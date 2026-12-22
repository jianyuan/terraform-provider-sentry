package provider

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/samber/lo"
)

func TestAccOrganizationSettingsResource_basic(t *testing.T) {
	rn := "sentry_organization_settings.test"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.PreCheck(t)
			testAccRestoreOrganizationSettings(t)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		// Destroy must keep both the organization and the last applied settings.
		CheckDestroy: func(s *terraform.State) error {
			organization, err := testAccReadOrganization()
			if err != nil {
				return err
			}
			if got := lo.FromPtr(organization.StoreCrashReports); got != 10 {
				return fmt.Errorf("expected destroy to keep storeCrashReports at 10, got %d", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testAccOrganizationSettingsResourceConfig(`
					scrape_javascript   = false
					store_crash_reports = 5
				`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.StringExact(acctest.TestOrganization)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("organization"), knownvalue.StringExact(acctest.TestOrganization)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("scrape_javascript"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("store_crash_reports"), knownvalue.Int64Exact(5)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("default_role"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("open_membership"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("allow_member_invite"), knownvalue.NotNull()),
				},
			},
			{
				Config: testAccOrganizationSettingsResourceConfig(`
					store_crash_reports = 10
				`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("scrape_javascript"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("store_crash_reports"), knownvalue.Int64Exact(10)),
				},
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateId:     acctest.TestOrganization,
				ImportStateVerify: true,
			},
		},
	})
}

// testAccRestoreOrganizationSettings restores the settings that the test changes, because destroy keeps them.
func testAccRestoreOrganizationSettings(t *testing.T) {
	t.Helper()

	organization, err := testAccReadOrganization()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		httpResp, err := acctest.SharedApiClient.UpdateOrganizationWithResponse(context.Background(), acctest.TestOrganization, apiclient.UpdateOrganizationJSONRequestBody{
			ScrapeJavaScript:  organization.ScrapeJavaScript,
			StoreCrashReports: organization.StoreCrashReports,
		})
		if err != nil {
			t.Errorf("failed to restore organization settings: %s", err)
		} else if httpResp.StatusCode() != http.StatusOK {
			t.Errorf("failed to restore organization settings: status code %d: %s", httpResp.StatusCode(), httpResp.Body)
		}
	})
}

func testAccReadOrganization() (*apiclient.Organization, error) {
	httpResp, err := acctest.SharedApiClient.GetOrganizationWithResponse(context.Background(), acctest.TestOrganization)
	if err != nil {
		return nil, err
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		return nil, fmt.Errorf("unexpected status code %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	return httpResp.JSON200, nil
}

func testAccOrganizationSettingsResourceConfig(settings string) string {
	return fmt.Sprintf(`
resource "sentry_organization_settings" "test" {
	organization = "%[1]s"
	%[2]s
}
`, acctest.TestOrganization, settings)
}
