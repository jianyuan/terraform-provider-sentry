package provider

import (
	"regexp"
	"strings"
	"testing"
	"text/template"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
	"github.com/jianyuan/terraform-provider-sentry/internal/must"
	"github.com/jianyuan/terraform-provider-sentry/internal/resourceid"
)

func TestAccClientKeyResource_validation(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						rate_limit_window = 1
					}
				`,
				ExpectError: regexp.MustCompile(`These attributes must be configured together:\n\[rate_limit_window,rate_limit_count\]`),
			},
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						rate_limit_count = 1
					}
				`,
				ExpectError: regexp.MustCompile(`These attributes must be configured together:\n\[rate_limit_window,rate_limit_count\]`),
			},
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						rate_limit_window = 60
						rate_limit_count  = 0
					}
				`,
				ExpectError: regexp.MustCompile(`Attribute rate_limit_count value must be at least 1`),
			},
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						rate_limit_window = 0
						rate_limit_count  = 1000
					}
				`,
				ExpectError: regexp.MustCompile(`Attribute rate_limit_window value must be at least 1`),
			},
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						javascript_loader_script = {
							performance_monitoring_enabled = true
						}
					}
				`,
				ExpectError: regexp.MustCompile(`These attributes must be configured together:\n\[javascript_loader_script.performance_monitoring_enabled,javascript_loader_script.session_replay_enabled,javascript_loader_script.debug_enabled\]`),
			},
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						javascript_loader_script = {
							session_replay_enabled = true
						}
					}
				`,
				ExpectError: regexp.MustCompile(`These attributes must be configured together:\n\[javascript_loader_script.performance_monitoring_enabled,javascript_loader_script.session_replay_enabled,javascript_loader_script.debug_enabled\]`),
			},
			{
				Config: `
					resource "sentry_key" "test" {
						organization = "value"
						project      = "value"
						name 	     = "value"

						javascript_loader_script = {
							debug_enabled = true
						}
					}
				`,
				ExpectError: regexp.MustCompile(`These attributes must be configured together:\n\[javascript_loader_script.performance_monitoring_enabled,javascript_loader_script.session_replay_enabled,javascript_loader_script.debug_enabled\]`),
			},
		},
	})
}

func TestAccClientKeyResource(t *testing.T) {
	teamName := acctest.RandomWithPrefix("tf-team")
	projectName := acctest.RandomWithPrefix("tf-project")
	keyName := acctest.RandomWithPrefix("tf-key")
	rn := "sentry_key.test"

	checks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("id"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("organization"), knownvalue.StringExact(acctest.TestOrganization)),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("project"), knownvalue.StringExact(projectName)),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("project_id"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("public"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("secret"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("dsn"), knownvalue.MapPartial(map[string]knownvalue.Check{
			"public": knownvalue.NotNull(),
			"secret": knownvalue.NotNull(),
			"csp":    knownvalue.NotNull(),
		})),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("dsn_public"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("dsn_secret"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue(rn, tfjsonpath.New("dsn_csp"), knownvalue.NotNull()),
		statecheck.CompareValuePairs(rn, tfjsonpath.New("dsn_public"), rn, tfjsonpath.New("dsn").AtMapKey("public"), compare.ValuesSame()),
		statecheck.CompareValuePairs(rn, tfjsonpath.New("dsn_secret"), rn, tfjsonpath.New("dsn").AtMapKey("secret"), compare.ValuesSame()),
		statecheck.CompareValuePairs(rn, tfjsonpath.New("dsn_csp"), rn, tfjsonpath.New("dsn").AtMapKey("csp"), compare.ValuesSame()),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:    teamName,
					ProjectName: projectName,
					KeyName:     keyName,
				}),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(keyName)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.NotNull(),
						"performance_monitoring_enabled": knownvalue.Bool(true),
						"session_replay_enabled":         knownvalue.Bool(true),
						"debug_enabled":                  knownvalue.Bool(false),
					})),
				),
			},
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:    teamName,
					ProjectName: projectName,
					KeyName:     keyName + "-renamed",
				}),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(keyName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Null()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.NotNull(),
						"performance_monitoring_enabled": knownvalue.Bool(true),
						"session_replay_enabled":         knownvalue.Bool(true),
						"debug_enabled":                  knownvalue.Bool(false),
					})),
				),
			},
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:        teamName,
					ProjectName:     projectName,
					KeyName:         keyName + "-renamed",
					RateLimitWindow: new(1),
					RateLimitCount:  new(2),
					Extras: `
						javascript_loader_script = {
							browser_sdk_version = "7.x"
						}
					`,
				}),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(keyName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Int64Exact(2)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.StringExact("7.x"),
						"performance_monitoring_enabled": knownvalue.Bool(true),
						"session_replay_enabled":         knownvalue.Bool(true),
						"debug_enabled":                  knownvalue.Bool(false),
					})),
				),
			},
			// Remove browser_sdk_version
			// Add other flags
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:        teamName,
					ProjectName:     projectName,
					KeyName:         keyName + "-renamed",
					RateLimitWindow: new(3),
					RateLimitCount:  new(4),
					Extras: `
						javascript_loader_script = {
							performance_monitoring_enabled = false
							session_replay_enabled         = false
							debug_enabled                  = true
						}
					`,
				}),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(keyName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Int64Exact(3)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Int64Exact(4)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.StringExact("7.x"),
						"performance_monitoring_enabled": knownvalue.Bool(false),
						"session_replay_enabled":         knownvalue.Bool(false),
						"debug_enabled":                  knownvalue.Bool(true),
					})),
				),
			},
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:        teamName,
					ProjectName:     projectName,
					KeyName:         keyName + "-renamed",
					RateLimitWindow: new(3),
					RateLimitCount:  new(4),
					Extras: `
						javascript_loader_script = {
							performance_monitoring_enabled = false
							session_replay_enabled         = true
							debug_enabled                  = true
						}
					`,
				}),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(keyName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Int64Exact(3)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Int64Exact(4)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.StringExact("7.x"),
						"performance_monitoring_enabled": knownvalue.Bool(false),
						"session_replay_enabled":         knownvalue.Bool(true),
						"debug_enabled":                  knownvalue.Bool(true),
					})),
				),
			},
			// Remove all optional fields
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:    teamName,
					ProjectName: projectName,
					KeyName:     keyName + "-renamed",
				}),
				ConfigStateChecks: append(
					checks,
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("name"), knownvalue.StringExact(keyName+"-renamed")),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Int64Exact(3)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Int64Exact(4)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.StringExact("7.x"),
						"performance_monitoring_enabled": knownvalue.Bool(false),
						"session_replay_enabled":         knownvalue.Bool(true),
						"debug_enabled":                  knownvalue.Bool(true),
					})),
				),
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateIdFunc: resourceid.ImportState3PartIDFunc(rn, "organization", "project", "id"),
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccClientKeyResource_createWithRateLimit(t *testing.T) {
	teamName := acctest.RandomWithPrefix("tf-team")
	projectName := acctest.RandomWithPrefix("tf-project")
	keyName := acctest.RandomWithPrefix("tf-key")
	rn := "sentry_key.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:        teamName,
					ProjectName:     projectName,
					KeyName:         keyName,
					RateLimitWindow: new(60),
					RateLimitCount:  new(1000),
				}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Int64Exact(60)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Int64Exact(1000)),
				},
			},
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:        teamName,
					ProjectName:     projectName,
					KeyName:         keyName,
					RateLimitWindow: new(120),
					RateLimitCount:  new(2000),
				}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_window"), knownvalue.Int64Exact(120)),
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("rate_limit_count"), knownvalue.Int64Exact(2000)),
				},
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateIdFunc: resourceid.ImportState3PartIDFunc(rn, "organization", "project", "id"),
				ImportStateVerify: true,
			},
		},
	})
}

// Regression test for https://github.com/jianyuan/terraform-provider-sentry/issues/584
func TestAccClientKeyResource_createWithJavascriptLoaderScript(t *testing.T) {
	teamName := acctest.RandomWithPrefix("tf-team")
	projectName := acctest.RandomWithPrefix("tf-project")
	keyName := acctest.RandomWithPrefix("tf-key")
	rn := "sentry_key.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccClientKeyResourceConfig(testAccClientKeyResourceConfigData{
					TeamName:    teamName,
					ProjectName: projectName,
					KeyName:     keyName,
					Extras: `
						javascript_loader_script = {
							browser_sdk_version            = "7.x"
							performance_monitoring_enabled = false
							session_replay_enabled         = false
							debug_enabled                  = true
						}
					`,
				}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rn, tfjsonpath.New("javascript_loader_script"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"browser_sdk_version":            knownvalue.StringExact("7.x"),
						"performance_monitoring_enabled": knownvalue.Bool(false),
						"session_replay_enabled":         knownvalue.Bool(false),
						"debug_enabled":                  knownvalue.Bool(true),
					})),
				},
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateIdFunc: resourceid.ImportState3PartIDFunc(rn, "organization", "project", "id"),
				ImportStateVerify: true,
			},
		},
	})
}

var testAccClientKeyResourceConfigTemplate = template.Must(template.New("config").Parse(`
resource "sentry_key" "test" {
	organization = sentry_project.test.organization
	project      = sentry_project.test.id
	name         = "{{ .KeyName }}"

	{{ if ne .RateLimitWindow nil }}
	rate_limit_window = {{ .RateLimitWindow }}
	{{ end }}
	{{ if ne .RateLimitCount nil }}
	rate_limit_count  = {{ .RateLimitCount }}
	{{ end }}
	{{ .Extras }}
}
`))

type testAccClientKeyResourceConfigData struct {
	TeamName        string
	ProjectName     string
	KeyName         string
	RateLimitWindow *int
	RateLimitCount  *int
	Extras          string
}

func testAccClientKeyResourceConfig(data testAccClientKeyResourceConfigData) string {
	var builder strings.Builder

	must.Get(builder.WriteString(testAccProjectResourceConfig(testAccProjectResourceConfigData{
		TeamName:    data.TeamName,
		ProjectName: data.ProjectName,
		Platform:    "go",
	})))
	must.Do(testAccClientKeyResourceConfigTemplate.Execute(&builder, data))

	return builder.String()
}
