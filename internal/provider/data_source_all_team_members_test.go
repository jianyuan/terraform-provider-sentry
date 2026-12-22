package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
)

func TestAccAllTeamMembersDataSource_basic(t *testing.T) {
	rn := "data.sentry_all_team_members.test"
	teamName := acctest.RandomWithPrefix("tf-team")
	memberEmail := acctest.RandomWithPrefix("tf-member") + "@example.com"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAllTeamMembersDataSourceConfig(teamName, memberEmail),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("organization"), knownvalue.StringExact(acctest.TestOrganization)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("team"), knownvalue.StringExact(teamName)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("members"), knownvalue.SetPartial([]knownvalue.Check{
						knownvalue.ObjectPartial(map[string]knownvalue.Check{
							"email": knownvalue.StringExact(memberEmail),
							// Sentry returns null for "contributor", the minimum team role of an organization member.
							"role": knownvalue.StringExact("admin"),
						}),
					})),
					statecheck.CompareValueCollection(
						rn,
						[]tfjsonpath.Path{tfjsonpath.New("members"), tfjsonpath.New("id")},
						"sentry_organization_member.test",
						tfjsonpath.New("internal_id"),
						compare.ValuesSame(),
					),
				},
			},
		},
	})
}

func testAccAllTeamMembersDataSourceConfig(teamName, memberEmail string) string {
	return testAccOrganizationDataSourceConfig + fmt.Sprintf(`
resource "sentry_team" "test" {
	organization = data.sentry_organization.test.slug
	name         = "%[1]s"
	slug         = "%[1]s"
}

resource "sentry_organization_member" "test" {
	organization = data.sentry_organization.test.slug
	email        = "%[2]s"
	role         = "member"
}

resource "sentry_team_member" "test" {
	organization = data.sentry_organization.test.slug
	team         = sentry_team.test.slug
	member_id    = sentry_organization_member.test.internal_id
	role         = "admin"
}

data "sentry_all_team_members" "test" {
	organization = data.sentry_organization.test.slug
	team         = sentry_team.test.slug

	depends_on = [sentry_team_member.test]
}
`, teamName, memberEmail)
}
