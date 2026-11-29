package provider

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func testIntegrationConcurrentFakeConfig(baseUrl, resourceType, nameKey string, count int, nameSuffix string) string {
	return fmt.Sprintf(writeOnlyTestProviderConfig, baseUrl) + fmt.Sprintf(`
resource "%[1]s" "test" {
	count = %[2]d

	organization    = "my-org"
	integration_id  = "123"
	%[3]s = "svc-${count.index}%[4]s"
	integration_key = "key-${count.index}"
}
`, resourceType, count, nameKey, nameSuffix)
}

// expectIntegrationRows checks that the fake holds exactly the given rows, by
// name, and that every resource in state points at one of them.
func expectIntegrationRows(f *fakeIntegrationAPI, resourceType string, names ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		f.mu.Lock()
		ids := map[string]string{}
		var got []string
		for _, row := range f.rows {
			name := fmt.Sprint(row[f.nameKey])
			ids[fmt.Sprint(row["id"])] = name
			got = append(got, name)
		}
		f.mu.Unlock()

		slices.Sort(got)
		want := slices.Sorted(slices.Values(names))
		if !slices.Equal(got, want) {
			return fmt.Errorf("integration rows are %q, want %q", got, want)
		}

		if s == nil {
			return nil
		}
		for rn, rs := range s.RootModule().Resources {
			if rs.Type != resourceType {
				continue
			}
			name, ok := ids[rs.Primary.ID]
			if !ok {
				return fmt.Errorf("%s has ID %q, which is not in the integration", rn, rs.Primary.ID)
			}
			if want := rs.Primary.Attributes[f.nameKey]; name != want {
				return fmt.Errorf("%s: row %q is named %q, want %q", rn, rs.Primary.ID, name, want)
			}
		}
		return nil
	}
}

// TestIntegrationResources_concurrentFakeApi manages several rows of one
// integration at once. Terraform creates, updates and deletes them in parallel,
// and Sentry replaces the whole table on every update, so without a lock the
// writes drop each other's rows.
func TestIntegrationResources_concurrentFakeApi(t *testing.T) {
	t.Parallel()

	const count = 5

	for _, tc := range writeOnlyIntegrationTestCases {
		t.Run(tc.resourceType, func(t *testing.T) {
			t.Parallel()

			f, server := newFakeIntegrationAPI(t, tc.providerKey, tc.tableKey, tc.nameKey)
			f.latency = 20 * time.Millisecond

			config := func(n int, nameSuffix string) string {
				return testIntegrationConcurrentFakeConfig(server.URL, tc.resourceType, tc.nameKey, n, nameSuffix)
			}
			rows := func(n int, nameSuffix string) []string {
				names := []string{"other"}
				for i := range n {
					names = append(names, fmt.Sprintf("svc-%d%s", i, nameSuffix))
				}
				return names
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: func(*terraform.State) error {
					// The state passed here still lists the destroyed resources.
					return expectIntegrationRows(f, tc.resourceType, "other")(nil)
				},
				Steps: []resource.TestStep{
					{
						// Concurrent creates.
						Config: config(count, ""),
						Check:  expectIntegrationRows(f, tc.resourceType, rows(count, "")...),
					},
					{
						// Concurrent updates.
						Config: config(count, "-renamed"),
						Check:  expectIntegrationRows(f, tc.resourceType, rows(count, "-renamed")...),
					},
					{
						// Concurrent updates and deletes.
						Config: config(2, "-final"),
						Check:  expectIntegrationRows(f, tc.resourceType, rows(2, "-final")...),
					},
				},
			})
		})
	}
}
