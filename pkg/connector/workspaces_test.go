package connector

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/conductorone/baton-atlassian/pkg/client"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/types/resource"
)

const testWorkspaceID = "ws-1"
const testWorkspaceName = "Engineering"

// newWorkspaceFixture builds an httptest server answering ListWorkspaces with a single
// workspace whose attributes.type is productType, plus the workspace resource produced
// by parseIntoWorkspaceResource from that fixture.
func newWorkspaceFixture(t *testing.T, productType string) (*client.AtlassianClient, *v2.Resource) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/orgs/org/workspaces" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		body := fmt.Sprintf(
			`{"data":[{"id":%q,"type":"workspace","attributes":{"name":%q,"typeKey":"%s","type":"%s"}}],"links":{"next":"","prev":"","self":""}}`,
			testWorkspaceID, testWorkspaceName, productType, productType,
		)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	ctx := context.Background()
	c, err := client.New(ctx, client.WithAccessToken("token"), client.WithOrganizationID("org"), client.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}

	workspaces, _, err := c.ListWorkspaces(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(workspaces) != 1 {
		t.Fatalf("expected 1 workspace fixture, got %d", len(workspaces))
	}

	wsResource, err := parseIntoWorkspaceResource(workspaces[0])
	if err != nil {
		t.Fatal(err)
	}

	return c, wsResource
}

func newTestWorkspaceBuilder(c *client.AtlassianClient, validateWorkspaceRoles bool) *workspaceBuilder {
	return &workspaceBuilder{
		client:                 c,
		validateWorkspaceRoles: validateWorkspaceRoles,
	}
}

// extractedRoles runs each entitlement's composite Id through extractIDsFromEntitlements
// (the exact path Grant/Revoke use) and returns the bare role slugs.
func extractedRoles(t *testing.T, ents []*v2.Entitlement) []string {
	t.Helper()

	roles := make([]string, 0, len(ents))
	for _, ent := range ents {
		workspaceID, roleID, err := extractIDsFromEntitlements(ent.Id)
		if err != nil {
			t.Fatalf("extractIDsFromEntitlements(%q): %v", ent.Id, err)
		}
		if workspaceID != testWorkspaceID {
			t.Errorf("workspaceID = %q, want %q", workspaceID, testWorkspaceID)
		}
		roles = append(roles, roleID)
	}
	return roles
}

func TestWorkspaceEntitlementsValidation(t *testing.T) {
	fullSet := []string{
		"atlassian/user",
		"atlassian/user-access-admin",
		"atlassian/admin",
		"atlassian/guest",
		"atlassian/contributor",
		"atlassian/customer",
		"atlassian/basic",
		"atlassian/stakeholder",
		"atlassian/site-admin",
		"atlassian/org-admin",
	}
	analyticsSet := []string{
		"atlassian/user",
		"atlassian/user-access-admin",
		"atlassian/admin",
		"atlassian/site-admin",
		"atlassian/org-admin",
	}

	t.Run("analytics site emits only registered roles", func(t *testing.T) {
		c, wsResource := newWorkspaceFixture(t, "analytics")
		b := newTestWorkspaceBuilder(c, true)

		ents, _, _, err := b.Entitlements(context.Background(), wsResource, nil)
		if err != nil {
			t.Fatalf("Entitlements: %v", err)
		}

		got := extractedRoles(t, ents)
		if !reflect.DeepEqual(got, analyticsSet) {
			t.Errorf("roles = %v, want %v", got, analyticsSet)
		}
		for _, excluded := range []string{"atlassian/basic", "atlassian/guest", "atlassian/customer", "atlassian/stakeholder", "atlassian/contributor"} {
			for _, role := range got {
				if role == excluded {
					t.Errorf("analytics site emitted excluded role %s", excluded)
				}
			}
		}
	})

	t.Run("full site emits the legacy set byte-identically", func(t *testing.T) {
		c, wsResource := newWorkspaceFixture(t, "jira")
		b := newTestWorkspaceBuilder(c, true)

		ents, _, _, err := b.Entitlements(context.Background(), wsResource, nil)
		if err != nil {
			t.Fatalf("Entitlements: %v", err)
		}

		got := extractedRoles(t, ents)
		if !reflect.DeepEqual(got, fullSet) {
			t.Errorf("roles = %v, want the full atlassianRoles set in candidate order %v", got, fullSet)
		}

		// Assert the exact legacy construction for EVERY entitlement, not just ents[0].
		legacyDisplayName := fmt.Sprintf("jira: %s", testWorkspaceName)
		for i, ent := range ents {
			foundUser, foundGroup := false, false
			for _, rt := range ent.GrantableTo {
				if rt.Id == userResourceType.Id {
					foundUser = true
				}
				if rt.Id == groupResourceType.Id {
					foundGroup = true
				}
			}
			if !foundUser || !foundGroup {
				t.Errorf("ent %d grantable-to targets = %v, want user and group resource types", i, ent.GrantableTo)
			}
			wantDisplay := fmt.Sprintf("%s on %s", fullSet[i], legacyDisplayName)
			if ent.DisplayName != wantDisplay {
				t.Errorf("ent %d DisplayName = %q, want %q", i, ent.DisplayName, wantDisplay)
			}
			wantDescription := fmt.Sprintf("Role '%s' applied in %s.", fullSet[i], legacyDisplayName)
			if ent.Description != wantDescription {
				t.Errorf("ent %d Description = %q, want %q", i, ent.Description, wantDescription)
			}
		}
	})

	t.Run("unknown product type falls back to the legacy list with a Warn", func(t *testing.T) {
		c, wsResource := newWorkspaceFixture(t, "made-up-product")
		b := newTestWorkspaceBuilder(c, true)

		ctx, warnBuf := ctxWithWarnSink(t)
		warnUnknownProductOnce = sync.Once{}

		ents, _, _, err := b.Entitlements(ctx, wsResource, nil)
		if err != nil {
			t.Fatalf("Entitlements: %v (an unknown product type must fall back, not fail the sync)", err)
		}
		if got := extractedRoles(t, ents); !reflect.DeepEqual(got, fullSet) {
			t.Errorf("roles = %v, want the full legacy atlassianRoles set %v", got, fullSet)
		}
		for _, want := range []string{"unknown or missing workspace product type", "--validate-workspace-roles=false"} {
			if !strings.Contains(warnBuf.String(), want) {
				t.Errorf("Warn %q missing %q", warnBuf.String(), want)
			}
		}
	})

	t.Run("missing type falls back to the legacy list with a Warn", func(t *testing.T) {
		c, wsResource := newWorkspaceFixture(t, "")
		b := newTestWorkspaceBuilder(c, true)

		ctx, warnBuf := ctxWithWarnSink(t)
		warnUnknownProductOnce = sync.Once{}

		ents, _, _, err := b.Entitlements(ctx, wsResource, nil)
		if err != nil {
			t.Fatalf("Entitlements: %v (a missing product type must fall back, not fail the sync)", err)
		}
		if got := extractedRoles(t, ents); !reflect.DeepEqual(got, fullSet) {
			t.Errorf("roles = %v, want the full legacy atlassianRoles set %v", got, fullSet)
		}
		for _, want := range []string{"unknown or missing workspace product type", "--validate-workspace-roles=false"} {
			if !strings.Contains(warnBuf.String(), want) {
				t.Errorf("Warn %q missing %q", warnBuf.String(), want)
			}
		}
	})

	t.Run("flag off emits the full legacy list for every type", func(t *testing.T) {
		for _, productType := range []string{"analytics", "made-up-product"} {
			t.Run(productType, func(t *testing.T) {
				c, wsResource := newWorkspaceFixture(t, productType)
				b := newTestWorkspaceBuilder(c, false)

				ents, _, _, err := b.Entitlements(context.Background(), wsResource, nil)
				if err != nil {
					t.Fatalf("Entitlements: %v", err)
				}

				got := extractedRoles(t, ents)
				if !reflect.DeepEqual(got, fullSet) {
					t.Errorf("flag-off roles = %v, want the full legacy list %v", got, fullSet)
				}
			})
		}
	})
}

func TestParseIntoWorkspaceResourceStampsProfile(t *testing.T) {
	c, _ := newWorkspaceFixture(t, "analytics")
	workspaces, _, err := c.ListWorkspaces(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}

	r, err := parseIntoWorkspaceResource(workspaces[0])
	if err != nil {
		t.Fatal(err)
	}

	profile := resource.GetProfile(r)
	if profile == nil {
		t.Fatal("expected a stamped profile, got nil")
	}
	productType, ok := resource.GetProfileStringValue(profile, "productType")
	if !ok || productType != "analytics" {
		t.Errorf("productType = %q, ok = %v; want \"analytics\", true", productType, ok)
	}
	productTypeKey, ok := resource.GetProfileStringValue(profile, "productTypeKey")
	if !ok || productTypeKey != "analytics" {
		t.Errorf("productTypeKey = %q, ok = %v; want \"analytics\", true", productTypeKey, ok)
	}
}

func TestWorkspaceEntitlementSlugRoundTrip(t *testing.T) {
	c, wsResource := newWorkspaceFixture(t, "jira")
	b := newTestWorkspaceBuilder(c, true)

	ents, _, _, err := b.Entitlements(context.Background(), wsResource, nil)
	if err != nil {
		t.Fatalf("Entitlements: %v", err)
	}
	if len(ents) != len(atlassianRoles) {
		t.Fatalf("emitted %d entitlements, want %d", len(ents), len(atlassianRoles))
	}

	for _, ent := range ents {
		workspaceID, roleID, err := extractIDsFromEntitlements(ent.Id)
		if err != nil {
			t.Fatalf("extractIDsFromEntitlements(%q): %v", ent.Id, err)
		}
		if workspaceID != testWorkspaceID {
			t.Errorf("workspaceID = %q, want %q", workspaceID, testWorkspaceID)
		}
		if !strings.HasPrefix(roleID, "atlassian/") {
			t.Errorf("roleID %q is not an atlassian role slug", roleID)
		}
		wantRoleID := fmt.Sprintf("role:%s", roleID)
		if !strings.HasSuffix(ent.Id, wantRoleID) {
			t.Errorf("entitlement Id %q does not end with %q", ent.Id, wantRoleID)
		}
	}
}
