package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/querycheck/queryfilter"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// fakeTeamStore mimics Sentry's team endpoints. Like Sentry, it lists teams
// ordered by slug, one team per page here so that pagination is exercised.
type fakeTeamStore struct {
	mu     sync.Mutex
	nextId int
	teams  map[string]map[string]any
}

func newFakeTeamStore(names ...string) *fakeTeamStore {
	s := &fakeTeamStore{nextId: 1, teams: map[string]map[string]any{}}
	for _, name := range names {
		s.add(name, name)
	}
	return s
}

func (s *fakeTeamStore) add(name, slug string) map[string]any {
	team := map[string]any{"id": strconv.Itoa(s.nextId), "slug": slug, "name": name, "hasAccess": true, "isMember": false, "isPending": false}
	s.nextId++
	s.teams[slug] = team
	return team
}

func newTeamTestServer(t *testing.T, store *fakeTeamStore) *httptest.Server {
	return newFakeSentryServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/0/organizations/test-org/teams/", func(w http.ResponseWriter, r *http.Request) {
			store.mu.Lock()
			defer store.mu.Unlock()

			slugs := slices.Sorted(maps.Keys(store.teams))
			page, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
			if page >= len(slugs) {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			hasNext := page+1 < len(slugs)
			w.Header().Set("Link", fmt.Sprintf(`<http://%[1]s%[2]s?cursor=%[3]d>; rel="next"; results="%[4]t"; cursor="%[3]d"`, r.Host, r.URL.Path, page+1, hasNext))
			_ = json.NewEncoder(w).Encode([]any{store.teams[slugs[page]]})
		})
		mux.HandleFunc("POST /api/0/organizations/test-org/teams/", func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Name, Slug string }
			_ = json.NewDecoder(r.Body).Decode(&body)

			store.mu.Lock()
			defer store.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(store.add(body.Name, body.Slug))
		})
		mux.HandleFunc("GET /api/0/teams/test-org/{slug}/", func(w http.ResponseWriter, r *http.Request) {
			store.mu.Lock()
			defer store.mu.Unlock()
			team, ok := store.teams[r.PathValue("slug")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"detail":"The requested resource does not exist"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(team)
		})
		mux.HandleFunc("PUT /api/0/teams/test-org/{slug}/", func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Name, Slug string }
			_ = json.NewDecoder(r.Body).Decode(&body)

			store.mu.Lock()
			defer store.mu.Unlock()
			team, ok := store.teams[r.PathValue("slug")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(store.teams, r.PathValue("slug"))
			team["name"], team["slug"] = body.Name, body.Slug
			store.teams[body.Slug] = team
			_ = json.NewEncoder(w).Encode(team)
		})
		mux.HandleFunc("DELETE /api/0/teams/test-org/{slug}/", func(w http.ResponseWriter, r *http.Request) {
			store.mu.Lock()
			defer store.mu.Unlock()
			delete(store.teams, r.PathValue("slug"))
			w.WriteHeader(http.StatusNoContent)
		})
	})
}

func testTeamUnitProviderConfig(baseUrl string) string {
	return fmt.Sprintf(`
provider "sentry" {
	base_url = "%[1]s/api/"
	token    = "test"
}
`, baseUrl)
}

func testTeamUnitConfig(baseUrl, slug string) string {
	return testTeamUnitProviderConfig(baseUrl) + fmt.Sprintf(`
resource "sentry_team" "test" {
	organization = "test-org"
	name         = "Gamma"
	slug         = %[1]q
}
`, slug)
}

func TestTeamListResource_query(t *testing.T) {
	t.Parallel()

	rn := "sentry_team.test"
	store := newFakeTeamStore("alpha", "beta")
	server := newTeamTestServer(t, store)

	teamIdentity := func(slug string) map[string]knownvalue.Check {
		return map[string]knownvalue.Check{
			"organization": knownvalue.StringExact("test-org"),
			"slug":         knownvalue.StringExact(slug),
		}
	}

	resource.UnitTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_14_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testTeamUnitConfig(server.URL, "gamma"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(rn, teamIdentity("gamma")),
				},
			},
			{
				Query: true,
				// The provider configuration comes from the previous step's configuration.
				Config: `
list "sentry_team" "all" {
	provider         = sentry
	include_resource = true

	config {
		organization = "test-org"
	}
}
`,
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLength("sentry_team.all", 3),
					querycheck.ExpectIdentity("sentry_team.all", teamIdentity("alpha")),
					querycheck.ExpectIdentity("sentry_team.all", teamIdentity("beta")),
					querycheck.ExpectIdentity("sentry_team.all", teamIdentity("gamma")),
					querycheck.ExpectResourceDisplayName("sentry_team.all", queryfilter.ByResourceIdentity(teamIdentity("gamma")), knownvalue.StringExact("Gamma")),
					querycheck.ExpectResourceKnownValues("sentry_team.all", queryfilter.ByResourceIdentity(teamIdentity("gamma")), []querycheck.KnownValueCheck{
						{Path: tfjsonpath.New("id"), KnownValue: knownvalue.Null()},
						{Path: tfjsonpath.New("organization"), KnownValue: knownvalue.StringExact("test-org")},
						{Path: tfjsonpath.New("name"), KnownValue: knownvalue.StringExact("Gamma")},
						{Path: tfjsonpath.New("internal_id"), KnownValue: knownvalue.StringExact("3")},
						{Path: tfjsonpath.New("team_id"), KnownValue: knownvalue.StringExact("3")},
						{Path: tfjsonpath.New("has_access"), KnownValue: knownvalue.Bool(true)},
					}),
				},
			},
			{
				ResourceName:    rn,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				// Renaming the slug in place changes the identity.
				Config: testTeamUnitConfig(server.URL, "gamma-renamed"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(rn, teamIdentity("gamma-renamed")),
				},
			},
		},
	})
}

func TestTeamResource_importIdentityRejectsPath(t *testing.T) {
	t.Parallel()

	server := newTeamTestServer(t, newFakeTeamStore())

	resource.UnitTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testTeamUnitConfig(server.URL, "gamma") + `
import {
	to = sentry_team.test
	identity = {
		organization = "test-org"
		slug         = "../../organizations/test-org"
	}
}
`,
				ExpectError: regexp.MustCompile("unexpected ID format"),
			},
		},
	})
}
