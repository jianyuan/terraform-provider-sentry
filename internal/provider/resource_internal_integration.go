package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwtypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	intresource "github.com/jianyuan/terraform-provider-sentry/internal/resource"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
	"github.com/samber/lo"
)

// internalIntegrationMaxNameLength is the longest name Sentry accepts: the slug is the name plus
// "-" and 6 characters of a UUID, and must fit in 64 characters (SentryAppParser.validate_name).
const internalIntegrationMaxNameLength = 64 - 6 - 1

// internalIntegrationStatus is the status Sentry gives an internal integration.
const internalIntegrationStatus = "internal"

// sentryMaskedValue is what Sentry returns in place of a secret it won't show (MASKED_VALUE in
// src/sentry/sentry_apps/api/serializers/sentry_app.py).
const sentryMaskedValue = "**********"
const internalIntegrationAuthNote = "Sentry only lets a user create an internal integration, so the provider must use a user's token, " +
	"such as a personal auth token with the `org:write` scope. An org auth token or an internal integration token can't create one. " +
	"The endpoint that creates an internal integration isn't in Sentry's public API, so Sentry may change it without notice."

func newInternalIntegrationStatusError(action string, status int, body []byte) diag.ErrorDiagnostic {
	if status == http.StatusForbidden || status == http.StatusUnauthorized {
		return diag.NewErrorDiagnostic(
			"Not allowed to manage internal integrations",
			fmt.Sprintf(
				"Unable to %s the internal integration, got status %d: %s\n\n%s",
				action, status, string(body), internalIntegrationAuthNote,
			),
		)
	}
	if status >= 200 && status < 300 {
		// The body of an unexpected success response can hold the client secret, so leave it out.
		return diag.NewErrorDiagnostic("Client error", fmt.Sprintf("Unable to %s, got status %d with an unexpected response", action, status))
	}
	return diagutils.NewClientStatusError(action, status, body)
}

type InternalIntegrationResourceModel struct {
	Id           types.String                  `tfsdk:"id"`
	Organization types.String                  `tfsdk:"organization"`
	Name         types.String                  `tfsdk:"name"`
	Author       types.String                  `tfsdk:"author"`
	WebhookUrl   types.String                  `tfsdk:"webhook_url"`
	IsAlertable  types.Bool                    `tfsdk:"is_alertable"`
	Scopes       supertypes.SetValueOf[string] `tfsdk:"scopes"`
	Events       supertypes.SetValueOf[string] `tfsdk:"events"`
	Slug         types.String                  `tfsdk:"slug"`
	Uuid         types.String                  `tfsdk:"uuid"`
	ClientId     types.String                  `tfsdk:"client_id"`
	ClientSecret types.String                  `tfsdk:"client_secret"`
}

// Fill sets every attribute except organization and client_secret. Sentry masks the secret
// except just after the integration is created, so the value saved on create stays in state.
func (m *InternalIntegrationResourceModel) Fill(ctx context.Context, data apiclient.SentryApp) (diags diag.Diagnostics) {
	if data.Status != internalIntegrationStatus {
		diags.AddError(
			"Not an internal integration",
			fmt.Sprintf("The custom integration %q has status %q, not %q.", data.Slug, data.Status, internalIntegrationStatus),
		)
		return
	}

	m.Id = types.StringValue(data.Slug)
	m.Name = types.StringValue(data.Name)
	if v, err := data.Author.Get(); err == nil {
		m.Author = types.StringValue(v)
	} else {
		m.Author = types.StringNull()
	}
	// Sentry stores a cleared webhook URL as an empty string.
	if v, err := data.WebhookUrl.Get(); err == nil && v != "" {
		m.WebhookUrl = types.StringValue(v)
	} else {
		m.WebhookUrl = types.StringNull()
	}
	m.IsAlertable = types.BoolValue(data.IsAlertable)
	m.Scopes = supertypes.NewSetValueOfSlice(ctx, data.Scopes)
	// Sentry stores a resource subscription as every event it expands to (webhookEvents), and
	// reports the resources those events belong to in events, which is what the config holds.
	m.Events = supertypes.NewSetValueOfSlice(ctx, data.Events)
	m.Slug = types.StringValue(data.Slug)
	m.Uuid = types.StringValue(data.Uuid)
	m.ClientId = types.StringPointerValue(data.ClientId)

	return
}

// requestFields returns the arguments that create and update both send.
func (m *InternalIntegrationResourceModel) requestFields(ctx context.Context) (author *string, webhookUrl string, scopes []string, events []string, diags diag.Diagnostics) {
	if fwtypes.IsKnown(m.Author) {
		author = m.Author.ValueStringPointer()
	}
	// An empty string clears the webhook URL.
	webhookUrl = m.WebhookUrl.ValueString()

	scopes, d := m.Scopes.Get(ctx)
	diags.Append(d...)
	events, d = m.Events.Get(ctx)
	diags.Append(d...)

	// Always send the lists, so that removing every item clears them in Sentry.
	if scopes == nil {
		scopes = []string{}
	}
	if events == nil {
		events = []string{}
	}
	return
}

var _ resource.Resource = &InternalIntegrationResource{}
var _ resource.ResourceWithConfigure = &InternalIntegrationResource{}
var _ resource.ResourceWithImportState = &InternalIntegrationResource{}

func NewInternalIntegrationResource() resource.Resource {
	return &InternalIntegrationResource{}
}

type InternalIntegrationResource struct {
	baseResource
}

func (r *InternalIntegrationResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_internal_integration"
}

func (r *InternalIntegrationResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sentry Internal Integration. Creates an internal integration in one organization, for example to receive webhooks for issues and alerts. " +
			"Sentry installs an internal integration in its organization when it creates it. " +
			"The client secret, which signs every webhook, is only returned when the integration is created. It is stored in the Terraform state, so treat the state as sensitive. " +
			"It can't be recovered on import, so `client_secret` is null after an import.\n\n" +
			"~> " + internalIntegrationAuthNote,

		Attributes: map[string]schema.Attribute{
			"id": ResourceIdAttribute(),
			"organization": schema.StringAttribute{
				MarkdownDescription: "The slug of the organization the integration belongs to.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: fmt.Sprintf("The name of the integration, up to %d characters. Renaming the integration keeps its slug.", internalIntegrationMaxNameLength),
				Required:            true,
				Validators: []validator.String{
					stringvalidator.UTF8LengthBetween(1, internalIntegrationMaxNameLength),
				},
			},
			"author": schema.StringAttribute{
				MarkdownDescription: "The author shown for the integration. Sentry uses the organization's name if it isn't set.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"webhook_url": schema.StringAttribute{
				MarkdownDescription: "The URL that Sentry sends webhooks to. Sentry requires it when `events` is set or `is_alertable` is true.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 512),
				},
			},
			"is_alertable": schema.BoolAttribute{
				MarkdownDescription: "Whether alert rules can send notifications to the integration. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"scopes": schema.SetAttribute{
				MarkdownDescription: "The API scopes the integration's tokens get, such as `event:read`. Sentry only grants scopes that the provider's own token has. " +
					"Subscribing to `issue` or `error` events needs `event:read`.",
				CustomType: supertypes.NewSetTypeOf[string](ctx),
				Optional:   true,
				Computed:   true,
				Default:    setdefault.StaticValue(supertypes.NewSetValueOfSlice(ctx, []string{}).SetValue),
			},
			"events": schema.SetAttribute{
				MarkdownDescription: "The resources whose webhooks the integration subscribes to, such as `issue`, `error` or `comment`. Sentry sends every event of a subscribed resource, for example `issue.created` and `issue.resolved` for `issue`.",
				CustomType:          supertypes.NewSetTypeOf[string](ctx),
				Optional:            true,
				Computed:            true,
				Default:             setdefault.StaticValue(supertypes.NewSetValueOfSlice(ctx, []string{}).SetValue),
				Validators: []validator.Set{
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(
						regexp.MustCompile(`^[a-z_]+$`),
						"must be a resource name, such as `issue`, not a single event such as `issue.resolved`",
					)),
				},
			},
			"slug": schema.StringAttribute{
				MarkdownDescription: "The slug of the integration, which Sentry sets from the name when it creates the integration and never changes.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"uuid": schema.StringAttribute{
				MarkdownDescription: "The UUID of the integration.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"client_id": schema.StringAttribute{
				MarkdownDescription: "The integration's OAuth client ID.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"client_secret": schema.StringAttribute{
				MarkdownDescription: "The integration's client secret, which Sentry uses to sign every webhook. Only set when Terraform creates the integration; null after an import.",
				Computed:            true,
				Sensitive:           true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *InternalIntegrationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data InternalIntegrationResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	author, webhookUrl, scopes, events, diags := data.requestFields(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := apiclient.CreateSentryAppJSONRequestBody{
		Organization: data.Organization.ValueString(),
		Name:         data.Name.ValueString(),
		Author:       author,
		IsInternal:   lo.ToPtr(true),
		// Sentry ignores verifyInstall for internal integrations, but rejects a create without it.
		VerifyInstall: lo.ToPtr(false),
		IsAlertable:   data.IsAlertable.ValueBoolPointer(),
		Scopes:        &scopes,
		Events:        &events,
	}
	if webhookUrl != "" {
		body.WebhookUrl = &webhookUrl
	}

	httpResp, err := r.apiClient.CreateSentryAppWithResponse(ctx, body)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("create", err))
		return
	} else if httpResp.StatusCode() != http.StatusCreated || httpResp.JSON201 == nil {
		resp.Diagnostics.Append(newInternalIntegrationStatusError("create", httpResp.StatusCode(), httpResp.Body))
		return
	}

	app := *httpResp.JSON201
	resp.Diagnostics.Append(data.Fill(ctx, app)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The create response leaves out the client ID and secret, because Sentry serializes it without
	// the requesting user. A read within 5 minutes of creation returns both to an owner with
	// `org:write`, so read the integration back and fill from that.
	var secret string
	getResp, err := r.apiClient.GetSentryAppWithResponse(ctx, app.Slug)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("read", err))
	} else if getResp.StatusCode() != http.StatusOK || getResp.JSON200 == nil {
		resp.Diagnostics.Append(newInternalIntegrationStatusError("read", getResp.StatusCode(), getResp.Body))
	} else {
		resp.Diagnostics.Append(data.Fill(ctx, *getResp.JSON200)...)
		secret, _ = getResp.JSON200.ClientSecret.Get()
	}

	// Save the integration even if Sentry withheld its secret, so that it is deleted on destroy.
	data.ClientSecret = types.StringNull()
	if secret != "" && secret != sentryMaskedValue {
		data.ClientSecret = types.StringValue(secret)
	} else if !resp.Diagnostics.HasError() {
		resp.Diagnostics.AddError(
			"Client error",
			"Sentry created the internal integration but did not return its client secret. "+
				"Sentry only shows it to a member with `org:write` whose token has every scope the integration requests.",
		)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *InternalIntegrationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data InternalIntegrationResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.GetSentryAppWithResponse(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("read", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		resp.State.RemoveResource(ctx)
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		resp.Diagnostics.Append(newInternalIntegrationStatusError("read", httpResp.StatusCode(), httpResp.Body))
		return
	}

	// The endpoint isn't scoped to an organization, and a wrong one in state would replace the integration.
	// Sentry only returns the owner to its members. Without it an import, which has no UUID yet, can't be checked.
	owner := httpResp.JSON200.Owner
	if owner == nil && data.Uuid.IsNull() {
		resp.Diagnostics.AddError(
			"Unable to verify organization",
			fmt.Sprintf(
				"Sentry did not return the organization that owns the integration %q. Import it with the token of a user who is a member of organization %q.",
				data.Id.ValueString(), data.Organization.ValueString(),
			),
		)
		return
	}
	if owner != nil && owner.Slug != data.Organization.ValueString() {
		resp.Diagnostics.AddError(
			"Wrong organization",
			fmt.Sprintf("The internal integration %q belongs to organization %q, not %q.", data.Id.ValueString(), owner.Slug, data.Organization.ValueString()),
		)
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *InternalIntegrationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state InternalIntegrationResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	author, webhookUrl, scopes, events, diags := data.requestFields(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.UpdateSentryAppWithResponse(
		ctx,
		state.Id.ValueString(),
		apiclient.UpdateSentryAppJSONRequestBody{
			Name:        data.Name.ValueString(),
			Author:      author,
			WebhookUrl:  &webhookUrl,
			IsAlertable: data.IsAlertable.ValueBoolPointer(),
			Scopes:      &scopes,
			Events:      &events,
		},
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("update", err))
		return
	} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
		resp.Diagnostics.Append(newInternalIntegrationStatusError("update", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ClientSecret = state.ClientSecret

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *InternalIntegrationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data InternalIntegrationResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.DeleteSentryAppWithResponse(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("delete", err))
		return
	} else if httpResp.StatusCode() != http.StatusNoContent && httpResp.StatusCode() != http.StatusNotFound {
		resp.Diagnostics.Append(newInternalIntegrationStatusError("delete", httpResp.StatusCode(), httpResp.Body))
		return
	}
}

func (r *InternalIntegrationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	intresource.ImportState2PartPath("organization", "id")(ctx, req, resp)
}
