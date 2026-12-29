package provider

import (
	"encoding/json"
	"fmt"
	"testing"

	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"

	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
)

func TestUptimeMonitorResource_environmentRequest(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		environment supertypes.StringValue
		want        string
	}{
		"set":  {environment: supertypes.NewStringValue("production"), want: `"production"`},
		"null": {environment: supertypes.NewStringNull(), want: `null`},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := &UptimeMonitorResource{}
			req, diags := r.getUpdateJSONRequestBody(t.Context(), UptimeMonitorResourceModel{Environment: tc.environment})
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}

			body, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Config map[string]json.RawMessage `json:"config"`
			}
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}

			// Sentry rejects the config when the key is missing.
			if environment, ok := got.Config["environment"]; !ok || string(environment) != tc.want {
				t.Errorf("got environment %q (present: %t), want %q", environment, ok, tc.want)
			}
		})
	}
}

func TestUptimeMonitor_environmentFill(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		environment string
		want        supertypes.StringValue
	}{
		"set":  {environment: `"production"`, want: supertypes.NewStringValue("production")},
		"null": {environment: `null`, want: supertypes.NewStringNull()},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var monitor apiclient.ProjectMonitor
			if err := json.Unmarshal(fmt.Appendf(nil, `{
				"id": "1",
				"projectId": "2",
				"name": "uptime monitor",
				"type": "uptime_domain_failure",
				"enabled": true,
				"config": {"mode": 1, "environment": %s, "recoveryThreshold": 1, "downtimeThreshold": 3},
				"dataSources": [{
					"type": "uptime_subscription",
					"queryObj": {"url": "https://sentry.io", "method": "GET", "headers": [], "body": null, "intervalSeconds": 60, "timeoutMs": 5000}
				}]
			}`, tc.environment), &monitor); err != nil {
				t.Fatal(err)
			}

			var resourceModel UptimeMonitorResourceModel
			if diags := resourceModel.Fill(t.Context(), monitor); diags.HasError() {
				t.Fatalf("unexpected resource diagnostics: %v", diags)
			}
			if !resourceModel.Environment.Equal(tc.want) {
				t.Errorf("got resource environment %s, want %s", resourceModel.Environment, tc.want)
			}

			var dataSourceModel UptimeMonitorDataSourceModel
			if diags := dataSourceModel.Fill(t.Context(), monitor); diags.HasError() {
				t.Fatalf("unexpected data source diagnostics: %v", diags)
			}
			if !dataSourceModel.Environment.Equal(tc.want) {
				t.Errorf("got data source environment %s, want %s", dataSourceModel.Environment, tc.want)
			}
		})
	}
}
