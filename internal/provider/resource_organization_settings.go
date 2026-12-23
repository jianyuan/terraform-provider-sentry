package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwdiag"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwtypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	intresource "github.com/jianyuan/terraform-provider-sentry/internal/resource"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentrytypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/tfutils"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
	"github.com/samber/lo"
)

type OrganizationSettingsTrustedRelayModel struct {
	Name        sentrytypes.TrimmedString `tfsdk:"name"`
	PublicKey   types.String              `tfsdk:"public_key"`
	Description types.String              `tfsdk:"description"`
}

type OrganizationSettingsResourceModel struct {
	Id                         types.String                                                             `tfsdk:"id"`
	Organization               types.String                                                             `tfsdk:"organization"`
	IsEarlyAdopter             types.Bool                                                               `tfsdk:"is_early_adopter"`
	HideAiFeatures             types.Bool                                                               `tfsdk:"hide_ai_features"`
	DefaultRole                types.String                                                             `tfsdk:"default_role"`
	OpenMembership             types.Bool                                                               `tfsdk:"open_membership"`
	AllowMemberInvite          types.Bool                                                               `tfsdk:"allow_member_invite"`
	AllowMemberProjectCreation types.Bool                                                               `tfsdk:"allow_member_project_creation"`
	AllowJoinRequests          types.Bool                                                               `tfsdk:"allow_join_requests"`
	EventsMemberAdmin          types.Bool                                                               `tfsdk:"events_member_admin"`
	AlertsMemberWrite          types.Bool                                                               `tfsdk:"alerts_member_write"`
	AttachmentsRole            types.String                                                             `tfsdk:"attachments_role"`
	DebugFilesRole             types.String                                                             `tfsdk:"debug_files_role"`
	Require2fa                 types.Bool                                                               `tfsdk:"require_2fa"`
	AllowSharedIssues          types.Bool                                                               `tfsdk:"allow_shared_issues"`
	EnhancedPrivacy            types.Bool                                                               `tfsdk:"enhanced_privacy"`
	ScrapeJavascript           types.Bool                                                               `tfsdk:"scrape_javascript"`
	StoreCrashReports          types.Int64                                                              `tfsdk:"store_crash_reports"`
	AvatarType                 types.String                                                             `tfsdk:"avatar_type"`
	Avatar                     types.String                                                             `tfsdk:"avatar"`
	TrustedRelays              supertypes.SetNestedObjectValueOf[OrganizationSettingsTrustedRelayModel] `tfsdk:"trusted_relays"`
}

// Fill keeps the configured organization, which may be the internal ID, and avatar, which Sentry does not return.
func (m *OrganizationSettingsResourceModel) Fill(ctx context.Context, organization apiclient.Organization) (diags diag.Diagnostics) {
	m.Id = types.StringValue(organization.Slug)
	m.IsEarlyAdopter = types.BoolPointerValue(organization.IsEarlyAdopter)
	m.HideAiFeatures = types.BoolPointerValue(organization.HideAiFeatures)
	m.DefaultRole = types.StringPointerValue(organization.DefaultRole)
	m.OpenMembership = types.BoolPointerValue(organization.OpenMembership)
	m.AllowMemberInvite = types.BoolPointerValue(organization.AllowMemberInvite)
	m.AllowMemberProjectCreation = types.BoolPointerValue(organization.AllowMemberProjectCreation)
	m.AllowJoinRequests = types.BoolPointerValue(organization.AllowJoinRequests)
	m.EventsMemberAdmin = types.BoolPointerValue(organization.EventsMemberAdmin)
	m.AlertsMemberWrite = types.BoolPointerValue(organization.AlertsMemberWrite)
	m.AttachmentsRole = types.StringPointerValue(organization.AttachmentsRole)
	m.DebugFilesRole = types.StringPointerValue(organization.DebugFilesRole)
	m.Require2fa = types.BoolPointerValue(organization.Require2FA)
	m.AllowSharedIssues = types.BoolPointerValue(organization.AllowSharedIssues)
	m.EnhancedPrivacy = types.BoolPointerValue(organization.EnhancedPrivacy)
	m.ScrapeJavascript = types.BoolPointerValue(organization.ScrapeJavaScript)
	m.StoreCrashReports = types.Int64PointerValue(organization.StoreCrashReports)

	m.AvatarType = types.StringNull()
	if organization.Avatar != nil {
		m.AvatarType = types.StringPointerValue(organization.Avatar.AvatarType)
	}

	m.TrustedRelays = supertypes.NewSetNestedObjectValueOfValueSlice(ctx, lo.Map(lo.FromPtr(organization.TrustedRelays), func(relay apiclient.TrustedRelay, _ int) OrganizationSettingsTrustedRelayModel {
		return OrganizationSettingsTrustedRelayModel{
			Name:        sentrytypes.TrimmedStringValue(relay.Name),
			PublicKey:   types.StringValue(relay.PublicKey),
			Description: types.StringPointerValue(relay.Description),
		}
	}))
	return
}

// UpdateBody leaves out null settings, which Sentry then keeps unchanged.
func (m OrganizationSettingsResourceModel) UpdateBody(ctx context.Context) (body apiclient.UpdateOrganizationJSONRequestBody, diags diag.Diagnostics) {
	body = apiclient.UpdateOrganizationJSONRequestBody{
		IsEarlyAdopter:             m.IsEarlyAdopter.ValueBoolPointer(),
		HideAiFeatures:             m.HideAiFeatures.ValueBoolPointer(),
		DefaultRole:                m.DefaultRole.ValueStringPointer(),
		OpenMembership:             m.OpenMembership.ValueBoolPointer(),
		AllowMemberInvite:          m.AllowMemberInvite.ValueBoolPointer(),
		AllowMemberProjectCreation: m.AllowMemberProjectCreation.ValueBoolPointer(),
		AllowJoinRequests:          m.AllowJoinRequests.ValueBoolPointer(),
		EventsMemberAdmin:          m.EventsMemberAdmin.ValueBoolPointer(),
		AlertsMemberWrite:          m.AlertsMemberWrite.ValueBoolPointer(),
		AttachmentsRole:            m.AttachmentsRole.ValueStringPointer(),
		DebugFilesRole:             m.DebugFilesRole.ValueStringPointer(),
		Require2FA:                 m.Require2fa.ValueBoolPointer(),
		AllowSharedIssues:          m.AllowSharedIssues.ValueBoolPointer(),
		EnhancedPrivacy:            m.EnhancedPrivacy.ValueBoolPointer(),
		ScrapeJavaScript:           m.ScrapeJavascript.ValueBoolPointer(),
		StoreCrashReports:          m.StoreCrashReports.ValueInt64Pointer(),
		AvatarType:                 m.AvatarType.ValueStringPointer(),
		Avatar:                     m.Avatar.ValueStringPointer(),
	}

	if fwtypes.IsKnown(m.TrustedRelays) {
		relays := fwdiag.Merge(m.TrustedRelays.Get(ctx))(&diags)
		body.TrustedRelays = new(lo.Map(relays, func(relay *OrganizationSettingsTrustedRelayModel, _ int) apiclient.TrustedRelay {
			return apiclient.TrustedRelay{
				Name:        relay.Name.ValueString(),
				PublicKey:   relay.PublicKey.ValueString(),
				Description: relay.Description.ValueStringPointer(),
			}
		}))
	}
	return
}

var _ resource.Resource = &OrganizationSettingsResource{}
var _ resource.ResourceWithConfigure = &OrganizationSettingsResource{}
var _ resource.ResourceWithImportState = &OrganizationSettingsResource{}

func NewOrganizationSettingsResource() resource.Resource {
	return &OrganizationSettingsResource{}
}

type OrganizationSettingsResource struct {
	baseResource
}

func (r *OrganizationSettingsResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_settings"
}

func (r *OrganizationSettingsResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	boolSetting := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{
			MarkdownDescription: description,
			Optional:            true,
			Computed:            true,
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		}
	}
	roleSetting := func(description string) schema.StringAttribute {
		return tfutils.WithEnumStringAttribute(schema.StringAttribute{
			MarkdownDescription: description,
			Optional:            true,
			Computed:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}, []string{"member", "admin", "manager", "owner"})
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "Sentry Organization Settings resource. Manages the settings of an existing organization, which does not have to be managed by Terraform. Omitted attributes keep their current value in Sentry. Destroying the resource only removes it from the Terraform state: the organization and its settings stay unchanged. For data scrubbing settings, use `sentry_organization_data_scrubbing`.",

		Attributes: map[string]schema.Attribute{
			"id": ResourceIdAttribute(),
			"organization": schema.StringAttribute{
				MarkdownDescription: "The slug or internal ID of the organization.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"is_early_adopter":              boolSetting("Opt in to new features before they're released to the public."),
			"hide_ai_features":              boolSetting("Hide AI features from the organization."),
			"default_role":                  roleSetting("The default role new members will receive. Changing it requires a token with the `org:admin` scope."),
			"open_membership":               boolSetting("Allow organization members to freely join any team."),
			"allow_member_invite":           boolSetting("Allow members to invite other members."),
			"allow_member_project_creation": boolSetting("Allow members to create projects."),
			"allow_join_requests":           boolSetting("Allow users to request to join the organization."),
			"events_member_admin":           boolSetting("Allow members to delete events by granting them the `event:admin` scope."),
			"alerts_member_write":           boolSetting("Allow members to create, edit, and delete alert rules by granting them the `alerts:write` scope."),
			"attachments_role":              roleSetting("The role required to download event attachments, such as native crash reports or log files."),
			"debug_files_role":              roleSetting("The role required to download debug information files, ProGuard mappings and source maps."),
			"require_2fa":                   boolSetting("Require and enforce two-factor authentication for all members. Sentry only accepts `true` if the owner of the token uses two-factor authentication and the organization does not use single sign-on."),
			"allow_shared_issues":           boolSetting("Allow sharing of limited details on issues to anonymous users."),
			"enhanced_privacy":              boolSetting("Enable enhanced privacy controls to limit personally identifiable information (PII) as well as source code in things like notifications."),
			"scrape_javascript":             boolSetting("Allow Sentry to scrape missing JavaScript source context when possible."),
			"store_crash_reports": tfutils.WithEnumInt64Attribute(schema.Int64Attribute{
				MarkdownDescription: "How many native crash reports to store per issue. `0` disables storing and `-1` stores an unlimited number.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			}, []int64{0, 1, 5, 10, 20, 50, 100, -1}),
			"avatar_type": tfutils.WithEnumStringAttribute(schema.StringAttribute{
				MarkdownDescription: "The type of display picture for the organization.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			}, []string{"letter_avatar", "upload"}),
			"avatar": schema.StringAttribute{
				MarkdownDescription: "The image to upload as the organization avatar, in base64. Must be set together with `avatar_type`. Required if `avatar_type` is `upload` and the organization has no uploaded avatar yet. Sentry does not return the image, so changes made outside of Terraform are not detected.",
				Optional:            true,
				Validators: []validator.String{
					// Without avatar_type, Sentry switches it to upload, which would contradict the planned value.
					stringvalidator.AlsoRequires(path.MatchRoot("avatar_type")),
				},
			},
			"trusted_relays": schema.SetNestedAttribute{
				MarkdownDescription: "The local Relays registered for the organization. The set replaces all registered Relays. This feature is only available on the Business and Enterprise plans.",
				CustomType:          supertypes.NewSetNestedObjectTypeOf[OrganizationSettingsTrustedRelayModel](ctx),
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the Relay.",
							CustomType:          sentrytypes.TrimmedStringType{},
							Required:            true,
						},
						"public_key": schema.StringAttribute{
							MarkdownDescription: "The public key of the Relay.",
							Required:            true,
						},
						"description": schema.StringAttribute{
							MarkdownDescription: "The description of the Relay.",
							Optional:            true,
						},
					},
				},
			},
		},
	}
}

func (r *OrganizationSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Config, &resp.State, &resp.Diagnostics, "create")
}

func (r *OrganizationSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data OrganizationSettingsResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.GetOrganizationWithResponse(ctx, data.Organization.ValueString())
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

	resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OrganizationSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Config, &resp.State, &resp.Diagnostics, "update")
}

// Delete sends no request, because resetting settings such as require_2fa could weaken the security of the organization.
func (r *OrganizationSettingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
}

func (r *OrganizationSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	intresource.ImportState1PartPassthrough("organization")(ctx, req, resp)
}

// write is shared by Create and Update, because the organization already exists. It reads the configuration instead of
// the plan to tell configured settings from computed ones: only configured settings are sent.
func (r *OrganizationSettingsResource) write(ctx context.Context, config tfsdk.Config, state *tfsdk.State, diags *diag.Diagnostics, action string) {
	var data OrganizationSettingsResourceModel

	diags.Append(config.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}

	body := fwdiag.Merge(data.UpdateBody(ctx))(diags)
	if diags.HasError() {
		return
	}

	httpResp, err := r.apiClient.UpdateOrganizationWithResponse(ctx, data.Organization.ValueString(), body)
	if err != nil {
		diags.Append(diagutils.NewClientError(action, err))
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		diags.Append(diagutils.NewClientStatusError(action, httpResp.StatusCode(), httpResp.Body))
		return
	}

	if configured, got := data.DefaultRole.ValueString(), lo.FromPtr(httpResp.JSON200.DefaultRole); !data.DefaultRole.IsNull() && got != configured {
		diags.AddAttributeError(
			path.Root("default_role"),
			"Default role not changed",
			fmt.Sprintf("Sentry kept the default role %q instead of changing it to %q. Sentry ignores this setting if the token does not have the `org:admin` scope.", got, configured),
		)
		return
	}

	diags.Append(data.Fill(ctx, *httpResp.JSON200)...)
	if diags.HasError() {
		return
	}

	diags.Append(state.Set(ctx, &data)...)
}
