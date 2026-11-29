package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwdiag"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	"github.com/jianyuan/terraform-provider-sentry/internal/must"
	intresource "github.com/jianyuan/terraform-provider-sentry/internal/resource"
	"github.com/jianyuan/terraform-provider-sentry/internal/resourceid"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrydata"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrytypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/tfutils"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
)

var _ resource.Resource = &IssueAlertResource{}
var _ resource.ResourceWithConfigValidators = &IssueAlertResource{}
var _ resource.ResourceWithValidateConfig = &IssueAlertResource{}
var _ resource.ResourceWithConfigure = &IssueAlertResource{}
var _ resource.ResourceWithImportState = &IssueAlertResource{}
var _ resource.ResourceWithUpgradeState = &IssueAlertResource{}

func NewIssueAlertResource() resource.Resource {
	return &IssueAlertResource{}
}

type IssueAlertResource struct {
	baseResource
}

func (r *IssueAlertResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_issue_alert"
}

func (r *IssueAlertResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	nameStringAttribute := schema.StringAttribute{
		Computed: true,
	}
	intervalStringAttribute := tfutils.WithEnumStringAttribute(schema.StringAttribute{
		MarkdownDescription: "`m` for minutes, `h` for hours, `d` for days, and `w` for weeks.",
		Optional:            true,
	}, []string{"1m", "5m", "15m", "1h", "1d", "1w", "30d"})
	conditionComparisonTypeStringAttribute := tfutils.WithEnumStringAttribute(schema.StringAttribute{
		Required: true,
	}, []string{"count", "percent"})
	conditionComparisonIntervalStringAttribute := tfutils.WithEnumStringAttribute(schema.StringAttribute{
		MarkdownDescription: "`m` for minutes, `h` for hours, `d` for days, and `w` for weeks.",
		Optional:            true,
	}, []string{"5m", "15m", "1h", "1d", "1w", "30d"})

	resp.Schema = schema.Schema{
		MarkdownDescription: "⚠️ This resource is deprecated in favor of [`sentry_alert`](alert.md).\n\nCreate an Issue Alert Rule for a Project. See the [Sentry Documentation](https://docs.sentry.io/api/alerts/create-an-issue-alert-rule-for-a-project/) for more information.\n\n" +
			"### Migrating to `sentry_alert`\n\n" +
			"A classic issue alert maps onto [`sentry_alert`](alert.md) as follows:\n\n" +
			"- Issue-state `conditions` (`first_seen_event`, `regression_event`, `reappeared_event`) become `trigger_conditions`. Frequency conditions (e.g. `event_frequency`) move to `action_filters[].conditions` (e.g. `event_frequency_count`).\n" +
			"- `filters` become `action_filters[].conditions` (e.g. `tagged_event`, `age_comparison`, `level`), and `filter_match` becomes `action_filters[].logic_type`.\n" +
			"- `actions` become `action_filters[].actions` (e.g. `email`, `slack`), and `frequency` becomes `frequency_minutes`.\n" +
			"- `sentry_alert` requires `monitor_ids`. For a classic alert that is not tied to a monitor, reference a project default monitor with the [`sentry_project_error_monitor`](../data-sources/project_error_monitor.md) or [`sentry_project_issue_stream_monitor`](../data-sources/project_issue_stream_monitor.md) data source — no monitor resource needs to be created.\n\n" +
			"A few legacy trigger types (e.g. `new_high_priority_issue`, `existing_high_priority_issue`) are currently only available through `sentry_alert`'s `legacy_trigger_conditions` passthrough.\n\n" +
			"**NOTE:** The `conditions`, `filters`, and `actions` attributes, which are JSON strings, have been deprecated in favor of `conditions_v2`, `filters_v2`, and `actions_v2`, which are lists of objects.\n\n" +
			"The `*_v2` attributes are available starting from v0.14.2.",
		DeprecationMessage: "This resource is deprecated in favor of `sentry_alert`. See the sentry_issue_alert resource documentation for a migration guide (note: `monitor_ids` can reference a project default monitor via the sentry_project_error_monitor / sentry_project_issue_stream_monitor data sources).",

		Version: 2,

		Attributes: map[string]schema.Attribute{
			"id":           ResourceIdAttribute(),
			"organization": ResourceOrganizationAttribute(),
			"project":      ResourceProjectAttribute(),
			"name": schema.StringAttribute{
				MarkdownDescription: "The issue alert name.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 256),
				},
			},
			"conditions": schema.StringAttribute{
				MarkdownDescription: "**Deprecated** in favor of `conditions_v2`. A list of triggers that determine when the rule fires. In JSON string format.",
				DeprecationMessage:  "Use `conditions_v2` instead.",
				Optional:            true,
				CustomType: sentrytypes.LossyJsonType{
					IgnoreKeys: []string{"name"},
				},
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("conditions_v2")),
				},
			},
			"conditions_v2": schema.ListNestedAttribute{
				MarkdownDescription: "A list of triggers that determine when the rule fires.",
				Optional:            true,
				CustomType:          supertypes.NewListNestedObjectTypeOf[IssueAlertConditionModel](ctx),
				Validators: []validator.List{
					listvalidator.ConflictsWith(path.MatchRoot("conditions")),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: tfutils.WithMutuallyExclusiveValidator(map[string]schema.SingleNestedAttribute{
						"first_seen_event": {
							MarkdownDescription: "A new issue is created.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionFirstSeenEventModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"regression_event": {
							MarkdownDescription: "The issue changes state from resolved to unresolved.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionRegressionEventModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"reappeared_event": {
							MarkdownDescription: "The issue changes state from ignored to unresolved.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionReappearedEventModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"new_high_priority_issue": {
							MarkdownDescription: "Sentry marks a new issue as high priority.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionNewHighPriorityIssueModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"existing_high_priority_issue": {
							MarkdownDescription: "Sentry marks an existing issue as high priority.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionExistingHighPriorityIssueModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"event_frequency": {
							MarkdownDescription: "When the `comparison_type` is `count`, the number of events in an issue is more than `value` in `interval`. When the `comparison_type` is `percent`, the number of events in an issue is `value` % higher in `interval` compared to `comparison_interval` ago.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionEventFrequencyModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name":                nameStringAttribute,
								"comparison_type":     conditionComparisonTypeStringAttribute,
								"comparison_interval": conditionComparisonIntervalStringAttribute,
								"value": schema.Int64Attribute{
									Required: true,
								},
								"interval": intervalStringAttribute,
							},
						},
						"event_unique_user_frequency": {
							MarkdownDescription: "When the `comparison_type` is `count`, the number of users affected by an issue is more than `value` in `interval`. When the `comparison_type` is `percent`, the number of users affected by an issue is `value` % higher in `interval` compared to `comparison_interval` ago.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionEventUniqueUserFrequencyModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name":                nameStringAttribute,
								"comparison_type":     conditionComparisonTypeStringAttribute,
								"comparison_interval": conditionComparisonIntervalStringAttribute,
								"value": schema.Int64Attribute{
									Required: true,
								},
								"interval": intervalStringAttribute,
							},
						},
						"event_frequency_percent": {
							MarkdownDescription: "When the `comparison_type` is `count`, the percent of sessions affected by an issue is more than `value` in `interval`. When the `comparison_type` is `percent`, the percent of sessions affected by an issue is `value` % higher in `interval` compared to `comparison_interval` ago.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertConditionEventFrequencyPercentModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name":                nameStringAttribute,
								"comparison_type":     conditionComparisonTypeStringAttribute,
								"comparison_interval": conditionComparisonIntervalStringAttribute,
								"value": schema.Float64Attribute{
									Required: true,
								},
								"interval": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									MarkdownDescription: "`m` for minutes, `h` for hours.",
									Required:            true,
								}, []string{"5m", "10m", "30m", "1h"}),
							},
						},
					}),
				},
			},
			"filters": schema.StringAttribute{
				MarkdownDescription: "**Deprecated** in favor of `filters_v2`. A list of filters that determine if a rule fires after the necessary conditions have been met. In JSON string format.",
				DeprecationMessage:  "Use `filters_v2` instead.",
				Optional:            true,
				CustomType:          sentrytypes.LossyJsonType{},
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("filters_v2")),
				},
			},
			"filters_v2": schema.ListNestedAttribute{
				MarkdownDescription: "A list of filters that determine if a rule fires after the necessary conditions have been met.",
				Optional:            true,
				CustomType:          supertypes.NewListNestedObjectTypeOf[IssueAlertFilterModel](ctx),
				Validators: []validator.List{
					listvalidator.ConflictsWith(path.MatchRoot("filters")),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: tfutils.WithMutuallyExclusiveValidator(map[string]schema.SingleNestedAttribute{
						"age_comparison": {
							MarkdownDescription: "The issue is older or newer than `value` `time`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterAgeComparisonModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"comparison_type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, []string{"older", "newer"}),
								"value": schema.Int64Attribute{
									Required: true,
								},
								"time": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, []string{"minute", "hour", "day", "week"}),
							},
						},
						"issue_occurrences": {
							MarkdownDescription: "The issue has happened at least `value` times (Note: this is approximate).",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterIssueOccurrencesModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"value": schema.Int64Attribute{
									Required: true,
								},
							},
						},
						"assigned_to": {
							MarkdownDescription: "The issue is assigned to no one, team, or member.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterAssignedToModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"target_type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, []string{"Unassigned", "Team", "Member"}),
								"target_identifier": schema.StringAttribute{
									MarkdownDescription: "The target's ID. Only required when `target_type` is `Team` or `Member`.",
									Optional:            true,
								},
							},
						},
						"latest_adopted_release": {
							MarkdownDescription: "The {oldest_or_newest} adopted release associated with the event's issue is {older_or_newer} than the latest adopted release in {environment}.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterLatestAdoptedReleaseModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"oldest_or_newest": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, []string{"oldest", "newest"}),
								"older_or_newer": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, []string{"older", "newer"}),
								"environment": schema.StringAttribute{
									Required: true,
								},
							},
						},
						"latest_release": {
							MarkdownDescription: "The event is from the latest release.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterLatestReleaseModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"issue_category": {
							MarkdownDescription: "The issue's category is equal to `value`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterIssueCategoryModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"value": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, sentrydata.IssueGroupCategories),
							},
						},
						"event_attribute": {
							MarkdownDescription: "The event's `attribute` value `match` `value`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterEventAttributeModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"attribute": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, sentrydata.EventAttributes),
								"match": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									MarkdownDescription: "The comparison operator.",
									Required:            true,
								}, sentrydata.MatchTypes),
								"value": schema.StringAttribute{
									Optional: true,
								},
							},
						},
						"tagged_event": {
							MarkdownDescription: "The event's tags match `key` `match` `value`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterTaggedEventModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"key": schema.StringAttribute{
									MarkdownDescription: "The tag.",
									Required:            true,
								},
								"match": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									MarkdownDescription: "The comparison operator.",
									Required:            true,
								}, sentrydata.MatchTypes),
								"value": schema.StringAttribute{
									Optional: true,
								},
							},
						},
						"level": {
							MarkdownDescription: "The event's level is `match` `level`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertFilterLevelModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"match": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									MarkdownDescription: "The comparison operator.",
									Required:            true,
								}, sentrydata.LevelMatchTypes),
								"level": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, sentrydata.LogLevels),
							},
						},
					}),
				},
			},
			"actions": schema.StringAttribute{
				MarkdownDescription: "**Deprecated** in favor of `actions_v2`. A list of actions that take place when all required conditions and filters for the rule are met. In JSON string format.",
				DeprecationMessage:  "Use `actions_v2` instead.",
				Optional:            true,
				// "label" is API-injected display text on sentry-app action settings
				// entries — returned on PUT but omitted on GET. Ignoring it lets existing
				// configs keep label keys while state stores the canonical (label-free)
				// form. The ignore is recursive: any "label" key in the actions JSON is
				// dropped from comparison.
				CustomType: sentrytypes.LossyJsonType{
					IgnoreKeys: []string{"label"},
				},
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("actions_v2")),
				},
			},
			"actions_v2": schema.ListNestedAttribute{
				MarkdownDescription: "A list of actions that take place when all required conditions and filters for the rule are met.",
				Optional:            true,
				CustomType:          supertypes.NewListNestedObjectTypeOf[IssueAlertActionModel](ctx),
				Validators: []validator.List{
					listvalidator.ConflictsWith(path.MatchRoot("actions")),
					listvalidator.SizeAtLeast(1),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: tfutils.WithMutuallyExclusiveValidator(map[string]schema.SingleNestedAttribute{
						"notify_email": {
							MarkdownDescription: "Send a notification to `target_type` and if none can be found then send a notification to `fallthrough_type`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionNotifyEmailModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"target_type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									Required: true,
								}, []string{"IssueOwners", "Team", "Member"}),
								"target_identifier": schema.StringAttribute{
									MarkdownDescription: "The ID of the Member or Team the notification should be sent to. Only required when `target_type` is `Team` or `Member`.",
									Optional:            true,
								},
								"fallthrough_type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
									MarkdownDescription: "Who the notification should be sent to if there are no suggested assignees.",
									Optional:            true,
									// Computed because the API defaults a fallthroughType
									// (ActiveMembers) for email actions even when one is not
									// supplied — and for every target_type, not just
									// IssueOwners (see getsentry/sentry#118404). Without this,
									// omitting fallthrough_type plans null but the API returns
									// a value, producing "inconsistent result after apply".
									Computed: true,
								}, []string{"AllMembers", "ActiveMembers", "NoOne"}),
							},
						},
						"notify_event": {
							MarkdownDescription: "Send a notification to all legacy integrations.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionNotifyEventModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
							},
						},
						"notify_event_service": {
							MarkdownDescription: "Send a notification via an integration.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionNotifyEventServiceModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"service": schema.StringAttribute{
									MarkdownDescription: "The slug of the integration service. Sourced from `https://terraform-provider-sentry.sentry.io/settings/developer-settings/<service>/`.",
									Required:            true,
								},
							},
						},
						"notify_event_sentry_app": {
							MarkdownDescription: "Send a notification to a Sentry app.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionNotifyEventSentryAppModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"sentry_app_installation_uuid": schema.StringAttribute{
									Required: true,
								},
								"settings": schema.MapAttribute{
									Optional:   true,
									CustomType: supertypes.NewMapTypeOf[string](ctx),
								},
								"settings_labels": schema.MapAttribute{
									MarkdownDescription: "Optional mapping of setting keys to human-readable display labels. This is primarily used for `async-select` fields in the Sentry UI.",
									Optional:            true,
									Computed:            true,
									CustomType:          supertypes.NewMapTypeOf[string](ctx),
								},
							},
						},
						"opsgenie_notify_team": {
							MarkdownDescription: "Send a notification to Opsgenie account `account` and team `team` with `priority` priority.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionOpsgenieNotifyTeam](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"account": schema.StringAttribute{
									Required: true,
								},
								"team": schema.StringAttribute{
									Required: true,
								},
								"priority": schema.StringAttribute{
									Required: true,
								},
							},
						},
						"pagerduty_notify_service": {
							MarkdownDescription: "Send a notification to PagerDuty account `account` and service `service` with `severity` severity.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionPagerDutyNotifyServiceModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"account": schema.StringAttribute{
									Required: true,
								},
								"service": schema.StringAttribute{
									Required: true,
								},
								"severity": schema.StringAttribute{
									Required: true,
								},
							},
						},
						"slack_notify_service": {
							MarkdownDescription: "Send a notification to the `workspace` Slack workspace to `channel` (optionally, an ID: `channel_id`) and show tags `tags` and notes `notes` in notification.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionSlackNotifyServiceModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"workspace": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with the Slack workspace.",
									Required:            true,
								},
								"channel": schema.StringAttribute{
									MarkdownDescription: "The name of the channel to send the notification to (e.g., #critical, Jane Schmidt).",
									Required:            true,
									CustomType:          sentrytypes.SlackChannelType{},
								},
								"channel_id": schema.StringAttribute{
									MarkdownDescription: "The ID of the channel to send the notification to.",
									Optional:            true,
									Computed:            true,
								},
								"tags": schema.SetAttribute{
									MarkdownDescription: "A string of tags to show in the notification.",
									Optional:            true,
									CustomType: sentrytypes.StringSetType{
										SetType: types.SetType{
											ElemType: types.StringType,
										},
									},
								},
								"notes": schema.StringAttribute{
									MarkdownDescription: "Text to show alongside the notification. To @ a user, include their user id like `@<USER_ID>`. To include a clickable link, format the link and title like `<http://example.com|Click Here>`.",
									Optional:            true,
								},
							},
						},
						"msteams_notify_service": {
							MarkdownDescription: "Send a notification to the `team` Team to `channel`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionMsTeamsNotifyServiceModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"team": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with the Microsoft Teams team.",
									Required:            true,
								},
								"channel": schema.StringAttribute{
									MarkdownDescription: "The name of the channel to send the notification to.",
									Required:            true,
								},
								"channel_id": schema.StringAttribute{
									Computed: true,
								},
							},
						},
						"discord_notify_service": {
							MarkdownDescription: "Send a notification to the `server` Discord server in the channel with ID or URL: `channel_id` and show tags `tags` in the notification.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionDiscordNotifyServiceModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"server": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with the Discord server.",
									Required:            true,
								},
								"channel_id": schema.StringAttribute{
									MarkdownDescription: "The ID of the channel to send the notification to. You must enter either a channel ID or a channel URL, not a channel name",
									Required:            true,
								},
								"tags": schema.SetAttribute{
									MarkdownDescription: "A string of tags to show in the notification.",
									Optional:            true,
									CustomType: sentrytypes.StringSetType{
										SetType: types.SetType{
											ElemType: types.StringType,
										},
									},
								},
							},
						},
						"jira_create_ticket": {
							MarkdownDescription: "Create a Jira issue in `integration`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionJiraCreateTicketModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"integration": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with Jira.",
									Required:            true,
								},
								"project": schema.StringAttribute{
									MarkdownDescription: "The ID of the Jira project.",
									Required:            true,
								},
								"issue_type": schema.StringAttribute{
									MarkdownDescription: "The ID of the type of issue that the ticket should be created as.",
									Required:            true,
								},
							},
						},
						"jira_server_create_ticket": {
							MarkdownDescription: "Create a Jira Server issue in `integration`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionJiraServerCreateTicketModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"integration": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with Jira Server.",
									Required:            true,
								},
								"project": schema.StringAttribute{
									MarkdownDescription: "The ID of the Jira Server project.",
									Required:            true,
								},
								"issue_type": schema.StringAttribute{
									MarkdownDescription: "The ID of the type of issue that the ticket should be created as.",
									Required:            true,
								},
							},
						},
						"github_create_ticket": {
							MarkdownDescription: "Create a GitHub issue in `integration`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionGitHubCreateTicketModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"integration": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with GitHub.",
									Required:            true,
								},
								"repo": schema.StringAttribute{
									MarkdownDescription: "The name of the repository to create the issue in.",
									Required:            true,
								},
								"assignee": schema.StringAttribute{
									MarkdownDescription: "The GitHub user to assign the issue to.",
									Optional:            true,
								},
								"labels": schema.SetAttribute{
									MarkdownDescription: "A list of labels to assign to the issue.",
									Optional:            true,
									CustomType:          supertypes.NewSetTypeOf[string](ctx),
								},
							},
						},
						"github_enterprise_create_ticket": {
							MarkdownDescription: "Create a GitHub Enterprise issue in `integration`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionGitHubEnterpriseCreateTicketModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"integration": schema.StringAttribute{
									MarkdownDescription: "The integration ID associated with GitHub Enterprise.",
									Required:            true,
								},
								"repo": schema.StringAttribute{
									MarkdownDescription: "The name of the repository to create the issue in.",
									Required:            true,
								},
								"assignee": schema.StringAttribute{
									MarkdownDescription: "The GitHub user to assign the issue to.",
									Optional:            true,
								},
								"labels": schema.SetAttribute{
									MarkdownDescription: "A list of labels to assign to the issue.",
									Optional:            true,
									CustomType:          supertypes.NewSetTypeOf[string](ctx),
								},
							},
						},
						"azure_devops_create_ticket": {
							MarkdownDescription: "Create an Azure DevOps work item in `integration`.",
							Optional:            true,
							CustomType:          supertypes.NewSingleNestedObjectTypeOf[IssueAlertActionAzureDevopsCreateTicketModel](ctx),
							Attributes: map[string]schema.Attribute{
								"name": nameStringAttribute,
								"integration": schema.StringAttribute{
									MarkdownDescription: "The integration ID.",
									Required:            true,
								},
								"project": schema.StringAttribute{
									MarkdownDescription: "The ID of the Azure DevOps project.",
									Required:            true,
								},
								"work_item_type": schema.StringAttribute{
									MarkdownDescription: "The type of work item to create.",
									Required:            true,
								},
							},
						},
					}),
				},
			},
			"action_match": tfutils.WithEnumStringAttribute(schema.StringAttribute{
				MarkdownDescription: "Trigger actions when an event is captured by Sentry and `any` or `all` of the specified conditions happen.",
				Required:            true,
			}, []string{"all", "any"}),
			"filter_match": tfutils.WithEnumStringAttribute(schema.StringAttribute{
				MarkdownDescription: "A string determining which filters need to be true before any actions take place. Required when a value is provided for `filters`.",
				Optional:            true,
			}, []string{"all", "any", "none"}),
			"frequency": schema.Int64Attribute{
				MarkdownDescription: "Perform actions at most once every `X` minutes for this issue.",
				Required:            true,
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "Perform issue alert in a specific environment.",
				Optional:            true,
			},
			"owner": schema.StringAttribute{
				MarkdownDescription: "The ID of the team or user that owns the rule.",
				Optional:            true,
			},
		},
	}
}

func (r *IssueAlertResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.AtLeastOneOf(
			path.MatchRoot("actions"),
			path.MatchRoot("actions_v2"),
		),
	}
}

func (r *IssueAlertResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data IssueAlertModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if data.ConditionsV2.IsKnown() {
		diags := forEachFullyKnownElement(ctx, data.ConditionsV2, func(i int, item *IssueAlertConditionModel) {
			if _, diags := item.ToApi(ctx); diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("conditions_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert condition: %s", diags),
				)
			}
		})
		resp.Diagnostics.Append(diags...)
		if diags.HasError() {
			return
		}
	}

	if data.FiltersV2.IsKnown() {
		diags := forEachFullyKnownElement(ctx, data.FiltersV2, func(i int, item *IssueAlertFilterModel) {
			if _, diags := item.ToApi(ctx); diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("filters_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert filter: %s", diags),
				)
			}
		})
		resp.Diagnostics.Append(diags...)
		if diags.HasError() {
			return
		}
	}

	if !data.Actions.IsNull() {
		if ok, _ := data.Actions.StringSemanticEquals(ctx, sentrytypes.NewLossyJsonValue(`[]`)); ok {
			resp.Diagnostics.AddAttributeError(
				path.Root("actions"),
				"Missing attribute configuration",
				"You must add an action for this alert to fire",
			)
		}
	} else if data.ActionsV2.IsKnown() {
		if len(data.ActionsV2.Elements()) == 0 {
			resp.Diagnostics.AddAttributeError(
				path.Root("actions_v2"),
				"Missing attribute configuration",
				"You must add an action for this alert to fire",
			)
		}

		resp.Diagnostics.Append(forEachFullyKnownElement(ctx, data.ActionsV2, func(i int, item *IssueAlertActionModel) {
			if _, diags := item.ToApi(ctx); diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("actions_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert action: %s", diags),
				)
			}
		})...)
	}
}

// forEachFullyKnownElement calls fn with the index and model of each element of list that is
// fully known. An element that holds an unknown value anywhere, such as a variable during
// validate or another resource's attribute during plan, is skipped: it can't be converted to
// its API model yet, and is checked once its values are known.
func forEachFullyKnownElement[T any](ctx context.Context, list supertypes.ListNestedObjectValueOf[T], fn func(i int, item *T)) (diags diag.Diagnostics) {
	for i, element := range list.Elements() {
		value, err := element.ToTerraformValue(ctx)
		if err != nil {
			diags.AddError("Invalid list element", err.Error())
			return
		}
		if !value.IsFullyKnown() {
			continue
		}

		objectValuable, ok := element.(basetypes.ObjectValuable)
		if !ok {
			diags.AddError("Invalid list element", fmt.Sprintf("Unexpected list element type %T. Please report this to the provider developers.", element))
			return
		}
		object := fwdiag.Merge(objectValuable.ToObjectValue(ctx))(&diags)
		if diags.HasError() {
			return
		}

		var item T
		diags.Append(object.As(ctx, &item, basetypes.ObjectAsOptions{})...)
		if diags.HasError() {
			return
		}

		fn(i, &item)
	}
	return
}

func (r *IssueAlertResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data IssueAlertModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := apiclient.CreateProjectRuleJSONRequestBody{
		Name:        data.Name.ValueString(),
		ActionMatch: data.ActionMatch.ValueString(),
		FilterMatch: data.FilterMatch.ValueString(),
		Frequency:   data.Frequency.ValueInt64(),
		Owner:       data.Owner.ValueStringPointer(),
		Environment: data.Environment.ValueStringPointer(),
		Projects:    []string{data.Project.ValueString()},
	}

	if !data.Conditions.IsNull() {
		resp.Diagnostics.Append(data.Conditions.Unmarshal(&body.Conditions)...)
	} else if !data.ConditionsV2.IsNull() {
		var conditions []IssueAlertConditionModel
		resp.Diagnostics.Append(data.ConditionsV2.ElementsAs(ctx, &conditions, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		body.Conditions = []apiclient.ProjectRuleCondition{}
		for i, item := range conditions {
			condition, diags := item.ToApi(ctx)
			if diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("conditions_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert condition: %s", diags),
				)
				return
			}
			body.Conditions = append(body.Conditions, *condition)
		}
	} else {
		body.Conditions = []apiclient.ProjectRuleCondition{}
	}

	if !data.Filters.IsNull() {
		resp.Diagnostics.Append(data.Filters.Unmarshal(&body.Filters)...)
	} else if !data.FiltersV2.IsNull() {
		var filters []IssueAlertFilterModel
		resp.Diagnostics.Append(data.FiltersV2.ElementsAs(ctx, &filters, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		body.Filters = []apiclient.ProjectRuleFilter{}
		for i, item := range filters {
			filter, diags := item.ToApi(ctx)
			if diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("filters_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert filter: %s", diags),
				)
				return
			}
			body.Filters = append(body.Filters, *filter)
		}
	} else {
		body.Filters = []apiclient.ProjectRuleFilter{}
	}

	if !data.Actions.IsNull() {
		resp.Diagnostics.Append(data.Actions.Unmarshal(&body.Actions)...)
		if !resp.Diagnostics.HasError() {
			if err := injectLegacyActionsHasSchemaFormConfig(body.Actions); err != nil {
				resp.Diagnostics.AddError("Failed to normalize actions", err.Error())
				return
			}
		}
	} else if !data.ActionsV2.IsNull() {
		var actions []IssueAlertActionModel
		resp.Diagnostics.Append(data.ActionsV2.ElementsAs(ctx, &actions, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		body.Actions = []apiclient.ProjectRuleAction{}
		for i, item := range actions {
			action, diags := item.ToApi(ctx)
			if diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("actions_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert action: %s", diags),
				)
				return
			}
			body.Actions = append(body.Actions, *action)
		}
	} else {
		body.Actions = []apiclient.ProjectRuleAction{}
	}

	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.CreateProjectRuleWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		body,
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("create", err))
		return
	} else if (httpResp.StatusCode() != http.StatusOK && httpResp.StatusCode() != http.StatusCreated) || (httpResp.JSON200 == nil && httpResp.JSON201 == nil) {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("create", httpResp.StatusCode(), httpResp.Body))
		return
	}

	rule := httpResp.JSON200
	if rule == nil {
		rule = httpResp.JSON201
	}
	resp.Diagnostics.Append(data.Fill(ctx, *rule)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *IssueAlertResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data IssueAlertModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(r.read(ctx, &resp.State, &data)...)
}

func (r *IssueAlertResource) read(ctx context.Context, state *tfsdk.State, data *IssueAlertModel) (diags diag.Diagnostics) {
	httpResp, err := r.apiClient.GetProjectRuleWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		data.Id.ValueString(),
	)
	if err != nil {
		diags.Append(diagutils.NewClientError("read", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		state.RemoveResource(ctx)
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		diags.Append(diagutils.NewClientStatusError("read", httpResp.StatusCode(), httpResp.Body))
		return
	}

	diags.Append(data.Fill(ctx, *httpResp.JSON200)...)
	if diags.HasError() {
		return
	}

	diags.Append(state.Set(ctx, data)...)
	return
}

func (r *IssueAlertResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data IssueAlertModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := apiclient.UpdateProjectRuleJSONRequestBody{
		Name:        data.Name.ValueString(),
		ActionMatch: data.ActionMatch.ValueString(),
		FilterMatch: data.FilterMatch.ValueString(),
		Frequency:   data.Frequency.ValueInt64(),
		Owner:       data.Owner.ValueStringPointer(),
		Environment: data.Environment.ValueStringPointer(),
		Projects:    []string{data.Project.ValueString()},
	}

	if !data.Conditions.IsNull() {
		resp.Diagnostics.Append(data.Conditions.Unmarshal(&body.Conditions)...)
	} else if !data.ConditionsV2.IsNull() {
		var conditions []IssueAlertConditionModel
		resp.Diagnostics.Append(data.ConditionsV2.ElementsAs(ctx, &conditions, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		body.Conditions = []apiclient.ProjectRuleCondition{}
		for i, item := range conditions {
			condition, diags := item.ToApi(ctx)
			if diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("conditions_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert condition: %s", diags),
				)
				return
			}
			body.Conditions = append(body.Conditions, *condition)
		}
	} else {
		body.Conditions = []apiclient.ProjectRuleCondition{}
	}

	if !data.Filters.IsNull() {
		resp.Diagnostics.Append(data.Filters.Unmarshal(&body.Filters)...)
	} else if !data.FiltersV2.IsNull() {
		var filters []IssueAlertFilterModel
		resp.Diagnostics.Append(data.FiltersV2.ElementsAs(ctx, &filters, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		body.Filters = []apiclient.ProjectRuleFilter{}
		for i, item := range filters {
			filter, diags := item.ToApi(ctx)
			if diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("filters_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert filter: %s", diags),
				)
				return
			}
			body.Filters = append(body.Filters, *filter)
		}
	} else {
		body.Filters = []apiclient.ProjectRuleFilter{}
	}

	if !data.Actions.IsNull() {
		resp.Diagnostics.Append(data.Actions.Unmarshal(&body.Actions)...)
		if !resp.Diagnostics.HasError() {
			if err := injectLegacyActionsHasSchemaFormConfig(body.Actions); err != nil {
				resp.Diagnostics.AddError("Failed to normalize actions", err.Error())
				return
			}
		}
	} else if !data.ActionsV2.IsNull() {
		var actions []IssueAlertActionModel
		resp.Diagnostics.Append(data.ActionsV2.ElementsAs(ctx, &actions, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		body.Actions = []apiclient.ProjectRuleAction{}
		for i, item := range actions {
			action, diags := item.ToApi(ctx)
			if diags.HasError() {
				resp.Diagnostics.AddAttributeError(
					path.Root("actions_v2").AtListIndex(i),
					"Missing attribute configuration",
					fmt.Sprintf("Failed to convert action: %s", diags),
				)
				return
			}
			body.Actions = append(body.Actions, *action)
		}
	} else {
		body.Actions = []apiclient.ProjectRuleAction{}
	}

	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.UpdateProjectRuleWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		data.Id.ValueString(),
		body,
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("update", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		resp.Diagnostics.Append(diagutils.NewNotFoundError("issue alert"))
		resp.State.RemoveResource(ctx)
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("update", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(r.read(ctx, &resp.State, &data)...)
}

func (r *IssueAlertResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data IssueAlertModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.DeleteProjectRuleWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		data.Id.ValueString(),
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("delete", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		return
	} else if httpResp.StatusCode() != http.StatusAccepted {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("delete", httpResp.StatusCode(), httpResp.Body))
		return
	}
}

func (r *IssueAlertResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	intresource.ImportState3PartPath("organization", "project", "id")(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return
	}

	// terraform import only provides the resource ID, never the configuration. Fill
	// (used by the subsequent Read) only refreshes the conditions/filters/actions
	// representation that is already present in state: it populates the legacy JSON
	// attributes when they are non-null, or the typed *_v2 lists when those are
	// non-null, and otherwise leaves the rule body untouched. After a bare import all
	// of those attributes are null, so the rule body would never be read back into
	// state, producing perpetual drift (and a doomed update that targets a rule the
	// plan thinks must change). Seed the typed (*_v2) lists -- the non-deprecated
	// representation -- so Read populates the rule body from the API.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("conditions_v2"), supertypes.NewListNestedObjectValueOfValueSlice(ctx, []IssueAlertConditionModel{}))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("filters_v2"), supertypes.NewListNestedObjectValueOfValueSlice(ctx, []IssueAlertFilterModel{}))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("actions_v2"), supertypes.NewListNestedObjectValueOfValueSlice(ctx, []IssueAlertActionModel{}))...)
}

func (r *IssueAlertResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	type modelV0 struct {
		Id           types.String `tfsdk:"id"`
		Organization types.String `tfsdk:"organization"`
		Project      types.String `tfsdk:"project"`
		Name         types.String `tfsdk:"name"`
		Conditions   types.List   `tfsdk:"conditions"`
		Filters      types.List   `tfsdk:"filters"`
		Actions      types.List   `tfsdk:"actions"`
		ActionMatch  types.String `tfsdk:"action_match"`
		FilterMatch  types.String `tfsdk:"filter_match"`
		Frequency    types.Int64  `tfsdk:"frequency"`
		Environment  types.String `tfsdk:"environment"`
	}

	return map[int64]resource.StateUpgrader{
		0: {
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				// No-op
			},
		},
		1: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"id": schema.StringAttribute{
						Computed: true,
					},
					"organization": schema.StringAttribute{
						Required: true,
					},
					"project": schema.StringAttribute{
						Required: true,
					},
					"name": schema.StringAttribute{
						Required: true,
					},
					"conditions": schema.ListAttribute{
						ElementType: types.MapType{
							ElemType: types.StringType,
						},
						Required: true,
					},
					"filters": schema.ListAttribute{
						ElementType: types.MapType{
							ElemType: types.StringType,
						},
						Optional: true,
					},
					"actions": schema.ListAttribute{
						ElementType: types.MapType{
							ElemType: types.StringType,
						},
						Required: true,
					},
					"action_match": schema.StringAttribute{
						Optional: true,
					},
					"filter_match": schema.StringAttribute{
						Optional: true,
					},
					"frequency": schema.Int64Attribute{
						Optional: true,
					},
					"environment": schema.StringAttribute{
						Optional: true,
					},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var priorStateData modelV0

				resp.Diagnostics.Append(req.State.Get(ctx, &priorStateData)...)
				if resp.Diagnostics.HasError() {
					return
				}

				organization, project, actionId, err := resourceid.Split3Path(priorStateData.Id.ValueString(), "organization", "project-slug", "alert-id")
				if err != nil {
					resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Error parsing ID: %s", err.Error()))
					return
				}

				upgradedStateData := IssueAlertModel{
					Id:           types.StringValue(actionId),
					Organization: types.StringValue(organization),
					Project:      types.StringValue(project),
					Name:         priorStateData.Name,
					ActionMatch:  priorStateData.ActionMatch,
					FilterMatch:  priorStateData.FilterMatch,
					Frequency:    priorStateData.Frequency,
					Environment:  priorStateData.Environment,
				}

				upgradedStateData.ConditionsV2 = supertypes.NewListNestedObjectValueOfNull[IssueAlertConditionModel](ctx)
				upgradedStateData.FiltersV2 = supertypes.NewListNestedObjectValueOfNull[IssueAlertFilterModel](ctx)
				upgradedStateData.ActionsV2 = supertypes.NewListNestedObjectValueOfNull[IssueAlertActionModel](ctx)

				upgradedStateData.Conditions = sentrytypes.NewLossyJsonNull()
				if !priorStateData.Conditions.IsNull() {
					conditions := []map[string]string{}
					resp.Diagnostics.Append(priorStateData.Conditions.ElementsAs(ctx, &conditions, false)...)
					if resp.Diagnostics.HasError() {
						return
					}

					if len(conditions) > 0 {
						upgradedStateData.Conditions = sentrytypes.NewLossyJsonValue(string(must.Get(json.Marshal(conditions))))
					}
				}

				upgradedStateData.Filters = sentrytypes.NewLossyJsonNull()
				if !priorStateData.Filters.IsNull() {
					filters := []map[string]string{}
					resp.Diagnostics.Append(priorStateData.Filters.ElementsAs(ctx, &filters, false)...)
					if resp.Diagnostics.HasError() {
						return
					}

					if len(filters) > 0 {
						upgradedStateData.Filters = sentrytypes.NewLossyJsonValue(string(must.Get(json.Marshal(filters))))
					}
				}

				upgradedStateData.Actions = sentrytypes.NewLossyJsonNull()
				if !priorStateData.Actions.IsNull() {
					actions := []map[string]string{}
					resp.Diagnostics.Append(priorStateData.Actions.ElementsAs(ctx, &actions, false)...)
					if resp.Diagnostics.HasError() {
						return
					}

					if len(actions) > 0 {
						upgradedStateData.Actions = sentrytypes.NewLossyJsonValue(string(must.Get(json.Marshal(actions))))
					}
				}

				resp.Diagnostics.Append(resp.State.Set(ctx, &upgradedStateData)...)
			},
		},
	}
}

// injectLegacyActionsHasSchemaFormConfig ensures hasSchemaFormConfig is always true for
// notify_event_sentry_app actions in the legacy actions payload. The field is required by
// the Sentry API but never returned in GET responses, so we inject it automatically rather
// than requiring users to include it in their jsonencode config.
func injectLegacyActionsHasSchemaFormConfig(actions []apiclient.ProjectRuleAction) error {
	for i, action := range actions {
		sentryApp, err := action.AsProjectRuleActionNotifyEventSentryApp()
		if err != nil {
			continue
		}
		if sentryApp.Id != apiclient.SentryRulesActionsNotifyEventSentryAppNotifyEventSentryAppAction {
			continue
		}
		sentryApp.HasSchemaFormConfig = true
		if err := actions[i].FromProjectRuleActionNotifyEventSentryApp(sentryApp); err != nil {
			return err
		}
	}
	return nil
}
