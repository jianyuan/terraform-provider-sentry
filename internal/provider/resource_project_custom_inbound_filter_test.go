package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
)

func TestAccProjectCustomInboundFilterResource(t *testing.T) {
	rn := "sentry_project_custom_inbound_filter.test"
	project := acctest.RandomWithPrefix("tf-project")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccProjectCustomInboundFilterConfig(project, `
					name      = "first"
					active    = true
					data_type = "error"
					conditions = [
						{
							type     = "error_message"
							operator = "contains"
							value    = ["FirstError", "SecondError"]
						},
						{
							type     = "environment"
							operator = "equals"
							value    = ["staging"]
						},
					]
				`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "organization", acctest.TestOrganization),
					resource.TestCheckResourceAttr(rn, "project", project),
					resource.TestCheckResourceAttr(rn, "name", "first"),
					resource.TestCheckResourceAttr(rn, "active", "true"),
					resource.TestCheckResourceAttr(rn, "data_type", "error"),
					resource.TestCheckResourceAttr(rn, "conditions.#", "2"),
					resource.TestCheckResourceAttr(rn, "conditions.0.type", "error_message"),
					resource.TestCheckResourceAttr(rn, "conditions.0.operator", "contains"),
					resource.TestCheckResourceAttr(rn, "conditions.0.value.#", "2"),
					resource.TestCheckResourceAttr(rn, "conditions.0.value.0", "FirstError"),
					resource.TestCheckResourceAttr(rn, "conditions.0.value.1", "SecondError"),
					resource.TestCheckResourceAttr(rn, "conditions.1.type", "environment"),
					resource.TestCheckResourceAttr(rn, "conditions.1.operator", "equals"),
					resource.TestCheckResourceAttr(rn, "conditions.1.value.#", "1"),
					resource.TestCheckResourceAttr(rn, "conditions.1.value.0", "staging"),
					resource.TestCheckNoResourceAttr(rn, "notes"),
				),
			},
			{
				Config: testAccProjectCustomInboundFilterConfig(project, `
					name      = "second"
					active    = false
					data_type = "error"
					conditions = [
						{
							type     = "release"
							operator = "glob"
							value    = ["myapp@*"]
						},
					]
					notes = "updated"
				`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "name", "second"),
					resource.TestCheckResourceAttr(rn, "active", "false"),
					resource.TestCheckResourceAttr(rn, "data_type", "error"),
					resource.TestCheckResourceAttr(rn, "conditions.#", "1"),
					resource.TestCheckResourceAttr(rn, "conditions.0.type", "release"),
					resource.TestCheckResourceAttr(rn, "conditions.0.operator", "glob"),
					resource.TestCheckResourceAttr(rn, "conditions.0.value.#", "1"),
					resource.TestCheckResourceAttr(rn, "conditions.0.value.0", "myapp@*"),
					resource.TestCheckResourceAttr(rn, "notes", "updated"),
				),
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func testAccProjectCustomInboundFilterConfig(projectName, body string) string {
	return fmt.Sprintf(`
resource "sentry_project" "test" {
	organization = "%[1]s"
	teams        = ["%[2]s"]
	name         = "%[3]s"
	platform     = "go"
}

resource "sentry_project_custom_inbound_filter" "test" {
	organization = "%[1]s"
	project      = sentry_project.test.id
	%[4]s
}
`, acctest.TestOrganization, acctest.TestTeam.Slug, projectName, body)
}
