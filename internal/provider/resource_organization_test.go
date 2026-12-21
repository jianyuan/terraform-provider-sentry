package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
)

func TestAccOrganizationResource_validation(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				PlanOnly: true,
				Config: `
					resource "sentry_organization" "test" {
						name = "tf-org"
					}
				`,
				ExpectError: acctest.ExpectLiteralError(`The argument "agree_terms" is required, but no definition was found.`),
			},
		},
	})
}

func TestAccOrganizationResource_basic(t *testing.T) {
	orgName := acctest.RandomWithPrefix("tf-org")
	rn := "sentry_organization.test"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.PreCheck(t)

			if os.Getenv("SENTRY_RUN_ORGANIZATION_TEST") == "" {
				// Organization creation is rate limited. Only run the test once in a while.
				t.Skip("Skipping Organization tests. Set SENTRY_RUN_ORGANIZATION_TEST=true to enable.")
			}
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccOrganizationResourceConfig(orgName),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(orgName)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("internal_id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("agree_terms"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.Bool(true)),
				},
			},
			{
				Config: testAccOrganizationResourceConfig(orgName + "-renamed"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(orgName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("internal_id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("agree_terms"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.Bool(true)),
				},
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// State written by the SDKv2 resource in the last release that shipped it must
// load into the providergen resource without a diff, and must keep working for
// updates afterwards.
func TestAccOrganizationResource_upgradeFromVersion(t *testing.T) {
	orgName := acctest.RandomWithPrefix("tf-org")
	rn := "sentry_organization.test"

	checks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(orgName)),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("slug"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("agree_terms"), knownvalue.Bool(true)),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("internal_id"), knownvalue.NotNull()),
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.PreCheck(t)

			if os.Getenv("SENTRY_RUN_ORGANIZATION_TEST") == "" {
				// Organization creation is rate limited. Only run the test once in a while.
				t.Skip("Skipping Organization tests. Set SENTRY_RUN_ORGANIZATION_TEST=true to enable.")
			}
		},
		CheckDestroy: testAccCheckOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					acctest.ProviderName: {
						Source:            "jianyuan/sentry",
						VersionConstraint: "0.19.0",
					},
				},
				Config:            testAccOrganizationResourceMinimalConfig(orgName),
				ConfigStateChecks: checks,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccOrganizationResourceMinimalConfig(orgName),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("default_role"), knownvalue.NotNull()),
				),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccOrganizationResourceConfig(orgName + "-renamed"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(orgName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.Bool(true)),
				},
			},
		},
	})
}

func testAccCheckOrganizationDestroy(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "sentry_organization" {
			continue
		}

		ctx := context.Background()
		httpResp, err := acctest.SharedApiClient.GetOrganizationWithResponse(ctx, rs.Primary.ID)
		if err != nil {
			return err
		}
		if httpResp.StatusCode() == http.StatusNotFound {
			continue
		}
		if httpResp.StatusCode() == http.StatusOK {
			// Sentry deletes organizations asynchronously: until the deletion job
			// runs, the organization is still returned with a deletion status.
			var body struct {
				Status struct {
					Id string `json:"id"`
				} `json:"status"`
			}
			if err := json.Unmarshal(httpResp.Body, &body); err != nil {
				return err
			}
			if body.Status.Id == "pending_deletion" || body.Status.Id == "deletion_in_progress" {
				continue
			}
			return fmt.Errorf("organization %q still exists", rs.Primary.ID)
		}
		return fmt.Errorf("unexpected status checking organization %q: %s", rs.Primary.ID, httpResp.Status())
	}

	return nil
}

func testAccOrganizationResourceConfig(name string) string {
	return fmt.Sprintf(`
resource "sentry_organization" "test" {
	name            = "%[1]s"
	agree_terms     = true
	open_membership = true
}
`, name)
}

func testAccOrganizationResourceMinimalConfig(name string) string {
	return fmt.Sprintf(`
resource "sentry_organization" "test" {
	name        = "%[1]s"
	agree_terms = true
}
`, name)
}
