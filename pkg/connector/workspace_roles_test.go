package connector

import (
	"slices"
	"strings"
	"testing"
)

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
	t.Run("empty type", func(t *testing.T) {
		roles, err := validRolesForProduct("")
		if err == nil {
			t.Fatal("expected an error for an empty product type")
		}
		for _, want := range []string{"baton-atlassian:", "update the connector's product-role registry", "disable workspace role validation"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
		if roles != nil {
			t.Errorf("roles = %v, want nil on the error path", roles)
		}
	})

	t.Run("whitespace-only type", func(t *testing.T) {
		if _, err := validRolesForProduct("   "); err == nil {
			t.Fatal("expected an error for a whitespace-only product type")
		}
	})

	t.Run("unknown type", func(t *testing.T) {
		roles, err := validRolesForProduct("made-up-product")
		if err == nil {
			t.Fatal("expected an error for an unknown product type")
		}
		for _, want := range []string{"baton-atlassian:", "made-up-product", "update the connector's product-role registry", "disable workspace role validation"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
		if roles != nil {
			t.Errorf("roles = %v, want nil on the error path", roles)
		}
	})

	t.Run("type is normalized case and space", func(t *testing.T) {
		roles, err := validRolesForProduct("  Analytics ")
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

		roles, err := validRolesForProduct("temp-registry-bug")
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
		roles, err := validRolesForProduct("jira")
		if err != nil {
			t.Fatalf("validRolesForProduct: %v", err)
		}
		if len(roles) != len(atlassianRoles) {
			t.Errorf("jira roles = %v, want the full candidate set", roles)
		}
	})
}
