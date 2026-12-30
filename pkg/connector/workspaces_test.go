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

func newTestWorkspaceBuilder(t *testing.T, offerAll bool, handler http.HandlerFunc) *workspaceBuilder {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := client.New(context.Background(), client.WithAccessToken("token"), client.WithOrganizationID("org"), client.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	return newWorkspaceBuilder(c, offerAll)
}

// listWorkspace returns the builder and the resource List produces for a workspace with the
// given product.
func listWorkspace(t *testing.T, offerAll bool, productType, productTypeKey string) (*workspaceBuilder, *v2.Resource) {
	t.Helper()
	b := newTestWorkspaceBuilder(t, offerAll, func(w http.ResponseWriter, r *http.Request) {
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
	_, ws := listWorkspace(t, false, "Jira Software", "jira-software")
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
		offerAll                          bool
		want                              []string
	}{
		// "Jira Software" is not a key, so this only passes if typeKey is read.
		{"filtered by type key", "Jira Software", "jira-software", false, jiraSoftware},
		// The type key is unknown here, so this only passes if type is read.
		{"filtered by display name", "Analytics", "some-key", false, without("atlassian/basic")},
		{"unknown product", "New Product", "new-product", false, atlassianRoles},
		{"every role offered", "Jira Software", "jira-software", true, atlassianRoles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, ws := listWorkspace(t, tt.offerAll, tt.productType, tt.productTypeKey)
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

func TestWorkspaceProvisioning(t *testing.T) {
	ws := &v2.Resource{Id: &v2.ResourceId{ResourceType: workspaceResourceType.Id, Resource: testWorkspaceID}}
	ent := entitlement.NewPermissionEntitlement(ws, "role:atlassian/user")

	type request struct{ path, role, resource string }
	provision := func(t *testing.T, principalType *v2.ResourceType, statusCode int) ([]request, error, error) {
		t.Helper()
		var requests []request
		b := newTestWorkspaceBuilder(t, false, func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Role, Resource string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
			}
			requests = append(requests, request{r.URL.Path, body.Role, body.Resource})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(statusCode)
			if statusCode == http.StatusNotFound {
				_, _ = w.Write([]byte(`{"errors":[{"code":"ADMIN-UAM-404-1","status":"404","title":"Unknown Resource","detail":"No role definition found"}]}`))
			}
		})
		principal := &v2.Resource{Id: &v2.ResourceId{ResourceType: principalType.Id, Resource: "p1"}}
		_, grantErr := b.Grant(context.Background(), principal, ent)
		_, revokeErr := b.Revoke(context.Background(), grant.NewGrant(ws, "role:atlassian/user", principal))
		return requests, grantErr, revokeErr
	}

	t.Run("group is rejected without calling Atlassian", func(t *testing.T) {
		requests, grantErr, revokeErr := provision(t, groupResourceType, http.StatusNoContent)
		for _, err := range []error{grantErr, revokeErr} {
			if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "baton-atlassian: only users") {
				t.Errorf("error = %v, want a users-only InvalidArgument error", err)
			}
		}
		if len(requests) != 0 {
			t.Errorf("unexpected requests %v", requests)
		}
	})

	t.Run("user is granted and revoked", func(t *testing.T) {
		requests, grantErr, revokeErr := provision(t, userResourceType, http.StatusNoContent)
		if grantErr != nil || revokeErr != nil {
			t.Fatalf("grant: %v, revoke: %v", grantErr, revokeErr)
		}
		want := []request{
			{"/v1/orgs/org/users/p1/roles/assign", "atlassian/user", testWorkspaceID},
			{"/v1/orgs/org/users/p1/roles/revoke", "atlassian/user", testWorkspaceID},
		}
		if !reflect.DeepEqual(requests, want) {
			t.Errorf("requests = %v, want %v", requests, want)
		}
	})

	t.Run("Atlassian error names the role and workspace", func(t *testing.T) {
		_, grantErr, revokeErr := provision(t, userResourceType, http.StatusNotFound)
		for action, err := range map[string]error{"assign": grantErr, "revoke": revokeErr} {
			want := "baton-atlassian: failed to " + action + " role atlassian/user on workspace " + testWorkspaceID
			if status.Code(err) != codes.NotFound || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "No role definition found") {
				t.Errorf("%s error = %v", action, err)
			}
		}
	})
}
