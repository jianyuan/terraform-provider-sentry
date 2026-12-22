# Retrieve all members of a team
data "sentry_all_team_members" "default" {
  organization = "my-organization"
  team         = "my-team"
}

# Warn when the team has members that this configuration does not manage
check "all_team_members_managed" {
  assert {
    condition = length(setsubtract(
      data.sentry_all_team_members.default.members[*].id,
      [for member in sentry_team_member.managed : member.member_id],
    )) == 0
    error_message = "Unmanaged team members: ${join(", ", [
      for member in data.sentry_all_team_members.default.members : member.email
      if !contains([for m in sentry_team_member.managed : m.member_id], member.id)
    ])}"
  }
}
