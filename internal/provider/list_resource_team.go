package provider

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentryclient"
)

var _ list.ListResource = &TeamListResource{}
var _ list.ListResourceWithConfigure = &TeamListResource{}
var _ list.ListResourceWithRawV6Schemas = &TeamListResource{}

func NewTeamListResource(sdkSchemas *sdkResourceSchemas) func() list.ListResource {
	return func() list.ListResource {
		return &TeamListResource{sdkSchemas: sdkSchemas}
	}
}

// TeamListResource lists the teams of an organization for the SDKv2
// `sentry_team` resource.
type TeamListResource struct {
	baseListResource

	sdkSchemas *sdkResourceSchemas
}

type TeamListResourceModel struct {
	Organization types.String `tfsdk:"organization"`
}

// TeamListResourceResultModel matches what the SDKv2 `sentry_team` resource
// stores after a read, except for the implicit SDKv2 "id" attribute, which is
// left null: Terraform would copy it into the configuration that
// `terraform query -generate-config-out` writes, where the SDK rejects it.
type TeamListResourceResultModel struct {
	Id           types.String `tfsdk:"id"`
	Organization types.String `tfsdk:"organization"`
	Name         types.String `tfsdk:"name"`
	Slug         types.String `tfsdk:"slug"`
	InternalId   types.String `tfsdk:"internal_id"`
	TeamId       types.String `tfsdk:"team_id"`
	HasAccess    types.Bool   `tfsdk:"has_access"`
	IsPending    types.Bool   `tfsdk:"is_pending"`
	IsMember     types.Bool   `tfsdk:"is_member"`
}

func (m *TeamListResourceResultModel) Fill(ctx context.Context, team apiclient.Team) (diags diag.Diagnostics) {
	m.Name = types.StringValue(team.Name)
	m.Slug = types.StringValue(team.Slug)
	m.InternalId = types.StringValue(team.Id)
	m.TeamId = types.StringValue(team.Id)
	m.HasAccess = types.BoolPointerValue(team.HasAccess)
	m.IsPending = types.BoolPointerValue(team.IsPending)
	m.IsMember = types.BoolPointerValue(team.IsMember)
	return
}

func (r *TeamListResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (r *TeamListResource) ListResourceConfigSchema(ctx context.Context, req list.ListResourceSchemaRequest, resp *list.ListResourceSchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists the active teams in an organization.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				MarkdownDescription: "The slug of the organization to list teams for.",
				Required:            true,
			},
		},
	}
}

func (r *TeamListResource) RawV6Schemas(ctx context.Context, req list.RawV6SchemaRequest, resp *list.RawV6SchemaResponse) {
	r.sdkSchemas.RawV6Schemas(ctx, "sentry_team", resp)
}

func (r *TeamListResource) List(ctx context.Context, req list.ListRequest, stream *list.ListResultsStream) {
	var config TeamListResourceModel
	if diags := req.Config.Get(ctx, &config); diags.HasError() {
		stream.Results = list.ListResultsStreamDiagnostics(diags)
		return
	}
	org := config.Organization.ValueString()

	stream.Results = func(push func(list.ListResult) bool) {
		var count int64
		params := &apiclient.ListOrganizationTeamsParams{}

		for {
			httpResp, err := r.apiClient.ListOrganizationTeamsWithResponse(ctx, org, params)
			if err != nil {
				push(listErrorResult(diagutils.NewClientError("list teams", err)))
				return
			} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
				push(listErrorResult(diagutils.NewClientStatusError("list teams", httpResp.StatusCode(), httpResp.Body)))
				return
			}

			for _, team := range *httpResp.JSON200 {
				if req.Limit > 0 && count >= req.Limit {
					return
				}
				count++

				if !push(r.listResult(ctx, req, org, team)) {
					return
				}
			}

			params.Cursor = sentryclient.ParseNextPaginationCursor(httpResp.HTTPResponse)
			if params.Cursor == nil {
				return
			}
		}
	}
}

func (r *TeamListResource) listResult(ctx context.Context, req list.ListRequest, org string, team apiclient.Team) list.ListResult {
	result := req.NewListResult(ctx)
	result.DisplayName = team.Name

	result.Diagnostics.Append(result.Identity.SetAttribute(ctx, path.Root("organization"), org)...)
	result.Diagnostics.Append(result.Identity.SetAttribute(ctx, path.Root("slug"), team.Slug)...)

	if req.IncludeResource {
		resourceData := TeamListResourceResultModel{
			Organization: types.StringValue(org),
		}
		result.Diagnostics.Append(resourceData.Fill(ctx, team)...)
		result.Diagnostics.Append(result.Resource.Set(ctx, &resourceData)...)
	}

	return result
}

func listErrorResult(d diag.Diagnostic) list.ListResult {
	return list.ListResult{Diagnostics: diag.Diagnostics{d}}
}
