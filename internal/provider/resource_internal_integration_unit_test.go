package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// fakeSentryAppAPI mimics the Sentry custom integration endpoints: create rejects a missing
// verifyInstall and returns no client secret, the first read returns the secret and later reads
// mask it, the slug is set from the name on create and never changes, the author defaults to the
// organization's name, and webhookEvents holds the stored subscriptions while events consolidates
// them to resources.
type fakeSentryAppAPI struct {
	mu   sync.Mutex
	apps map[string]map[string]any
	// secrets holds each new integration's secret until its first read.
	secrets map[string]string
	// creates and updates count successful requests.
	creates int
	updates int
	// lastUpdate holds the body of the last update request.
	lastUpdate map[string]any
	// forbidden makes every endpoint return 403, as Sentry does for a token that isn't a user's.
	forbidden bool
}

func (f *fakeSentryAppAPI) delete(slug string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.apps, slug)
}

// hideOwner drops the fields Sentry only returns to members of the owner organization.
func (f *fakeSentryAppAPI) hideOwner(slug string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.apps[slug], "owner")
	delete(f.apps[slug], "clientId")
}

func (f *fakeSentryAppAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.apps)
}

func (f *fakeSentryAppAPI) add(app map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apps[app["slug"].(string)] = app
}

// fakeSentryAppEventExpansion is a subset of EVENT_EXPANSION in src/sentry/sentry_apps/utils/webhooks.py.
var fakeSentryAppEventExpansion = map[string][]string{
	"issue":   {"issue.assigned", "issue.created", "issue.ignored", "issue.resolved", "issue.unresolved"},
	"comment": {"comment.created", "comment.deleted", "comment.updated"},
}

// storeSentryAppEvents mimics how Sentry stores a subscription: each resource as every event it
// expands to (webhookEvents), and events as the resources those stored events belong to.
func storeSentryAppEvents(requested []any) (webhookEvents []string, events []string) {
	webhookEvents, events = []string{}, []string{}
	for _, r := range requested {
		webhookEvents = append(webhookEvents, fakeSentryAppEventExpansion[r.(string)]...)
		events = append(events, r.(string))
	}
	return
}

func listOrEmpty(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return []any{}
}

func newFakeSentryAppAPI(t *testing.T) (*fakeSentryAppAPI, *httptest.Server) {
	t.Helper()
	f := &fakeSentryAppAPI{apps: map[string]map[string]any{}, secrets: map[string]string{}}

	forbidden := func(w http.ResponseWriter) bool {
		if !f.forbidden {
			return false
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"detail":"You do not have permission to perform this action."}`))
		return true
	}
	masked := func(app map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range app {
			out[k] = v
		}
		out["clientSecret"] = sentryMaskedValue
		return out
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/0/internal/health/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"healthy":{}}`))
	})
	mux.HandleFunc("POST /api/0/sentry-apps/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if forbidden(w) {
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["organization"] != "my-org" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"detail":"Please provide a valid value for the 'organization' field."}`))
			return
		}
		// Sentry passes the raw value to its parser, which rejects a missing verifyInstall as null.
		if _, ok := body["verifyInstall"].(bool); !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"verifyInstall":["This field may not be null."]}`))
			return
		}
		status := "unpublished"
		if body["isInternal"] == true {
			status = "internal"
		}
		author := body["author"]
		if author == nil {
			author = "My Org"
		}

		f.creates++
		slug := strings.ReplaceAll(strings.ToLower(body["name"].(string)), " ", "-") + "-a1b2c3"
		webhookEvents, events := storeSentryAppEvents(listOrEmpty(body["events"]))
		app := map[string]any{
			"slug":          slug,
			"uuid":          "uuid-" + slug,
			"name":          body["name"],
			"author":        author,
			"status":        status,
			"webhookUrl":    body["webhookUrl"],
			"isAlertable":   body["isAlertable"] == true,
			"scopes":        listOrEmpty(body["scopes"]),
			"events":        events,
			"webhookEvents": webhookEvents,
			"clientId":      "client-" + slug,
			"clientSecret":  nil,
			"owner":         map[string]any{"slug": "my-org"},
		}
		f.apps[slug] = app
		f.secrets[slug] = "secret-" + slug

		// Like Sentry, the create response has no client ID or secret.
		resp := map[string]any{}
		for k, v := range app {
			if k != "clientSecret" && k != "clientId" {
				resp[k] = v
			}
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("GET /api/0/sentry-apps/{slug}/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if forbidden(w) {
			return
		}
		app, ok := f.apps[r.PathValue("slug")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// Sentry shows the secret for a few minutes after creation; the first read stands in for that window.
		if secret, ok := f.secrets[r.PathValue("slug")]; ok {
			delete(f.secrets, r.PathValue("slug"))
			out := masked(app)
			out["clientSecret"] = secret
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		_ = json.NewEncoder(w).Encode(masked(app))
	})
	mux.HandleFunc("PUT /api/0/sentry-apps/{slug}/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if forbidden(w) {
			return
		}
		app, ok := f.apps[r.PathValue("slug")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.lastUpdate = body
		f.updates++

		for _, k := range []string{"name", "author", "webhookUrl", "isAlertable", "scopes"} {
			if v, ok := body[k]; ok {
				app[k] = v
			}
		}
		if v, ok := body["events"]; ok {
			app["webhookEvents"], app["events"] = storeSentryAppEvents(listOrEmpty(v))
		}
		_ = json.NewEncoder(w).Encode(masked(app))
	})
	mux.HandleFunc("DELETE /api/0/sentry-apps/{slug}/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if forbidden(w) {
			return
		}
		if _, ok := f.apps[r.PathValue("slug")]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.apps, r.PathValue("slug"))
		w.WriteHeader(http.StatusNoContent)
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return f, server
}

func testInternalIntegrationUnitConfig(baseUrl string, attrs string) string {
	return fmt.Sprintf(`
provider "sentry" {
	base_url = "%s/api/"
	token    = "test"
}

resource "sentry_internal_integration" "test" {
	organization = "my-org"
	%s
}
`, baseUrl, attrs)
}

func TestInternalIntegrationResource_lifecycle(t *testing.T) {
	t.Parallel()

	rn := "sentry_internal_integration.test"
	f, server := newFakeSentryAppAPI(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testInternalIntegrationUnitConfig(server.URL, `
	name         = "Alert Intake"
	webhook_url  = "https://example.com/webhooks/sentry"
	is_alertable = true
	scopes       = ["event:read"]
	events       = ["issue"]
`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.StringExact("alert-intake-a1b2c3")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact("alert-intake-a1b2c3")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("author"), knownvalue.StringExact("My Org")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("is_alertable"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("events"), knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact("issue")})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("client_id"), knownvalue.StringExact("client-alert-intake-a1b2c3")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("client_secret"), knownvalue.StringExact("secret-alert-intake-a1b2c3")),
					statecheck.ExpectSensitiveValue(rn, tfjsonpath.New("client_secret")),
				},
			},
			{
				// A refresh gets a masked secret: the secret saved on create stays in state and nothing changes.
				Config: testInternalIntegrationUnitConfig(server.URL, `
	name         = "Alert Intake"
	webhook_url  = "https://example.com/webhooks/sentry"
	is_alertable = true
	scopes       = ["event:read"]
	events       = ["issue"]
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("client_secret"), knownvalue.StringExact("secret-alert-intake-a1b2c3")),
				},
			},
			{
				// Renaming and adding a resource update in place and keep the slug and secret.
				Config: testInternalIntegrationUnitConfig(server.URL, `
	name         = "Alert Intake v2"
	webhook_url  = "https://example.com/webhooks/sentry"
	is_alertable = true
	scopes       = ["event:read"]
	events       = ["issue", "comment"]
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.StringExact("alert-intake-a1b2c3")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact("Alert Intake v2")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("events"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.StringExact("issue"),
						knownvalue.StringExact("comment"),
					})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("client_secret"), knownvalue.StringExact("secret-alert-intake-a1b2c3")),
				},
			},
			{
				// Removing the webhook URL, the events and the alert action clears them in Sentry.
				Config: testInternalIntegrationUnitConfig(server.URL, `name = "Alert Intake v2"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("webhook_url"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("is_alertable"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("scopes"), knownvalue.SetExact([]knownvalue.Check{})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("events"), knownvalue.SetExact([]knownvalue.Check{})),
				},
			},
			{
				ResourceName:            rn,
				ImportState:             true,
				ImportStateId:           "my-org/alert-intake-a1b2c3",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"client_secret"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported resource, got %d", len(states))
					}
					if v, ok := states[0].Attributes["client_secret"]; ok && v != "" {
						return fmt.Errorf("expected client_secret to be null after import, got %q", v)
					}
					return nil
				},
			},
		},
	})

	if f.creates != 1 {
		t.Fatalf("expected 1 create, got %d", f.creates)
	}
	if f.updates != 2 {
		t.Fatalf("expected 2 updates, got %d", f.updates)
	}
	wantLastUpdate := map[string]any{
		"name":        "Alert Intake v2",
		"author":      "My Org",
		"webhookUrl":  "",
		"isAlertable": false,
		"scopes":      []any{},
		"events":      []any{},
	}
	if !reflect.DeepEqual(f.lastUpdate, wantLastUpdate) {
		t.Fatalf("expected the last update to clear the URL and lists, got %#v", f.lastUpdate)
	}
	if n := f.count(); n != 0 {
		t.Fatalf("expected every integration to be deleted, %d left", n)
	}
}

func TestInternalIntegrationResource_deletedOutsideTerraform(t *testing.T) {
	t.Parallel()

	rn := "sentry_internal_integration.test"
	f, server := newFakeSentryAppAPI(t)
	config := testInternalIntegrationUnitConfig(server.URL, `name = "Alert Intake"`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				// The deleted integration is removed from state on refresh, and a new one is created with a new secret.
				PreConfig: func() { f.delete("alert-intake-a1b2c3") },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("client_secret"), knownvalue.StringExact("secret-alert-intake-a1b2c3")),
				},
			},
		},
	})

	if f.creates != 2 {
		t.Fatalf("expected 2 creates, got %d", f.creates)
	}
}

func TestInternalIntegrationResource_importPublicIntegration(t *testing.T) {
	t.Parallel()

	f, server := newFakeSentryAppAPI(t)
	f.add(map[string]any{
		"slug": "public-app-a1b2c3", "uuid": "uuid", "name": "Public App", "author": "My Org",
		"status": "published", "webhookUrl": nil, "isAlertable": false,
		"scopes": []any{}, "events": []any{}, "webhookEvents": []any{},
		"clientId": "client", "clientSecret": sentryMaskedValue,
		"owner": map[string]any{"slug": "my-org"},
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:        testInternalIntegrationUnitConfig(server.URL, `name = "Public App"`),
				ResourceName:  "sentry_internal_integration.test",
				ImportState:   true,
				ImportStateId: "my-org/public-app-a1b2c3",
				ExpectError:   regexp.MustCompile(`(?s)Not\s+an\s+internal\s+integration.*status\s+"published"`),
			},
		},
	})
}

func TestInternalIntegrationResource_importWrongOrganization(t *testing.T) {
	t.Parallel()

	f, server := newFakeSentryAppAPI(t)
	f.add(map[string]any{
		"slug": "other-app-a1b2c3", "uuid": "uuid", "name": "Other App", "author": "Other Org",
		"status": "internal", "webhookUrl": nil, "isAlertable": false,
		"scopes": []any{}, "events": []any{}, "webhookEvents": []any{},
		"clientId": "client", "clientSecret": sentryMaskedValue,
		"owner": map[string]any{"slug": "other-org"},
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:        testInternalIntegrationUnitConfig(server.URL, `name = "Other App"`),
				ResourceName:  "sentry_internal_integration.test",
				ImportState:   true,
				ImportStateId: "my-org/other-app-a1b2c3",
				ExpectError:   regexp.MustCompile(`(?s)Wrong\s+organization.*belongs\s+to\s+organization\s+"other-org"`),
			},
		},
	})
}

func TestInternalIntegrationResource_ownerHidden(t *testing.T) {
	t.Parallel()

	f, server := newFakeSentryAppAPI(t)
	config := testInternalIntegrationUnitConfig(server.URL, `name = "Alert Intake"`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				// An integration already in state still refreshes.
				PreConfig: func() { f.hideOwner("alert-intake-a1b2c3") },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				Config:        config,
				ResourceName:  "sentry_internal_integration.test",
				ImportState:   true,
				ImportStateId: "my-org/alert-intake-a1b2c3",
				ExpectError:   regexp.MustCompile(`Unable\s+to\s+verify\s+organization`),
			},
		},
	})
}

func TestInternalIntegrationResource_statusErrorHidesSecret(t *testing.T) {
	t.Parallel()

	body := []byte(`{"clientSecret":"s3cret"}`)
	if detail := newInternalIntegrationStatusError("read", http.StatusOK, body).Detail(); strings.Contains(detail, "s3cret") {
		t.Fatalf("expected the body of a success response to be left out, got %q", detail)
	}
	if detail := newInternalIntegrationStatusError("read", http.StatusBadRequest, []byte("bad name")).Detail(); !strings.Contains(detail, "bad name") {
		t.Fatalf("expected the body of an error response, got %q", detail)
	}
}

func TestInternalIntegrationResource_forbidden(t *testing.T) {
	t.Parallel()

	f, server := newFakeSentryAppAPI(t)
	f.forbidden = true

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testInternalIntegrationUnitConfig(server.URL, `name = "Alert Intake"`),
				ExpectError: regexp.MustCompile(`(?s)Not\s+allowed\s+to\s+manage\s+internal\s+integrations.*got\s+status\s+403.*personal\s+auth\s+token`),
			},
		},
	})

	if f.creates != 0 {
		t.Fatalf("expected no creates, got %d", f.creates)
	}
}

func TestInternalIntegrationResource_singleEventRejected(t *testing.T) {
	t.Parallel()

	f, server := newFakeSentryAppAPI(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testInternalIntegrationUnitConfig(server.URL, `
	name   = "Alert Intake"
	events = ["issue.resolved"]
`),
				ExpectError: regexp.MustCompile(`(?s)must\s+be\s+a\s+resource\s+name`),
			},
		},
	})

	if f.creates != 0 {
		t.Fatalf("expected no creates, got %d", f.creates)
	}
}
