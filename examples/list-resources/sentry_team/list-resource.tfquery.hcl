# List every active team in an organization. Run `terraform query` to see them,
# or `terraform query -generate-config-out=teams.tf` to generate import blocks.
list "sentry_team" "all" {
  provider = sentry

  config {
    organization = "my-organization"
  }
}
