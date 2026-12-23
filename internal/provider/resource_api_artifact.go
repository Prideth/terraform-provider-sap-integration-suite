package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/cloudintegration"
)

const apiArtifactType = "sapintegrationsuite_api_artifact"

// maxAPIArtifactContentBytes bounds the local bundle this provider reads, for
// the reasons documented on maxIntegrationFlowContentBytes.
const maxAPIArtifactContentBytes = 32 * 1024 * 1024 // 32 MiB

// apiArtifactIDPattern is the rule SAP's 400 states: "ID should begin with
// alphabet or underscore (_) and can also contain numbers, period(.) or
// hyphen(-). But it should not have space(s) or end with period(.)".
var apiArtifactIDPattern = regexp.MustCompile(`^[A-Za-z_]([A-Za-z0-9_.-]*[A-Za-z0-9_-])?$`)

// NewAPIArtifactResource returns the resource for sapintegrationsuite_api_artifact.
func NewAPIArtifactResource() resource.Resource {
	return &apiArtifactResource{}
}

type apiArtifactResource struct {
	client *cloudintegration.Client
}

type apiArtifactModel struct {
	ID               types.String `tfsdk:"id"`
	PackageID        types.String `tfsdk:"package_id"`
	ArtifactID       types.String `tfsdk:"artifact_id"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	ServiceType      types.String `tfsdk:"service_type"`
	APIBasePath      types.String `tfsdk:"api_base_path"`
	URL              types.String `tfsdk:"url"`
	VirtualHost      types.String `tfsdk:"virtual_host"`
	Reusable         types.Bool   `tfsdk:"reusable"`
	Content          types.String `tfsdk:"content"`
	ContentHash      types.String `tfsdk:"content_hash"`
	Version          types.String `tfsdk:"version"`
	SaveAsVersion    types.String `tfsdk:"save_as_version"`
	ValidationResult types.String `tfsdk:"validation_result"`
}

func (r *apiArtifactResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_artifact"
}

func (r *apiArtifactResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "UNOFFICIAL: an API artifact of SAP's API-centric integration, the API that runs on " +
			"the Integration Cell (SAP's new API gateway), in an integration package. Without content SAP " +
			"generates the artifact from the attributes; with content the artifact is created from a bundle, " +
			"such as one downloaded from the Integration Suite UI. SAP does not document the " +
			"APIDesigntimeArtifacts requests this resource uses: they are known only from the tenant's " +
			"$metadata and tenant probes (November 2026), so the resource needs enable_unofficial = true. " +
			"SAP answers every update with 501, so changing anything but save_as_version replaces the " +
			"artifact. Deploy it with sapintegrationsuite_api_artifact_deployment.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Composite identifier in the form \"<package_id>/<artifact_id>\".",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"package_id": schema.StringAttribute{
				Required:      true,
				Description:   "ID of the integration package that holds the API artifact.",
				PlanModifiers: replaceString(),
			},
			"artifact_id": schema.StringAttribute{
				Required: true,
				Description: "The API artifact's technical ID: a letter or underscore first, then letters, digits, " +
					"underscores, periods and hyphens, not ending with a period. SAP writes it into the bundle's " +
					"manifest, whatever ID an uploaded bundle carries.",
				PlanModifiers: replaceString(),
				Validators: []validator.String{stringvalidator.RegexMatches(apiArtifactIDPattern,
					"must start with a letter or underscore and contain only letters, digits, underscores, periods "+
						"and hyphens, not ending with a period")},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The API artifact's display name. Changing it replaces the artifact.",
				PlanModifiers: replaceString(),
			},
			"description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: "A description. Without it SAP generates one (\"<p>This is <name> API.</p>\") or " +
					"takes it from the bundle. Changing it replaces the artifact.",
				PlanModifiers: replaceComputedString(),
			},
			"service_type": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: "REST, SOAP or OData. Required without content; with content SAP takes it from the " +
					"bundle. Changing it replaces the artifact.",
				PlanModifiers: replaceComputedString(),
				Validators:    []validator.String{stringvalidator.OneOf(cloudintegration.APIArtifactServiceTypes...)},
			},
			"api_base_path": schema.StringAttribute{
				Required: true,
				Description: "The path under which the Integration Cell serves the API, for example " +
					"\"/sales-orders\". SAP requires it on every create, with content too. SAP does not return it " +
					"on a read, so the configured value is kept. Changing it replaces the artifact.",
				PlanModifiers: replaceString(),
				Validators:    []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^/`), "must start with /")},
			},
			"url": schema.StringAttribute{
				Optional: true,
				Description: "The URL of the backend the API calls. Required unless reusable is true (SAP: \"The " +
					"URL field is required\"). SAP does not return it on a read, so the configured value is kept. " +
					"Changing it replaces the artifact.",
				PlanModifiers: replaceString(),
			},
			"virtual_host": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: "The Integration Cell virtual host the API is designed for; SAP uses \"default\" " +
					"when it is not set. Changing it replaces the artifact.",
				PlanModifiers: replaceComputedString(),
			},
			"reusable": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Whether this is a reusable API, which other API artifacts call and which needs no " +
					"url. Changing it replaces the artifact.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"content": schema.StringAttribute{
				Optional: true,
				Description: "Path to a local API artifact bundle (ZIP), for example one downloaded from the " +
					"Integration Suite UI. The bundle must contain the integration flow SAP generates for an API " +
					"artifact; one with only the OpenAPI definition is refused. Without content SAP generates the " +
					"artifact. Changing it replaces the artifact.",
				PlanModifiers: replaceString(),
			},
			"content_hash": schema.StringAttribute{
				Optional: true,
				Description: "SHA-256 hash of the content file, for example filesha256(\"${path.module}/api.zip\"). " +
					"Terraform replaces the artifact when it changes.",
				PlanModifiers: replaceString(),
			},
			"version": schema.StringAttribute{
				Computed:    true,
				Description: "The version SAP holds: 1.0.0 after a create, or save_as_version once that is set.",
			},
			"save_as_version": schema.StringAttribute{
				Optional: true,
				Description: "A version number to give the artifact, for example \"1.0.3\", through " +
					"APIDesigntimeArtifactSaveAsVersion. SAP keeps one version of an API artifact, so this relabels " +
					"it, even to a lower number; a changed value relabels in place.",
				Validators: []validator.String{
					stringvalidator.RegexMatches(designtimeVersionPattern, "must be a version of the form major.minor.patch, for example 1.0.3"),
				},
			},
			"validation_result": schema.StringAttribute{
				Computed: true,
				Description: "SAP's answer to ValidateAPIDesigntimeArtifact after the last create or relabel, " +
					"for example \"Check execution result: Passed\". A result that does not pass is a warning.",
			},
		},
	}
}

func (r *apiArtifactResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m apiArtifactModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	reusable := !m.Reusable.IsNull() && !m.Reusable.IsUnknown() && m.Reusable.ValueBool()
	if !reusable && !m.Reusable.IsUnknown() && m.URL.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "url is required",
			"SAP requires the backend URL of an API artifact that is not reusable (\"The URL field is required and "+
				"cannot be empty\"). Set url, or reusable = true for a reusable API.")
	}
	if m.Content.IsNull() && m.ServiceType.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("service_type"), "service_type is required without content",
			"Without content SAP generates the API artifact and needs its service type (\"ServiceType is required. "+
				"Accepted values are: REST, SOAP, OData.\"). Set service_type, or content.")
	}
}

func (r *apiArtifactResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*Data)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data type", "Expected *provider.Data")
		return
	}
	if !requireOptIn(data, apiArtifactType, &resp.Diagnostics) || !requireHTTPClient(data, "resource", &resp.Diagnostics) {
		return
	}
	r.client = cloudintegration.New(data.HTTPClient, data.Host)
}

func (r *apiArtifactResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apiArtifactModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var content []byte
	if !plan.Content.IsNull() {
		var err error
		content, err = readBoundedFile(plan.Content.ValueString(), maxAPIArtifactContentBytes)
		if err != nil {
			resp.Diagnostics.AddError("Failed to read API artifact content file", err.Error())
			return
		}
		if err := verifyContentHash(content, plan.ContentHash.ValueString()); err != nil {
			resp.Diagnostics.AddError("API artifact content hash mismatch", err.Error())
			return
		}
	}

	id := plan.ArtifactID.ValueString()
	artifact, err := r.client.CreateAPIArtifact(ctx, cloudintegration.APIArtifactCreate{
		ID:            id,
		Name:          plan.Name.ValueString(),
		PackageID:     plan.PackageID.ValueString(),
		Description:   plan.Description.ValueString(),
		ServiceType:   plan.ServiceType.ValueString(),
		APIBasePath:   plan.APIBasePath.ValueString(),
		URL:           plan.URL.ValueString(),
		VirtualHost:   plan.VirtualHost.ValueString(),
		IsReusableAPI: plan.Reusable.ValueBool(),
	}, content)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create SAP Integration Suite API artifact", diagnosticDetail(err))
		return
	}
	if v, due := versionToSave(plan.SaveAsVersion, types.StringNull()); due {
		saved, err := r.client.SaveAPIArtifactAsVersion(ctx, id, v)
		if err != nil {
			unsaved := plan
			unsaved.SaveAsVersion = types.StringNull()
			unsaved.ValidationResult = types.StringNull()
			resp.Diagnostics.Append(resp.State.Set(ctx, apiArtifactToModel(artifact, unsaved))...)
			resp.Diagnostics.AddError("API artifact created, but saving it as version "+v+" failed", diagnosticDetail(err))
			return
		}
		artifact = saved
	}

	m := apiArtifactToModel(artifact, plan)
	m.ValidationResult = r.validate(ctx, id, artifact.Version, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// validate runs SAP's checks. Failing to run them, or a result that does not
// pass, is a warning: the artifact exists either way, and SAP's checks are
// advice, not a precondition of its API.
func (r *apiArtifactResource) validate(ctx context.Context, id, version string, diags *diag.Diagnostics) types.String {
	result, err := r.client.ValidateAPIArtifact(ctx, id, version)
	if err != nil {
		diags.AddWarning("Could not validate the API artifact", diagnosticDetail(err))
		return types.StringNull()
	}
	if !cloudintegration.APIArtifactValidationPassed(result) {
		diags.AddWarning("The API artifact does not pass SAP's checks", result)
	}
	return types.StringValue(result)
}

func (r *apiArtifactResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state apiArtifactModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	artifact, err := r.client.GetAPIArtifact(ctx, state.ArtifactID.ValueString(), "")
	if err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read SAP Integration Suite API artifact", diagnosticDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, apiArtifactToModel(artifact, state))...)
}

// Update only relabels: every other attribute replaces the artifact, because
// a tenant answered each update of an API artifact with 501 (2026-11-14).
func (r *apiArtifactResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior apiArtifactModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := plan.ArtifactID.ValueString()
	var artifact *cloudintegration.APIArtifact
	var err error
	v, due := versionToSave(plan.SaveAsVersion, prior.SaveAsVersion)
	if due {
		artifact, err = r.client.SaveAPIArtifactAsVersion(ctx, id, v)
	} else {
		artifact, err = r.client.GetAPIArtifact(ctx, id, "")
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to update SAP Integration Suite API artifact", diagnosticDetail(err))
		return
	}
	m := apiArtifactToModel(artifact, plan)
	m.ValidationResult = prior.ValidationResult
	if due {
		m.ValidationResult = r.validate(ctx, id, artifact.Version, &resp.Diagnostics)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *apiArtifactResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state apiArtifactModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAPIArtifact(ctx, state.ArtifactID.ValueString()); err != nil && !isNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete SAP Integration Suite API artifact", diagnosticDetail(err))
	}
}

func (r *apiArtifactResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	packageID, artifactID, err := splitCompositeID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathRoot("package_id"), packageID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathRoot("artifact_id"), artifactID)...)
}

// apiArtifactToModel takes what SAP returns and keeps the rest from previous:
// a read returns ApiBasePath and Url as null, and SAP stores the description
// it was given. On import, name, description, service type, virtual host and
// reusable come from SAP.
func apiArtifactToModel(a *cloudintegration.APIArtifact, previous apiArtifactModel) apiArtifactModel {
	m := previous
	m.ID = types.StringValue(previous.PackageID.ValueString() + "/" + a.ID)
	m.ArtifactID = types.StringValue(a.ID)
	if a.PackageID != "" {
		m.PackageID = types.StringValue(a.PackageID)
		m.ID = types.StringValue(a.PackageID + "/" + a.ID)
	}
	if a.Name != "" {
		m.Name = types.StringValue(a.Name)
	}
	if previous.Description.IsUnknown() || previous.Description.IsNull() {
		m.Description = stringOrNull(a.Description)
	}
	if a.ServiceType != "" {
		m.ServiceType = types.StringValue(a.ServiceType)
	}
	if a.VirtualHost != "" {
		m.VirtualHost = types.StringValue(a.VirtualHost)
	}
	m.Reusable = types.BoolValue(a.IsReusableAPI)
	m.Version = types.StringValue(a.Version)
	if m.ValidationResult.IsUnknown() {
		m.ValidationResult = types.StringNull()
	}
	return m
}
