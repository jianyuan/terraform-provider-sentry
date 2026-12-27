# The last part is the repository's `id` in the Sentry API, not its `identifier`.
# The `sentry_all_organization_repositories` data source returns the full import ID as `import_id`.
terraform import sentry_organization_repository.this org-slug/integration-type/integration-id/repository-id
