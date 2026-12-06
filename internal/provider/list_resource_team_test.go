package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/querycheck/queryfilter"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
)

func TestAccTeamListResource_basic(t *testing.T) {
	rn := "sentry_team.test"
	teamName := acctest.RandomWithPrefix("tf-team")
	teamIdentity := map[string]knownvalue.Check{
		"organization": knownvalue.StringExact(acctest.TestOrganization),
		"slug":         knownvalue.StringExact(teamName),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_14_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccTeamListResourceTeamConfig(teamName),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(rn, teamIdentity),
				},
			},
			{
				Query: true,
				Config: fmt.Sprintf(`
list "sentry_team" "all" {
	provider         = sentry
	include_resource = true

	config {
		organization = %[1]q
	}
}
`, acctest.TestOrganization),
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectIdentity("sentry_team.all", teamIdentity),
					querycheck.ExpectResourceDisplayName("sentry_team.all", queryfilter.ByResourceIdentity(teamIdentity), knownvalue.StringExact(teamName)),
					querycheck.ExpectResourceKnownValues("sentry_team.all", queryfilter.ByResourceIdentity(teamIdentity), []querycheck.KnownValueCheck{
						{Path: tfjsonpath.New("id"), KnownValue: knownvalue.Null()},
						{Path: tfjsonpath.New("name"), KnownValue: knownvalue.StringExact(teamName)},
						{Path: tfjsonpath.New("internal_id"), KnownValue: knownvalue.NotNull()},
					}),
				},
			},
			{
				ResourceName:    rn,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func testAccTeamListResourceTeamConfig(teamName string) string {
	return fmt.Sprintf(`
resource "sentry_team" "test" {
	organization = %[1]q
	name         = %[2]q
	slug         = %[2]q
}
`, acctest.TestOrganization, teamName)
}
