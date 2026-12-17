package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

type planCheckFunc func()

func (f planCheckFunc) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	f()
}

// Sentry hides the security token from callers without project:write or
// project:admin. Planning with such a token and applying with a write token must
// not produce an inconsistent result.
func TestProjectResource_planWithReadOnlyToken(t *testing.T) {
	t.Parallel()

	const securityToken = "security-token"

	var readOnly atomic.Bool
	var name atomic.Value
	name.Store("before")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			var body struct {
				Name *string `json:"name"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body.Name != nil {
				name.Store(*body.Name)
			}
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		}

		visibleToken := securityToken
		if readOnly.Load() {
			visibleToken = ""
		}
		_, _ = fmt.Fprintf(w, `{
			"id": "1",
			"slug": "my-project",
			"name": %q,
			"platform": "go",
			"organization": {"id": "1", "slug": "my-org"},
			"teams": [{"id": "1", "slug": "my-team"}],
			"features": [],
			"allowedDomains": ["*"],
			"securityToken": %q
		}`, name.Load(), visibleToken)
	}))
	t.Cleanup(server.Close)

	config := func(name string) string {
		return fmt.Sprintf(`
provider "sentry" {
	base_url = "%s/api/"
	token    = "test"
}

resource "sentry_project" "test" {
	organization = "my-org"
	teams        = ["my-team"]
	name         = %q
	platform     = "go"
}
`, server.URL, name)
	}

	rn := "sentry_project.test"
	expectSecurityToken := statecheck.ExpectKnownValue(
		rn,
		tfjsonpath.New("client_security").AtMapKey("security_token"),
		knownvalue.StringExact(securityToken),
	)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:            config("before"),
				ConfigStateChecks: []statecheck.StateCheck{expectSecurityToken},
			},
			{
				PreConfig: func() { readOnly.Store(true) },
				Config:    config("after"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
						// The plan is made: switch to the write token for the apply.
						planCheckFunc(func() { readOnly.Store(false) }),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{expectSecurityToken},
			},
			{
				PreConfig: func() { readOnly.Store(true) },
				Config:    config("after"),
				PlanOnly:  true,
			},
		},
	})
}
