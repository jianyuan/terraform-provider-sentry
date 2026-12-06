package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
)

func TestAccAllTeamsDataSource_basic(t *testing.T) {
	rn := "data.sentry_all_teams.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAllTeamsDataSourceConfig(),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("organization"), knownvalue.StringExact(acctest.TestOrganization)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("teams"), knownvalue.SetPartial([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"internal_id": knownvalue.StringRegexp(regexp.MustCompile(`^\d+$`)),
							"slug":        knownvalue.StringExact(acctest.TestTeam.Slug),
							"name":        knownvalue.StringExact(acctest.TestTeam.Name),
						}),
					})),
				},
			},
		},
	})
}

func testAccAllTeamsDataSourceConfig() string {
	return fmt.Sprintf(`
data "sentry_all_teams" "test" {
	organization = "%s"
}
`, acctest.TestOrganization)
}
