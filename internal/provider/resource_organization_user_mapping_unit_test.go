package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// fakeExternalUserApi holds at most one mapping. Like Sentry, it ignores `id` in requests, omits
// `externalId` when it is empty, and leaves `userId` out of update responses. The mapping is on the
// second page of members.
type fakeExternalUserApi struct {
	mu      sync.Mutex
	mapping map[string]any
}

func (f *fakeExternalUserApi) edit(fn func(mapping map[string]any)) func() {
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		fn(f.mapping)
	}
}

func (f *fakeExternalUserApi) register(mux *http.ServeMux) {
	const base = "/api/0/organizations/test-org"

	handle := func(pattern string, fn http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			fn(w, r)
		})
	}
	// save applies the request and returns the stored mapping.
	save := func(r *http.Request) map[string]any {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		m := map[string]any{
			"id":            "42",
			"userId":        fmt.Sprint(body["user_id"]),
			"externalName":  body["external_name"],
			"provider":      body["provider"],
			"integrationId": fmt.Sprint(body["integration_id"]),
		}
		if v, ok := body["external_id"].(string); ok && v != "" {
			m["externalId"] = v
		}
		return m
	}

	handle("POST "+base+"/external-users/", func(w http.ResponseWriter, r *http.Request) {
		f.mapping = save(r)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(f.mapping)
	})
	handle("PUT "+base+"/external-users/42/", func(w http.ResponseWriter, r *http.Request) {
		f.mapping = save(r)
		resp := map[string]any{}
		for k, v := range f.mapping {
			if k != "userId" {
				resp[k] = v
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	handle("DELETE "+base+"/external-users/42/", func(w http.ResponseWriter, r *http.Request) {
		f.mapping = nil
		w.WriteHeader(http.StatusNoContent)
	})
	handle("GET "+base+"/members/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("expand") != "externalUsers" || q.Get("query") != "hasExternalUsers:true" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		next := fmt.Sprintf(`<http://%s%s?cursor=0:100:0>; rel="next"; results="%%t"; cursor="0:100:0"`, r.Host, r.URL.Path)
		member := map[string]any{"id": "1", "user": map[string]any{"id": "1"}, "externalUsers": []any{}}
		if q.Get("cursor") == "" {
			w.Header().Set("Link", fmt.Sprintf(next, true))
		} else {
			w.Header().Set("Link", fmt.Sprintf(next, false))
			if f.mapping != nil {
				member["externalUsers"] = []any{f.mapping}
			}
		}
		_ = json.NewEncoder(w).Encode([]any{member})
	})
}

func TestOrganizationUserMappingResource_lifecycle(t *testing.T) {
	api := &fakeExternalUserApi{}
	server := newFakeSentryServer(t, api.register)
	rn := "sentry_organization_user_mapping.test"

	config := func(name string) string {
		return fmt.Sprintf(`
			provider "sentry" {
				base_url = "%s/api/"
				token    = "test"
			}

			resource "sentry_organization_user_mapping" "test" {
				organization      = "test-org"
				user_id           = 7
				integration_id    = 9
				external_provider = "slack"
				external_id       = "U0123"
				external_name     = "%s"
			}
		`, server.URL, name)
	}
	expectAction := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, action)},
		}
	}

	// Every step also checks that a plan after apply is empty, so each one fails if Sentry did not
	// store what was configured.
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("jane"),
				Check:  resource.TestCheckResourceAttr(rn, "external_id", "U0123"),
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:           config("jane.doe"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				// v0.20.0 created mappings without an external ID.
				PreConfig:        api.edit(func(m map[string]any) { delete(m, "externalId") }),
				Config:           config("jane.doe"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				PreConfig:        api.edit(func(m map[string]any) { m["externalName"] = "changed" }),
				Config:           config("jane.doe"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				PreConfig:        api.edit(func(map[string]any) { api.mapping = nil }),
				Config:           config("jane.doe"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionCreate),
			},
		},
	})
}
