package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/cloudintegration"
)

func validateAPIArtifactConfig(t *testing.T, values map[string]tftypes.Value) []string {
	t.Helper()
	r := &apiArtifactResource{}
	raw, state := resourceObject(t, r, values)
	resp := &resource.ValidateConfigResponse{}
	r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: state.Schema, Raw: raw}}, resp)
	var summaries []string
	for _, d := range resp.Diagnostics.Errors() {
		summaries = append(summaries, d.Summary())
	}
	return summaries
}

// SAP refuses a create without these; the plan says so first.
func TestAPIArtifact_ValidateConfig_RequiresWhatSAPRequires(t *testing.T) {
	base := map[string]tftypes.Value{"package_id": str("APIs"), "artifact_id": str("SalesOrders"), "name": str("x"), "api_base_path": str("/x")}
	with := func(extra map[string]tftypes.Value) map[string]tftypes.Value {
		m := map[string]tftypes.Value{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tests := []struct {
		name   string
		values map[string]tftypes.Value
		want   string
	}{
		{"no url", with(map[string]tftypes.Value{"service_type": str("REST")}), "url is required"},
		{"no service type", with(map[string]tftypes.Value{"url": str("https://erp.example.com")}), "service_type is required without content"},
		{"reusable needs no url", with(map[string]tftypes.Value{"service_type": str("REST"), "reusable": tftypes.NewValue(tftypes.Bool, true)}), ""},
		{"content brings the service type", with(map[string]tftypes.Value{"url": str("https://erp.example.com"), "content": str("api.zip")}), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(validateAPIArtifactConfig(t, tc.values), "; ")
			if tc.want == "" && got != "" {
				t.Errorf("errors %q, want none", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("errors %q, want %q", got, tc.want)
			}
		})
	}
}

// A read returns ApiBasePath and Url as null: the configured values stay, and
// what SAP returns fills the computed attributes.
func TestAPIArtifactToModel_KeepsWhatSAPDoesNotReturn(t *testing.T) {
	previous := apiArtifactModel{
		PackageID: types.StringValue("APIs"), ArtifactID: types.StringValue("SalesOrders"), Name: types.StringValue("Sales Orders"),
		Description: types.StringValue("Orders"), APIBasePath: types.StringValue("/sales-orders"),
		URL: types.StringValue("https://erp.example.com"), ServiceType: types.StringUnknown(), VirtualHost: types.StringUnknown(),
		ValidationResult: types.StringUnknown(),
	}
	m := apiArtifactToModel(&cloudintegration.APIArtifact{
		ID: "SalesOrders", Version: "1.0.1", PackageID: "APIs", Name: "Sales Orders", ServiceType: "REST", VirtualHost: "default",
	}, previous)
	if m.APIBasePath.ValueString() != "/sales-orders" || m.URL.ValueString() != "https://erp.example.com" {
		t.Errorf("base path %s, url %s", m.APIBasePath, m.URL)
	}
	if m.ServiceType.ValueString() != "REST" || m.VirtualHost.ValueString() != "default" || m.Version.ValueString() != "1.0.1" {
		t.Errorf("computed: %+v", m)
	}
	if m.ID.ValueString() != "APIs/SalesOrders" || m.Reusable.ValueBool() || !m.ValidationResult.IsNull() {
		t.Errorf("id %s, reusable %s, validation %s", m.ID, m.Reusable, m.ValidationResult)
	}

	// On import only package and artifact ID are known: SAP fills the rest.
	imported := apiArtifactToModel(&cloudintegration.APIArtifact{
		ID: "SalesOrders", Version: "1.0.0", PackageID: "APIs", Name: "Sales Orders", Description: "Orders", IsReusableAPI: true,
	}, apiArtifactModel{PackageID: types.StringValue("APIs"), ArtifactID: types.StringValue("SalesOrders")})
	if imported.Name.ValueString() != "Sales Orders" || imported.Description.ValueString() != "Orders" || !imported.Reusable.ValueBool() {
		t.Errorf("imported: %+v", imported)
	}
}

func TestAPIArtifactIDPattern_FollowsSAPsRule(t *testing.T) {
	for id, ok := range map[string]bool{
		"SalesOrders": true, "_internal": true, "sales.orders-v2_1": true,
		"1orders": false, "sales orders": false, "orders.": false, "-orders": false,
	} {
		if apiArtifactIDPattern.MatchString(id) != ok {
			t.Errorf("%q: match %v, want %v", id, !ok, ok)
		}
	}
}
