package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// fakeTeamMemberAPI mimics the Sentry endpoints for one organization member and one team. Like
// Sentry, it lists a membership without an explicit role with a null role.
type fakeTeamMemberAPI struct {
	mu      sync.Mutex
	onTeam  bool
	role    any
	creates int
	// needsApproval makes adding the member create an access request instead.
	needsApproval bool
	// failRoleUpdate makes role updates return 400.
	failRoleUpdate bool
	// failMemberRead makes reading the member return 400.
	failMemberRead bool
	// failReadAfterRoleUpdate makes reading the member return 400 once the role was updated.
	failReadAfterRoleUpdate bool
	// noTeamRoles makes the member's list of available team roles empty.
	noTeamRoles bool
}

func (f *fakeTeamMemberAPI) set(fn func(f *fakeTeamMemberAPI)) func() {
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		fn(f)
	}
}

func newFakeTeamMemberAPI(t *testing.T) (*fakeTeamMemberAPI, *httptest.Server) {
	t.Helper()
	f := &fakeTeamMemberAPI{}

	const memberPath = "/api/0/organizations/my-org/members/1/"
	const teamPath = memberPath + "teams/my-team/"
	orgRoles := []map[string]any{{"id": "member", "minimumTeamRole": "contributor"}}
	teamRoles := []map[string]any{{"id": "contributor"}, {"id": "admin"}}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/0/internal/health/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"healthy":{}}`))
	})
	mux.HandleFunc("GET /api/0/organizations/my-org/{$}", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "1", "slug": "my-org", "name": "My Org", "orgRoleList": orgRoles, "teamRoleList": teamRoles,
		})
	})
	mux.HandleFunc("GET "+memberPath+"{$}", func(w http.ResponseWriter, r *http.Request) {
		if f.failMemberRead {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		memberships := []map[string]any{{"teamSlug": "other-team", "role": "admin"}}
		if f.onTeam {
			memberships = append(memberships, map[string]any{"teamSlug": "my-team", "role": f.role})
		}
		available := teamRoles
		if f.noTeamRoles {
			available = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "1", "orgRole": "member", "orgRoleList": orgRoles, "teamRoleList": available, "teamRoles": memberships,
		})
	})
	mux.HandleFunc("POST "+teamPath, func(w http.ResponseWriter, r *http.Request) {
		if f.onTeam {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if f.needsApproval {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		f.onTeam, f.role = true, nil
		f.creates++
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"slug":"my-team"}`))
	})
	mux.HandleFunc("PUT "+teamPath, func(w http.ResponseWriter, r *http.Request) {
		if f.failRoleUpdate {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"detail":"role update failed"}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.role = body["teamRole"]
		if f.failReadAfterRoleUpdate {
			f.failMemberRead = true
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"isActive": true, "teamRole": f.role})
	})
	mux.HandleFunc("DELETE "+teamPath, func(w http.ResponseWriter, r *http.Request) {
		if !f.onTeam {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.onTeam = false
		_, _ = w.Write([]byte(`{"slug":"my-team"}`))
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return f, server
}

func testTeamMemberUnitConfig(baseUrl string, attrs string) string {
	return fmt.Sprintf(`
provider "sentry" {
	base_url = "%s/api/"
	token    = "test"
}

resource "sentry_team_member" "test" {
	organization = "my-org"
	team         = "my-team"
	member_id    = "1"
	%s
}
`, baseUrl, attrs)
}

func testTeamMemberUnit(t *testing.T, f *fakeTeamMemberAPI, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_4_6),
		},
		Steps: steps,
	})
	if f.onTeam {
		t.Fatal("expected the member to be removed from the team on destroy")
	}
}

func TestTeamMemberResource_removedOutOfBand(t *testing.T) {
	t.Parallel()

	rn := "sentry_team_member.test"
	f, server := newFakeTeamMemberAPI(t)
	config := testTeamMemberUnitConfig(server.URL, "")
	checks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("role"), knownvalue.Null()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("effective_role"), knownvalue.StringExact("contributor")),
	}

	testTeamMemberUnit(t, f,
		resource.TestStep{Config: config, ConfigStateChecks: checks},
		resource.TestStep{
			// A membership with a null role is still a membership.
			Config:           config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		resource.TestStep{
			PreConfig: f.set(func(f *fakeTeamMemberAPI) { f.onTeam = false }),
			Config:    config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(rn, plancheck.ResourceActionCreate),
			}},
			ConfigStateChecks: checks,
		},
	)
	if f.creates != 2 {
		t.Fatalf("expected 2 creates, got %d", f.creates)
	}
}

// A create that fails after the member was added must keep the membership in state, so that the
// next apply replaces it.
func TestTeamMemberResource_createFailsAfterAdd(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		fail    func(f *fakeTeamMemberAPI, v bool)
		wantErr string
	}{
		"role update":   {func(f *fakeTeamMemberAPI, v bool) { f.failRoleUpdate = v }, `unable to update team member role`},
		"member read":   {func(f *fakeTeamMemberAPI, v bool) { f.failMemberRead = v }, `unable to read organization\s+member`},
		"no team roles": {func(f *fakeTeamMemberAPI, v bool) { f.noTeamRoles = v }, `got no team\s+roles`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rn := "sentry_team_member.test"
			f, server := newFakeTeamMemberAPI(t)
			attrs := `role = "admin"`
			if name == "no team roles" {
				attrs = ""
			}
			config := testTeamMemberUnitConfig(server.URL, attrs)

			testTeamMemberUnit(t, f,
				resource.TestStep{
					PreConfig:   f.set(func(f *fakeTeamMemberAPI) { tc.fail(f, true) }),
					Config:      config,
					ExpectError: regexp.MustCompile(tc.wantErr),
				},
				resource.TestStep{
					PreConfig: f.set(func(f *fakeTeamMemberAPI) { tc.fail(f, false) }),
					Config:    config,
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionDestroyBeforeCreate),
					}},
				},
			)
		})
	}
}

// An access request doesn't add the member, so nothing is saved and the next apply tries again.
func TestTeamMemberResource_accessRequest(t *testing.T) {
	t.Parallel()

	f, server := newFakeTeamMemberAPI(t)
	config := testTeamMemberUnitConfig(server.URL, "")

	testTeamMemberUnit(t, f,
		resource.TestStep{
			PreConfig:   f.set(func(f *fakeTeamMemberAPI) { f.needsApproval = true }),
			Config:      config,
			ExpectError: regexp.MustCompile(`access\s+request`),
		},
		resource.TestStep{
			PreConfig: f.set(func(f *fakeTeamMemberAPI) { f.needsApproval = false }),
			Config:    config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("sentry_team_member.test", plancheck.ResourceActionCreate),
			}},
		},
	)
}

func TestTeamMemberResource_alreadyOnTeam(t *testing.T) {
	t.Parallel()

	f, server := newFakeTeamMemberAPI(t)
	f.onTeam = true

	testTeamMemberUnit(t, f, resource.TestStep{
		Config: testTeamMemberUnitConfig(server.URL, `role = "admin"`),
		ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectKnownValue("sentry_team_member.test", tfjsonpath.New("effective_role"), knownvalue.StringExact("admin")),
		},
	})
	if f.creates != 0 {
		t.Fatalf("expected no creates, got %d", f.creates)
	}
}

// An update that fails after changing the role must not drop the membership from state.
func TestTeamMemberResource_updateReadFails(t *testing.T) {
	t.Parallel()

	rn := "sentry_team_member.test"
	f, server := newFakeTeamMemberAPI(t)

	testTeamMemberUnit(t, f,
		resource.TestStep{Config: testTeamMemberUnitConfig(server.URL, `role = "contributor"`)},
		resource.TestStep{
			Config:      testTeamMemberUnitConfig(server.URL, `role = "admin"`),
			PreConfig:   f.set(func(f *fakeTeamMemberAPI) { f.failReadAfterRoleUpdate = true }),
			ExpectError: regexp.MustCompile(`unable to read organization\s+member`),
		},
		resource.TestStep{
			PreConfig: f.set(func(f *fakeTeamMemberAPI) { f.failReadAfterRoleUpdate, f.failMemberRead = false, false }),
			Config:    testTeamMemberUnitConfig(server.URL, `role = "admin"`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
			}},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(rn, tfjsonpath.New("effective_role"), knownvalue.StringExact("admin")),
			},
		},
	)
}
