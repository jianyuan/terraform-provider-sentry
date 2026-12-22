package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/jianyuan/terraform-provider-sentry/internal/apiclient"
	"github.com/jianyuan/terraform-provider-sentry/internal/providerdata"
)

func TestAllTeamMembersDataSourceRead_paginates(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/0/teams/my-org/my-team/members/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		next := fmt.Sprintf(`<http://%s%s?cursor=100:1:0>; rel="next"; results="true"; cursor="100:1:0"`, r.Host, r.URL.Path)
		body := `[{"id":"1","email":"a@example.com","name":"A","teamRole":"admin","teamSlug":"my-team"}]`
		if r.URL.Query().Get("cursor") == "100:1:0" {
			next = fmt.Sprintf(`<http://%s%s?cursor=100:2:0>; rel="next"; results="false"; cursor="100:2:0"`, r.Host, r.URL.Path)
			body = `[{"id":"2","email":"b@example.com","name":"B","teamRole":null,"teamSlug":"my-team"}]`
		}
		w.Header().Set("Link", next)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	ctx := context.Background()
	apiClient, err := apiclient.NewClientWithResponses(server.URL + "/api/")
	if err != nil {
		t.Fatal(err)
	}

	d := NewAllTeamMembersDataSource()
	configureResp := &datasource.ConfigureResponse{}
	d.(datasource.DataSourceWithConfigure).Configure(ctx, datasource.ConfigureRequest{
		ProviderData: &providerdata.ProviderData{ApiClient: apiClient},
	}, configureResp)
	if configureResp.Diagnostics.HasError() {
		t.Fatalf("configure: %v", configureResp.Diagnostics)
	}

	schemaResp := &datasource.SchemaResponse{}
	d.Schema(ctx, datasource.SchemaRequest{}, schemaResp)
	objType := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	config := tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objType, map[string]tftypes.Value{
		"organization": tftypes.NewValue(tftypes.String, "my-org"),
		"team":         tftypes.NewValue(tftypes.String, "my-team"),
		"members":      tftypes.NewValue(objType.AttributeTypes["members"], nil),
	})}

	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: schemaResp.Schema}}
	d.Read(ctx, datasource.ReadRequest{Config: config}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}

	var data AllTeamMembersDataSourceModel
	if diags := resp.State.Get(ctx, &data); diags.HasError() {
		t.Fatalf("state: %v", diags)
	}
	members, diags := data.Members.Get(ctx)
	if diags.HasError() {
		t.Fatalf("members: %v", diags)
	}
	got := map[string]string{}
	for _, m := range members {
		role := "<null>"
		if !m.Role.IsNull() {
			role = m.Role.ValueString()
		}
		got[m.Id.ValueString()] = m.Email.ValueString() + "/" + m.Name.ValueString() + "/" + role
	}
	want := map[string]string{"1": "a@example.com/A/admin", "2": "b@example.com/B/<null>"}
	if len(got) != len(want) || got["1"] != want["1"] || got["2"] != want["2"] {
		t.Fatalf("members = %v, want %v", got, want)
	}
}
