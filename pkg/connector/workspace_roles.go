package connector

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/grpc-ecosystem/go-grpc-middleware/logging/zap/ctxzap"
	"go.uber.org/zap"
)

// workspaceRolesByProduct maps an Atlassian workspace product type (the lowercase
// `attributes.type` string returned by the Admin API's workspaces endpoint) to the roles
// registered as available on that product.
//
// attributes.type carries the human display name on real API responses (e.g. "Jira
// Software", with the machine key in a separate `typeKey` field), so each product
// family is registered under BOTH forms, lowercased: the display name ("jira software")
// and the machine typeKey ("jira-software"). Alias keys point at the same role slice,
// so adding a row means adding its aliases too. Types that lowercase-match neither
// form fall back to the full legacy list (see validRolesForProduct).
//
// Source: Atlassian role/product documentation and the assign/revoke role API schema
// (POST /v1/orgs/{orgId}/users/{accountId}/roles/assign). The vendor API exposes no
// role-definition enumeration endpoint, so this registry is the per-product existence
// source for workspace role entitlements.
//
// Invariant: every value is a subset of atlassianRoles (the global candidate set).
// A known product type resolving to an empty slice is a registry data bug and fails
// loudly (see validRolesForProduct). Unknown or missing type strings fall back to the
// full legacy atlassianRoles list with a one-shot Warn, so an unregistered product
// type can never fail the whole sync on deploy; the registry keeps filtering the
// known types.
var workspaceRolesByProduct = map[string][]string{
	// Full candidate set: Jira-class sites carry every registered role (AC3 baseline).
	// Aliases: human display name ("Jira Software") and machine typeKey ("jira-software").
	"jira":          atlassianRoles,
	"jira software": atlassianRoles,
	"jira-software": atlassianRoles,
	"confluence": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/guest",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
	// Aliases: display name ("Jira Service Management") and typeKey
	// ("jira-service-management"); the contracted "jira-servicemanagement" form kept too.
	"jira-servicemanagement":  jsmRoles,
	"jira-service-management": jsmRoles,
	"jira service management": jsmRoles,
	"jsm":                     jsmRoles,
	"jira-product-discovery": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/contributor",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
	// Aliases: display name ("Jira Product Discovery") and typeKey ("jira-product-discovery").
	"jira product discovery": {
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
// All of that family's registry keys ("jsm", "jira-servicemanagement" and its display
// name / typeKey aliases) reference this same slice.
var jsmRoles = []string{
	"atlassian/user",
	"atlassian/admin",
	"atlassian/user-access-admin",
	"atlassian/customer",
	"atlassian/stakeholder",
	"atlassian/site-admin",
	"atlassian/org-admin",
}

// warnedUnknownProductTypes keys the normalized product type to struct{}{} values,
// making the unknown/missing-type warning one-shot per distinct registry gap: each
// unregistered type warns once per process without spamming the log for every
// workspace of that type. Concurrency-safe for parallel sync workers.
var warnedUnknownProductTypes sync.Map

// validRolesForProduct returns the registered roles for an Atlassian workspace product
// type. A missing/empty or unknown type falls back to the full legacy atlassianRoles
// list with a one-shot Warn instead of failing the sync — the registry filtering is an
// enhancement for known types, never a deploy-time hazard. It still fails loudly for a
// known type with an empty registered role set: that is a registry data bug, which no
// customer action can surface any other way. Callers wrap the returned error with %w.
func validRolesForProduct(ctx context.Context, productType string) ([]string, error) {
	normalized := strings.ToLower(strings.TrimSpace(productType))
	if normalized == "" {
		warnUnknownProductType(ctx, productType)
		return atlassianRoles, nil
	}

	roles, ok := workspaceRolesByProduct[normalized]
	if !ok {
		warnUnknownProductType(ctx, productType)
		return atlassianRoles, nil
	}

	// Developer-facing registry data bug: the remedies are intentionally omitted here
	// because no customer action can fix a registry defect — they request the registry
	// row change upstream, unlike the unknown/missing-type fallback above, which keeps
	// the sync running and names the customer-actionable remedies in its Warn.
	if len(roles) == 0 {
		return nil, fmt.Errorf(
			"baton-atlassian: product type %q has an empty registered role set — this is a registry data bug",
			productType,
		)
	}

	return roles, nil
}

// warnUnknownProductType emits the one-shot Warn naming both remedies: add a registry
// row for the type, or opt out of the registry filtering entirely with
// --validate-workspace-roles=false.
func warnUnknownProductType(ctx context.Context, productType string) {
	normalized := strings.ToLower(strings.TrimSpace(productType))
	if _, alreadyWarned := warnedUnknownProductTypes.LoadOrStore(normalized, struct{}{}); alreadyWarned {
		return
	}
	ctxzap.Extract(ctx).Warn(
		"baton-atlassian: unknown or missing workspace product type; emitting the full legacy role list for such workspaces",
		zap.String("product_type", productType),
		zap.String("remedy", "add a registry row for this product type, or run with --validate-workspace-roles=false"),
	)
}
