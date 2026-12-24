resource "sentry_project" "default" {
  organization = "my-organization"

  teams = ["my-first-team", "my-second-team"]
  name  = "web-app"

  platform = "javascript"
}

# Create a custom inbound filter for a project
resource "sentry_project_custom_inbound_filter" "neocore_pobeda_staging" {
  organization = sentry_project.default.organization
  project      = sentry_project.default.id

  name      = "neocore-pobeda: messenger User-not-found (staging)"
  active    = true
  data_type = "error"

  conditions = [
    {
      type     = "error_message"
      operator = "contains"
      value    = ["UnrecoverableMessageHandlingException", "UserWasGotInSegmentMessage"]
    },
    {
      type     = "environment"
      operator = "equals"
      value    = ["staging"]
    },
  ]

  notes = "Drops known noisy errors for the staging environment."
}
