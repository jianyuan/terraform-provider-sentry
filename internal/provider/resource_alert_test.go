package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwsweep"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/providerdata"
	"github.com/jianyuan/terraform-provider-sentry/internal/resourceid"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentryclient"
)

func init() {
	fwsweep.Register(
		"sentry_alert",
		func() *providerdata.ProviderData { return acctest.SharedProviderData },
		func(ctx context.Context, pd *providerdata.ProviderData) ([]fwsweep.Sweepable, error) {
			var sweepables []fwsweep.Sweepable

			params := &apiclient.ListOrganizationWorkflowsParams{
				// Without this, only workflows of projects the user is a member of are listed.
				Project: new("-1"),
			}
			for {
				listHttpResp, err := acctest.SharedApiClient.ListOrganizationWorkflowsWithResponse(ctx, acctest.TestOrganization, params)
				if err != nil {
					return nil, err
				} else if listHttpResp.StatusCode() != http.StatusOK || listHttpResp.JSON200 == nil {
					return nil, fmt.Errorf("failed to list organization workflows: %s", listHttpResp.Status())
				}

				for _, workflow := range *listHttpResp.JSON200 {
					if !strings.HasPrefix(workflow.Name, "tf-alert") && workflow.Name != "Send a notification for high priority issues" {
						continue
					}

					sweepables = append(sweepables, fwsweep.NewResource(NewAlertResource, pd, map[string]any{
						"organization": acctest.TestOrganization,
						"id":           workflow.Id,
					}))
				}

				params.Cursor = sentryclient.ParseNextPaginationCursor(listHttpResp.HTTPResponse)
				if params.Cursor == nil {
					break
				}
			}

			return sweepables, nil
		},
	)
}

var _ statecheck.StateCheck = (*expectAlertExists)(nil)

type expectAlertExists struct {
	resourceAddress string
	workflow        *apiclient.OrganizationWorkflow
}

func (e *expectAlertExists) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	if req.State == nil {
		resp.Error = fmt.Errorf("state is nil")
		return
	} else if req.State.Values == nil {
		resp.Error = fmt.Errorf("state does not contain any state values")
		return
	} else if req.State.Values.RootModule == nil {
		resp.Error = fmt.Errorf("state does not contain a root module")
		return
	}

	var resource *tfjson.StateResource
	for _, r := range req.State.Values.RootModule.Resources {
		if e.resourceAddress == r.Address {
			resource = r
			break
		}
	}

	if resource == nil {
		resp.Error = fmt.Errorf("%s - Resource not found in state", e.resourceAddress)
		return
	}

	result, err := tfjsonpath.Traverse(resource.AttributeValues, tfjsonpath.New("id"))
	if err != nil {
		resp.Error = err
		return
	}

	id, ok := result.(string)
	if !ok {
		resp.Error = fmt.Errorf("%s - Expected id to be a string, got %T", e.resourceAddress, result)
		return
	}

	httpResp, err := acctest.SharedApiClient.GetOrganizationWorkflowWithResponse(ctx, acctest.TestOrganization, id)
	if err != nil {
		resp.Error = err
		return
	} else if httpResp.StatusCode() != http.StatusOK {
		resp.Error = fmt.Errorf("%s - Expected status code %d, got %d", e.resourceAddress, http.StatusOK, httpResp.StatusCode())
		return
	} else if httpResp.JSON200 == nil {
		resp.Error = fmt.Errorf("%s - Expected status code %d, got nil", e.resourceAddress, http.StatusOK)
		return
	}

	*e.workflow = *httpResp.JSON200
}

func stateCheckAlertExists(resourceAddress string, workflow *apiclient.OrganizationWorkflow) statecheck.StateCheck {
	return &expectAlertExists{
		resourceAddress: resourceAddress,
		workflow:        workflow,
	}
}

func TestAccAlertResource_validation(t *testing.T) {
	invalidIntervalConfig := func(condition string) string {
		return fmt.Sprintf(`
			resource "sentry_alert" "test" {
				organization      = "1"
				name              = "alert name"
				frequency_minutes = 1440
				monitor_ids       = ["1"]
				trigger_conditions = []
				action_filters = [{
					logic_type = "all"
					conditions = [{ %s }]
					actions = [{
						email = {
							target_type      = "issue_owners"
							fallthrough_type = "AllMembers"
						}
					}]
				}]
			}
		`, condition)
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				PlanOnly: true,
				Config: `
					resource "sentry_alert" "test" {
						organization = "1"
						name         = "alert name"

						frequency_minutes = 1440
						environment       = "production"
						monitor_ids       = ["1"]

						trigger_conditions = []

						action_filters = []
					}
				`,
				ExpectError: acctest.ExpectLiteralError(`Attribute action_filters list must contain at least 1 elements, got: 0`),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_alert" "test" {
						organization = "1"
						name         = "alert name"

						frequency_minutes = 1440
						environment       = "production"
						monitor_ids       = ["1"]

						trigger_conditions = []

						action_filters = [
							{}
						]
					}
				`,
				ExpectError: acctest.ExpectLiteralError(`Inappropriate value for attribute "action_filters": element 0: attributes "actions" and "logic_type" are required.`),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_alert" "test" {
						organization = "1"
						name         = "alert name"

						frequency_minutes = 1440
						environment       = "production"
						monitor_ids       = ["1"]

						trigger_conditions = []

						action_filters = [
							{
								logic_type = "all"
								actions = []
							}
						]
					}
				`,
				ExpectError: acctest.ExpectLiteralError(`Attribute action_filters[0].actions list must contain at least 1 elements, got: 0`),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_alert" "test" {
						organization = "1"
						name         = "alert name"

						frequency_minutes = 1440
						environment       = "production"
						monitor_ids       = ["1"]

						trigger_conditions = []

						action_filters = [
							{
								logic_type = "all"
								conditions = [
									{
										age_comparison = {
											value = 1
											time = "minute"
											comparison_type = "older"
										}
										assigned_to = {
											target_type = "Team"
											target_id = "1"
										}
									}
								]
								actions = [
									{
										email = {
											target_type = "issue_owners"
											fallthrough_type = "AllMembers"
										}
									},
								]
							}
						]
					}
				`,
				ExpectError: acctest.ExpectLiteralError(`Attribute "action_filters[0].conditions[0].assigned_to" cannot be specified when "action_filters[0].conditions[0].age_comparison" is specified`),
			},
			{
				PlanOnly:    true,
				Config:      invalidIntervalConfig(`percent_sessions_count = { value = 10, interval = "15m" }`),
				ExpectError: acctest.ExpectLiteralError(`Attribute action_filters[0].conditions[0].percent_sessions_count.interval value must be one of: ["1m" "5m" "10m" "30m" "1h"], got: "15m"`),
			},
			{
				PlanOnly:    true,
				Config:      invalidIntervalConfig(`percent_sessions_percent = { value = 10, interval = "15m", comparison_interval = "5m" }`),
				ExpectError: acctest.ExpectLiteralError(`Attribute action_filters[0].conditions[0].percent_sessions_percent.interval value must be one of: ["1m" "5m" "10m" "30m" "1h"], got: "15m"`),
			},
			{
				PlanOnly:    true,
				Config:      invalidIntervalConfig(`percent_sessions_percent = { value = 10, interval = "30m", comparison_interval = "1m" }`),
				ExpectError: acctest.ExpectLiteralError(`Attribute action_filters[0].conditions[0].percent_sessions_percent.comparison_interval value must be one of: ["5m" "15m" "1h" "1d" "1w" "30d"], got: "1m"`),
			},
			{
				PlanOnly:    true,
				Config:      invalidIntervalConfig(`event_frequency_percent = { value = 100, interval = "1h", comparison_interval = "1m" }`),
				ExpectError: acctest.ExpectLiteralError(`Attribute action_filters[0].conditions[0].event_frequency_percent.comparison_interval value must be one of: ["5m" "15m" "1h" "1d" "1w" "30d"], got: "1m"`),
			},
		},
	})
}

func TestAccAlertResource_basic(t *testing.T) {
	projectName := acctest.RandomWithPrefix("tf-project")
	monitorName := acctest.RandomWithPrefix("tf-monitor")
	alertName := acctest.RandomWithPrefix("tf-alert")
	opsgenieTeamName := acctest.RandomWithPrefix("tf-opsgenie")
	rn := "sentry_alert.test"

	var workflow apiclient.OrganizationWorkflow
	checks := []statecheck.StateCheck{
		stateCheckAlertExists(rn, &workflow),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.NotNull()),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAlertResourceConfig(projectName, monitorName, alertName, opsgenieTeamName),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(alertName)),
				),
			},
			{
				Config: testAccAlertResourceConfig(projectName, monitorName, alertName+"-updated", opsgenieTeamName),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(alertName+"-updated")),
				),
				PostApplyFunc: func() {
					// Simulate external deletion of the alert
					httpResp, err := acctest.SharedApiClient.DeleteOrganizationWorkflowWithResponse(t.Context(), acctest.TestOrganization, workflow.Id)
					if err != nil {
						t.Errorf("%s - Failed to delete alert: %v", rn, err)
					} else if httpResp.StatusCode() != http.StatusNoContent {
						t.Errorf("%s - Expected status code %d, got %d", rn, http.StatusNoContent, httpResp.StatusCode())
					}
				},
			},
			{
				Config: testAccAlertResourceConfig(projectName, monitorName, alertName, opsgenieTeamName),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(alertName)),
				),
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateIdFunc: resourceid.ImportState2PartIDFunc(rn, "organization", "id"),
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"action_filters.0.actions.3.slack.channel_name", // Sentry API returns the channel name with `#` prefix
				},
			},
			{
				ResourceName: rn,
				ImportState:  true,
				ImportStateIdFunc: resourceid.ImportStateURL2PartIDFunc(
					rn,
					"https://{organization}.sentry.io/monitors/alerts/{id}/",
					"organization", "organization",
					"id", "id",
				),
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"action_filters.0.actions.3.slack.channel_name", // Sentry API returns the channel name with `#` prefix
				},
			},
		},
	})
}

func TestParseEventFrequencyCountTriggerComparisonRejectsFilters(t *testing.T) {
	_, _, err := parseEventFrequencyCountTriggerComparison(map[string]any{
		"interval": "1m",
		"value":    float64(1),
		"filters":  []any{map[string]any{"key": "level"}},
	})
	if err == nil || !strings.Contains(err.Error(), "filters are not supported") {
		t.Fatalf("expected unsupported filters error, got %v", err)
	}
}

func TestParseEventFrequencyPercentTriggerComparisonRejectsFilters(t *testing.T) {
	_, _, _, err := parseEventFrequencyPercentTriggerComparison(map[string]any{
		"interval":           "1h",
		"comparisonInterval": "1w",
		"value":              float64(300),
		"filters":            []any{map[string]any{"key": "level"}},
	})
	if err == nil || !strings.Contains(err.Error(), "filters are not supported") {
		t.Fatalf("expected unsupported filters error, got %v", err)
	}
}

func TestParseEventUniqueUserFrequencyCountTriggerComparisonRejectsFilters(t *testing.T) {
	_, _, err := parseEventUniqueUserFrequencyCountTriggerComparison(map[string]any{
		"interval": "1m",
		"value":    float64(1),
		"filters":  []any{map[string]any{"key": "level"}},
	})
	if err == nil || !strings.Contains(err.Error(), "filters are not supported") {
		t.Fatalf("expected unsupported filters error, got %v", err)
	}
}

func TestParsePercentSessionsCountTriggerComparisonRejectsFilters(t *testing.T) {
	_, _, err := parsePercentSessionsCountTriggerComparison(map[string]any{
		"interval": "10m",
		"value":    17.2,
		"filters":  []any{map[string]any{"key": "level"}},
	})
	if err == nil || !strings.Contains(err.Error(), "filters are not supported") {
		t.Fatalf("expected unsupported filters error, got %v", err)
	}
}

func TestParsePercentSessionsPercentTriggerComparisonRejectsFilters(t *testing.T) {
	_, _, _, err := parsePercentSessionsPercentTriggerComparison(map[string]any{
		"interval":           "1h",
		"comparisonInterval": "1w",
		"value":              float64(20),
		"filters":            []any{map[string]any{"key": "level"}},
	})
	if err == nil || !strings.Contains(err.Error(), "filters are not supported") {
		t.Fatalf("expected unsupported filters error, got %v", err)
	}
}

func TestAccAlertResource_eventFrequencyCountTriggerRoundTrip(t *testing.T) {
	t.Skip("temporarily skipped: Sentry rejects eventFrequencyCount as a workflow_trigger condition")
	projectName := acctest.RandomWithPrefix("tf-project")
	alertName := acctest.RandomWithPrefix("tf-alert")
	rn := "sentry_alert.test"
	config := testAccAlertResourceEventFrequencyCountConfig(projectName, alertName)

	var workflow apiclient.OrganizationWorkflow
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckAlertExists(rn, &workflow),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("trigger_conditions"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectPartial(map[string]knownvalue.Check{
							"event_frequency_count": knownvalue.ObjectExact(map[string]knownvalue.Check{
								"interval": knownvalue.StringExact("1m"),
								"value":    knownvalue.Int64Exact(0),
							}),
						}),
					})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("legacy_trigger_conditions"), knownvalue.Null()),
				},
				PostApplyFunc: func() {
					requireEventFrequencyCountTriggerComparison(t, workflow)
				},
			},
		},
	})
}

func requireEventFrequencyCountTriggerComparison(t *testing.T, workflow apiclient.OrganizationWorkflow) {
	t.Helper()

	triggers, err := workflow.Triggers.AsOrganizationWorkflowTrigger()
	if err != nil {
		t.Fatalf("failed to parse workflow triggers: %v", err)
	}
	for _, condition := range triggers.Conditions {
		if condition.Type != "event_frequency_count" {
			continue
		}

		comparison, err := condition.Comparison.AsOrganizationWorkflowTriggerConditionComparison1()
		if err != nil {
			t.Fatalf("event_frequency_count comparison is not an object: %v", err)
		}
		if comparison["interval"] != "1m" || comparison["value"] != float64(0) {
			t.Fatalf("unexpected event_frequency_count comparison: %#v", comparison)
		}

		return
	}

	t.Fatal("event_frequency_count trigger not found in workflow API response")
}

func testAccAlertResourceEventFrequencyCountConfig(projectName, alertName string) string {
	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[2]s"]
			name         = "%[3]s"
			platform     = "go"
		}

		data "sentry_project_issue_stream_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
		}

		resource "sentry_alert" "test" {
			organization      = "%[1]s"
			name              = "%[4]s"
			frequency_minutes = 1440
			monitor_ids       = [data.sentry_project_issue_stream_monitor.test.id]

			trigger_conditions = [
				{
				event_frequency_count = {
					value    = 0
					interval = "1m"
				}
				},
			]

			action_filters = [
				{
					logic_type = "all"
					conditions = []
					actions = [
						{
							email = {
								target_type      = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
					]
				},
			]
		}
	`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, alertName)
}

func TestAccAlertResource_eventFrequencyPercentTriggerRoundTrip(t *testing.T) {
	t.Skip("temporarily skipped: Sentry rejects eventFrequencyPercent as a workflow_trigger condition")
	projectName := acctest.RandomWithPrefix("tf-project")
	alertName := acctest.RandomWithPrefix("tf-alert")
	rn := "sentry_alert.test"
	config := testAccAlertResourceEventFrequencyPercentConfig(projectName, alertName)

	var workflow apiclient.OrganizationWorkflow
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckAlertExists(rn, &workflow),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("trigger_conditions"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectPartial(map[string]knownvalue.Check{
							"event_frequency_percent": knownvalue.ObjectExact(map[string]knownvalue.Check{
								"interval":            knownvalue.StringExact("1h"),
								"comparison_interval": knownvalue.StringExact("1w"),
								"value":               knownvalue.Int64Exact(300),
							}),
						}),
					})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("legacy_trigger_conditions"), knownvalue.Null()),
				},
				PostApplyFunc: func() {
					requireEventFrequencyPercentTriggerComparison(t, workflow)
				},
			},
		},
	})
}

func requireEventFrequencyPercentTriggerComparison(t *testing.T, workflow apiclient.OrganizationWorkflow) {
	t.Helper()

	triggers, err := workflow.Triggers.AsOrganizationWorkflowTrigger()
	if err != nil {
		t.Fatalf("failed to parse workflow triggers: %v", err)
	}
	for _, condition := range triggers.Conditions {
		if condition.Type != "event_frequency_percent" {
			continue
		}

		comparison, err := condition.Comparison.AsOrganizationWorkflowTriggerConditionComparison1()
		if err != nil {
			t.Fatalf("event_frequency_percent comparison is not an object: %v", err)
		}
		if comparison["interval"] != "1h" || comparison["comparisonInterval"] != "1w" || comparison["value"] != float64(300) {
			t.Fatalf("unexpected event_frequency_percent comparison: %#v", comparison)
		}

		return
	}

	t.Fatal("event_frequency_percent trigger not found in workflow API response")
}

func testAccAlertResourceEventFrequencyPercentConfig(projectName, alertName string) string {
	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[2]s"]
			name         = "%[3]s"
			platform     = "go"
		}

		data "sentry_project_issue_stream_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
		}

		resource "sentry_alert" "test" {
			organization      = "%[1]s"
			name              = "%[4]s"
			frequency_minutes = 1440
			monitor_ids       = [data.sentry_project_issue_stream_monitor.test.id]

			trigger_conditions = [
				{
					event_frequency_percent = {
						value               = 300
						interval            = "1h"
						comparison_interval = "1w"
					}
				},
			]

			action_filters = [
				{
					logic_type = "all"
					conditions = []
					actions = [
						{
							email = {
								target_type      = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
					]
				},
			]
		}
	`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, alertName)
}

func TestAccAlertResource_eventUniqueUserFrequencyCountTriggerRoundTrip(t *testing.T) {
	t.Skip("temporarily skipped: Sentry rejects eventUniqueUserFrequencyCount as a workflow_trigger condition")
	projectName := acctest.RandomWithPrefix("tf-project")
	alertName := acctest.RandomWithPrefix("tf-alert")
	rn := "sentry_alert.test"
	config := testAccAlertResourceEventUniqueUserFrequencyCountConfig(projectName, alertName)

	var workflow apiclient.OrganizationWorkflow
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckAlertExists(rn, &workflow),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("trigger_conditions"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectPartial(map[string]knownvalue.Check{
							"event_unique_user_frequency_count": knownvalue.ObjectExact(map[string]knownvalue.Check{
								"interval": knownvalue.StringExact("5m"),
								"value":    knownvalue.Int64Exact(3),
							}),
						}),
					})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("legacy_trigger_conditions"), knownvalue.Null()),
				},
				PostApplyFunc: func() {
					requireEventUniqueUserFrequencyCountTriggerComparison(t, workflow)
				},
			},
		},
	})
}

func requireEventUniqueUserFrequencyCountTriggerComparison(t *testing.T, workflow apiclient.OrganizationWorkflow) {
	t.Helper()

	triggers, err := workflow.Triggers.AsOrganizationWorkflowTrigger()
	if err != nil {
		t.Fatalf("failed to parse workflow triggers: %v", err)
	}
	for _, condition := range triggers.Conditions {
		if condition.Type != "event_unique_user_frequency_count" {
			continue
		}

		comparison, err := condition.Comparison.AsOrganizationWorkflowTriggerConditionComparison1()
		if err != nil {
			t.Fatalf("event_unique_user_frequency_count comparison is not an object: %v", err)
		}
		if comparison["interval"] != "5m" || comparison["value"] != float64(3) {
			t.Fatalf("unexpected event_unique_user_frequency_count comparison: %#v", comparison)
		}

		return
	}

	t.Fatal("event_unique_user_frequency_count trigger not found in workflow API response")
}

func testAccAlertResourceEventUniqueUserFrequencyCountConfig(projectName, alertName string) string {
	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[2]s"]
			name         = "%[3]s"
			platform     = "go"
		}

		data "sentry_project_issue_stream_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
		}

		resource "sentry_alert" "test" {
			organization      = "%[1]s"
			name              = "%[4]s"
			frequency_minutes = 1440
			monitor_ids       = [data.sentry_project_issue_stream_monitor.test.id]

			trigger_conditions = [
				{
				event_unique_user_frequency_count = {
					value    = 3
					interval = "5m"
				}
				},
			]

			action_filters = [
				{
					logic_type = "all"
					conditions = []
					actions = [
						{
							email = {
								target_type      = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
					]
				},
			]
		}
	`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, alertName)
}

func TestAccAlertResource_percentSessionsCountTriggerRoundTrip(t *testing.T) {
	t.Skip("temporarily skipped: Sentry rejects percentSessionsCount as a workflow_trigger condition")
	projectName := acctest.RandomWithPrefix("tf-project")
	alertName := acctest.RandomWithPrefix("tf-alert")
	rn := "sentry_alert.test"
	config := testAccAlertResourcePercentSessionsCountConfig(projectName, alertName)

	var workflow apiclient.OrganizationWorkflow
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckAlertExists(rn, &workflow),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("trigger_conditions"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectPartial(map[string]knownvalue.Check{
							"percent_sessions_count": knownvalue.ObjectExact(map[string]knownvalue.Check{
								"interval": knownvalue.StringExact("10m"),
								"value":    knownvalue.Float64Exact(17.2),
							}),
						}),
					})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("legacy_trigger_conditions"), knownvalue.Null()),
				},
				PostApplyFunc: func() {
					requirePercentSessionsCountTriggerComparison(t, workflow)
				},
			},
		},
	})
}

func requirePercentSessionsCountTriggerComparison(t *testing.T, workflow apiclient.OrganizationWorkflow) {
	t.Helper()

	triggers, err := workflow.Triggers.AsOrganizationWorkflowTrigger()
	if err != nil {
		t.Fatalf("failed to parse workflow triggers: %v", err)
	}
	for _, condition := range triggers.Conditions {
		if condition.Type != "percent_sessions_count" {
			continue
		}

		comparison, err := condition.Comparison.AsOrganizationWorkflowTriggerConditionComparison1()
		if err != nil {
			t.Fatalf("percent_sessions_count comparison is not an object: %v", err)
		}
		if comparison["interval"] != "10m" || comparison["value"] != 17.2 {
			t.Fatalf("unexpected percent_sessions_count comparison: %#v", comparison)
		}

		return
	}

	t.Fatal("percent_sessions_count trigger not found in workflow API response")
}

func testAccAlertResourcePercentSessionsCountConfig(projectName, alertName string) string {
	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[2]s"]
			name         = "%[3]s"
			platform     = "go"
		}

		data "sentry_project_issue_stream_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
		}

		resource "sentry_alert" "test" {
			organization      = "%[1]s"
			name              = "%[4]s"
			frequency_minutes = 1440
			monitor_ids       = [data.sentry_project_issue_stream_monitor.test.id]

			trigger_conditions = [
				{
				percent_sessions_count = {
					value    = 17.2
					interval = "10m"
				}
				},
			]

			action_filters = [
				{
					logic_type = "all"
					conditions = []
					actions = [
						{
							email = {
								target_type      = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
					]
				},
			]
		}
	`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, alertName)
}

func TestAccAlertResource_percentSessionsPercentTriggerRoundTrip(t *testing.T) {
	t.Skip("temporarily skipped: Sentry rejects percentSessionsPercent as a workflow_trigger condition")
	projectName := acctest.RandomWithPrefix("tf-project")
	alertName := acctest.RandomWithPrefix("tf-alert")
	rn := "sentry_alert.test"
	config := testAccAlertResourcePercentSessionsPercentConfig(projectName, alertName)

	var workflow apiclient.OrganizationWorkflow
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckAlertExists(rn, &workflow),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("trigger_conditions"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectPartial(map[string]knownvalue.Check{
							"percent_sessions_percent": knownvalue.ObjectExact(map[string]knownvalue.Check{
								"interval":            knownvalue.StringExact("1h"),
								"comparison_interval": knownvalue.StringExact("1w"),
								"value":               knownvalue.Float64Exact(20),
							}),
						}),
					})),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("legacy_trigger_conditions"), knownvalue.Null()),
				},
				PostApplyFunc: func() {
					requirePercentSessionsPercentTriggerComparison(t, workflow)
				},
			},
		},
	})
}

func requirePercentSessionsPercentTriggerComparison(t *testing.T, workflow apiclient.OrganizationWorkflow) {
	t.Helper()

	triggers, err := workflow.Triggers.AsOrganizationWorkflowTrigger()
	if err != nil {
		t.Fatalf("failed to parse workflow triggers: %v", err)
	}
	for _, condition := range triggers.Conditions {
		if condition.Type != "percent_sessions_percent" {
			continue
		}

		comparison, err := condition.Comparison.AsOrganizationWorkflowTriggerConditionComparison1()
		if err != nil {
			t.Fatalf("percent_sessions_percent comparison is not an object: %v", err)
		}
		if comparison["interval"] != "1h" || comparison["comparisonInterval"] != "1w" || comparison["value"] != float64(20) {
			t.Fatalf("unexpected percent_sessions_percent comparison: %#v", comparison)
		}

		return
	}

	t.Fatal("percent_sessions_percent trigger not found in workflow API response")
}

func testAccAlertResourcePercentSessionsPercentConfig(projectName, alertName string) string {
	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[2]s"]
			name         = "%[3]s"
			platform     = "go"
		}

		data "sentry_project_issue_stream_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
		}

		resource "sentry_alert" "test" {
			organization      = "%[1]s"
			name              = "%[4]s"
			frequency_minutes = 1440
			monitor_ids       = [data.sentry_project_issue_stream_monitor.test.id]

			trigger_conditions = [
				{
					percent_sessions_percent = {
						value               = 20
						interval            = "1h"
						comparison_interval = "1w"
					}
				},
			]

			action_filters = [
				{
					logic_type = "all"
					conditions = []
					actions = [
						{
							email = {
								target_type      = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
					]
				},
			]
		}
	`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, alertName)
}

func testAccAlertResourceConfig(projectName, monitorName, name, opsgenieTeamName string) string {
	return testAccMetricMonitorResourceConfig(projectName, monitorName, `
		aggregate = "count()"
		dataset = "events"
		event_types = ["default", "error"]
		time_window_seconds = 3600

		condition_group = {
			conditions = [
				{
					type = "gt"
					comparison = 100
					condition_result = 75
				},
				{
					type = "lte"
					comparison = 50
					condition_result = 0
				},
			]
		}

		issue_detection = {
			type = "static"
		}
	`) + fmt.Sprintf(`
		resource "sentry_alert" "test" {
			organization = "%[1]s"
			name         = "%[2]s"

			frequency_minutes = 1440
			environment       = "production"
			monitor_ids       = [sentry_metric_monitor.test.id]

			trigger_conditions = [
				{ first_seen_event = {} },
				{ issue_resolved_trigger = {} },
				{ reappeared_event = {} },
				{ regression_event = {} },
			]

			action_filters = [
				{
					logic_type = "all"
					conditions = [
						{
							age_comparison = {
								value = 1
								time = "minute"
								comparison_type = "older"
							}
						},
						{
							assigned_to = {
								target_type = "Team"
								target_id = "%[3]s"
							}
						},
						{
							issue_category = {
								value = 1
							}
						},
						{
							issue_occurrences = {
								value = 1
							}
						},
						{
							issue_priority_deescalating = {
								comparison = 75
							}
						},
						{
							issue_priority_greater_or_equal = {
								comparison = 75
							}
						},
						{
							event_unique_user_frequency_count = {
								value = 1
								interval = "5m"
							}
						},
						{
							event_unique_user_frequency_count = {
								value = 1
								filters = [
									{ "key": "foo", "match": "eq", "value": "bar" }
								]
								interval = "1m"
							}
						},
						{
							event_frequency_count = {
								value = 100
								interval = "1m"
							}
						},
						{
							event_frequency_percent = {
								value = 100
								interval = "1h"
								comparison_interval = "1w"
							}
						},
						{
							percent_sessions_count = {
								value = 10
								interval = "10m"
							}
						},
						{
							percent_sessions_percent = {
								value = 10
								interval = "30m"
								comparison_interval = "1w"
							}
						},
						{
							event_attribute = {
								attribute = "message"
								match = "co"
								value = "bar"
							}
						},
						{
							tagged_event = {
								key = "level"
								match = "eq"
								value = "error"
							}
						},
						{
							tagged_event = {
								key = "level"
								match = "is"
							}
						},
						{
							latest_release = {}
						},
						{
							latest_adopted_release = {
								environment = "test"
								age_comparison = "older"
								release_age_type = "oldest"
							}
						},
						{
							level = {
								match = "eq"
								level = 50
							}
						},
						{
							issue_type = {
								value   = "performance_large_http_payload"
								include = false
							}
						},
						{
							event_attribute = {
								attribute = "message"
								match     = "is"
							}
						},
						{
							event_attribute = {
								attribute = "message"
								match     = "ns"
							}
						},
						{
							event_frequency_count = {
								value = 10
								filters = [
									{ attribute = "message", match = "co", value = "error" }
								]
								interval = "1m"
							}
						},
						{
							event_frequency_percent = {
								value = 50
								filters = [
									{ key = "tag", match = "eq", value = "test" }
								]
								interval  = "1h"
								comparison_interval = "1w"
							}
						},
						{
							percent_sessions_percent = {
								value = 25
								filters = [
									{ attribute = "message", match = "eq", value = "crash" }
								]
								interval            = "10m"
								comparison_interval = "1w"
							}
						}
					]
					actions = [
						{
							email = {
								target_type = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
						{
							email = {
								target_type = "team"
								target_id = "%[3]s"
							}
						},
						{
							slack = {
								integration_id = data.sentry_organization_integration.slack.id
								channel_name   = "#general"
								tags           = "one, two,three"
								notes          = "Please <http://example.com|click here> for triage information"
							}
						},
						{
							slack = {
								integration_id = data.sentry_organization_integration.slack.id
								channel_name   = "general"
								notes          = "Please <http://example.com|click here> for triage information"
							}
						},
						{
							pagerduty = {
								integration_id = sentry_integration_pagerduty.pagerduty.integration_id
								service_name   = sentry_integration_pagerduty.pagerduty.service
								service_id     = sentry_integration_pagerduty.pagerduty.id
								severity       = "default"
							}
						},
						{
							discord = {
								integration_id = data.sentry_organization_integration.discord.id
								channel_id     = "714123428994482189"
							}
						},
						{
							discord = {
								integration_id = data.sentry_organization_integration.discord.id
								channel_id     = "714123428994482189"
								tags           = "environment, level"
							}
						},
						{
							opsgenie = {
								integration_id = sentry_integration_opsgenie.opsgenie.integration_id
								team_id        = sentry_integration_opsgenie.opsgenie.id
								team_name      = sentry_integration_opsgenie.opsgenie.team
								priority       = "P1"
							}
						},
						{
							github = {
								integration_id = data.sentry_organization_integration.github.id
								repo           = "terraform-provider-sentry"
								assignee       = "jianyuan"
								labels         = ["bug"]
							}
						},
						{
							webhook = {
								service = "terraform-provider-sentry-ea4fdd"
							}
						},
					]
				}
			]
		}
	`, acctest.TestOrganization, name, acctest.TestTeam.Id) + fmt.Sprintf(`
		# Slack
		data "sentry_organization_integration" "slack" {
			organization = "%[1]s"
			provider_key = "slack"
			name         = "A2 Marketing"  # TODO: Use a real integration name
		}

		# PagerDuty
		data "sentry_organization_integration" "pagerduty" {
			organization = sentry_project.test.organization
			provider_key = "pagerduty"
			name         = "terraform-provider-sentry"
		}

		resource "sentry_integration_pagerduty" "pagerduty" {
			organization    = data.sentry_organization_integration.pagerduty.organization
			integration_id  = data.sentry_organization_integration.pagerduty.id
			service         = "issue-alert-service"
			integration_key = "issue-alert-integration-key"
		}

		# Discord
		data "sentry_organization_integration" "discord" {
			organization = sentry_project.test.organization
			provider_key = "discord"
			name         = "jy's server"
		}

		# Opsgenie
		data "sentry_organization_integration" "opsgenie" {
			organization = sentry_project.test.organization
			provider_key = "opsgenie"
			name         = "terraform-provider-sentry"
		}

		resource "sentry_integration_opsgenie" "opsgenie" {
			organization    = data.sentry_organization_integration.opsgenie.organization
			integration_id  = data.sentry_organization_integration.opsgenie.id
			integration_key = "%[2]s"
			team            = "%[3]s"
		}

		# GitHub
		data "sentry_organization_integration" "github" {
			organization = sentry_project.test.organization
			provider_key = "github"
			name         = "jianyuan"
		}
	`, acctest.TestOrganization, acctest.TestOpsgenieIntegrationKey, opsgenieTeamName)
}

func TestAccAlertResource_multipleActionFilters(t *testing.T) {
	projectName := acctest.RandomWithPrefix("tf-project")
	alertName := acctest.RandomWithPrefix("tf-alert")
	rn := "sentry_alert.test"

	expectTaggedEventValues := func(values ...string) statecheck.StateCheck {
		blocks := make([]knownvalue.Check, len(values))
		for i, value := range values {
			blocks[i] = knownvalue.ObjectPartial(map[string]knownvalue.Check{
				"conditions": knownvalue.ListExact([]knownvalue.Check{
					knownvalue.ObjectPartial(map[string]knownvalue.Check{
						"tagged_event": knownvalue.ObjectExact(map[string]knownvalue.Check{
							"key":   knownvalue.StringExact("url"),
							"match": knownvalue.StringExact("co"),
							"value": knownvalue.StringExact(value),
						}),
					}),
				}),
			})
		}
		return statecheck.ExpectKnownValue(rn, tfjsonpath.New("action_filters"), knownvalue.ListExact(blocks))
	}

	var workflow apiclient.OrganizationWorkflow
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAlertResourceMultipleActionFiltersConfig(projectName, alertName, "tasks"),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckAlertExists(rn, &workflow),
					expectTaggedEventValues("tasks"),
				},
			},
			{
				Config: testAccAlertResourceMultipleActionFiltersConfig(projectName, alertName, "tasks", "automations", "billing"),
				ConfigStateChecks: []statecheck.StateCheck{
					expectTaggedEventValues("tasks", "automations", "billing"),
				},
			},
			{
				Config: testAccAlertResourceMultipleActionFiltersConfig(projectName, alertName, "billing", "tasks", "automations"),
				ConfigStateChecks: []statecheck.StateCheck{
					expectTaggedEventValues("billing", "tasks", "automations"),
				},
			},
		},
	})
}

func testAccAlertResourceMultipleActionFiltersConfig(projectName, alertName string, urls ...string) string {
	var actionFilters strings.Builder
	for _, url := range urls {
		fmt.Fprintf(&actionFilters, `
				{
					logic_type = "all"
					conditions = [
						{
							tagged_event = {
								key   = "url"
								match = "co"
								value = %q
							}
						},
					]
					actions = [
						{
							email = {
								target_type      = "issue_owners"
								fallthrough_type = "AllMembers"
							}
						},
					]
				},`, url)
	}

	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[2]s"]
			name         = "%[3]s"
			platform     = "go"
		}

		data "sentry_project_issue_stream_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
		}

		resource "sentry_alert" "test" {
			organization      = "%[1]s"
			name              = "%[4]s"
			frequency_minutes = 1440
			monitor_ids       = [data.sentry_project_issue_stream_monitor.test.id]

			trigger_conditions = [
				{
					first_seen_event = {}
				},
			]

			action_filters = [%[5]s
			]
		}
	`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, alertName, actionFilters.String())
}
