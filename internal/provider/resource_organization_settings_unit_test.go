package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// fakeOrganization mimics the Sentry organization endpoint: an update changes only the settings in the request body.
type fakeOrganization struct {
	mu       sync.Mutex
	settings map[string]any
	updates  []map[string]any

	// ignoreDefaultRole mimics a token without the org:admin scope: Sentry answers with 200 but keeps the role.
	ignoreDefaultRole bool
}

func newFakeOrganization() *fakeOrganization {
	return &fakeOrganization{settings: map[string]any{
		"id": "1234", "slug": "my-org", "name": "My Org", "orgRoleList": []any{}, "teamRoleList": []any{},
		"isEarlyAdopter": false, "hideAiFeatures": false, "defaultRole": "member", "openMembership": true,
		"allowMemberInvite": true, "allowMemberProjectCreation": true, "allowJoinRequests": true,
		"eventsMemberAdmin": true, "alertsMemberWrite": true, "attachmentsRole": "member", "debugFilesRole": "admin",
		"require2FA": false, "allowSharedIssues": true, "enhancedPrivacy": false, "scrapeJavaScript": true,
		"storeCrashReports": 0, "avatar": map[string]any{"avatarType": "letter_avatar"}, "trustedRelays": []any{},
	}}
}

func (o *fakeOrganization) update(settings map[string]any) {
	o.mu.Lock()
	defer o.mu.Unlock()

	settings = maps.Clone(settings)

	if o.ignoreDefaultRole {
		delete(settings, "defaultRole")
	}

	// A request sends the image in avatar, but a response describes the avatar with an object.
	delete(settings, "avatar")
	if avatarType, ok := settings["avatarType"]; ok {
		settings["avatar"] = map[string]any{"avatarType": avatarType}
		delete(settings, "avatarType")
	}

	if relays, ok := settings["trustedRelays"].([]any); ok {
		// Sentry trims names and does not save a changed order, so the response order can differ from the request.
		stored := make([]any, len(relays))
		for i, relay := range relays {
			relay := maps.Clone(relay.(map[string]any))
			relay["name"] = strings.TrimSpace(relay["name"].(string))
			stored[len(relays)-1-i] = relay
		}
		settings["trustedRelays"] = stored
	}

	maps.Copy(o.settings, settings)
}

func (o *fakeOrganization) takeUpdates() []map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()

	updates := o.updates
	o.updates = nil
	return updates
}

func (o *fakeOrganization) server(t *testing.T) *httptest.Server {
	t.Helper()

	respond := func(w http.ResponseWriter) {
		o.mu.Lock()
		defer o.mu.Unlock()
		_ = json.NewEncoder(w).Encode(o.settings)
	}

	return newFakeSentryServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/0/organizations/{organization}/", func(w http.ResponseWriter, r *http.Request) {
			respond(w)
		})
		mux.HandleFunc("PUT /api/0/organizations/{organization}/", func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			o.update(body)
			o.mu.Lock()
			o.updates = append(o.updates, body)
			o.mu.Unlock()
			respond(w)
		})
	})
}

func expectOrganizationUpdates(t *testing.T, organization *fakeOrganization, expected ...map[string]any) {
	t.Helper()

	// Terraform sends the elements of a set in no particular order.
	ignoreOrder := cmpopts.SortSlices(func(a, b any) bool { return fmt.Sprint(a) < fmt.Sprint(b) })
	if diff := cmp.Diff(expected, organization.takeUpdates(), ignoreOrder); diff != "" {
		t.Errorf("unexpected update requests (-want +got):\n%s", diff)
	}
}

func testOrganizationSettingsUnitConfig(baseUrl string, organization string, settings string) string {
	return fmt.Sprintf(`
provider "sentry" {
	base_url = "%[1]s/api/"
	token    = "test"
}

resource "sentry_organization_settings" "test" {
	organization = %[2]q
	%[3]s
}
`, baseUrl, organization, settings)
}

func TestOrganizationSettingsResource_lifecycle(t *testing.T) {
	t.Parallel()

	rn := "sentry_organization_settings.test"
	organization := newFakeOrganization()
	server := organization.server(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testOrganizationSettingsUnitConfig(server.URL, "my-org", `
					open_membership     = false
					allow_member_invite = false
				`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.StringExact("my-org")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("allow_member_invite"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("default_role"), knownvalue.StringExact("member")),
				},
			},
			{
				PreConfig: func() {
					expectOrganizationUpdates(t, organization, map[string]any{"openMembership": false, "allowMemberInvite": false})
				},
				// A setting removed from the configuration is no longer sent and keeps its value in Sentry.
				Config: testOrganizationSettingsUnitConfig(server.URL, "my-org", `
					allow_member_invite = false
					default_role        = "admin"
				`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("default_role"), knownvalue.StringExact("admin")),
				},
			},
			{
				PreConfig: func() {
					expectOrganizationUpdates(t, organization, map[string]any{"allowMemberInvite": false, "defaultRole": "admin"})
				},
				ResourceName:      rn,
				ImportState:       true,
				ImportStateId:     "my-org",
				ImportStateVerify: true,
			},
			{
				Config: testOrganizationSettingsUnitConfig(server.URL, "1234", `default_role = "admin"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionReplace),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.StringExact("my-org")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("organization"), knownvalue.StringExact("1234")),
				},
			},
		},
	})

	// The replacement sent the only update: neither its destroy nor the final one changed anything in Sentry.
	expectOrganizationUpdates(t, organization, map[string]any{"defaultRole": "admin"})
}

func TestOrganizationSettingsResource_allSettings(t *testing.T) {
	t.Parallel()

	rn := "sentry_organization_settings.test"
	organization := newFakeOrganization()
	server := organization.server(t)

	const settings = `
		is_early_adopter              = true
		hide_ai_features              = true
		default_role                  = "manager"
		open_membership               = false
		allow_member_invite           = false
		allow_member_project_creation = false
		allow_join_requests           = false
		events_member_admin           = false
		alerts_member_write           = false
		attachments_role              = "admin"
		debug_files_role              = "owner"
		require_2fa                   = true
		allow_shared_issues           = false
		enhanced_privacy              = true
		scrape_javascript             = false
		store_crash_reports           = -1
		avatar_type                   = "upload"
		avatar                        = "aW1hZ2U="
	`
	// JSON numbers decode to float64.
	expected := map[string]any{
		"isEarlyAdopter": true, "hideAiFeatures": true, "defaultRole": "manager", "openMembership": false,
		"allowMemberInvite": false, "allowMemberProjectCreation": false, "allowJoinRequests": false,
		"eventsMemberAdmin": false, "alertsMemberWrite": false, "attachmentsRole": "admin", "debugFilesRole": "owner",
		"require2FA": true, "allowSharedIssues": false, "enhancedPrivacy": true, "scrapeJavaScript": false,
		"storeCrashReports": float64(-1), "avatarType": "upload", "avatar": "aW1hZ2U=",
	}

	withRelays := maps.Clone(expected)
	withRelays["trustedRelays"] = []any{
		map[string]any{"name": "relay-1", "publicKey": "key-1", "description": "First relay"},
		map[string]any{"name": "relay-2", "publicKey": "key-2"},
	}
	withoutRelays := maps.Clone(expected)
	withoutRelays["trustedRelays"] = []any{}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testOrganizationSettingsUnitConfig(server.URL, "my-org", settings+`
					trusted_relays = [
						{ name = "relay-1", public_key = "key-1", description = "First relay" },
						{ name = "relay-2", public_key = "key-2" },
					]
				`),
			},
			{
				PreConfig:               func() { expectOrganizationUpdates(t, organization, withRelays) },
				ResourceName:            rn,
				ImportState:             true,
				ImportStateId:           "my-org",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"avatar"},
			},
			{
				Config: testOrganizationSettingsUnitConfig(server.URL, "my-org", settings+`
					trusted_relays = []
				`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("trusted_relays"), knownvalue.SetSizeExact(0)),
				},
			},
		},
	})

	expectOrganizationUpdates(t, organization, withoutRelays)
}

func TestOrganizationSettingsResource_changedOutsideTerraform(t *testing.T) {
	t.Parallel()

	rn := "sentry_organization_settings.test"
	organization := newFakeOrganization()
	server := organization.server(t)
	config := testOrganizationSettingsUnitConfig(server.URL, "my-org", `open_membership = false`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() { organization.update(map[string]any{"hideAiFeatures": true}) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionNoop),
					},
				},
			},
			{
				PreConfig: func() { organization.update(map[string]any{"openMembership": true}) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("hide_ai_features"), knownvalue.Bool(true)),
				},
			},
		},
	})
}

func TestOrganizationSettingsResource_defaultRoleIgnored(t *testing.T) {
	t.Parallel()

	organization := newFakeOrganization()
	organization.ignoreDefaultRole = true
	server := organization.server(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testOrganizationSettingsUnitConfig(server.URL, "my-org", `default_role = "admin"`),
				ExpectError: regexp.MustCompile(`(?s)Default role not changed.*org:admin`),
			},
		},
	})
}

func TestOrganizationSettingsResource_unconfiguredTrustedRelays(t *testing.T) {
	t.Parallel()

	rn := "sentry_organization_settings.test"
	organization := newFakeOrganization()
	organization.settings["trustedRelays"] = []any{map[string]any{"name": "relay-1", "publicKey": "key-1"}}
	server := organization.server(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// The test framework fails this step if the plan after apply is not empty.
				Config: testOrganizationSettingsUnitConfig(server.URL, "my-org", `open_membership = false`),
			},
			{
				Config: testOrganizationSettingsUnitConfig(server.URL, "my-org", `open_membership = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectKnownValue(rn, tfjsonpath.New("trusted_relays"), knownvalue.SetSizeExact(1)),
						plancheck.ExpectKnownValue(rn, tfjsonpath.New("allow_member_invite"), knownvalue.Bool(true)),
						plancheck.ExpectKnownValue(rn, tfjsonpath.New("default_role"), knownvalue.StringExact("member")),
						plancheck.ExpectKnownValue(rn, tfjsonpath.New("store_crash_reports"), knownvalue.Int64Exact(0)),
					},
				},
			},
		},
	})
}
