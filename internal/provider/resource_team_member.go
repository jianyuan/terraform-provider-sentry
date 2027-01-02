package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/go-sentry/v2/sentry"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	"github.com/jianyuan/terraform-provider-sentry/internal/resourceid"
	"github.com/samber/lo"
)

var errNotFound = errors.New("not found")

type TeamMemberResourceModel struct {
	Id            types.String `tfsdk:"id"`
	Organization  types.String `tfsdk:"organization"`
	MemberId      types.String `tfsdk:"member_id"`
	Team          types.String `tfsdk:"team"`
	Role          types.String `tfsdk:"role"`
	EffectiveRole types.String `tfsdk:"effective_role"`
}

func (data *TeamMemberResourceModel) Fill(organization string, team string, memberId string, role *string, effectiveRole *string) error {
	if id, err := resourceid.BuildPath3(organization, team, memberId); err != nil {
		return err
	} else {
		data.Id = types.StringValue(id)
	}
	data.Organization = types.StringValue(organization)
	data.MemberId = types.StringValue(memberId)
	data.Team = types.StringValue(team)
	data.Role = types.StringPointerValue(role)
	data.EffectiveRole = types.StringPointerValue(effectiveRole)

	return nil
}

var _ resource.Resource = &TeamMemberResource{}
var _ resource.ResourceWithConfigure = &TeamMemberResource{}
var _ resource.ResourceWithImportState = &TeamMemberResource{}

func NewTeamMemberResource() resource.Resource {
	return &TeamMemberResource{}
}

type TeamMemberResource struct {
	baseResource

	roleMu sync.Mutex
}

func (r *TeamMemberResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_member"
}

func (r *TeamMemberResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sentry Team Member resource.",

		Attributes: map[string]schema.Attribute{
			"id":           ResourceIdAttribute(),
			"organization": ResourceOrganizationAttribute(),
			"member_id": schema.StringAttribute{
				Description: "The ID of the member to add to the team.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"team": schema.StringAttribute{
				Description: "The slug of the team to add the member to.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"role": schema.StringAttribute{
				Description: "The role of the member in the team. When not set, resolve to the minimum team role given by this member's organization role.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("contributor", "admin"),
				},
			},
			"effective_role": schema.StringAttribute{
				Description: "The effective role of the member in the team. This represents the highest role, determined by comparing the lower role assigned by the member's organizational role with the role assigned by the member's team role.",
				Computed:    true,
			},
		},
	}
}

func hasOrgRoleOverwrite(orgRole *apiclient.OrganizationRoleListItem, orgRoleList []apiclient.OrganizationRoleListItem, teamRoleList []apiclient.TeamRoleListItem) bool {
	if orgRole == nil {
		return false
	}

	teamRoleIndex := slices.IndexFunc(teamRoleList, func(teamRole apiclient.TeamRoleListItem) bool {
		return teamRole.Id == orgRole.MinimumTeamRole
	})

	return teamRoleIndex > 0
}

// Adapted from https://github.com/getsentry/sentry/blob/23.12.1/static/app/components/teamRoleSelect.tsx#L30-L69
func (r *TeamMemberResource) getEffectiveTeamRole(ctx context.Context, organization string, memberId string, teamSlug string) (*string, error) {
	r.roleMu.Lock()
	defer r.roleMu.Unlock()

	orgHttpResp, err := r.apiClient.GetOrganizationWithResponse(ctx, organization)
	if err != nil {
		return nil, fmt.Errorf("unable to read organization %q, got error: %s", organization, err)
	} else if orgHttpResp.StatusCode() == http.StatusNotFound {
		return nil, fmt.Errorf("unable to read organization %q: %w", organization, errNotFound)
	} else if orgHttpResp.StatusCode() != http.StatusOK || orgHttpResp.JSON200 == nil {
		return nil, fmt.Errorf("unable to read organization %q, got status code: %d", organization, orgHttpResp.StatusCode())
	}
	org := orgHttpResp.JSON200

	memberHttpResp, err := r.apiClient.GetOrganizationMemberWithResponse(ctx, organization, memberId)
	if err != nil {
		return nil, fmt.Errorf("unable to read organization member (organization=%s, member_id=%s), got error: %s", organization, memberId, err)
	} else if memberHttpResp.StatusCode() == http.StatusNotFound {
		return nil, fmt.Errorf("unable to read organization member (organization=%s, member_id=%s): %w", organization, memberId, errNotFound)
	} else if memberHttpResp.StatusCode() != http.StatusOK || memberHttpResp.JSON200 == nil {
		return nil, fmt.Errorf("unable to read organization member (organization=%s, member_id=%s), got status code: %d", organization, memberId, memberHttpResp.StatusCode())
	}
	member := memberHttpResp.JSON200

	// Sentry lists every team the member is on, with a null role when none is set explicitly.
	memberTeamRole, ok := lo.Find(member.TeamRoles, func(teamRole apiclient.TeamRole) bool {
		return teamRole.TeamSlug == teamSlug
	})
	if !ok {
		return nil, fmt.Errorf("organization member is not on the team (organization=%s, team=%s, member_id=%s): %w", organization, teamSlug, memberId, errNotFound)
	}

	if memberOrgRole, ok := lo.Find(org.OrgRoleList, func(orgRole apiclient.OrganizationRoleListItem) bool {
		return orgRole.Id == member.OrgRole
	}); ok && hasOrgRoleOverwrite(&memberOrgRole, org.OrgRoleList, org.TeamRoleList) {
		if effectiveTeamRole, ok := lo.Find(org.TeamRoleList, func(teamRole apiclient.TeamRoleListItem) bool {
			return teamRole.Id == memberOrgRole.MinimumTeamRole
		}); ok {
			return &effectiveTeamRole.Id, nil
		}
	}

	if memberTeamRole.Role.IsSpecified() && !memberTeamRole.Role.IsNull() {
		if teamRole, ok := lo.Find(org.TeamRoleList, func(teamRole apiclient.TeamRoleListItem) bool {
			return teamRole.Id == memberTeamRole.Role.MustGet()
		}); ok {
			return &teamRole.Id, nil
		}
	}

	if len(member.TeamRoleList) == 0 {
		return nil, fmt.Errorf("unable to determine team role, got no team roles (organization=%s, member_id=%s)", organization, memberId)
	}

	return &member.TeamRoleList[0].Id, nil
}

func (r *TeamMemberResource) updateRole(ctx context.Context, organization string, memberId string, team string, role string) (*string, error) {
	r.roleMu.Lock()
	defer r.roleMu.Unlock()

	member, _, err := r.client.TeamMembers.Update(ctx, organization, memberId, team, &sentry.UpdateTeamMemberParams{
		TeamRole: sentry.String(role),
	})
	if err != nil {
		return nil, fmt.Errorf("unable to update team member role (organization=%s, team=%s, member_id=%s), got error: %s", organization, team, memberId, err)
	}

	if !sentry.BoolValue(member.IsActive) {
		return nil, fmt.Errorf("team member is not active")
	}

	return member.TeamRole, nil
}

func (r *TeamMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data TeamMemberResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, _, err := r.client.TeamMembers.Create(
		ctx,
		data.Organization.ValueString(),
		data.MemberId.ValueString(),
		data.Team.ValueString(),
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("create", err))
		return
	}

	// The member is on the team now, so save it before the steps below can fail. Otherwise Terraform loses track of it.
	if err := data.Fill(
		data.Organization.ValueString(),
		data.Team.ValueString(),
		data.MemberId.ValueString(),
		data.Role.ValueStringPointer(),
		nil,
	); err != nil {
		resp.Diagnostics.Append(diagutils.NewFillError(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !data.Role.IsNull() {
		_, err = r.updateRole(ctx, data.Organization.ValueString(), data.MemberId.ValueString(), data.Team.ValueString(), data.Role.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagutils.NewClientError("create", err))
			return
		}
	}

	effectiveRole, err := r.getEffectiveTeamRole(ctx, data.Organization.ValueString(), data.MemberId.ValueString(), data.Team.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("create", err))
		return
	}

	if err := data.Fill(
		data.Organization.ValueString(),
		data.Team.ValueString(),
		data.MemberId.ValueString(),
		data.Role.ValueStringPointer(),
		effectiveRole,
	); err != nil {
		resp.Diagnostics.Append(diagutils.NewFillError(err))
		return
	}

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *TeamMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data TeamMemberResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	effectiveRole, err := r.getEffectiveTeamRole(ctx, data.Organization.ValueString(), data.MemberId.ValueString(), data.Team.ValueString())
	if err != nil {
		if errors.Is(err, errNotFound) {
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.Append(diagutils.NewClientError("read", err))
		}
		return
	}

	if err := data.Fill(
		data.Organization.ValueString(),
		data.Team.ValueString(),
		data.MemberId.ValueString(),
		data.Role.ValueStringPointer(),
		effectiveRole,
	); err != nil {
		resp.Diagnostics.Append(diagutils.NewFillError(err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *TeamMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state TeamMemberResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Update the role if it has changed
	if !plan.Role.Equal(state.Role) {
		_, err := r.updateRole(ctx, plan.Organization.ValueString(), plan.MemberId.ValueString(), plan.Team.ValueString(), plan.Role.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagutils.NewClientError("update", err))
			return
		}

		effectiveRole, err := r.getEffectiveTeamRole(ctx, plan.Organization.ValueString(), plan.MemberId.ValueString(), plan.Team.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagutils.NewClientError("update", err))
			return
		}

		if err := plan.Fill(
			plan.Organization.ValueString(),
			plan.Team.ValueString(),
			plan.MemberId.ValueString(),
			plan.Role.ValueStringPointer(),
			effectiveRole,
		); err != nil {
			resp.Diagnostics.Append(diagutils.NewFillError(err))
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TeamMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data TeamMemberResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, apiResp, err := r.client.TeamMembers.Delete(
		ctx,
		data.Organization.ValueString(),
		data.MemberId.ValueString(),
		data.Team.ValueString(),
	)
	// The membership is already gone (e.g. the team was deleted or re-slugged
	// out-of-band), so treat a 404 as a successful delete.
	if apiResp != nil && apiResp.StatusCode == http.StatusNotFound {
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("delete", err))
		return
	}
}

func (r *TeamMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	organization, team, memberId, err := resourceid.Split3Path(req.ID, "organization", "team-slug", "member-id")
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewImportError(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(
		ctx, path.Root("organization"), organization,
	)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(
		ctx, path.Root("team"), team,
	)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(
		ctx, path.Root("member_id"), memberId,
	)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(
		ctx, path.Root("id"), req.ID,
	)...)
}
