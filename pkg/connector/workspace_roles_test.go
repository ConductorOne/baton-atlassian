package connector

import (
	"reflect"
	"slices"
	"testing"
)

// A misspelled role or a key that isn't lowercase would silently exclude nothing.
func TestUnavailableWorkspaceRolesEntries(t *testing.T) {
	for product, roles := range unavailableWorkspaceRoles {
		if product != normalizeProduct(product) {
			t.Errorf("key %q is not normalized", product)
		}
		for _, role := range roles {
			if !slices.Contains(atlassianRoles, role) {
				t.Errorf("%s lists unknown role %q", product, role)
			}
		}
	}
}

func TestAvailableWorkspaceRoles(t *testing.T) {
	common := []string{"atlassian/user", "atlassian/user-access-admin", "atlassian/admin"}
	admins := []string{"atlassian/site-admin", "atlassian/org-admin"}
	withGuest := slices.Concat(common, []string{"atlassian/guest"}, admins)
	withoutGuest := slices.Concat(common, admins)
	withoutBasic := slices.DeleteFunc(slices.Clone(atlassianRoles), func(r string) bool { return r == "atlassian/basic" })

	tests := []struct {
		name, productType, productTypeKey string
		want                              []string
	}{
		{"analytics by display name", "Analytics", "", withoutBasic},
		{"confluence keeps guest", "Confluence", "confluence", withGuest},
		{"jira software by type key", "Jira Software", "jira-software", withGuest},
		{"rovo", "Rovo", "rovo", withoutGuest},
		{"bitbucket", "Bitbucket", "bitbucket", withoutGuest},
		{"case and spaces are ignored", "  ROVO ", "", withoutGuest},
		{"unverified product keeps every role", "Jira Service Management", "jira-servicedesk", atlassianRoles},
		{"assets", "Assets", "cmdb", withoutGuest},
		{"studio", "Studio", "studio", withoutGuest},
		{"jira administration", "Jira Administration", "jira", slices.Concat([]string{"atlassian/admin"}, admins)},
		{"bare jira type key keeps every role", "Jira", "jira", atlassianRoles},
		{"unknown product keeps every role", "New Product", "new-product", atlassianRoles},
		{"missing product keeps every role", "", "", atlassianRoles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := availableWorkspaceRoles(tt.productType, tt.productTypeKey); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("roles = %v, want %v", got, tt.want)
			}
		})
	}
}
