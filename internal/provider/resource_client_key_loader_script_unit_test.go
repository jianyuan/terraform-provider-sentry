package provider

import (
	"encoding/json"
	"fmt"
	"maps"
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
)

// fakeClientKeyLoaderScriptAPI mimics the Sentry client key endpoints. Like Sentry, create
// ignores `browserSdkVersion` and `dynamicSdkLoaderOptions` and gives the key the project
// defaults, and only update applies them, merging the loader options into the stored ones.
type fakeClientKeyLoaderScriptAPI struct {
	mu   sync.Mutex
	keys map[string]map[string]any
	// creates counts successful creates.
	creates int
	// updates holds the body of every update request.
	updates []map[string]any
	// updateStatus, when set, makes every update fail with this status.
	updateStatus int
}

func (f *fakeClientKeyLoaderScriptAPI) snapshot() (creates int, updates []map[string]any, keys int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates, append([]map[string]any(nil), f.updates...), len(f.keys)
}

func (f *fakeClientKeyLoaderScriptAPI) setUpdateStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateStatus = status
}

func newFakeClientKeyLoaderScriptAPI(t *testing.T) (*fakeClientKeyLoaderScriptAPI, *httptest.Server) {
	t.Helper()
	f := &fakeClientKeyLoaderScriptAPI{keys: map[string]map[string]any{}}

	const keysPath = "/api/0/projects/test-org/test-project/keys/"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/0/internal/health/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"healthy":{}}`))
	})
	mux.HandleFunc("POST "+keysPath, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)

		f.creates++
		id := fmt.Sprintf("key%d", f.creates)
		key := map[string]any{
			"id":                id,
			"name":              body["name"],
			"label":             body["name"],
			"projectId":         1,
			"public":            "public" + id,
			"secret":            "secret" + id,
			"isActive":          true,
			"rateLimit":         nil,
			"dsn":               map[string]string{"public": "https://public@example.com/1"},
			"browserSdkVersion": "10.x",
			// The `sentry:default_loader_options` project option.
			"dynamicSdkLoaderOptions": map[string]any{"hasDebug": false, "hasPerformance": true, "hasReplay": true},
			"dateCreated":             "2026-01-01T00:00:00Z",
		}
		f.keys[id] = key

		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(key)
	})
	mux.HandleFunc("GET "+keysPath+"{id}/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		key, ok := f.keys[r.PathValue("id")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"The requested resource does not exist"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(key)
	})
	mux.HandleFunc("PUT "+keysPath+"{id}/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.updates = append(f.updates, body)

		if f.updateStatus != 0 {
			w.WriteHeader(f.updateStatus)
			_, _ = w.Write([]byte(`{"detail":"You do not have permission to perform this action."}`))
			return
		}

		key, ok := f.keys[r.PathValue("id")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"The requested resource does not exist"}`))
			return
		}
		if v, ok := body["name"]; ok {
			key["name"] = v
			key["label"] = v
		}
		if v, ok := body["browserSdkVersion"]; ok {
			key["browserSdkVersion"] = v
		}
		if v, ok := body["dynamicSdkLoaderOptions"].(map[string]any); ok {
			maps.Copy(key["dynamicSdkLoaderOptions"].(map[string]any), v)
		}
		_ = json.NewEncoder(w).Encode(key)
	})
	mux.HandleFunc("DELETE "+keysPath+"{id}/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.keys, r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return f, server
}

func testClientKeyLoaderScriptConfig(baseUrl string, javascriptLoaderScript string) string {
	return `
provider "sentry" {
	base_url = "` + baseUrl + `/api/"
	token    = "test"
}

resource "sentry_key" "test" {
	organization = "test-org"
	project      = "test-project"
	name         = "test"
` + javascriptLoaderScript + `
}
`
}

// Regression test for https://github.com/jianyuan/terraform-provider-sentry/issues/584
func TestClientKeyResource_createWithJavascriptLoaderScript(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name                   string
		javascriptLoaderScript string
		expected               map[string]knownvalue.Check
		// expectedUpdate is the body of the update request sent after create, or nil if
		// no update should be sent.
		expectedUpdate map[string]any
	}{
		{
			name: "all options",
			javascriptLoaderScript: `
	javascript_loader_script = {
		browser_sdk_version            = "7.x"
		performance_monitoring_enabled = false
		session_replay_enabled         = false
		debug_enabled                  = true
	}`,
			expected: map[string]knownvalue.Check{
				"browser_sdk_version":            knownvalue.StringExact("7.x"),
				"performance_monitoring_enabled": knownvalue.Bool(false),
				"session_replay_enabled":         knownvalue.Bool(false),
				"debug_enabled":                  knownvalue.Bool(true),
			},
			expectedUpdate: map[string]any{
				"browserSdkVersion":       "7.x",
				"dynamicSdkLoaderOptions": map[string]any{"hasDebug": true, "hasPerformance": false, "hasReplay": false},
			},
		},
		{
			name: "options without browser_sdk_version",
			javascriptLoaderScript: `
	javascript_loader_script = {
		performance_monitoring_enabled = false
		session_replay_enabled         = false
		debug_enabled                  = false
	}`,
			expected: map[string]knownvalue.Check{
				"browser_sdk_version":            knownvalue.StringExact("10.x"),
				"performance_monitoring_enabled": knownvalue.Bool(false),
				"session_replay_enabled":         knownvalue.Bool(false),
				"debug_enabled":                  knownvalue.Bool(false),
			},
			expectedUpdate: map[string]any{
				"dynamicSdkLoaderOptions": map[string]any{"hasDebug": false, "hasPerformance": false, "hasReplay": false},
			},
		},
		{
			name: "browser_sdk_version only",
			javascriptLoaderScript: `
	javascript_loader_script = {
		browser_sdk_version = "7.x"
	}`,
			expected: map[string]knownvalue.Check{
				"browser_sdk_version":            knownvalue.StringExact("7.x"),
				"performance_monitoring_enabled": knownvalue.Bool(true),
				"session_replay_enabled":         knownvalue.Bool(true),
				"debug_enabled":                  knownvalue.Bool(false),
			},
			// The loader options are not configured, so they must not be sent.
			expectedUpdate: map[string]any{
				"browserSdkVersion": "7.x",
			},
		},
		{
			name: "not configured",
			expected: map[string]knownvalue.Check{
				"browser_sdk_version":            knownvalue.StringExact("10.x"),
				"performance_monitoring_enabled": knownvalue.Bool(true),
				"session_replay_enabled":         knownvalue.Bool(true),
				"debug_enabled":                  knownvalue.Bool(false),
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake, server := newFakeClientKeyLoaderScriptAPI(t)
			config := testClientKeyLoaderScriptConfig(server.URL, tc.javascriptLoaderScript)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: config,
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue("sentry_key.test", tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(tc.expected)),
						},
					},
					{
						Config: config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectEmptyPlan(),
							},
						},
					},
				},
			})

			creates, updates, keys := fake.snapshot()
			if creates != 1 {
				t.Errorf("expected 1 create, got %d", creates)
			}
			if keys != 0 {
				t.Errorf("expected the key to be deleted on destroy, %d left", keys)
			}

			var expectedUpdates []map[string]any
			if tc.expectedUpdate != nil {
				expectedUpdates = []map[string]any{tc.expectedUpdate}
			}
			got, _ := json.Marshal(updates)
			want, _ := json.Marshal(expectedUpdates)
			if string(got) != string(want) {
				t.Errorf("unexpected update requests:\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

// A failure to apply the loader script options after the key is created must leave the key
// in the state (tainted), not orphaned in Sentry.
func TestClientKeyResource_createWithJavascriptLoaderScriptUpdateFails(t *testing.T) {
	t.Parallel()

	fake, server := newFakeClientKeyLoaderScriptAPI(t)
	fake.setUpdateStatus(http.StatusForbidden)

	config := testClientKeyLoaderScriptConfig(server.URL, `
	javascript_loader_script = {
		performance_monitoring_enabled = false
		session_replay_enabled         = false
		debug_enabled                  = false
	}`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`Unable to update, got status 403`),
			},
			{
				PreConfig: func() {
					if _, _, keys := fake.snapshot(); keys != 1 {
						t.Fatalf("expected the created key to still exist, got %d keys", keys)
					}
					fake.setUpdateStatus(0)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						// The key is in the state and tainted, so it is replaced.
						plancheck.ExpectResourceAction("sentry_key.test", plancheck.ResourceActionReplace),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("sentry_key.test", tfjsonpath.New("id"), knownvalue.StringExact("key2")),
					statecheck.ExpectKnownValue("sentry_key.test", tfjsonpath.New("javascript_loader_script").AtMapKey("performance_monitoring_enabled"), knownvalue.Bool(false)),
				},
			},
		},
	})

	if creates, _, keys := fake.snapshot(); creates != 2 || keys != 0 {
		t.Errorf("expected 2 creates and no keys left, got %d creates and %d keys", creates, keys)
	}
}
