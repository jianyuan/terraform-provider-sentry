package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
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
				push(listErrorResult(fmt.Sprintf("Unable to list teams, got error: %s", err)))
				return
			} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
				push(listErrorResult(fmt.Sprintf("Unable to list teams, got status code %d: %s", httpResp.StatusCode(), string(httpResp.Body))))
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
		// Match what the SDKv2 resource stores after a read, except for the
		// implicit SDKv2 "id" attribute: Terraform would copy it into the
		// configuration that `terraform query -generate-config-out` writes,
		// where the SDK rejects it. Import uses the identity instead.
		for name, value := range map[string]any{
			"organization": org,
			"name":         team.Name,
			"slug":         team.Slug,
			"internal_id":  team.Id,
			"team_id":      team.Id,
			"has_access":   types.BoolPointerValue(team.HasAccess),
			"is_pending":   types.BoolPointerValue(team.IsPending),
			"is_member":    types.BoolPointerValue(team.IsMember),
		} {
			result.Diagnostics.Append(result.Resource.SetAttribute(ctx, path.Root(name), value)...)
		}
	}

	return result
}

func listErrorResult(detail string) list.ListResult {
	return list.ListResult{
		Diagnostics: diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", detail)},
	}
}
