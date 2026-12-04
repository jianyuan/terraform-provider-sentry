package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// fakeCronMonitorAPI mimics the Sentry detectors API for a single cron monitor.
type fakeCronMonitorAPI struct {
	// noSeat makes the fake behave like an organization without a free cron
	// monitor seat: Sentry creates the monitor, then disables it.
	noSeat bool

	mu      sync.Mutex
	exists  bool
	name    string
	slug    string
	enabled bool
	posts   []map[string]any
	puts    []map[string]any
	deletes int
}

func (f *fakeCronMonitorAPI) monitorJSON() map[string]any {
	status := "active"
	if !f.enabled {
		status = "disabled"
	}
	return map[string]any{
		"id":             "1234567",
		"name":           f.name,
		"type":           "monitor_check_in_failure",
		"projectId":      "4500000000000001",
		"enabled":        f.enabled,
		"description":    nil,
		"owner":          nil,
		"config":         map[string]any{},
		"conditionGroup": nil,
		"dateCreated":    "2026-11-01T00:00:00Z",
		"dateUpdated":    "2026-11-01T00:00:00Z",
		"dataSources": []any{map[string]any{
			"type": "cron_monitor",
			"queryObj": map[string]any{
				"name":    f.name,
				"slug":    f.slug,
				"status":  status,
				"isMuted": false,
				"config": map[string]any{
					"schedule_type":           "crontab",
					"schedule":                "0 * * * *",
					"checkin_margin":          5,
					"max_runtime":             10,
					"timezone":                "UTC",
					"failure_issue_threshold": 1,
					"recovery_threshold":      1,
				},
			},
		}},
	}
}

// applyBody copies the name and slug the provider sent, the way Sentry's
// MonitorDataSourceValidator does. A missing slug keeps the current one, or on
// create is derived from the name.
func (f *fakeCronMonitorAPI) applyBody(body map[string]any) {
	f.name, _ = body["name"].(string)
	if ds, ok := body["dataSources"].([]any); ok && len(ds) == 1 {
		if slug, ok := ds[0].(map[string]any)["slug"].(string); ok {
			f.slug = slug
		}
	}
	if f.slug == "" {
		f.slug = strings.ToLower(f.name)
	}
}

func (f *fakeCronMonitorAPI) server(t *testing.T) *httptest.Server {
	t.Helper()

	decode := func(r *http.Request) map[string]any {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		return body
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/0/internal/health/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"healthy":{}}`))
	})
	mux.HandleFunc("POST /api/0/organizations/test-org/projects/test-project/detectors/", func(w http.ResponseWriter, r *http.Request) {
		body := decode(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts = append(f.posts, body)
		f.exists = true
		f.applyBody(body)
		// Sentry's detector create ignores `enabled`; the monitor starts active and
		// is disabled when no seat can be assigned.
		f.enabled = !f.noSeat
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(f.monitorJSON())
	})
	mux.HandleFunc("GET /api/0/organizations/test-org/detectors/1234567/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(f.monitorJSON())
	})
	mux.HandleFunc("PUT /api/0/organizations/test-org/detectors/1234567/", func(w http.ResponseWriter, r *http.Request) {
		body := decode(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.puts = append(f.puts, body)
		f.applyBody(body)
		if enabled, ok := body["enabled"].(bool); ok {
			f.enabled = enabled
		}
		_ = json.NewEncoder(w).Encode(f.monitorJSON())
	})
	mux.HandleFunc("DELETE /api/0/organizations/test-org/detectors/1234567/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.deletes++
		f.exists = false
		w.WriteHeader(http.StatusNoContent)
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func (f *fakeCronMonitorAPI) requestSlug(t *testing.T, body map[string]any) (string, bool) {
	t.Helper()
	ds, ok := body["dataSources"].([]any)
	if !ok || len(ds) != 1 {
		t.Fatalf("request has no single data source: %v", body)
	}
	slug, ok := ds[0].(map[string]any)["slug"].(string)
	return slug, ok
}

func testCronMonitorFakeAPIConfig(baseUrl, attrs string) string {
	return `
provider "sentry" {
	base_url = "` + baseUrl + `/api/"
	token    = "test"
}

resource "sentry_cron_monitor" "test" {
	organization = "test-org"
	project      = "test-project"
	` + attrs + `

	checkin_margin_minutes  = 5
	failure_issue_threshold = 1
	max_runtime_minutes     = 10
	recovery_threshold      = 1

	schedule = {
		crontab = "0 * * * *"
	}
}
`
}

func TestCronMonitorResource_fakeApiSlug(t *testing.T) {
	t.Parallel()

	api := &fakeCronMonitorAPI{}
	server := api.server(t)
	rn := "sentry_cron_monitor.test"

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testCronMonitorFakeAPIConfig(server.URL, `
					name = "nightly-backup"
					slug = "nightly-backup-job"
				`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact("nightly-backup-job")),
				},
			},
			{
				Config: testCronMonitorFakeAPIConfig(server.URL, `
					name = "nightly-backup"
					slug = "nightly-backup-renamed"
				`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.StringExact("1234567")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact("nightly-backup-renamed")),
				},
			},
		},
	})

	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.posts) != 1 {
		t.Fatalf("expected 1 create, got %d", len(api.posts))
	}
	if slug, ok := api.requestSlug(t, api.posts[0]); !ok || slug != "nightly-backup-job" {
		t.Errorf("create request slug = %q (sent %t), want %q", slug, ok, "nightly-backup-job")
	}
	if len(api.puts) != 1 {
		t.Fatalf("expected 1 update, got %d", len(api.puts))
	}
	if slug, ok := api.requestSlug(t, api.puts[0]); !ok || slug != "nightly-backup-renamed" {
		t.Errorf("update request slug = %q (sent %t), want %q", slug, ok, "nightly-backup-renamed")
	}
	if api.deletes != 1 {
		t.Errorf("expected 1 delete, got %d", api.deletes)
	}
}

func TestCronMonitorResource_fakeApiSlugDerived(t *testing.T) {
	t.Parallel()

	api := &fakeCronMonitorAPI{}
	server := api.server(t)
	rn := "sentry_cron_monitor.test"

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testCronMonitorFakeAPIConfig(server.URL, `name = "Nightly"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact("nightly")),
				},
			},
			{
				// Renaming keeps the slug Sentry derived on create.
				Config: testCronMonitorFakeAPIConfig(server.URL, `name = "Nightly backup"`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact("nightly")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact("nightly")),
				},
			},
		},
	})

	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.posts) != 1 {
		t.Fatalf("expected 1 create, got %d", len(api.posts))
	}
	if slug, ok := api.requestSlug(t, api.posts[0]); ok {
		t.Errorf("create request sent slug %q, want it left out so Sentry derives it", slug)
	}
}

// Regression test for https://github.com/jianyuan/terraform-provider-sentry/issues/814
func TestCronMonitorResource_fakeApiCreatedDisabledWithoutSeat(t *testing.T) {
	t.Parallel()

	api := &fakeCronMonitorAPI{noSeat: true}
	server := api.server(t)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      testCronMonitorFakeAPIConfig(server.URL, `name = "nightly-backup"`),
				ExpectError: regexp.MustCompile(`Cron monitor was created disabled`),
			},
		},
	})

	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.posts) != 1 {
		t.Fatalf("expected 1 create, got %d", len(api.posts))
	}
	if enabled, _ := api.posts[0]["enabled"].(bool); !enabled {
		t.Errorf("create request enabled = %v, want true", api.posts[0]["enabled"])
	}
	// The test framework destroys what is in state when the test ends, so a delete
	// shows the monitor was kept in state rather than orphaned.
	if api.deletes != 1 {
		t.Errorf("expected the monitor to be kept in state and destroyed once, got %d deletes", api.deletes)
	}
}

func TestCronMonitorResource_slugValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	schemaResp := &resource.SchemaResponse{}
	NewCronMonitorResource().Schema(ctx, resource.SchemaRequest{}, schemaResp)
	attr, ok := schemaResp.Schema.Attributes["slug"].(schema.StringAttribute)
	if !ok {
		t.Fatal("slug attribute not found")
	}

	validate := func(v string) bool {
		var resp validator.StringResponse
		for _, val := range attr.Validators {
			val.ValidateString(ctx, validator.StringRequest{ConfigValue: types.StringValue(v)}, &resp)
		}
		return !resp.Diagnostics.HasError()
	}

	for _, v := range []string{"a", "nightly-backup", "nightly_backup", "job-2", "a_-_b", "2nd-job", strings.Repeat("a", 50)} {
		if !validate(v) {
			t.Errorf("slug %q rejected, want accepted", v)
		}
	}
	// Sentry would reject or rewrite these, which would surface as an inconsistent result.
	for _, v := range []string{"", "Nightly", "night ly", "a--b", "-a", "a-", "_a", "a_", "123", "a.b", strings.Repeat("a", 51)} {
		if validate(v) {
			t.Errorf("slug %q accepted, want rejected", v)
		}
	}
}
