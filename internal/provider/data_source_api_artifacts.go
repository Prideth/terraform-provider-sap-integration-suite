package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/cloudintegration"
)

const apiArtifactsType = "sapintegrationsuite_api_artifacts"

// NewAPIArtifactsDataSource returns the data source for
// sapintegrationsuite_api_artifacts.
func NewAPIArtifactsDataSource() datasource.DataSource {
	return &apiArtifactsDataSource{}
}

type apiArtifactsDataSource struct {
	client *cloudintegration.Client
}

type apiArtifactsModel struct {
	ID        types.String     `tfsdk:"id"`
	PackageID types.String     `tfsdk:"package_id"`
	Artifacts []apiArtifactRow `tfsdk:"artifacts"`
}

type apiArtifactRow struct {
	ArtifactID  types.String `tfsdk:"artifact_id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Version     types.String `tfsdk:"version"`
	ServiceType types.String `tfsdk:"service_type"`
	VirtualHost types.String `tfsdk:"virtual_host"`
	LocationID  types.String `tfsdk:"location_id"`
	Reusable    types.Bool   `tfsdk:"reusable"`
}

func (d *apiArtifactsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_artifacts"
}

func (d *apiArtifactsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: desc}
	}
	resp.Schema = schema.Schema{
		Description: "UNOFFICIAL: the API artifacts of an integration package, the APIs of SAP's API-centric " +
			"integration that run on the Integration Cell, read through " +
			"IntegrationPackages('<id>')/APIDesigntimeArtifacts. SAP does not document that request; it is " +
			"known from the tenant's $metadata and tenant probes (November 2026), so the data source needs " +
			"enable_unofficial = true. MCP servers are not listed: SAP exposes no request for them.",
		Attributes: map[string]schema.Attribute{
			"id": computed("The package ID."),
			"package_id": schema.StringAttribute{
				Required:    true,
				Description: "ID of the integration package.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"artifacts": schema.ListNestedAttribute{
				Computed:    true,
				Description: "One entry per API artifact, in the order SAP returns them.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"artifact_id":  computed("The API artifact's technical ID."),
					"name":         computed("The display name."),
					"description":  computed("The description SAP holds."),
					"version":      computed("The version SAP holds."),
					"service_type": computed("REST, SOAP or OData."),
					"virtual_host": computed("The virtual host the API is designed for."),
					"location_id":  computed("The runtime the API artifact belongs to, \"integrationcell\" for the Integration Cell."),
					"reusable":     schema.BoolAttribute{Computed: true, Description: "Whether it is a reusable API."},
				}},
			},
		},
	}
}

func (d *apiArtifactsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*Data)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data type", "Expected *provider.Data")
		return
	}
	if !requireOptIn(data, apiArtifactsType, &resp.Diagnostics) || !requireHTTPClient(data, "data source", &resp.Diagnostics) {
		return
	}
	d.client = cloudintegration.New(data.HTTPClient, data.Host)
}

func (d *apiArtifactsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m apiArtifactsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	packageID := m.PackageID.ValueString()
	artifacts, err := d.client.ListPackageAPIArtifacts(ctx, packageID)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read the API artifacts of package "+packageID, diagnosticDetail(err))
		return
	}
	m.Artifacts = make([]apiArtifactRow, 0, len(artifacts))
	for _, a := range artifacts {
		m.Artifacts = append(m.Artifacts, apiArtifactRow{
			ArtifactID:  types.StringValue(a.ID),
			Name:        types.StringValue(a.Name),
			Description: stringOrNull(a.Description),
			Version:     types.StringValue(a.Version),
			ServiceType: stringOrNull(a.ServiceType),
			VirtualHost: stringOrNull(a.VirtualHost),
			LocationID:  stringOrNull(a.LocationID),
			Reusable:    types.BoolValue(a.IsReusableAPI),
		})
	}
	m.ID = types.StringValue(packageID)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
