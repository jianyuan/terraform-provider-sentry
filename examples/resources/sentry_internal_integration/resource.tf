resource "sentry_internal_integration" "webhooks" {
  organization = "my-organization"
  name         = "Alert Intake"
  webhook_url  = "https://example.com/webhooks/sentry"

  # Lets alert rules send notifications to the integration.
  is_alertable = true

  scopes = ["event:read"]
  events = ["issue"]
}

resource "aws_secretsmanager_secret" "sentry_client_secret" {
  name = "alert-intake/sentry-client-secret"
}

resource "aws_secretsmanager_secret_version" "sentry_client_secret" {
  secret_id        = aws_secretsmanager_secret.sentry_client_secret.id
  secret_string_wo = sentry_internal_integration.webhooks.client_secret
  # Bump this when the integration is replaced, so the new secret is pushed.
  secret_string_wo_version = 1
}
