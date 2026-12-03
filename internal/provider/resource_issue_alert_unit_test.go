package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrytypes"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
)

func TestIssueAlertConditionModel_ToApi_emptyElement(t *testing.T) {
	model := IssueAlertConditionModel{}
	_, diags := model.ToApi(context.Background())
	if !diags.HasError() {
		t.Fatal("expected error for empty condition element")
	}
	found := false
	for _, d := range diags.Errors() {
		if d.Summary() == "Exactly one condition must be set" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'Exactly one condition must be set' error, got: %s", diags)
	}
}

func TestIssueAlertFilterModel_ToApi_emptyElement(t *testing.T) {
	model := IssueAlertFilterModel{}
	_, diags := model.ToApi(context.Background())
	if !diags.HasError() {
		t.Fatal("expected error for empty filter element")
	}
	found := false
	for _, d := range diags.Errors() {
		if d.Summary() == "Exactly one filter must be set" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'Exactly one filter must be set' error, got: %s", diags)
	}
}

func TestIssueAlertActionModel_ToApi_emptyElement(t *testing.T) {
	model := IssueAlertActionModel{}
	_, diags := model.ToApi(context.Background())
	if !diags.HasError() {
		t.Fatal("expected error for empty action element")
	}
	found := false
	for _, d := range diags.Errors() {
		if d.Summary() == "Exactly one action must be set" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'Exactly one action must be set' error, got: %s", diags)
	}
}

func TestIssueAlertActionSlackNotifyServiceModel_ToApi_withChannelId(t *testing.T) {
	channelId := "C1234567890"
	model := IssueAlertActionSlackNotifyServiceModel{
		Workspace: types.StringValue("ws123"),
		Channel:   sentrytypes.NewSlackChannelValue("#general"),
		ChannelId: types.StringValue(channelId),
	}
	result, diags := model.ToApi(context.Background())
	if diags.HasError() {
		t.Fatalf("unexpected error: %s", diags)
	}
	slack, err := result.AsProjectRuleActionSlackNotifyService()
	if err != nil {
		t.Fatalf("failed to decode result: %s", err)
	}
	if slack.ChannelId == nil || *slack.ChannelId != channelId {
		t.Errorf("expected channel_id %q, got %v", channelId, slack.ChannelId)
	}
}

func TestIssueAlertActionSlackNotifyServiceModel_ToApi_withoutChannelId(t *testing.T) {
	model := IssueAlertActionSlackNotifyServiceModel{
		Workspace: types.StringValue("ws123"),
		Channel:   sentrytypes.NewSlackChannelValue("#general"),
		ChannelId: types.StringNull(),
	}
	result, diags := model.ToApi(context.Background())
	if diags.HasError() {
		t.Fatalf("unexpected error: %s", diags)
	}
	slack, err := result.AsProjectRuleActionSlackNotifyService()
	if err != nil {
		t.Fatalf("failed to decode result: %s", err)
	}
	if slack.ChannelId != nil {
		t.Errorf("expected channel_id to be nil, got %q", *slack.ChannelId)
	}
}

func TestIssueAlertActionSlackNotifyServiceModel_Fill_setsChannelId(t *testing.T) {
	channelId := "C9876543210"
	action := apiclient.ProjectRuleActionSlackNotifyService{
		Workspace: "ws123",
		Channel:   "#general",
		ChannelId: &channelId,
	}
	var model IssueAlertActionSlackNotifyServiceModel
	diags := model.Fill(context.Background(), action)
	if diags.HasError() {
		t.Fatalf("unexpected error: %s", diags)
	}
	if model.ChannelId.IsNull() || model.ChannelId.ValueString() != channelId {
		t.Errorf("expected channel_id %q, got %q", channelId, model.ChannelId.ValueString())
	}
}

func TestSlackChannel_SemanticEquals_ignoresHashPrefix(t *testing.T) {
	tests := []struct {
		name  string
		a, b  string
		equal bool
	}{
		{"both with hash", "#general", "#general", true},
		{"both without hash", "general", "general", true},
		{"first with hash", "#general", "general", true},
		{"second with hash", "general", "#general", true},
		{"different channels", "#general", "#random", false},
		{"different without hash", "general", "random", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := sentrytypes.NewSlackChannelValue(tt.a)
			b := sentrytypes.NewSlackChannelValue(tt.b)
			result, diags := a.StringSemanticEquals(context.Background(), b)
			if diags.HasError() {
				t.Fatalf("unexpected error: %s", diags)
			}
			if result != tt.equal {
				t.Errorf("SlackChannel(%q).SemanticEquals(%q) = %v, want %v", tt.a, tt.b, result, tt.equal)
			}
		})
	}
}

func TestReorderToMatchPrior_preservesPriorOrder(t *testing.T) {
	identity := func(s string) string { return s }

	prior := []string{"a", "b", "c"}
	incoming := []string{"c", "a", "b"}
	got := reorderToMatchPrior(prior, incoming, identity)
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("len mismatch: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestReorderToMatchPrior_appendsNewItems(t *testing.T) {
	identity := func(s string) string { return s }

	prior := []string{"a", "b"}
	incoming := []string{"c", "b", "a"}
	got := reorderToMatchPrior(prior, incoming, identity)
	// prior items first in order, then unmatched "c"
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("len mismatch: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestReorderToMatchPrior_handlesDuplicateTypes(t *testing.T) {
	identity := func(s string) string { return s }

	prior := []string{"x", "x", "y"}
	incoming := []string{"y", "x", "x"}
	got := reorderToMatchPrior(prior, incoming, identity)
	want := []string{"x", "x", "y"}
	if len(got) != len(want) {
		t.Fatalf("len mismatch: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// nullActionModel returns an IssueAlertActionModel with every action variant
// set to null, so a caller can populate exactly one variant.
func nullActionModel(ctx context.Context) IssueAlertActionModel {
	return IssueAlertActionModel{
		NotifyEmail:                  supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionNotifyEmailModel](ctx),
		NotifyEvent:                  supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionNotifyEventModel](ctx),
		NotifyEventService:           supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionNotifyEventServiceModel](ctx),
		NotifyEventSentryApp:         supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionNotifyEventSentryAppModel](ctx),
		OpsgenieNotifyTeam:           supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionOpsgenieNotifyTeam](ctx),
		PagerDutyNotifyService:       supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionPagerDutyNotifyServiceModel](ctx),
		SlackNotifyService:           supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionSlackNotifyServiceModel](ctx),
		MsTeamsNotifyService:         supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionMsTeamsNotifyServiceModel](ctx),
		DiscordNotifyService:         supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionDiscordNotifyServiceModel](ctx),
		JiraCreateTicket:             supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionJiraCreateTicketModel](ctx),
		JiraServerCreateTicket:       supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionJiraServerCreateTicketModel](ctx),
		GitHubCreateTicket:           supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionGitHubCreateTicketModel](ctx),
		GitHubEnterpriseCreateTicket: supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionGitHubEnterpriseCreateTicketModel](ctx),
		AzureDevopsCreateTicket:      supertypes.NewSingleNestedObjectValueOfNull[IssueAlertActionAzureDevopsCreateTicketModel](ctx),
	}
}

func slackAction(ctx context.Context, workspace, channel string) IssueAlertActionModel {
	m := nullActionModel(ctx)
	m.SlackNotifyService = supertypes.NewSingleNestedObjectValueOf(ctx, &IssueAlertActionSlackNotifyServiceModel{
		Name:      types.StringNull(),
		Workspace: types.StringValue(workspace),
		Channel:   sentrytypes.NewSlackChannelValue(channel),
		ChannelId: types.StringValue("C123"),
		Tags:      sentrytypes.StringSetNull(),
		Notes:     types.StringNull(),
	})
	return m
}

// A slack_notify_service action key must ignore a leading "#" on the channel,
// matching sentrytypes.SlackChannel's StringSemanticEquals. Sentry returns the
// channel without the "#", so without this the prior and incoming keys diverge
// and reorderToMatchPrior cannot pair them.
func TestIssueAlertActionModelKey_slackChannelIgnoresHashPrefix(t *testing.T) {
	ctx := context.Background()
	key := issueAlertActionModelKey(ctx)

	withHash := key(slackAction(ctx, "ws123", "#errors-prod"))
	withoutHash := key(slackAction(ctx, "ws123", "errors-prod"))

	if withHash != withoutHash {
		t.Errorf("slack action key should ignore leading '#': %q != %q", withHash, withoutHash)
	}
}

// End-to-end: when Sentry reorders actions AND returns channels without the
// "#", reorderToMatchPrior must still restore the prior order.
func TestReorderToMatchPrior_slackActionsWithNormalizedChannel(t *testing.T) {
	ctx := context.Background()
	keyFn := issueAlertActionModelKey(ctx)

	prior := []IssueAlertActionModel{
		slackAction(ctx, "A", "#errors-prod"),
		slackAction(ctx, "B", "#errors-staging"),
	}
	// Sentry: reordered, and "#" stripped.
	incoming := []IssueAlertActionModel{
		slackAction(ctx, "B", "errors-staging"),
		slackAction(ctx, "A", "errors-prod"),
	}

	got := reorderToMatchPrior(prior, incoming, keyFn)
	if len(got) != 2 {
		t.Fatalf("len mismatch: got %d, want 2", len(got))
	}
	if ws := got[0].SlackNotifyService.MustGet(ctx).Workspace.ValueString(); ws != "A" {
		t.Errorf("index 0: got workspace %q, want A", ws)
	}
	if ws := got[1].SlackNotifyService.MustGet(ctx).Workspace.ValueString(); ws != "B" {
		t.Errorf("index 1: got workspace %q, want B", ws)
	}
}

func TestReorderToMatchPrior_emptyPriorReturnsincoming(t *testing.T) {
	identity := func(s string) string { return s }

	prior := []string{}
	incoming := []string{"c", "b", "a"}
	got := reorderToMatchPrior(prior, incoming, identity)
	if len(got) != len(incoming) {
		t.Fatalf("len mismatch: got %v, want %v", got, incoming)
	}
	for i := range incoming {
		if got[i] != incoming[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], incoming[i])
		}
	}
}

// fakeIssueAlertAPI mimics the Sentry project rule endpoints for one rule. It stores the last
// create or update body and returns it, adding a label to each sentry app setting as Sentry
// does.
type fakeIssueAlertAPI struct {
	mu   sync.Mutex
	rule map[string]any
}

// sentryAppSettings returns the settings of the first action in the stored rule as a name to
// value map.
func (f *fakeIssueAlertAPI) sentryAppSettings() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	settings := map[string]any{}
	actions, _ := f.rule["actions"].([]any)
	if len(actions) == 0 {
		return settings
	}
	items, _ := actions[0].(map[string]any)["settings"].([]any)
	for _, item := range items {
		setting := item.(map[string]any)
		settings[setting["name"].(string)] = setting["value"]
	}
	return settings
}

func newFakeIssueAlertAPI(t *testing.T) (*fakeIssueAlertAPI, *httptest.Server) {
	t.Helper()
	f := &fakeIssueAlertAPI{}

	save := func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["id"] = "77"
		body["projects"] = []string{"test-project"}
		actions, _ := body["actions"].([]any)
		for _, action := range actions {
			settings, _ := action.(map[string]any)["settings"].([]any)
			for _, setting := range settings {
				setting := setting.(map[string]any)
				setting["label"] = "Label " + setting["value"].(string)
			}
		}
		f.rule = body
		_ = json.NewEncoder(w).Encode(body)
	}

	const rulesPath = "/api/0/projects/test-org/test-project/rules/"
	server := newFakeSentryServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST "+rulesPath, save)
		mux.HandleFunc("PUT "+rulesPath+"77/", save)
		mux.HandleFunc("GET "+rulesPath+"77/", func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.rule == nil {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"detail":"Not found"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(f.rule)
		})
		mux.HandleFunc("DELETE "+rulesPath+"77/", func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.rule = nil
			w.WriteHeader(http.StatusAccepted)
		})
	})
	return f, server
}

// issueAlertUnitTestConfig returns a config for an issue alert served by server. extra is added
// at the top level, and body inside the sentry_issue_alert resource.
func issueAlertUnitTestConfig(server *httptest.Server, extra, body string) string {
	return `
provider "sentry" {
  base_url = "` + server.URL + `/api/"
  token    = "test"
}

` + extra + `

resource "sentry_issue_alert" "test" {
  organization = "test-org"
  project      = "test-project"
  name         = "test"
  action_match = "any"
  filter_match = "all"
  frequency    = 30

` + body + `
}
`
}

// Regression test for https://github.com/jianyuan/terraform-provider-sentry/issues/917: sentry
// app settings that are unknown during validate or plan must not fail validation, and must be
// sent with their final value on apply.
func TestIssueAlertResource_sentryAppSettingsUnknown(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		extra func(team string) string
		team  string
	}{
		// A variable is unknown while Terraform validates the config.
		"variable": {
			extra: func(team string) string {
				return `variable "team" {
  default = "` + team + `"
}`
			},
			team: "var.team",
		},
		// Another resource's attribute is unknown until that resource is applied.
		"resource reference": {
			extra: func(team string) string {
				return `resource "terraform_data" "team" {
  input = "` + team + `"
}`
			},
			team: "terraform_data.team.output",
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, server := newFakeIssueAlertAPI(t)
			config := func(team string) string {
				return issueAlertUnitTestConfig(server, tc.extra(team), `
  conditions_v2 = [{ new_high_priority_issue = {} }]

  actions_v2 = [{
    notify_event_sentry_app = {
      sentry_app_installation_uuid = "abc"
      settings = {
        teamId  = `+tc.team+`
        stateId = "state-1"
      }
    }
  }]
`)
			}
			check := func(team string) resource.TestCheckFunc {
				return resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sentry_issue_alert.test", "actions_v2.0.notify_event_sentry_app.settings.teamId", team),
					resource.TestCheckResourceAttr("sentry_issue_alert.test", "actions_v2.0.notify_event_sentry_app.settings.stateId", "state-1"),
					func(*terraform.State) error {
						want := map[string]any{"teamId": team, "stateId": "state-1"}
						if got := api.sentryAppSettings(); !reflect.DeepEqual(got, want) {
							return fmt.Errorf("sentry app settings sent to the API: got %v, want %v", got, want)
						}
						return nil
					},
				)
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					// terraform_data was added in Terraform 1.4.
					tfversion.SkipBelow(tfversion.Version1_4_0),
				},
				Steps: []resource.TestStep{
					{
						Config: config("team-1"),
						Check:  check("team-1"),
					},
					// Changing the value updates the rule in place.
					{
						Config: config("team-2"),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction("sentry_issue_alert.test", plancheck.ResourceActionUpdate),
							},
						},
						Check: check("team-2"),
					},
				},
			})
		})
	}
}

// Elements with unknown values anywhere in them are skipped by validation, whatever the
// condition, filter or action type and wherever the unknown value is.
func TestIssueAlertResource_validateSkipsUnknownElements(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		extra string
		body  string
	}{
		"github labels": {
			extra: `resource "terraform_data" "label" {
  input = "bug"
}`,
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2 = [{
    github_create_ticket = {
      integration = "1"
      repo        = "repo"
      labels      = [terraform_data.label.output]
    }
  }]
`,
		},
		"github enterprise labels": {
			extra: `resource "terraform_data" "label" {
  input = "bug"
}`,
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2 = [{
    github_enterprise_create_ticket = {
      integration = "1"
      repo        = "repo"
      labels      = [terraform_data.label.output]
    }
  }]
`,
		},
		"whole action": {
			extra: `variable "action" {
  default = { sentry_app_installation_uuid = "abc" }
}`,
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2    = [{ notify_event_sentry_app = var.action }]
`,
		},
		"whole list element": {
			extra: `variable "action" {
  default = { notify_event = {} }
}`,
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2    = [var.action]
`,
		},
		"whole condition": {
			extra: `variable "condition" {
  default = {}
}`,
			body: `
  conditions_v2 = [{ new_high_priority_issue = var.condition }]
  actions_v2    = [{ notify_event = {} }]
`,
		},
		"whole filter": {
			extra: `variable "filter" {
  default = { value = 5 }
}`,
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  filters_v2    = [{ issue_occurrences = var.filter }]
  actions_v2    = [{ notify_event = {} }]
`,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, server := newFakeIssueAlertAPI(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					// terraform_data was added in Terraform 1.4.
					tfversion.SkipBelow(tfversion.Version1_4_0),
				},
				Steps: []resource.TestStep{
					{
						Config:             issueAlertUnitTestConfig(server, tc.extra, tc.body),
						PlanOnly:           true,
						ExpectNonEmptyPlan: true,
					},
				},
			})
		})
	}
}

// Known values are still validated, including next to an element that holds an unknown value.
func TestIssueAlertResource_validateKnownInvalid(t *testing.T) {
	t.Parallel()

	const unknownSentryApp = `{
    notify_event_sentry_app = {
      sentry_app_installation_uuid = "abc"
      settings = { teamId = terraform_data.team.output }
    }
  }`

	testCases := map[string]struct {
		body        string
		expectError *regexp.Regexp
	}{
		"empty action": {
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2    = [{}]
`,
			expectError: regexp.MustCompile(`Exactly one action must be set`),
		},
		"empty action next to unknown action": {
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2    = [` + unknownSentryApp + `, {}]
`,
			// The error points at the second, empty element.
			expectError: regexp.MustCompile(`(?s)\}, \{\}\]\n.*Exactly one action must be set`),
		},
		"no actions": {
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  actions_v2    = []
`,
			expectError: regexp.MustCompile(`You must add an action for this alert to fire`),
		},
		"empty condition": {
			body: `
  conditions_v2 = [{}]
  actions_v2    = [` + unknownSentryApp + `]
`,
			expectError: regexp.MustCompile(`Exactly one condition must be set`),
		},
		"empty filter": {
			body: `
  conditions_v2 = [{ new_high_priority_issue = {} }]
  filters_v2    = [{}]
  actions_v2    = [` + unknownSentryApp + `]
`,
			expectError: regexp.MustCompile(`Exactly one filter must be set`),
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, server := newFakeIssueAlertAPI(t)
			config := issueAlertUnitTestConfig(server, `resource "terraform_data" "team" {
  input = "team-1"
}`, tc.body)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					// terraform_data was added in Terraform 1.4.
					tfversion.SkipBelow(tfversion.Version1_4_0),
				},
				Steps: []resource.TestStep{
					{
						Config:      config,
						PlanOnly:    true,
						ExpectError: tc.expectError,
					},
				},
			})
		})
	}
}
