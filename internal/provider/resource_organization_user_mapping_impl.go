package provider

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/diagutils"
	"github.com/jianyuan/terraform-provider-sentry/internal/resourceid"
	"github.com/jianyuan/terraform-provider-sentry/internal/sentryclient"
	supertypes "github.com/orange-cloudavenue/terraform-plugin-framework-supertypes"
	"github.com/samber/lo"
)

func (r *OrganizationUserMappingResource) getCreateJSONRequestBody(ctx context.Context, data OrganizationUserMappingResourceModel) (*apiclient.CreateOrganizationExternalUserJSONRequestBody, diag.Diagnostics) {
	return &apiclient.CreateOrganizationExternalUserJSONRequestBody{
		UserId:        int(data.UserId.ValueInt64()),
		ExternalName:  data.ExternalName.ValueString(),
		Provider:      data.ExternalProvider.ValueString(),
		IntegrationId: int(data.IntegrationId.ValueInt64()),
		ExternalId:    data.ExternalId.ValueString(),
	}, nil
}

func (r *OrganizationUserMappingResource) getUpdateJSONRequestBody(ctx context.Context, data OrganizationUserMappingResourceModel) (*apiclient.UpdateOrganizationExternalUserJSONRequestBody, diag.Diagnostics) {
	createBody, diags := r.getCreateJSONRequestBody(ctx, data)
	if diags.HasError() || createBody == nil {
		return nil, diags
	}
	body := apiclient.UpdateOrganizationExternalUserJSONRequestBody(*createBody)
	return &body, diags
}

// read finds the mapping through the organization members list, because Sentry has no endpoint to
// retrieve external users. It reports false when the mapping no longer exists.
func (r *OrganizationUserMappingResource) read(ctx context.Context, data *OrganizationUserMappingResourceModel) (found bool, diags diag.Diagnostics) {
	params := &apiclient.ListOrganizationMembersParams{}

	for {
		httpResp, err := r.apiClient.ListOrganizationMembersWithResponse(
			ctx,
			data.Organization.ValueString(),
			params,
			apiclient.WithQueryParam("expand", "externalUsers"),
			apiclient.WithQueryParam("query", "hasExternalUsers:true"),
		)
		if err != nil {
			diags.Append(diagutils.NewClientError("read", err))
			return false, diags
		} else if httpResp.StatusCode() == http.StatusNotFound {
			return false, diags
		} else if httpResp.StatusCode() != http.StatusOK || httpResp.JSON200 == nil {
			diags.Append(diagutils.NewClientStatusError("read", httpResp.StatusCode(), httpResp.Body))
			return false, diags
		}

		for _, member := range *httpResp.JSON200 {
			for _, externalUser := range lo.FromPtr(member.ExternalUsers) {
				if externalUser.Id == data.InternalId.ValueString() {
					diags.Append(data.Fill(ctx, externalUser)...)
					return true, diags
				}
			}
		}

		params.Cursor = sentryclient.ParseNextPaginationCursor(httpResp.HTTPResponse)
		if params.Cursor == nil {
			return false, diags
		}
	}
}

func (m *OrganizationUserMappingResourceModel) Fill(ctx context.Context, data apiclient.ExternalUser) (diags diag.Diagnostics) {
	m.InternalId = supertypes.NewStringValue(data.Id)
	if !m.Organization.IsNull() && !m.Organization.IsUnknown() {
		id, err := resourceid.BuildPath2(m.Organization.ValueString(), data.Id)
		if err != nil {
			diags.AddError("Invalid ID", err.Error())
		} else {
			m.Id = supertypes.NewStringValue(id)
		}
	} else {
		m.Id = supertypes.NewStringValue(data.Id)
	}

	m.ExternalName = supertypes.NewStringValue(data.ExternalName)
	m.ExternalProvider = supertypes.NewStringValue(data.Provider)
	// Null when Sentry has no external ID, as for mappings created by v0.20.0, so the next plan adds it.
	m.ExternalId = supertypes.NewStringPointerValue(data.ExternalId)

	// Sentry's external-user update response omits userId. Keep the id from the request.
	if data.UserId == "" {
		if m.UserId.IsNull() || m.UserId.IsUnknown() {
			diags.AddError("Client Error", `Unable to parse userId "": strconv.ParseInt: parsing "": invalid syntax`)
		}
	} else if userID, err := strconv.ParseInt(data.UserId, 10, 64); err == nil {
		m.UserId = supertypes.NewInt64Value(userID)
	} else {
		diags.AddError("Client Error", fmt.Sprintf("Unable to parse userId %q: %s", data.UserId, err))
	}
	if integrationID, err := strconv.ParseInt(data.IntegrationId, 10, 64); err == nil {
		m.IntegrationId = supertypes.NewInt64Value(integrationID)
	} else {
		diags.AddError("Client Error", fmt.Sprintf("Unable to parse integrationId %q: %s", data.IntegrationId, err))
	}

	return diags
}
