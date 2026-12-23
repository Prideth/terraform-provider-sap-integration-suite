package provider

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/cloudintegration"
)

const apiArtifactDeploymentType = "sapintegrationsuite_api_artifact_deployment"

// NewAPIArtifactDeploymentResource returns the resource for
// sapintegrationsuite_api_artifact_deployment.
func NewAPIArtifactDeploymentResource() resource.Resource {
	return &apiArtifactDeploymentResource{}
}

type apiArtifactDeploymentResource struct {
	client *cloudintegration.Client
}

type apiArtifactDeploymentModel struct {
	ID               types.String   `tfsdk:"id"`
	PackageID        types.String   `tfsdk:"package_id"`
	ArtifactID       types.String   `tfsdk:"artifact_id"`
	ArtifactVersion  types.String   `tfsdk:"artifact_version"`
	VirtualHost      types.String   `tfsdk:"virtual_host"`
	Status           types.String   `tfsdk:"status"`
	RedeployTriggers types.Map      `tfsdk:"redeploy_triggers"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`
}

func (r *apiArtifactDeploymentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_artifact_deployment"
}

func (r *apiArtifactDeploymentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "UNOFFICIAL: the deployment of an API artifact to the Integration Cell. It deploys with " +
			"DeployAPIDesigntimeArtifact, follows the task SAP returns and reads the status from the Integration " +
			"Cell's runtime artifacts under /location/integrationcell/api/v1, the only place that lists such a " +
			"deployment. SAP documents none of these requests; they are known from the tenant's $metadata and " +
			"tenant probes (November 2026), so the resource needs enable_unofficial = true.",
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
				Required:      true,
				Description:   "ID of the API artifact to deploy.",
				PlanModifiers: replaceString(),
			},
			"artifact_version": schema.StringAttribute{
				Required: true,
				Description: "The version to deploy, typically sapintegrationsuite_api_artifact.<name>.version. " +
					"Changing it redeploys in place. After a refresh it holds the version the Integration Cell " +
					"runs, so a deployment changed outside Terraform shows as drift.",
			},
			"virtual_host": schema.StringAttribute{
				Optional: true,
				Description: "The Integration Cell virtual host to deploy to. Without it SAP deploys to the " +
					"default virtual host. A host SAP does not know fails the deploy with an internal error. " +
					"Changing it redeploys in place.",
			},
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "The runtime status the Integration Cell reports, for example STARTED or ERROR.",
			},
			"redeploy_triggers": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Arbitrary values that redeploy the API artifact in place whenever they change.",
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *apiArtifactDeploymentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*Data)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data type", "Expected *provider.Data")
		return
	}
	if !requireOptIn(data, apiArtifactDeploymentType, &resp.Diagnostics) || !requireHTTPClient(data, "resource", &resp.Diagnostics) {
		return
	}
	r.client = cloudintegration.New(data.HTTPClient, data.Host)
}

func (r *apiArtifactDeploymentResource) runtime(diags *diag.Diagnostics) (runtimeView, bool) {
	ic, err := integrationCellRuntime(r.client)
	if err != nil {
		diags.AddError("Cannot address the Integration Cell", err.Error())
		return runtimeView{}, false
	}
	return ic, true
}

// deploy deploys and waits; on a failed wait it returns what one more read
// of the Integration Cell shows, so that Create can keep the deployment in
// state.
func (r *apiArtifactDeploymentResource) deploy(ctx context.Context, plan apiArtifactDeploymentModel, ic runtimeView) (*cloudintegration.RuntimeArtifact, error) {
	id := plan.ArtifactID.ValueString()
	taskID, err := r.client.DeployAPIArtifact(ctx, id, plan.ArtifactVersion.ValueString(), plan.VirtualHost.ValueString())
	if err != nil {
		return nil, err
	}
	artifact, _, err := deploymentWait{
		tasks:        r.client,
		view:         ic,
		missingPolls: missingPollsOnIntegrationCell,
		elsewhere:    integrationCellMissing,
	}.run(ctx, id, taskID)
	if err != nil {
		return unconfirmedDeploymentIn(ctx, ic, id, plan.ArtifactVersion.ValueString()), errDeploymentWait{err}
	}
	return artifact, nil
}

// errDeploymentWait marks a deploy SAP accepted whose wait failed.
type errDeploymentWait struct{ err error }

func (e errDeploymentWait) Error() string { return e.err.Error() }

func (r *apiArtifactDeploymentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apiArtifactDeploymentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ic, ok := r.runtime(&resp.Diagnostics)
	if !ok {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	artifact, err := r.deploy(ctx, plan, ic)
	if err != nil {
		if _, accepted := err.(errDeploymentWait); !accepted {
			resp.Diagnostics.AddError("Failed to deploy SAP Integration Suite API artifact", diagnosticDetail(err))
			return
		}
		resp.Diagnostics.AddError("Deployment did not reach a ready state", diagnosticDetail(err)+deploymentTaintedNote)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, apiDeploymentToModel(plan, artifact))...)
}

func (r *apiArtifactDeploymentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state apiArtifactDeploymentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ic, ok := r.runtime(&resp.Diagnostics)
	if !ok {
		return
	}
	artifact, err := ic.get(ctx, state.ArtifactID.ValueString())
	if err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read the API artifact deployment", diagnosticDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, apiDeploymentToModel(state, artifact))...)
}

func (r *apiArtifactDeploymentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan apiArtifactDeploymentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ic, ok := r.runtime(&resp.Diagnostics)
	if !ok {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// A second deploy while STARTED answered 202 and was STARTED again
	// (tenant, 2026-11-14), so a redeploy needs no undeploy first.
	artifact, err := r.deploy(ctx, plan, ic)
	if err != nil {
		resp.Diagnostics.AddError("Failed to redeploy SAP Integration Suite API artifact", diagnosticDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, apiDeploymentToModel(plan, artifact))...)
}

func (r *apiArtifactDeploymentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state apiArtifactDeploymentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ic, ok := r.runtime(&resp.Diagnostics)
	if !ok {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The single entity's DELETE undeploys although its GET answers 404. The
	// undeploy runs asynchronously (STOPPING), so wait until it is gone.
	id := state.ArtifactID.ValueString()
	if err := ic.client.UndeployRuntimeArtifact(ctx, id); err != nil && !isNotFound(err) {
		resp.Diagnostics.AddError("Failed to undeploy SAP Integration Suite API artifact", diagnosticDetail(err))
		return
	}
	if err := waitForUndeploy(ctx, ic, id); err != nil {
		resp.Diagnostics.AddError("The API artifact is still deployed", diagnosticDetail(err)+
			"\n\nSAP accepted the undeploy; the Integration Cell may still be stopping it. Raise timeouts.delete if this was a timeout.")
	}
}

func (r *apiArtifactDeploymentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	packageID, artifactID, err := splitCompositeID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathRoot("package_id"), packageID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, pathRoot("artifact_id"), artifactID)...)
}

func apiDeploymentToModel(previous apiArtifactDeploymentModel, a *cloudintegration.RuntimeArtifact) apiArtifactDeploymentModel {
	m := previous
	m.ID = types.StringValue(previous.PackageID.ValueString() + "/" + previous.ArtifactID.ValueString())
	if a.Version != "" {
		m.ArtifactVersion = types.StringValue(a.Version)
	}
	m.Status = types.StringValue(a.Status)
	return m
}
