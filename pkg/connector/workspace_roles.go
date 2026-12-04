package connector

import (
	"fmt"
	"strings"
)

// workspaceRolesByProduct maps an Atlassian workspace product type (the lowercase
// `attributes.type` string returned by the Admin API's workspaces endpoint) to the roles
// registered as available on that product.
//
// Source: Atlassian role/product documentation and the assign/revoke role API schema
// (POST /v1/orgs/{orgId}/users/{accountId}/roles/assign). The vendor API exposes no
// role-definition enumeration endpoint, so this registry is the per-product existence
// source for workspace role entitlements.
//
// Invariant: every value is a subset of atlassianRoles (the global candidate set).
// A known product type resolving to an empty slice is a registry data bug and fails
// loudly (see validRolesForProduct). Unknown real-world type strings surface as the
// unknown-product-type error from validRolesForProduct.
var workspaceRolesByProduct = map[string][]string{
	// Full candidate set: Jira-class sites carry every registered role (AC3 baseline).
	"jira": atlassianRoles,
	"confluence": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/guest",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
	"jira-servicemanagement": jsmRoles,
	"jsm":                     jsmRoles,
	"jira-product-discovery": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/contributor",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
	"compass": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/basic",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
	// Analytics MUST NOT include atlassian/basic: granting it on an Analytics site
	// 404s at the vendor assign API with "No role definition found" (the P1 this
	// registry fixes).
	"analytics": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
}

// jsmRoles is the registered role set for Jira Service Management-class products.
// Both the "jsm" and "jira-servicemanagement" keys reference this same slice.
var jsmRoles = []string{
	"atlassian/user",
	"atlassian/admin",
	"atlassian/user-access-admin",
	"atlassian/customer",
	"atlassian/stakeholder",
	"atlassian/site-admin",
	"atlassian/org-admin",
}

// validRolesForProduct returns the registered roles for an Atlassian workspace product
// type. It fails loudly for a missing/empty type, an unknown type, and a known type
// with an empty registered role set; callers wrap the returned error with %w.
func validRolesForProduct(productType string) ([]string, error) {
	normalized := strings.ToLower(strings.TrimSpace(productType))
	if normalized == "" {
		return nil, fmt.Errorf("baton-atlassian: workspace product type is missing or empty; cannot determine which roles it defines — update the connector's product-role registry or disable workspace role validation")
	}

	roles, ok := workspaceRolesByProduct[normalized]
	if !ok {
		return nil, fmt.Errorf("baton-atlassian: unknown workspace product type %q; cannot determine which roles it defines — update the connector's product-role registry or disable workspace role validation", productType)
	}

	// Developer-facing registry data bug: the remedies are intentionally omitted here
	// because no customer action can fix a registry defect — they request the registry
	// row change upstream, unlike the unknown/missing-type errors below, which name
	// customer-actionable remedies.
	if len(roles) == 0 {
		return nil, fmt.Errorf("baton-atlassian: product type %q has an empty registered role set — this is a registry data bug", productType)
	}

	return roles, nil
}
