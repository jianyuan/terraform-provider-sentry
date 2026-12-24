package provider

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	"github.com/jianyuan/terraform-provider-sentry/internal/resourceid"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrytypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/tfutils"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
	"github.com/samber/lo"
)

var customInboundFilterDataTypes = []string{"all", "error", "log", "metric", "replay", "span"}

var customInboundFilterConditionTypes = []string{
	"error_type",
	"error_message",
	"log_message",
	"metric_name",
	"release",
	"environment",
	"ip_address",
	"geo_country_code",
	"browser_name",
	"browser_version",
}

var customInboundFilterConditionOperators = []string{
	"glob",
	"equals",
	"starts_with",
	"contains",
	"ends_with",
	"does_not_start_with",
	"does_not_contain",
	"does_not_end_with",
	"cidr",
	"not_cidr",
	"gt",
	"gte",
	"lt",
	"lte",
}

type ProjectCustomInboundFilterConditionModel struct {
	Type     types.String                   `tfsdk:"type"`
	Operator types.String                   `tfsdk:"operator"`
	Value    supertypes.ListValueOf[string] `tfsdk:"value"`
}

type ProjectCustomInboundFilterResourceModel struct {
	Id           types.String                                                                 `tfsdk:"id"`
	Organization types.String                                                                 `tfsdk:"organization"`
	Project      types.String                                                                 `tfsdk:"project"`
	Name         sentrytypes.TrimmedString                                                    `tfsdk:"name"`
	DataType     types.String                                                                 `tfsdk:"data_type"`
	Active       types.Bool                                                                   `tfsdk:"active"`
	Conditions   supertypes.ListNestedObjectValueOf[ProjectCustomInboundFilterConditionModel] `tfsdk:"conditions"`
	Notes        sentrytypes.TrimmedString                                                    `tfsdk:"notes"`
}

// FilterId splits the filter ID out of the resource ID, which is formatted as
// "organization/project/filter-id".
func (m ProjectCustomInboundFilterResourceModel) FilterId() (string, error) {
	_, _, filterID, err := resourceid.Split3Path(m.Id.ValueString(), "organization", "project-slug", "filter-id")
	return filterID, err
}

// Fill sets the model fields from the API response. It keeps the configured
// organization and project and rebuilds the combined resource ID.
func (m *ProjectCustomInboundFilterResourceModel) Fill(ctx context.Context, organization, project string, filter apiclient.CustomInboundFilter) (diags diag.Diagnostics) {
	id, err := resourceid.BuildPath3(organization, project, filter.Id)
	if err != nil {
		diags.AddError("Unable to build resource ID", err.Error())
		return
	}
	m.Id = types.StringValue(id)
	m.Organization = types.StringValue(organization)
	m.Project = types.StringValue(project)
	m.Name = sentrytypes.TrimmedStringPointerValue(filter.Name)
	m.DataType = types.StringValue(filter.DataType)
	m.Active = types.BoolValue(filter.Active)
	m.Notes = sentrytypes.TrimmedStringPointerValue(filter.Notes)

	m.Conditions = supertypes.NewListNestedObjectValueOfValueSlice(ctx, lo.Map(filter.Conditions, func(c apiclient.CustomInboundFilterCondition, _ int) ProjectCustomInboundFilterConditionModel {
		return ProjectCustomInboundFilterConditionModel{
			Type:     types.StringValue(c.Type),
			Operator: types.StringValue(c.Operator),
			Value:    supertypes.NewListValueOfSlice(ctx, c.Value),
		}
	}))

	return
}

// RequestBody builds the JSON body sent to Sentry. Unset optional fields are
// omitted so that Sentry keeps their current value on an update.
func (m ProjectCustomInboundFilterResourceModel) RequestBody(ctx context.Context) (apiclient.CustomInboundFilterRequest, diag.Diagnostics) {
	var diags diag.Diagnostics

	conditions, d := m.Conditions.Get(ctx)
	diags.Append(d...)
	if diags.HasError() {
		return apiclient.CustomInboundFilterRequest{}, diags
	}

	body := apiclient.CustomInboundFilterRequest{
		Name:     sentrytypes.KnownStringPointer(m.Name),
		Active:   m.Active.ValueBoolPointer(),
		DataType: m.DataType.ValueString(),
		Conditions: lo.Map(conditions, func(c *ProjectCustomInboundFilterConditionModel, _ int) apiclient.CustomInboundFilterCondition {
			return apiclient.CustomInboundFilterCondition{
				Type:     c.Type.ValueString(),
				Operator: c.Operator.ValueString(),
				Value:    c.Value.MustGet(ctx),
			}
		}),
		Notes: sentrytypes.KnownStringPointer(m.Notes),
	}

	return body, diags
}

var _ resource.Resource = &ProjectCustomInboundFilterResource{}
var _ resource.ResourceWithConfigure = &ProjectCustomInboundFilterResource{}
var _ resource.ResourceWithImportState = &ProjectCustomInboundFilterResource{}

func NewProjectCustomInboundFilterResource() resource.Resource {
	return &ProjectCustomInboundFilterResource{}
}

type ProjectCustomInboundFilterResource struct {
	baseResource
}

func (r *ProjectCustomInboundFilterResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_custom_inbound_filter"
}

func (r *ProjectCustomInboundFilterResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sentry Project Custom Inbound Filter resource. This resource is used to create and manage custom inbound filters for a project. Custom inbound filters are only available on Sentry 26.12 and later.",

		Attributes: map[string]schema.Attribute{
			"id": ResourceIdAttribute(),
			"organization": schema.StringAttribute{
				MarkdownDescription: "The slug of the organization the project belongs to.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"project": schema.StringAttribute{
				MarkdownDescription: "The slug of the project the filter applies to.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "A human-readable label for the filter.",
				CustomType:          sentrytypes.TrimmedStringType{},
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"data_type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
				MarkdownDescription: "The data the filter matches against.",
				Required:            true,
			}, customInboundFilterDataTypes),
			"active": schema.BoolAttribute{
				MarkdownDescription: "Whether the filter drops matching data. An inactive filter is kept but ignored.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"conditions": schema.ListNestedAttribute{
				MarkdownDescription: "The conditions an event must match for the filter to drop it. Conditions are combined with AND: an event must match every condition to be filtered out. The values of a single condition are combined with OR.",
				CustomType:          supertypes.NewListNestedObjectTypeOf[ProjectCustomInboundFilterConditionModel](ctx),
				Required:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
							MarkdownDescription: "The field the condition matches against.",
							Required:            true,
						}, customInboundFilterConditionTypes),
						"operator": tfutils.WithEnumStringAttribute(schema.StringAttribute{
							MarkdownDescription: "How the field compares to `value`. `glob` matches the field against each value as a glob pattern. `equals`, `starts_with`, `contains` and `ends_with` match the field against each value case-insensitively; `does_not_start_with`, `does_not_contain` and `does_not_end_with` match when the field is set and no value does. `cidr` matches `ip_address` against each value as an address or a CIDR range, and `not_cidr` matches when no value does. `gt`, `gte`, `lt` and `lte` compare one value as a version and only apply to `release` and `browser_version`.",
							Required:            true,
						}, customInboundFilterConditionOperators),
						"value": schema.ListAttribute{
							MarkdownDescription: "The values the field is compared to. The condition matches when any value matches. A version comparison takes one release with a version such as `1.2.0` or `myapp@1.2.0`.",
							CustomType:          supertypes.NewListTypeOf[string](ctx),
							Required:            true,
							Validators: []validator.List{
								listvalidator.SizeAtLeast(1),
							},
						},
					},
				},
			},
			"notes": schema.StringAttribute{
				MarkdownDescription: "Free-form notes about the filter, such as why it exists.",
				CustomType:          sentrytypes.TrimmedStringType{},
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *ProjectCustomInboundFilterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ProjectCustomInboundFilterResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body, diags := data.RequestBody(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.CreateProjectCustomInboundFilterWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		apiclient.CreateProjectCustomInboundFilterJSONRequestBody(body),
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("create", err))
		return
	} else if httpResp.StatusCode() != http.StatusCreated || httpResp.JSON201 == nil {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("create", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, data.Organization.ValueString(), data.Project.ValueString(), *httpResp.JSON201)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ProjectCustomInboundFilterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ProjectCustomInboundFilterResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	filterID, err := data.FilterId()
	if err != nil {
		resp.Diagnostics.AddError("Invalid resource ID", err.Error())
		return
	}

	httpResp, err := r.apiClient.GetProjectCustomInboundFilterWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		filterID,
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("read", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		resp.State.RemoveResource(ctx)
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("read", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, data.Organization.ValueString(), data.Project.ValueString(), *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ProjectCustomInboundFilterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ProjectCustomInboundFilterResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	filterID, err := data.FilterId()
	if err != nil {
		resp.Diagnostics.AddError("Invalid resource ID", err.Error())
		return
	}

	body, diags := data.RequestBody(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.UpdateProjectCustomInboundFilterWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		filterID,
		apiclient.UpdateProjectCustomInboundFilterJSONRequestBody(body),
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("update", err))
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("update", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, data.Organization.ValueString(), data.Project.ValueString(), *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ProjectCustomInboundFilterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ProjectCustomInboundFilterResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	filterID, err := data.FilterId()
	if err != nil {
		resp.Diagnostics.AddError("Invalid resource ID", err.Error())
		return
	}

	httpResp, err := r.apiClient.DeleteProjectCustomInboundFilterWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		filterID,
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("delete", err))
		return
	} else if httpResp.StatusCode() != http.StatusNoContent && httpResp.StatusCode() != http.StatusNotFound {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("delete", httpResp.StatusCode(), httpResp.Body))
		return
	}
}

func (r *ProjectCustomInboundFilterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	organization, project, _, err := resourceid.Split3Path(req.ID, "organization", "project-slug", "filter-id")
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewImportError(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), organization)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project"), project)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
