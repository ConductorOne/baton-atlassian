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
	// Range over the map directly so every row — current and future — is checked; a
	// row added later cannot escape these invariants by being left off a hardcoded list.
	for product, roles := range workspaceRolesByProduct {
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

		roles, err := validRolesForProduct(ctx, "", "")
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

		roles, err := validRolesForProduct(context.Background(), "   ", "")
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

		roles, err := validRolesForProduct(ctx, "made-up-product", "")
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
			if _, err := validRolesForProduct(ctx, productType, ""); err != nil {
				t.Fatalf("validRolesForProduct(%q): %v", productType, err)
			}
		}
		if got := strings.Count(warnBuf.String(), "unknown or missing workspace product type"); got != 2 {
			t.Errorf("Warn fired %d times, want exactly 2: one per distinct unknown type (made-up-product, another-made-up), none for the repeat", got)
		}
	})

	t.Run("type is normalized case and space", func(t *testing.T) {
		roles, err := validRolesForProduct(context.Background(), "  Analytics ", "")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if !slices.Contains(roles, "atlassian/user") || slices.Contains(roles, "atlassian/basic") {
			t.Errorf("roles = %v, want the analytics set without atlassian/basic", roles)
		}
	})

	t.Run("type unknown but typeKey matches a registered row is filtered, not fallback", func(t *testing.T) {
		// Real response shape: attributes.type carries a display name the registry
		// does not key on, while the stamped productTypeKey matches. The typeKey
		// lookup must win over the fallback.
		roles, err := validRolesForProduct(context.Background(), "Some Unregistered Display Name", "atlassian-analytics")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if !reflect.DeepEqual(roles, analyticsRoles) {
			t.Errorf("roles = %v, want the analytics set via the productTypeKey lookup", roles)
		}
	})

	t.Run("productType miss is tried first, typeKey second", func(t *testing.T) {
		// Both stamps registered: productType wins (its row is the lookup result).
		roles, err := validRolesForProduct(context.Background(), "Analytics", "jira")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if !reflect.DeepEqual(roles, analyticsRoles) {
			t.Errorf("roles = %v, want the analytics row (productType has precedence)", roles)
		}
	})

	t.Run("both stamps miss falls back with a Warn", func(t *testing.T) {
		ctx, warnBuf := ctxWithWarnSink(t)
		resetWarnedUnknownProductTypes(t)

		roles, err := validRolesForProduct(ctx, "made-up-product", "made-up-key")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v (both stamps missing must fall back, not fail the sync)", err)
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

	t.Run("missing type but matching typeKey is filtered, not fallback", func(t *testing.T) {
		// Profile missing attributes.type entirely but productTypeKey stamped.
		roles, err := validRolesForProduct(context.Background(), "", "Atlassian Analytics")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if !reflect.DeepEqual(roles, analyticsRoles) {
			t.Errorf("roles = %v, want the analytics set via the productTypeKey lookup", roles)
		}
	})

	t.Run("known type with empty registered set", func(t *testing.T) {
		workspaceRolesByProduct["temp-registry-bug"] = []string{}
		defer delete(workspaceRolesByProduct, "temp-registry-bug")

		roles, err := validRolesForProduct(context.Background(), "temp-registry-bug", "")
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

	t.Run("real-world attributes.type forms resolve to the right row", func(t *testing.T) {
		// Real API responses carry the human display name in attributes.type and the
		// machine key in a separate typeKey field; every evidenced form must match a row.
		cases := []struct {
			productType    string
			productTypeKey string
			want           []string
		}{
			{"Jira Software", "", atlassianRoles},
			{"jira-software", "", atlassianRoles},
			{"jira", "", atlassianRoles},
			{"Jira Service Management", "", jsmRoles},
			{"jira-service-management", "", jsmRoles},
			{"jira-servicemanagement", "", jsmRoles},
			{"Jira Product Discovery", "", workspaceRolesByProduct["jira-product-discovery"]},
			{"jira-product-discovery", "", workspaceRolesByProduct["jira-product-discovery"]},
			// Analytics family: the bare key, the display name and the typeKey form.
			{"Analytics", "", analyticsRoles},
			{"Atlassian Analytics", "", analyticsRoles},
			{"atlassian-analytics", "", analyticsRoles},
			{"Confluence", "", workspaceRolesByProduct["confluence"]},
			{"Compass", "", workspaceRolesByProduct["compass"]},
		}
		for _, tc := range cases {
			roles, err := validRolesForProduct(context.Background(), tc.productType, tc.productTypeKey)
			if err != nil {
				t.Fatalf("validRolesForProduct(%q): %v", tc.productType, err)
			}
			if !reflect.DeepEqual(roles, tc.want) {
				t.Errorf("validRolesForProduct(%q) = %v, want %v", tc.productType, roles, tc.want)
			}
		}
	})

	t.Run("jira returns the full candidate set", func(t *testing.T) {
		roles, err := validRolesForProduct(context.Background(), "jira", "")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if len(roles) != len(atlassianRoles) {
			t.Errorf("jira roles = %v, want the full candidate set", roles)
		}
	})
}
