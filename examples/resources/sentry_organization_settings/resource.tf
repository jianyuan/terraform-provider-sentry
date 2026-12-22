resource "sentry_organization_settings" "default" {
  organization = "my-organization"

  default_role                  = "member"
  open_membership               = false
  allow_member_invite           = false
  allow_member_project_creation = false
  allow_join_requests           = false
}
