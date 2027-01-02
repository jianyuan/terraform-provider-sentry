package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrytypes"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
)

func TestProjectCustomInboundFilterResourceModel_Fill(t *testing.T) {
	const response = `{
		"id": "42",
		"name": "my filter",
		"active": true,
		"dataType": "error",
		"conditions": [
			{"type": "error_message", "operator": "contains", "value": ["A", "B"]},
			{"type": "environment", "operator": "equals", "value": ["staging"]}
		],
		"notes": "some notes"
	}`

	var filter apiclient.CustomInboundFilter
	if err := json.Unmarshal([]byte(response), &filter); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var m ProjectCustomInboundFilterResourceModel
	if diags := m.Fill(context.Background(), "sentry", "web", filter); diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if got, want := m.Id.ValueString(), "sentry/web/42"; got != want {
		t.Errorf("Id = %q, want %q", got, want)
	}
	if got, want := m.Organization.ValueString(), "sentry"; got != want {
		t.Errorf("Organization = %q, want %q", got, want)
	}
	if got, want := m.Project.ValueString(), "web"; got != want {
		t.Errorf("Project = %q, want %q", got, want)
	}
	if got, want := m.Name.ValueString(), "my filter"; got != want {
		t.Errorf("Name = %q, want %q", got, want)
	}
	if got, want := m.DataType.ValueString(), "error"; got != want {
		t.Errorf("DataType = %q, want %q", got, want)
	}
	if !m.Active.ValueBool() {
		t.Errorf("Active = false, want true")
	}
	if got, want := m.Notes.ValueString(), "some notes"; got != want {
		t.Errorf("Notes = %q, want %q", got, want)
	}

	conditions, diags := m.Conditions.Get(context.Background())
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if len(conditions) != 2 {
		t.Fatalf("len(conditions) = %d, want 2", len(conditions))
	}
	if got, want := conditions[0].Type.ValueString(), "error_message"; got != want {
		t.Errorf("conditions[0].Type = %q, want %q", got, want)
	}
	if got, want := conditions[0].Operator.ValueString(), "contains"; got != want {
		t.Errorf("conditions[0].Operator = %q, want %q", got, want)
	}
	if got, want := conditions[0].Value.MustGet(context.Background()), []string{"A", "B"}; !cmp.Equal(got, want) {
		t.Errorf("conditions[0].Value = %v, want %v", got, want)
	}
	if got, want := conditions[1].Value.MustGet(context.Background()), []string{"staging"}; !cmp.Equal(got, want) {
		t.Errorf("conditions[1].Value = %v, want %v", got, want)
	}
}

func TestProjectCustomInboundFilterResourceModel_FillNullNameNotes(t *testing.T) {
	const response = `{"id":"42","active":false,"dataType":"log","conditions":[{"type":"log_message","operator":"glob","value":["*"]}]}`

	var filter apiclient.CustomInboundFilter
	if err := json.Unmarshal([]byte(response), &filter); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var m ProjectCustomInboundFilterResourceModel
	if diags := m.Fill(context.Background(), "sentry", "web", filter); diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if !m.Name.IsNull() {
		t.Errorf("Name = %q, want null", m.Name.ValueString())
	}
	if !m.Notes.IsNull() {
		t.Errorf("Notes = %q, want null", m.Notes.ValueString())
	}
	if m.Active.ValueBool() {
		t.Errorf("Active = true, want false")
	}
}

func TestProjectCustomInboundFilterResourceModel_RequestBody(t *testing.T) {
	ctx := context.Background()

	m := ProjectCustomInboundFilterResourceModel{
		Name:     sentrytypes.TrimmedStringValue("my filter"),
		DataType: types.StringValue("error"),
		Active:   types.BoolValue(true),
		Conditions: supertypes.NewListNestedObjectValueOfValueSlice(ctx, []ProjectCustomInboundFilterConditionModel{
			{
				Type:     types.StringValue("error_message"),
				Operator: types.StringValue("contains"),
				Value:    supertypes.NewListValueOfSlice(ctx, []string{"A", "B"}),
			},
		}),
		Notes: sentrytypes.TrimmedStringValue("some notes"),
	}

	body, diags := m.RequestBody(ctx)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	name := "my filter"
	active := true
	notes := "some notes"
	want := apiclient.CustomInboundFilterRequest{
		Name:     &name,
		Active:   &active,
		DataType: "error",
		Conditions: []apiclient.CustomInboundFilterCondition{
			{Type: "error_message", Operator: "contains", Value: []string{"A", "B"}},
		},
		Notes: &notes,
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Errorf("unexpected body (-want +got):\n%s", diff)
	}
}

func TestProjectCustomInboundFilterResourceModel_RequestBodyOmittedOptional(t *testing.T) {
	ctx := context.Background()

	m := ProjectCustomInboundFilterResourceModel{
		Name:     sentrytypes.TrimmedStringNull(),
		DataType: types.StringValue("error"),
		Active:   types.BoolValue(true),
		Conditions: supertypes.NewListNestedObjectValueOfValueSlice(ctx, []ProjectCustomInboundFilterConditionModel{
			{
				Type:     types.StringValue("environment"),
				Operator: types.StringValue("equals"),
				Value:    supertypes.NewListValueOfSlice(ctx, []string{"staging"}),
			},
		}),
		Notes: sentrytypes.TrimmedStringNull(),
	}

	body, diags := m.RequestBody(ctx)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if body.Name != nil {
		t.Errorf("Name = %q, want nil", *body.Name)
	}
	if body.Notes != nil {
		t.Errorf("Notes = %q, want nil", *body.Notes)
	}
	if body.Active == nil || !*body.Active {
		t.Errorf("Active = %v, want pointer to true", body.Active)
	}
}

func TestProjectCustomInboundFilterResourceModel_FilterId(t *testing.T) {
	m := ProjectCustomInboundFilterResourceModel{Id: types.StringValue("sentry/web/42")}
	got, err := m.FilterId()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "42" {
		t.Errorf("FilterId() = %q, want %q", got, "42")
	}
}
