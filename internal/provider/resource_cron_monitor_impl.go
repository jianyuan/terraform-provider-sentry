package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwdiag"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/oapi-codegen/nullable"
)

func (r *CronMonitorResource) getCreateJSONRequestBody(ctx context.Context, data CronMonitorResourceModel) (*apiclient.CreateProjectMonitorJSONRequestBody, diag.Diagnostics) {
	var diags diag.Diagnostics

	var outDs apiclient.ProjectMonitorDataSourceConfigCron

	inSchedule := fwdiag.Merge(data.Schedule.Get(ctx))(&diags)
	if diags.HasError() {
		return nil, diags
	}

	switch {
	case inSchedule.Crontab.IsKnown():
		if err := outDs.FromProjectMonitorDataSourceConfigCronCrontab(apiclient.ProjectMonitorDataSourceConfigCronCrontab{
			CheckinMargin:         data.CheckinMarginMinutes.Get(),
			FailureIssueThreshold: nullable.NewNullableWithValue(data.FailureIssueThreshold.Get()),
			MaxRuntime:            data.MaxRuntimeMinutes.Get(),
			RecoveryThreshold:     nullable.NewNullableWithValue(data.RecoveryThreshold.Get()),
			Timezone:              data.Timezone.Get(),
			Schedule:              inSchedule.Crontab.Get(),
		}); err != nil {
			diags.AddError("Failed to create cron monitor", err.Error())
			return nil, diags
		}
	case inSchedule.IntervalUnit.IsKnown() && inSchedule.IntervalValue.IsKnown():
		var intervalValue apiclient.ProjectMonitorDataSourceConfigCronInterval_Schedule_Item
		if err := intervalValue.FromProjectMonitorDataSourceConfigCronIntervalValue(inSchedule.IntervalValue.Get()); err != nil {
			diags.AddError("Failed to create cron monitor", err.Error())
			return nil, diags
		}
		var intervalUnit apiclient.ProjectMonitorDataSourceConfigCronInterval_Schedule_Item
		if err := intervalUnit.FromProjectMonitorDataSourceConfigCronIntervalUnit(apiclient.ProjectMonitorDataSourceConfigCronIntervalUnit(inSchedule.IntervalUnit.Get())); err != nil {
			diags.AddError("Failed to create cron monitor", err.Error())
			return nil, diags
		}

		if err := outDs.FromProjectMonitorDataSourceConfigCronInterval(apiclient.ProjectMonitorDataSourceConfigCronInterval{
			CheckinMargin:         data.CheckinMarginMinutes.Get(),
			FailureIssueThreshold: nullable.NewNullableWithValue(data.FailureIssueThreshold.Get()),
			MaxRuntime:            data.MaxRuntimeMinutes.Get(),
			RecoveryThreshold:     nullable.NewNullableWithValue(data.RecoveryThreshold.Get()),
			Timezone:              data.Timezone.Get(),
			Schedule: []apiclient.ProjectMonitorDataSourceConfigCronInterval_Schedule_Item{
				intervalValue,
				intervalUnit,
			},
		}); err != nil {
			diags.AddError("Failed to create cron monitor", err.Error())
			return nil, diags
		}
	}

	outDataSource := apiclient.ProjectMonitorDataSourceCron{
		Name:   data.Name.Get(),
		Config: outDs,
	}
	// Leave the slug out when it is not configured, so Sentry derives it from the name.
	if data.Slug.IsKnown() {
		outDataSource.Slug = new(data.Slug.Get())
	}

	out := apiclient.ProjectMonitorRequestMonitorCheckInFailure{
		Name:        data.Name.Get(),
		ProjectId:   data.Project.Get(),
		DataSources: []apiclient.ProjectMonitorDataSourceCron{outDataSource},
	}

	if data.Enabled.IsKnown() {
		out.Enabled.Set(data.Enabled.Get())
	} else {
		out.Enabled.SetNull()
	}

	if data.Description.IsKnown() {
		out.Description.Set(data.Description.Get())
	} else {
		out.Description.SetNull()
	}

	if data.Owner.IsKnown() {
		owner := fwdiag.Merge(data.Owner.Get(ctx))(&diags)
		if diags.HasError() {
			return nil, diags
		}

		if owner.TeamId.IsKnown() {
			out.Owner.Set(fmt.Sprintf("team:%s", owner.TeamId.Get()))
		} else if owner.UserId.IsKnown() {
			out.Owner.Set(fmt.Sprintf("user:%s", owner.UserId.Get()))
		} else {
			out.Owner.SetNull()
		}
	} else {
		out.Owner.SetNull()
	}

	var req apiclient.CreateProjectMonitorJSONRequestBody
	if err := req.FromProjectMonitorRequestMonitorCheckInFailure(out); err != nil {
		diags.AddError("Error marshalling JSON", err.Error())
		return nil, diags
	}
	return &req, diags
}

func (r *CronMonitorResource) getUpdateJSONRequestBody(ctx context.Context, data CronMonitorResourceModel) (*apiclient.UpdateProjectMonitorJSONRequestBody, diag.Diagnostics) {
	return r.getCreateJSONRequestBody(ctx, data)
}

func (m *CronMonitorResourceModel) Fill(ctx context.Context, data apiclient.ProjectMonitor) (diags diag.Diagnostics) {
	m.Id.Set(data.Id)
	m.Name.Set(data.Name)
	if v, err := data.Description.Get(); err == nil {
		m.Description.Set(v)
	} else {
		m.Description.SetNull()
	}
	m.Enabled.Set(data.Enabled)

	if data.Owner.IsSpecified() && !data.Owner.IsNull() {
		inOwner, err := data.Owner.Get()
		if err != nil {
			diags.AddError("Invalid owner", err.Error())
			return
		}

		inOwnerValue, err := inOwner.ValueByDiscriminator()
		if err != nil {
			diags.AddError("Invalid owner", err.Error())
			return
		}

		outOwner := &CronMonitorResourceModelOwner{}

		switch inOwnerValue := inOwnerValue.(type) {
		case apiclient.ProjectMonitorOwnerUser:
			outOwner.UserId.Set(inOwnerValue.Id)
			diags.Append(m.Owner.Set(ctx, outOwner)...)
		case apiclient.ProjectMonitorOwnerTeam:
			outOwner.TeamId.Set(inOwnerValue.Id)
			diags.Append(m.Owner.Set(ctx, outOwner)...)
		default:
			m.Owner.SetNull(ctx)
		}
	} else {
		m.Owner.SetNull(ctx)
	}

	if diags.HasError() {
		return
	}

	if len(data.DataSources) != 1 {
		diags.AddError("Invalid data source", fmt.Sprintf("Expected 1 data source, got %d", len(data.DataSources)))
		return
	}

	dataSource, err := data.DataSources[0].AsProjectMonitorDataSourceWrapperCronMonitor()
	if err != nil {
		diags.AddError("Invalid config", err.Error())
		return
	}

	m.Slug.SetPtr(dataSource.QueryObj.Slug)

	configValue, err := dataSource.QueryObj.Config.ValueByDiscriminator()
	if err != nil {
		diags.AddError("Invalid config", err.Error())
		return
	}

	schedule := &CronMonitorResourceModelSchedule{}

	switch configValue := configValue.(type) {
	case apiclient.ProjectMonitorDataSourceConfigCronCrontab:
		m.CheckinMarginMinutes.Set(configValue.CheckinMargin)
		m.FailureIssueThreshold.Set(cronMonitorThreshold(configValue.FailureIssueThreshold))
		m.MaxRuntimeMinutes.Set(configValue.MaxRuntime)
		m.RecoveryThreshold.Set(cronMonitorThreshold(configValue.RecoveryThreshold))
		m.Timezone.Set(configValue.Timezone)
		schedule.Crontab.Set(configValue.Schedule)

	case apiclient.ProjectMonitorDataSourceConfigCronInterval:
		m.CheckinMarginMinutes.Set(configValue.CheckinMargin)
		m.FailureIssueThreshold.Set(cronMonitorThreshold(configValue.FailureIssueThreshold))
		m.MaxRuntimeMinutes.Set(configValue.MaxRuntime)
		m.RecoveryThreshold.Set(cronMonitorThreshold(configValue.RecoveryThreshold))
		m.Timezone.Set(configValue.Timezone)

		if len(configValue.Schedule) != 2 {
			diags.AddError("Invalid schedule", fmt.Sprintf("Expected 2 items, got %d", len(configValue.Schedule)))

			return
		}

		if intervalValue, err := configValue.Schedule[0].AsProjectMonitorDataSourceConfigCronIntervalValue(); err == nil {
			schedule.IntervalValue.Set(intervalValue)
		} else {
			diags.AddError("Invalid schedule", "Invalid interval value")
			return
		}

		if intervalUnit, err := configValue.Schedule[1].AsProjectMonitorDataSourceConfigCronIntervalUnit(); err == nil {
			schedule.IntervalUnit.Set(intervalUnit)
		} else {
			diags.AddError("Invalid schedule", "Invalid interval unit")
			return
		}
	}

	diags.Append(m.Schedule.Set(ctx, schedule)...)

	return
}

// postCreate explains why a monitor that was planned as enabled came back
// disabled, instead of Terraform's generic "inconsistent result after apply"
// error. Sentry creates the monitor and then disables it when it cannot assign
// a billing seat to it, for example because the organization has used all of its
// cron monitor seats. The state has already been saved at this point, so the
// monitor stays managed by Terraform instead of being orphaned.
func (r *CronMonitorResource) postCreate(_ context.Context, planned CronMonitorResourceModel, data CronMonitorResourceModel) (diags diag.Diagnostics) {
	if planned.Enabled.IsKnown() && planned.Enabled.Get() && !data.Enabled.Get() {
		diags.AddAttributeError(
			path.Root("enabled"),
			"Cron monitor was created disabled",
			fmt.Sprintf("Sentry created the cron monitor %q (ID %s) but disabled it, which happens when no cron monitor seat could be assigned to it, "+
				"for example because the organization has reached the number of cron monitors its plan allows. "+
				"The monitor is saved in the Terraform state and marked as tainted, so the next apply recreates it. "+
				"Free up a seat or raise the plan's limit before applying again.", data.Name.Get(), data.Id.Get()),
		)
	}
	return
}

func (r *CronMonitorResource) postRead(ctx context.Context, data *CronMonitorResourceModel, monitor apiclient.ProjectMonitor) diag.Diagnostics {
	return fillMonitorProject(ctx, r.apiClient, data.Organization.Get(), &data.Project, monitor.ProjectId)
}

// cronMonitorThreshold returns the threshold Sentry applies. Sentry stores null
// for a threshold that was never set, for example on a monitor created by an SDK
// check-in upsert, and treats null as 1.
func cronMonitorThreshold(v nullable.Nullable[int64]) int64 {
	if threshold, err := v.Get(); err == nil {
		return threshold
	}
	return 1
}
