package connector

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/grpc-ecosystem/go-grpc-middleware/logging/zap/ctxzap"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// ctxWithWarnSink returns a ctx whose logger writes Warn+ entries to buf, so tests can
// observe the one-shot unknown-product-type warning.
func ctxWithWarnSink(t *testing.T) (context.Context, *bytes.Buffer) {
	t.Helper()

	buf := &bytes.Buffer{}
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	logger := zap.New(zapcore.NewCore(enc, zapcore.AddSync(buf), zap.WarnLevel))
	return ctxzap.ToContext(context.Background(), logger), buf
}

// resetWarnedUnknownProductTypes clears the per-type one-shot warning map, so tests
// start with no types already warned (never copies the sync.Map itself).
func resetWarnedUnknownProductTypes(t *testing.T) {
	t.Helper()
	warnedUnknownProductTypes.Range(func(key, _ any) bool {
		warnedUnknownProductTypes.Delete(key)
		return true
	})
}

// TestWorkspaceRolesRegistryInvariant pins the invariant documented on
// workspaceRolesByProduct: every registered role set is non-empty and every slug is a
// member of atlassianRoles (the global candidate set). A typo'd slug would otherwise
// silently drop that entitlement on the affected product types.
func TestWorkspaceRolesRegistryInvariant(t *testing.T) {
	for _, product := range []string{"jira", "analytics", "confluence", "jsm", "jira-servicemanagement", "jira-product-discovery", "compass"} {
		roles, ok := workspaceRolesByProduct[product]
		if !ok {
			t.Errorf("workspaceRolesByProduct missing required key %q", product)
			continue
		}
		if len(roles) == 0 {
			t.Errorf("workspaceRolesByProduct[%q] is empty — registry data bug", product)
		}
		for _, role := range roles {
			if !slices.Contains(atlassianRoles, role) {
				t.Errorf("workspaceRolesByProduct[%q] contains slug %q that is not a member of atlassianRoles", product, role)
			}
		}
	}
	if len(workspaceRolesByProduct["jira"]) != len(atlassianRoles) {
		t.Errorf("jira row has %d roles, want the full candidate set of %d", len(workspaceRolesByProduct["jira"]), len(atlassianRoles))
	}
	if !slices.Contains(workspaceRolesByProduct["analytics"], "atlassian/user") ||
		slices.Contains(workspaceRolesByProduct["analytics"], "atlassian/basic") {
		t.Errorf("analytics row must include registered roles and exclude atlassian/basic, got %v", workspaceRolesByProduct["analytics"])
	}
}

func TestValidRolesForProduct(t *testing.T) {
	t.Run("empty type falls back to the legacy list with a Warn", func(t *testing.T) {
		ctx, warnBuf := ctxWithWarnSink(t)
		resetWarnedUnknownProductTypes(t)

		roles, err := validRolesForProduct(ctx, "")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v (an empty type must fall back, not fail the sync)", err)
		}
		if !reflect.DeepEqual(roles, atlassianRoles) {
			t.Errorf("roles = %v, want the full legacy atlassianRoles list %v", roles, atlassianRoles)
		}
		for _, want := range []string{"unknown or missing workspace product type", "--validate-workspace-roles=false"} {
			if !strings.Contains(warnBuf.String(), want) {
				t.Errorf("Warn %q missing %q", warnBuf.String(), want)
			}
		}
	})

	t.Run("whitespace-only type falls back to the legacy list", func(t *testing.T) {
		resetWarnedUnknownProductTypes(t)

		roles, err := validRolesForProduct(context.Background(), "   ")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if !reflect.DeepEqual(roles, atlassianRoles) {
			t.Errorf("roles = %v, want the full legacy atlassianRoles list %v", roles, atlassianRoles)
		}
	})

	t.Run("unknown type falls back to the legacy list with a Warn", func(t *testing.T) {
		ctx, warnBuf := ctxWithWarnSink(t)
		resetWarnedUnknownProductTypes(t)

		roles, err := validRolesForProduct(ctx, "made-up-product")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v (an unknown type must fall back, not fail the sync)", err)
		}
		if !reflect.DeepEqual(roles, atlassianRoles) {
			t.Errorf("roles = %v, want the full legacy atlassianRoles list %v", roles, atlassianRoles)
		}
		for _, want := range []string{"unknown or missing workspace product type", "--validate-workspace-roles=false"} {
			if !strings.Contains(warnBuf.String(), want) {
				t.Errorf("Warn %q missing %q", warnBuf.String(), want)
			}
		}
	})

	t.Run("each distinct unknown type warns once, same type does not double-warn", func(t *testing.T) {
		ctx, warnBuf := ctxWithWarnSink(t)
		resetWarnedUnknownProductTypes(t)

		for _, productType := range []string{"made-up-product", "made-up-product", "another-made-up"} {
			if _, err := validRolesForProduct(ctx, productType); err != nil {
				t.Fatalf("validRolesForProduct(%q): %v", productType, err)
			}
		}
		if got := strings.Count(warnBuf.String(), "unknown or missing workspace product type"); got != 2 {
			t.Errorf("Warn fired %d times, want exactly 2: one per distinct unknown type (made-up-product, another-made-up), none for the repeat", got)
		}
	})

	t.Run("type is normalized case and space", func(t *testing.T) {
		roles, err := validRolesForProduct(context.Background(), "  Analytics ")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if !slices.Contains(roles, "atlassian/user") || slices.Contains(roles, "atlassian/basic") {
			t.Errorf("roles = %v, want the analytics set without atlassian/basic", roles)
		}
	})

	t.Run("known type with empty registered set", func(t *testing.T) {
		workspaceRolesByProduct["temp-registry-bug"] = []string{}
		defer delete(workspaceRolesByProduct, "temp-registry-bug")

		roles, err := validRolesForProduct(context.Background(), "temp-registry-bug")
		if err == nil {
			t.Fatal("expected an error for a known type with an empty registered role set")
		}
		if !strings.Contains(err.Error(), "empty registered role set") || !strings.Contains(err.Error(), "baton-atlassian:") {
			t.Errorf("error %q missing registry-data-bug content", err.Error())
		}
		if roles != nil {
			t.Errorf("roles = %v, want nil on the error path", roles)
		}
	})

	t.Run("jira returns the full candidate set", func(t *testing.T) {
		roles, err := validRolesForProduct(context.Background(), "jira")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if len(roles) != len(atlassianRoles) {
			t.Errorf("jira roles = %v, want the full candidate set", roles)
		}
	})
}
