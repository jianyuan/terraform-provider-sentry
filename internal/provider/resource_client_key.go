package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwdiag"
	"github.com/jianyuan/terraform-plugin-framework-utils/fwtypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	intresource "github.com/jianyuan/terraform-provider-sentry/internal/resource"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
	"github.com/samber/lo"
)

type ClientKeyResourceModel struct {
	Id                     types.String                                                               `tfsdk:"id"`
	Organization           types.String                                                               `tfsdk:"organization"`
	Project                types.String                                                               `tfsdk:"project"`
	ProjectId              types.String                                                               `tfsdk:"project_id"`
	Name                   types.String                                                               `tfsdk:"name"`
	RateLimitWindow        types.Int64                                                                `tfsdk:"rate_limit_window"`
	RateLimitCount         types.Int64                                                                `tfsdk:"rate_limit_count"`
	JavascriptLoaderScript supertypes.SingleNestedObjectValueOf[ClientKeyJavascriptLoaderScriptModel] `tfsdk:"javascript_loader_script"`
	Public                 types.String                                                               `tfsdk:"public"`
	Secret                 types.String                                                               `tfsdk:"secret"`
	Dsn                    types.Map                                                                  `tfsdk:"dsn"`
	DsnPublic              types.String                                                               `tfsdk:"dsn_public"`
	DsnSecret              types.String                                                               `tfsdk:"dsn_secret"`
	DsnCsp                 types.String                                                               `tfsdk:"dsn_csp"`
}

func (m *ClientKeyResourceModel) Fill(ctx context.Context, key apiclient.ProjectKey) (diags diag.Diagnostics) {
	m.Id = types.StringValue(key.Id)
	m.ProjectId = types.StringValue(key.ProjectId.String())
	m.Name = types.StringValue(key.Name)

	if v, err := key.RateLimit.Get(); err == nil {
		m.RateLimitWindow = types.Int64Value(v.Window)
		m.RateLimitCount = types.Int64Value(v.Count)

	} else {
		m.RateLimitWindow = types.Int64Null()
		m.RateLimitCount = types.Int64Null()
	}

	var javascriptLoaderScript ClientKeyJavascriptLoaderScriptModel
	diags.Append(javascriptLoaderScript.Fill(ctx, key)...)
	if diags.HasError() {
		return
	}

	m.JavascriptLoaderScript = supertypes.NewSingleNestedObjectValueOfNull[ClientKeyJavascriptLoaderScriptModel](ctx)
	diags.Append(m.JavascriptLoaderScript.Set(ctx, &javascriptLoaderScript)...)
	if diags.HasError() {
		return
	}

	m.Public = types.StringValue(key.Public)
	m.Secret = types.StringValue(key.Secret)

	m.Dsn = types.MapValueMust(types.StringType, lo.MapValues(key.Dsn, func(v string, _ string) attr.Value {
		return types.StringValue(v)
	}))

	if v, ok := key.Dsn["public"]; ok {
		m.DsnPublic = types.StringValue(v)
	} else {
		m.DsnPublic = types.StringNull()
	}

	if v, ok := key.Dsn["secret"]; ok {
		m.DsnSecret = types.StringValue(v)
	} else {
		m.DsnSecret = types.StringNull()
	}

	if v, ok := key.Dsn["csp"]; ok {
		m.DsnCsp = types.StringValue(v)
	} else {
		m.DsnCsp = types.StringNull()
	}

	return
}

var _ resource.Resource = &ClientKeyResource{}
var _ resource.ResourceWithConfigure = &ClientKeyResource{}
var _ resource.ResourceWithConfigValidators = &ClientKeyResource{}
var _ resource.ResourceWithImportState = &ClientKeyResource{}

func NewClientKeyResource() resource.Resource {
	return &ClientKeyResource{}
}

type ClientKeyResource struct {
	baseResource
}

func (r *ClientKeyResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_key"
}

func (d *ClientKeyResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.RequiredTogether(
			path.MatchRoot("rate_limit_window"),
			path.MatchRoot("rate_limit_count"),
		),
		resourcevalidator.RequiredTogether(
			path.MatchRoot("javascript_loader_script").AtName("performance_monitoring_enabled"),
			path.MatchRoot("javascript_loader_script").AtName("session_replay_enabled"),
			path.MatchRoot("javascript_loader_script").AtName("debug_enabled"),
		),
	}
}

func (r *ClientKeyResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Return a client key bound to a project.",
		Attributes: map[string]schema.Attribute{
			"id":           ResourceIdAttribute(),
			"organization": ResourceOrganizationAttribute(),
			"project":      ResourceProjectAttribute(),
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the client key.",
				Required:            true,
			},
			"rate_limit_window": schema.Int64Attribute{
				MarkdownDescription: "Length of time in seconds that will be considered when checking the rate limit. Requires a Sentry plan that supports per-key rate limits.",
				Optional:            true,
				Computed:            true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"rate_limit_count": schema.Int64Attribute{
				MarkdownDescription: "Number of events that can be reported within the rate limit window. Requires a Sentry plan that supports per-key rate limits.",
				Optional:            true,
				Computed:            true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"javascript_loader_script": schema.SingleNestedAttribute{
				MarkdownDescription: "The JavaScript loader script configuration.",
				Optional:            true,
				Computed:            true,
				CustomType:          supertypes.NewSingleNestedObjectTypeOf[ClientKeyJavascriptLoaderScriptModel](ctx),
				Attributes: map[string]schema.Attribute{
					"browser_sdk_version": schema.StringAttribute{
						MarkdownDescription: "The version of the browser SDK to load.",
						Optional:            true,
						Computed:            true,
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.UseStateForUnknown(),
						},
					},
					"performance_monitoring_enabled": schema.BoolAttribute{
						MarkdownDescription: "Whether performance monitoring is enabled for this key.",
						Optional:            true,
						Computed:            true,
						PlanModifiers: []planmodifier.Bool{
							boolplanmodifier.UseStateForUnknown(),
						},
					},
					"session_replay_enabled": schema.BoolAttribute{
						MarkdownDescription: "Whether session replay is enabled for this key.",
						Optional:            true,
						Computed:            true,
						PlanModifiers: []planmodifier.Bool{
							boolplanmodifier.UseStateForUnknown(),
						},
					},
					"debug_enabled": schema.BoolAttribute{
						MarkdownDescription: "Whether debug bundles & logging are enabled for this key.",
						Optional:            true,
						Computed:            true,
						PlanModifiers: []planmodifier.Bool{
							boolplanmodifier.UseStateForUnknown(),
						},
					},
				},
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				MarkdownDescription: "The ID of the project that the key belongs to.",
				Computed:            true,
			},
			"public": schema.StringAttribute{
				MarkdownDescription: "The public key.",
				Computed:            true,
			},
			"secret": schema.StringAttribute{
				MarkdownDescription: "The secret key.",
				Computed:            true,
				Sensitive:           true,
			},
			"dsn": schema.MapAttribute{
				MarkdownDescription: "This is a map of DSN values. The keys include `public`, `secret`, `csp`, `security`, `minidump`, `nel`, `unreal`, `cdn`, and `crons`.",
				ElementType:         types.StringType,
				Computed:            true,
				Sensitive:           true,
			},
			"dsn_public": schema.StringAttribute{
				MarkdownDescription: "The DSN tells the SDK where to send the events to. **Deprecated** Use `dsn[\"public\"]` instead.",
				DeprecationMessage:  "This field is deprecated and will be removed in a future version. Use `dsn[\"public\"]` instead.",
				Computed:            true,
			},
			"dsn_secret": schema.StringAttribute{
				MarkdownDescription: "Deprecated DSN includes a secret which is no longer required by newer SDK versions. If you are unsure which to use, follow installation instructions for your language. **Deprecated** Use `dsn[\"secret\"] instead.",
				DeprecationMessage:  "This field is deprecated and will be removed in a future version. Use `dsn[\"secret\"]` instead.",
				Computed:            true,
				Sensitive:           true,
			},
			"dsn_csp": schema.StringAttribute{
				MarkdownDescription: "Security header endpoint for features like CSP and Expect-CT reports. **Deprecated** Use `dsn[\"csp\"]` instead.",
				DeprecationMessage:  "This field is deprecated and will be removed in a future version. Use `dsn[\"csp\"]` instead.",
				Computed:            true,
			},
		},
	}
}

func (r *ClientKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ClientKeyResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := apiclient.CreateProjectClientKeyJSONRequestBody{
		Name: data.Name.ValueString(),
	}

	if !data.RateLimitWindow.IsUnknown() || !data.RateLimitCount.IsUnknown() {
		body.RateLimit = &struct {
			Count  int64 `json:"count"`
			Window int64 `json:"window"`
		}{
			Count:  data.RateLimitCount.ValueInt64(),
			Window: data.RateLimitWindow.ValueInt64(),
		}
	}

	// Sentry ignores the JavaScript loader script options on create and gives the key the
	// project defaults instead, so they are applied with an update once the key exists.
	var loaderScriptBody apiclient.UpdateProjectClientKeyJSONRequestBody
	var loaderScriptConfigured bool
	if fwtypes.IsKnown(data.JavascriptLoaderScript) {
		javascriptLoaderScript := fwdiag.Merge(data.JavascriptLoaderScript.Get(ctx))(&resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}

		loaderScriptBody, loaderScriptConfigured = newClientKeyJavascriptLoaderScriptUpdate(*javascriptLoaderScript)
	}

	if body.RateLimit != nil {
		resp.Diagnostics.Append(r.checkRateLimitsAvailable(ctx, data.Organization.ValueString(), data.Project.ValueString())...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	httpResp, err := r.apiClient.CreateProjectClientKeyWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		body,
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("create", err))
		return
	} else if httpResp.StatusCode() != http.StatusCreated {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("create", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON201)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Save the key to the state as soon as it exists, so that a failure below leaves it
	// tracked (and tainted) instead of orphaned in Sentry.
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if loaderScriptConfigured {
		httpRespUpdate, err := r.apiClient.UpdateProjectClientKeyWithResponse(
			ctx,
			data.Organization.ValueString(),
			data.Project.ValueString(),
			data.Id.ValueString(),
			loaderScriptBody,
		)
		if err != nil {
			resp.Diagnostics.Append(diagutils.NewClientError("update", err))
			return
		} else if httpRespUpdate.StatusCode() != http.StatusOK || httpRespUpdate.JSON200 == nil {
			resp.Diagnostics.Append(diagutils.NewClientStatusError("update", httpRespUpdate.StatusCode(), httpRespUpdate.Body))
			return
		}

		resp.Diagnostics.Append(data.Fill(ctx, *httpRespUpdate.JSON200)...)
		if resp.Diagnostics.HasError() {
			return
		}

		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	if body.RateLimit != nil && data.RateLimitCount.IsNull() {
		resp.Diagnostics.Append(newRateLimitNotAppliedError())
	}
}

func (r *ClientKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ClientKeyResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.GetProjectClientKeyWithResponse(
		ctx,
		data.Organization.ValueString(),
		data.Project.ValueString(),
		data.Id.ValueString(),
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("read", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		resp.State.RemoveResource(ctx)
		return
	} else if httpResp.StatusCode() != http.StatusOK {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("read", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(data.Fill(ctx, *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ClientKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ClientKeyResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := apiclient.UpdateProjectClientKeyJSONRequestBody{
		Name: plan.Name.ValueStringPointer(),
	}

	if !plan.RateLimitWindow.Equal(state.RateLimitWindow) || !plan.RateLimitCount.Equal(state.RateLimitCount) {
		body.RateLimit = &struct {
			Count  int64 `json:"count"`
			Window int64 `json:"window"`
		}{
			Count:  plan.RateLimitCount.ValueInt64(),
			Window: plan.RateLimitWindow.ValueInt64(),
		}
	}

	if !plan.JavascriptLoaderScript.Equal(state.JavascriptLoaderScript) {
		javascriptLoaderScript := fwdiag.Merge(plan.JavascriptLoaderScript.Get(ctx))(&resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}

		// NOTE: Both `BrowserSdkVersion` and `DynamicSdkLoaderOptions` must be set together.
		body.BrowserSdkVersion = javascriptLoaderScript.BrowserSdkVersion.ValueStringPointer()
		body.DynamicSdkLoaderOptions = &struct {
			HasDebug       *bool `json:"hasDebug,omitempty"`
			HasPerformance *bool `json:"hasPerformance,omitempty"`
			HasReplay      *bool `json:"hasReplay,omitempty"`
		}{
			HasReplay:      javascriptLoaderScript.SessionReplayEnabled.ValueBoolPointer(),
			HasDebug:       javascriptLoaderScript.DebugEnabled.ValueBoolPointer(),
			HasPerformance: javascriptLoaderScript.PerformanceMonitoringEnabled.ValueBoolPointer(),
		}
	}

	if body.RateLimit != nil {
		resp.Diagnostics.Append(r.checkRateLimitsAvailable(ctx, plan.Organization.ValueString(), plan.Project.ValueString())...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	httpResp, err := r.apiClient.UpdateProjectClientKeyWithResponse(
		ctx,
		plan.Organization.ValueString(),
		plan.Project.ValueString(),
		plan.Id.ValueString(),
		body,
	)
	if err != nil {
		resp.Diagnostics.Append(diagutils.NewClientError("update", err))
		return
	} else if httpResp.StatusCode() == http.StatusNotFound {
		resp.Diagnostics.Append(diagutils.NewNotFoundError("client key"))
		resp.State.RemoveResource(ctx)
		return
	} else if httpResp.StatusCode() != http.StatusOK {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("update", httpResp.StatusCode(), httpResp.Body))
		return
	}

	resp.Diagnostics.Append(plan.Fill(ctx, *httpResp.JSON200)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)

	if body.RateLimit != nil && plan.RateLimitCount.IsNull() {
		resp.Diagnostics.Append(newRateLimitNotAppliedError())
	}
}

func (r *ClientKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ClientKeyResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.apiClient.DeleteProjectClientKeyWithResponse(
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
	} else if httpResp.StatusCode() != http.StatusNoContent {
		resp.Diagnostics.Append(diagutils.NewClientStatusError("delete", httpResp.StatusCode(), httpResp.Body))
		return
	}
}

// newClientKeyJavascriptLoaderScriptUpdate returns the update request that applies the
// configured JavaScript loader script options, and whether any of them are configured. Options
// that are not configured are left out, so Sentry keeps its values for them.
func newClientKeyJavascriptLoaderScriptUpdate(m ClientKeyJavascriptLoaderScriptModel) (body apiclient.UpdateProjectClientKeyJSONRequestBody, ok bool) {
	if fwtypes.IsKnown(m.BrowserSdkVersion) {
		body.BrowserSdkVersion = m.BrowserSdkVersion.ValueStringPointer()
		ok = true
	}

	if fwtypes.IsKnown(m.SessionReplayEnabled) &&
		fwtypes.IsKnown(m.PerformanceMonitoringEnabled) &&
		fwtypes.IsKnown(m.DebugEnabled) {
		body.DynamicSdkLoaderOptions = &struct {
			HasDebug       *bool `json:"hasDebug,omitempty"`
			HasPerformance *bool `json:"hasPerformance,omitempty"`
			HasReplay      *bool `json:"hasReplay,omitempty"`
		}{
			HasReplay:      m.SessionReplayEnabled.ValueBoolPointer(),
			HasDebug:       m.DebugEnabled.ValueBoolPointer(),
			HasPerformance: m.PerformanceMonitoringEnabled.ValueBoolPointer(),
		}
		ok = true
	}

	return
}

// NOTE: Sentry silently ignores client key rate limits on projects without this feature.
const clientKeyRateLimitsFeature = "rate-limits"

func (r *ClientKeyResource) checkRateLimitsAvailable(ctx context.Context, organization string, project string) (diags diag.Diagnostics) {
	httpResp, err := r.apiClient.GetOrganizationProjectWithResponse(ctx, organization, project)
	if err != nil {
		diags.Append(diagutils.NewClientError("read project", err))
		return
	} else if httpResp.StatusCode() != http.StatusOK {
		diags.Append(diagutils.NewClientStatusError("read project", httpResp.StatusCode(), httpResp.Body))
		return
	} else if httpResp.JSON200 == nil {
		diags.Append(diagutils.NewClientError("read project", diagutils.ErrEmptyResponse))
		return
	}

	if !slices.Contains(httpResp.JSON200.Features, clientKeyRateLimitsFeature) {
		diags.AddAttributeError(
			path.Root("rate_limit_count"),
			"Rate limits are not available",
			fmt.Sprintf("The project %q does not have the %q feature enabled, so Sentry would ignore `rate_limit_window` and `rate_limit_count`. "+
				"Per-key rate limits depend on your Sentry plan. Remove these attributes or upgrade your plan.", project, clientKeyRateLimitsFeature),
		)
	}
	return
}

func newRateLimitNotAppliedError() diag.Diagnostic {
	return diag.NewAttributeErrorDiagnostic(
		path.Root("rate_limit_count"),
		"Rate limit was not applied",
		fmt.Sprintf("Sentry accepted the request but did not apply `rate_limit_window` and `rate_limit_count` to the client key. "+
			"This happens when the project does not have the %q feature enabled, which depends on your Sentry plan. "+
			"Remove these attributes or upgrade your plan.", clientKeyRateLimitsFeature),
	)
}

func (r *ClientKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	intresource.ImportState3PartPath("organization", "project", "id")(ctx, req, resp)
}
