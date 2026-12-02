package provider

import "sync"

// organizationIntegrationLocks holds one mutex per organization integration.
//
// The PagerDuty and Opsgenie resources each manage one row of an integration's
// service or team table, but Sentry only accepts the whole table: every create,
// update and delete reads the table, changes it and posts it back, and Sentry
// replaces the stored table with the one posted. Concurrent writers to the same
// integration would drop each other's rows, so they take this lock for the whole
// read-modify-write.
//
// The plugin framework creates a new resource instance per request, so the locks
// live at package level. They only cover one provider process; separate
// Terraform runs writing to the same integration can still race.
var organizationIntegrationLocks sync.Map // map[string]*sync.Mutex

// lockOrganizationIntegration locks the given organization integration and
// returns the function that unlocks it.
func lockOrganizationIntegration(organization, integrationId string) (unlock func()) {
	v, _ := organizationIntegrationLocks.LoadOrStore(organization+"/"+integrationId, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
