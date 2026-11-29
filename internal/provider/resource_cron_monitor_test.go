package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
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
		"sentry_cron_monitor",
		func() *providerdata.ProviderData { return acctest.SharedProviderData },
		func(ctx context.Context, pd *providerdata.ProviderData) ([]fwsweep.Sweepable, error) {
			var sweepables []fwsweep.Sweepable

			params := &apiclient.ListOrganizationMonitorsParams{
				Query: new("!type:issue_stream type:monitor_check_in_failure"),
			}
			for {
				listHttpResp, err := acctest.SharedApiClient.ListOrganizationMonitorsWithResponse(ctx, acctest.TestOrganization, params)
				if err != nil {
					return nil, err
				} else if listHttpResp.StatusCode() != http.StatusOK || listHttpResp.JSON200 == nil {
					return nil, fmt.Errorf("failed to list organization monitors: %s", listHttpResp.Status())
				}

				for _, monitor := range *listHttpResp.JSON200 {
					if !strings.HasPrefix(monitor.Name, "tf-cron-monitor") {
						continue
					}

					sweepables = append(sweepables, fwsweep.NewResource(NewCronMonitorResource, pd, map[string]any{
						"organization": acctest.TestOrganization,
						"id":           monitor.Id,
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

func TestAccCronMonitorResource_validation(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4
					}
				`,
				ExpectError: acctest.ExpectLiteralError(`The argument "schedule" is required, but no definition was found.`),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					"At least one attribute out of [schedule.crontab.<.interval_value,schedule.crontab] must be specified",
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					"At least one attribute out of [schedule.crontab.<.interval_unit,schedule.crontab] must be specified",
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {
							crontab = "0 0 * * *"
							interval_value = 1
							interval_unit = "day"
						}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					`Attribute "schedule.interval_value" cannot be specified when "schedule.crontab" is specified`,
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {
							crontab = "0 0 * * *"
							interval_value = 1
							interval_unit = "day"
						}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					`Attribute "schedule.interval_unit" cannot be specified when "schedule.crontab" is specified`,
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {
							interval_value = 1
						}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					`Attribute "schedule.interval_unit" must be specified when "schedule.interval_value" is specified`,
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {
							crontab = "0 0 * * *"
						}

						owner = {
							user_id = "3"
							team_id = "4"
						}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					`Attribute "owner.team_id" cannot be specified when "owner.user_id" is specified`,
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {
							crontab = "0 0 * * *"
						}

						owner = {
							user_id = "3"
							team_id = "4"
						}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					`Attribute "owner.user_id" cannot be specified when "owner.team_id" is specified`,
				),
			},
			{
				PlanOnly: true,
				Config: `
					resource "sentry_cron_monitor" "test" {
						organization = "1"
						project      = "2"
						name         = "cron monitor name"

						checkin_margin_minutes = 1
						failure_issue_threshold = 2
						max_runtime_minutes = 3
						recovery_threshold = 4

						schedule = {
							crontab = "0 0 * * *"
						}

						owner = {}
					}
				`,
				ExpectError: acctest.ExpectLiteralError(
					"No attribute specified when one (and only one) of [owner.user_id.<.team_id] is required",
				),
			},
		},
	})
}

func TestAccCronMonitorResource_basic(t *testing.T) {
	projectName := acctest.RandomWithPrefix("tf-project")
	monitorName := acctest.RandomWithPrefix("tf-cron-monitor")
	rn := "sentry_cron_monitor.test"

	checks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("organization"), knownvalue.StringExact(acctest.TestOrganization)),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("project"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("owner"), knownvalue.ObjectExact(map[string]knownvalue.Check{
			"user_id": knownvalue.Null(),
			"team_id": knownvalue.NotNull(),
		})),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccCronMonitorResourceConfig(projectName, monitorName, `
					description = "cron monitor description"
					checkin_margin_minutes = 1
					failure_issue_threshold = 2
					max_runtime_minutes = 3
					recovery_threshold = 4
					schedule = {
						interval_value = 1
						interval_unit = "day"
					}
				`),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(monitorName)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact(monitorName)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("description"), knownvalue.StringExact("cron monitor description")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("checkin_margin_minutes"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("failure_issue_threshold"), knownvalue.Int64Exact(2)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("max_runtime_minutes"), knownvalue.Int64Exact(3)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("recovery_threshold"), knownvalue.Int64Exact(4)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("schedule"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"crontab":        knownvalue.Null(),
						"interval_value": knownvalue.Int64Exact(1),
						"interval_unit":  knownvalue.StringExact("day"),
					})),
				),
			},
			{
				Config: testAccCronMonitorResourceConfig(projectName, monitorName+"-updated", `
					slug = "`+monitorName+`-renamed"
					enabled = true
					checkin_margin_minutes = 10
					failure_issue_threshold = 20
					max_runtime_minutes = 30
					recovery_threshold = 40
					schedule = {
						crontab = "0 0 * * *"
					}
				`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(monitorName+"-updated")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact(monitorName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("description"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("checkin_margin_minutes"), knownvalue.Int64Exact(10)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("failure_issue_threshold"), knownvalue.Int64Exact(20)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("max_runtime_minutes"), knownvalue.Int64Exact(30)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("recovery_threshold"), knownvalue.Int64Exact(40)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("schedule"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"crontab":        knownvalue.StringExact("0 0 * * *"),
						"interval_value": knownvalue.Null(),
						"interval_unit":  knownvalue.Null(),
					})),
				),
			},
			{
				Config: testAccCronMonitorResourceConfig(projectName, monitorName+"-updated", `
					slug = "`+monitorName+`-renamed"
					enabled = false
					checkin_margin_minutes = 10
					failure_issue_threshold = 20
					max_runtime_minutes = 30
					recovery_threshold = 40
					schedule = {
						crontab = "0 0 * * *"
					}
				`),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(monitorName+"-updated")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.StringExact(monitorName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("description"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("checkin_margin_minutes"), knownvalue.Int64Exact(10)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("failure_issue_threshold"), knownvalue.Int64Exact(20)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("max_runtime_minutes"), knownvalue.Int64Exact(30)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("recovery_threshold"), knownvalue.Int64Exact(40)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("schedule"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"crontab":        knownvalue.StringExact("0 0 * * *"),
						"interval_value": knownvalue.Null(),
						"interval_unit":  knownvalue.Null(),
					})),
				),
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateIdFunc: resourceid.ImportState2PartIDFunc(rn, "organization", "id"),
				ImportStateVerify: true,
			},
			{
				ResourceName: rn,
				ImportState:  true,
				ImportStateIdFunc: resourceid.ImportStateURL2PartIDFunc(
					rn,
					"https://{organization}.sentry.io/monitors/{id}/",
					"organization", "organization",
					"id", "id",
				),
				ImportStateVerify: true,
			},
		},
	})
}

func testAccCronMonitorResourceConfig(projectName, name, extras string) string {
	return fmt.Sprintf(`
		resource "sentry_project" "test" {
			organization = "%[1]s"
			teams        = ["%[3]s"]
			name         = "%[4]s"
			platform     = "go"
		}

		resource "sentry_cron_monitor" "test" {
			organization = "%[1]s"
			project      = sentry_project.test.slug
			name         = "%[5]s"

			%[6]s

			owner = {
				team_id = "%[2]s"
			}
		}
	`, acctest.TestOrganization, acctest.TestTeam.Id, acctest.TestTeam.Slug, projectName, name, extras)
}
