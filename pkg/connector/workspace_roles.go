package connector

import (
	"slices"
	"strings"
)

// unavailableWorkspaceRoles lists, per product, the roles Atlassian's assign endpoint
// (POST /v1/orgs/{orgId}/users/{userId}/roles/assign) rejects with a 404
// "No role definition found". Those roles are not emitted as entitlements unless
// offer-all-workspace-roles is on.
//
// Atlassian publishes neither a role list per product nor an endpoint to discover it, so
// only add a role here after seeing that 404 for it on that product. A role left out by
// mistake hides access people really hold: users.go and groups.go emit a grant for every
// role Atlassian reports, and the grant would reference an entitlement that doesn't exist.
//
// The analytics entry comes from a failed customer grant (CXH-2262), and only atlassian/basic
// was checked there. The others were observed on a test organization on 2026-12-22 by calling
// the endpoint for each role listed.
//
// "Unsupported role" (400) is not enough to exclude a role. Atlassian returns it for
// atlassian/guest on Confluence, where groups do hold that role.
//
// Keys are lowercase values of the workspace's attributes.typeKey ("jira-software") or
// attributes.type ("Analytics"). Jira Administration uses its type because its typeKey is
// just "jira". Products not listed here keep every role.
var unavailableWorkspaceRoles = map[string][]string{
	"analytics": {
		"atlassian/basic",
	},
	// Assets.
	"cmdb": {
		"atlassian/guest",
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
	"bitbucket": {
		"atlassian/guest",
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
	"confluence": {
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
	// App admin is the only role Atlassian defines here.
	"jira administration": {
		"atlassian/user",
		"atlassian/user-access-admin",
		"atlassian/guest",
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
	"jira-software": {
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
	"rovo": {
		"atlassian/guest",
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
	"studio": {
		"atlassian/guest",
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
	},
}

// availableWorkspaceRoles returns atlassianRoles, in order, without the roles known to be
// unavailable for the product. Either value may be empty or unknown.
func availableWorkspaceRoles(productType, productTypeKey string) []string {
	unavailable := slices.Concat(
		unavailableWorkspaceRoles[normalizeProduct(productType)],
		unavailableWorkspaceRoles[normalizeProduct(productTypeKey)],
	)

	roles := make([]string, 0, len(atlassianRoles))
	for _, role := range atlassianRoles {
		if !slices.Contains(unavailable, role) {
			roles = append(roles, role)
		}
	}
	return roles
}

func normalizeProduct(product string) string {
	return strings.ToLower(strings.TrimSpace(product))
}
