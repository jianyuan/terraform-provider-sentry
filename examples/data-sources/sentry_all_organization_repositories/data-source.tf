# Retrieve all repositories connected to an organization
data "sentry_all_organization_repositories" "default" {
  organization = "my-organization"
}

# Import IDs for sentry_organization_repository, keyed by repository identifier
output "github_repository_import_ids" {
  value = {
    for repo in data.sentry_all_organization_repositories.default.repositories :
    repo.identifier => repo.import_id if repo.integration_type == "github"
  }
}
