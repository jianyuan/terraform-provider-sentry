package provider

import (
	"context"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/providerdata"
)

type baseListResource struct {
	apiClient *apiclient.ClientWithResponses
}

func (r *baseListResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	providerData := req.ProviderData.(*providerdata.ProviderData)

	r.apiClient = providerData.ApiClient
}

// sdkResourceSchemas reads resource and identity schemas from the upgraded
// SDKv2 provider server, so list resources for SDKv2 resources always match
// the resources they list.
type sdkResourceSchemas struct {
	server tfprotov6.ProviderServer

	once            sync.Once
	schemas         map[string]*tfprotov6.Schema
	identitySchemas map[string]*tfprotov6.ResourceIdentitySchema
	diags           diag.Diagnostics
}

func newSdkResourceSchemas(server tfprotov6.ProviderServer) *sdkResourceSchemas {
	return &sdkResourceSchemas{server: server}
}

func (s *sdkResourceSchemas) load(ctx context.Context) {
	schemaResp, err := s.server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		s.diags.AddError("Unable to read the SDK provider schema", err.Error())
		return
	}
	for _, d := range schemaResp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			s.diags.AddError(d.Summary, d.Detail)
		}
	}

	identityResp, err := s.server.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		s.diags.AddError("Unable to read the SDK provider identity schemas", err.Error())
		return
	}
	for _, d := range identityResp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			s.diags.AddError(d.Summary, d.Detail)
		}
	}

	s.schemas = schemaResp.ResourceSchemas
	s.identitySchemas = identityResp.IdentitySchemas
}

// RawV6Schemas fills resp with the schemas of the SDKv2 resource typeName.
func (s *sdkResourceSchemas) RawV6Schemas(ctx context.Context, typeName string, resp *list.RawV6SchemaResponse) {
	s.once.Do(func() { s.load(ctx) })
	if s.diags.HasError() {
		return
	}

	resp.ProtoV6Schema = s.schemas[typeName]
	resp.ProtoV6IdentitySchema = s.identitySchemas[typeName]
}
