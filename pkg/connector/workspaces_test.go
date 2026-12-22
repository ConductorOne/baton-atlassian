package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/conductorone/baton-atlassian/pkg/client"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/pagination"
	"github.com/conductorone/baton-sdk/pkg/types/entitlement"
	"github.com/conductorone/baton-sdk/pkg/types/grant"
	"github.com/conductorone/baton-sdk/pkg/types/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const testWorkspaceID = "ari:cloud:jira-software::site/ws-1"

func newTestWorkspaceBuilder(t *testing.T, validate bool, handler http.HandlerFunc) *workspaceBuilder {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := client.New(context.Background(), client.WithAccessToken("token"), client.WithOrganizationID("org"), client.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	return newWorkspaceBuilder(c, validate)
}

// listWorkspace returns the builder and the resource List produces for a workspace with the
// given product.
func listWorkspace(t *testing.T, validate bool, productType, productTypeKey string) (*workspaceBuilder, *v2.Resource) {
	t.Helper()
	b := newTestWorkspaceBuilder(t, validate, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/orgs/org/workspaces" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{map[string]any{
				"id":         testWorkspaceID,
				"attributes": map[string]any{"name": "Engineering", "type": productType, "typeKey": productTypeKey},
			}},
		})
	})
	resources, _, _, err := b.List(context.Background(), nil, &pagination.Token{})
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 1 {
		t.Fatalf("got %d workspaces, want 1", len(resources))
	}
	return b, resources[0]
}

func TestWorkspaceListSetsProductProfile(t *testing.T) {
	_, ws := listWorkspace(t, true, "Jira Software", "jira-software")
	profile := resource.GetProfile(ws)
	if got, _ := resource.GetProfileStringValue(profile, profileProductType); got != "Jira Software" {
		t.Errorf("productType = %q", got)
	}
	if got, _ := resource.GetProfileStringValue(profile, profileProductTypeKey); got != "jira-software" {
		t.Errorf("productTypeKey = %q", got)
	}
}

func TestWorkspaceEntitlements(t *testing.T) {
	without := func(excluded ...string) []string {
		return slices.DeleteFunc(slices.Clone(atlassianRoles), func(r string) bool { return slices.Contains(excluded, r) })
	}
	jiraSoftware := without("atlassian/contributor", "atlassian/customer", "atlassian/basic", "atlassian/stakeholder")

	tests := []struct {
		name, productType, productTypeKey string
		validate                          bool
		want                              []string
	}{
		// "Jira Software" is not a key, so this only passes if typeKey is read.
		{"filtered by type key", "Jira Software", "jira-software", true, jiraSoftware},
		// The type key is unknown here, so this only passes if type is read.
		{"filtered by display name", "Analytics", "some-key", true, without("atlassian/basic")},
		{"unknown product", "Studio", "studio", true, atlassianRoles},
		{"validation disabled", "Jira Software", "jira-software", false, atlassianRoles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, ws := listWorkspace(t, tt.validate, tt.productType, tt.productTypeKey)
			ents, _, _, err := b.Entitlements(context.Background(), ws, nil)
			if err != nil {
				t.Fatal(err)
			}

			var got []string
			for _, ent := range ents {
				workspaceID, role, err := extractIDsFromEntitlements(ent.Id)
				if err != nil {
					t.Fatal(err)
				}
				if workspaceID != testWorkspaceID {
					t.Errorf("workspace ID = %q, want %q", workspaceID, testWorkspaceID)
				}
				got = append(got, role)

				if want := "workspace:" + testWorkspaceID + ":role:" + role; ent.Id != want {
					t.Errorf("entitlement ID = %q, want %q", ent.Id, want)
				}
				if want := role + " on " + tt.productType + ": Engineering"; ent.DisplayName != want {
					t.Errorf("display name = %q, want %q", ent.DisplayName, want)
				}
				if len(ent.GrantableTo) != 1 || ent.GrantableTo[0].Id != userResourceType.Id {
					t.Errorf("%s grantable to %v, want only users", role, ent.GrantableTo)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("roles = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWorkspaceProvisioningPrincipal(t *testing.T) {
	ws := &v2.Resource{Id: &v2.ResourceId{ResourceType: workspaceResourceType.Id, Resource: testWorkspaceID}}
	ent := entitlement.NewPermissionEntitlement(ws, "role:atlassian/user")

	provision := func(t *testing.T, principalType *v2.ResourceType) ([]string, error, error) {
		t.Helper()
		var paths []string
		b := newTestWorkspaceBuilder(t, true, func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		})
		principal := &v2.Resource{Id: &v2.ResourceId{ResourceType: principalType.Id, Resource: "p1"}}
		_, grantErr := b.Grant(context.Background(), principal, ent)
		_, revokeErr := b.Revoke(context.Background(), grant.NewGrant(ws, "role:atlassian/user", principal))
		return paths, grantErr, revokeErr
	}

	t.Run("group is rejected without calling Atlassian", func(t *testing.T) {
		paths, grantErr, revokeErr := provision(t, groupResourceType)
		for _, err := range []error{grantErr, revokeErr} {
			if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "baton-atlassian: only users") {
				t.Errorf("error = %v, want a users-only InvalidArgument error", err)
			}
		}
		if len(paths) != 0 {
			t.Errorf("unexpected requests %v", paths)
		}
	})

	t.Run("user is granted and revoked", func(t *testing.T) {
		paths, grantErr, revokeErr := provision(t, userResourceType)
		if grantErr != nil || revokeErr != nil {
			t.Fatalf("grant: %v, revoke: %v", grantErr, revokeErr)
		}
		want := []string{"/v1/orgs/org/users/p1/roles/assign", "/v1/orgs/org/users/p1/roles/revoke"}
		if !reflect.DeepEqual(paths, want) {
			t.Errorf("requests = %v, want %v", paths, want)
		}
	})
}
