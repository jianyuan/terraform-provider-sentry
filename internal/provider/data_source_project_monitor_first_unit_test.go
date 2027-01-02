package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestProjectMonitorDataSources_first(t *testing.T) {
	t.Parallel()

	for _, dataSource := range []string{"sentry_project_error_monitor", "sentry_project_issue_stream_monitor"} {
		for name, tc := range map[string]struct {
			first    string
			monitors int
			wantErr  bool
		}{
			"unset with many monitors": {"", 2, true},
			"false with many monitors": {"first = false", 2, true},
			"true with many monitors":  {"first = true", 2, false},
			"false with one monitor":   {"first = false", 1, false},
		} {
			t.Run(dataSource+"/"+name, func(t *testing.T) {
				t.Parallel()

				mux := http.NewServeMux()
				mux.HandleFunc("GET /api/0/internal/health/", func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(`{"healthy":{}}`))
				})
				mux.HandleFunc("GET /api/0/projects/my-org/my-project/", func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(`{"id":"1","slug":"my-project"}`))
				})
				mux.HandleFunc("GET /api/0/organizations/my-org/detectors/", func(w http.ResponseWriter, r *http.Request) {
					monitors := []string{`{"id":"10","name":"A","owner":null}`, `{"id":"11","name":"B","owner":null}`}
					_, _ = fmt.Fprintf(w, "[%s]", strings.Join(monitors[:tc.monitors], ","))
				})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					mux.ServeHTTP(w, r)
				}))
				t.Cleanup(server.Close)

				step := resource.TestStep{
					Config: fmt.Sprintf(`
provider "sentry" {
	base_url = "%s/api/"
	token    = "test"
}

data "%s" "test" {
	organization = "my-org"
	project      = "my-project"
	%s
}
`, server.URL, dataSource, tc.first),
				}
				if tc.wantErr {
					step.ExpectError = regexp.MustCompile("Multiple monitors found")
				} else {
					step.ConfigStateChecks = []statecheck.StateCheck{
						statecheck.ExpectKnownValue("data."+dataSource+".test", tfjsonpath.New("id"), knownvalue.StringExact("10")),
					}
				}

				resource.UnitTest(t, resource.TestCase{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Steps:                    []resource.TestStep{step},
				})
			})
		}
	}
}
