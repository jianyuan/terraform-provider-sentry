# Retrieve all active teams in an organization
data "sentry_all_teams" "default" {
  organization = "my-organization"
}

# Warn when the organization has teams that this configuration does not manage
check "all_teams_managed" {
  assert {
    condition = length(setsubtract(
      data.sentry_all_teams.default.teams[*].slug,
      [for team in sentry_team.managed : team.slug],
    )) == 0
    error_message = "Unmanaged teams: ${join(", ", setsubtract(
      data.sentry_all_teams.default.teams[*].slug,
      [for team in sentry_team.managed : team.slug],
    ))}"
  }
}
