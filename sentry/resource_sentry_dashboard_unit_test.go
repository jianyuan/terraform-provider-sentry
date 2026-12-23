package sentry

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
)

// newFakeDashboardAPI mimics the Sentry dashboard endpoints for a single
// dashboard. As in Sentry, a widget query attribute that is left out of an update
// request keeps its stored value.
func newFakeDashboardAPI(t *testing.T) *httptest.Server {
	t.Helper()

	var (
		mu        sync.Mutex
		dashboard map[string]any
	)

	// firstOf returns the first element of a list of JSON objects.
	firstOf := func(v any) map[string]any {
		list, _ := v.([]any)
		if len(list) == 0 {
			return nil
		}
		m, _ := list[0].(map[string]any)
		return m
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/api/0/internal/health/" {
			_, _ = w.Write([]byte("{}"))
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/0/organizations/my-org/dashboards/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		switch r.Method {
		case http.MethodPost, http.MethodPut:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			widget := firstOf(body["widgets"])
			query := firstOf(widget["queries"])
			if query == nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			stored := map[string]any{"fields": []any{}, "aggregates": []any{}, "columns": []any{}, "fieldAliases": []any{}}
			if r.Method == http.MethodPut {
				maps.Copy(stored, firstOf(firstOf(dashboard["widgets"])["queries"]))
			}
			maps.Copy(stored, query)
			stored["id"] = "3"
			widget["id"] = "2"
			widget["queries"] = []any{stored}
			body["id"] = "1"
			dashboard = body
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if err := json.NewEncoder(w).Encode(dashboard); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSentryDashboardResource_clearQueryLists(t *testing.T) {
	t.Parallel()

	server := newFakeDashboardAPI(t)

	config := func(query string) string {
		return fmt.Sprintf(`
provider "sentry" {
	base_url = "%s/api/"
	token    = "test"
}

resource "sentry_dashboard" "test" {
	organization = "my-org"
	title        = "Latency"

	widget {
		title        = "Server p95 over time"
		display_type = "line"

		query {
			conditions = "is_transaction:true"
			%s
		}

		layout {
			x     = 0
			y     = 0
			w     = 3
			h     = 2
			min_h = 2
		}
	}
}
`, server.URL, query)
	}

	const rn = "sentry_dashboard.test"
	const prefix = "widget.0.query.0."

	check := func(n string) resource.TestCheckFunc {
		return resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(rn, prefix+"fields.#", n),
			resource.TestCheckResourceAttr(rn, prefix+"aggregates.#", n),
			resource.TestCheckResourceAttr(rn, prefix+"columns.#", n),
			resource.TestCheckResourceAttr(rn, prefix+"field_aliases.#", n),
		)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`
					fields        = ["p95(span.duration)"]
					aggregates    = ["p95(span.duration)"]
					columns       = ["transaction"]
					field_aliases = ["p95"]
				`),
				Check: check("1"),
			},
			// Omitted lists keep their remote values.
			{
				Config: config(``),
				Check:  check("1"),
			},
			{
				Config: config(`
					fields        = []
					aggregates    = []
					columns       = []
					field_aliases = []
				`),
				Check: check("0"),
			},
		},
	})
}
