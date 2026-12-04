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
// so adding a row means adding its aliases too. validRolesForProduct tries the
// normalized productType first, then the normalized productTypeKey; workspaces whose
// stamps lowercase-match no registered key fall back to the full legacy list.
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
	//
	// Deliberate inclusion: the jira rows keep the FULL Atlassian canonical candidate
	// set (atlassianRoles), including atlassian/customer and the roles Atlassian's
	// RoleId schema scopes to other products (guest/contributor/stakeholder on
	// non-Jira products). Absence of a role definition on a specific Jira site cannot
	// be verified offline: the Organizations REST API exposes no role-definition
	// enumeration endpoint. Trimming these rows risks removing roles real tenants do
	// carry. A tenant requesting such a role on a site without the definition hits
	// the grant-time 404 at the assign API; the pre-existing descriptive error there
	// is the backstop. --validate-workspace-roles=false restores full unfiltered
	// emission.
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
	"jira-product-discovery":  jpdRoles,
	// Aliases: display name ("Atlassian Analytics") and typeKey ("atlassian-analytics").
	"analytics":           analyticsRoles,
	"atlassian analytics": analyticsRoles,
	"atlassian-analytics": analyticsRoles,
	// Aliases: display name ("Jira Product Discovery") and typeKey ("jira-product-discovery").
	"jira product discovery": jpdRoles,
	"compass": {
		"atlassian/user",
		"atlassian/admin",
		"atlassian/user-access-admin",
		"atlassian/basic",
		"atlassian/site-admin",
		"atlassian/org-admin",
	},
}

// analyticsRoles is the registered role set for Atlassian Analytics products.
// All of that family's registry keys ("analytics", the display name "Atlassian
// Analytics" and the typeKey "atlassian-analytics") reference this same slice.
//
// Analytics MUST NOT include atlassian/basic: granting it on an Analytics site
// 404s at the vendor assign API with "No role definition found" (the P1 this
// registry fixes).
var analyticsRoles = []string{
	"atlassian/user",
	"atlassian/admin",
	"atlassian/user-access-admin",
	"atlassian/site-admin",
	"atlassian/org-admin",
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

// jpdRoles is the registered role set for Jira Product Discovery products.
// Both of that family's registry keys — the typeKey "jira-product-discovery" and
// the display name "Jira Product Discovery" — reference this same slice, matching
// the file's alias convention (jira shares atlassianRoles, jsm shares jsmRoles,
// analytics shares analyticsRoles).
var jpdRoles = []string{
	"atlassian/user",
	"atlassian/admin",
	"atlassian/user-access-admin",
	"atlassian/contributor",
	"atlassian/site-admin",
	"atlassian/org-admin",
}

// warnedUnknownProductTypes keys the normalized product type to struct{}{} values,
// making the unknown/missing-type warning one-shot per distinct registry gap: each
// unregistered type warns once per process without spamming the log for every
// workspace of that type. Concurrency-safe for parallel sync workers.
var warnedUnknownProductTypes sync.Map

// validRolesForProduct returns the registered roles for an Atlassian workspace
// product. It looks up BOTH profile stamps, in order: the normalized product type
// (attributes.type, the display name on real responses) first, then the normalized
// productTypeKey (the machine key) — so a workspace whose type is unknown but whose
// typeKey matches a registered row still gets the filtered set. Only when BOTH miss
// does it fall back to the full legacy atlassianRoles list with a one-shot Warn
// instead of failing the sync — the registry filtering is an enhancement for known
// types, never a deploy-time hazard. It still fails loudly for a matched type with an
// empty registered role set: that is a registry data bug, which no customer action can
// surface any other way. Callers wrap the returned error with %w.
func validRolesForProduct(ctx context.Context, productType, productTypeKey string) ([]string, error) {
	typeNorm := strings.ToLower(strings.TrimSpace(productType))
	keyNorm := strings.ToLower(strings.TrimSpace(productTypeKey))

	for _, normalized := range []string{typeNorm, keyNorm} {
		if normalized == "" {
			continue
		}
		roles, ok := workspaceRolesByProduct[normalized]
		if !ok {
			continue
		}

		// Developer-facing registry data bug: the remedies are intentionally omitted
		// here because no customer action can fix a registry defect — they request the
		// registry row change upstream, unlike the unknown/missing-type fallback below,
		// which keeps the sync running and names the customer-actionable remedies in
		// its Warn.
		if len(roles) == 0 {
			return nil, fmt.Errorf(
				"baton-atlassian: product type %q has an empty registered role set — this is a registry data bug",
				normalized,
			)
		}

		return roles, nil
	}

	// Both stamps missed: fall back with a Warn keyed on whichever raw stamp is set.
	warnRaw := productType
	if strings.TrimSpace(warnRaw) == "" {
		warnRaw = productTypeKey
	}
	warnUnknownProductType(ctx, warnRaw)
	return atlassianRoles, nil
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
