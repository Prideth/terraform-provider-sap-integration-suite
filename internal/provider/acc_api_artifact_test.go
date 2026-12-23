package provider

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/cloudintegration"
	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/testutil/accgate"
)

// API artifacts run on the Integration Cell; everything here is unofficial
// (only the tenant $metadata and the probes of 2026-11-14 describe it), so
// the tests enable unofficial features and need an active Integration Cell.

func testAccAPIArtifactConfig(pkg, id, saveAs, extra string) string {
	save := ""
	if saveAs != "" {
		save = fmt.Sprintf("\n  save_as_version = %q", saveAs)
	}
	return testAccPackageConfig(pkg, "API artifact test") + fmt.Sprintf(`
resource "sapintegrationsuite_api_artifact" "test" {
  package_id    = sapintegrationsuite_integration_package.test.id
  artifact_id   = %[1]q
  name          = "tf-acc %[1]s"
  service_type  = "REST"
  api_base_path = "/%[1]s"
  url           = "https://example.com/tfacc"%[2]s
}
%[3]s`, id, save, extra)
}

const testAccAPIArtifactDeployment = `
resource "sapintegrationsuite_api_artifact_deployment" "test" {
  package_id       = sapintegrationsuite_api_artifact.test.package_id
  artifact_id      = sapintegrationsuite_api_artifact.test.artifact_id
  artifact_version = sapintegrationsuite_api_artifact.test.version
}
`

const testAccAPIArtifactsDataSource = `
data "sapintegrationsuite_api_artifacts" "test" {
  package_id = sapintegrationsuite_api_artifact.test.package_id
}
`

// testAccIntegrationCellRuntimeGone fails while the Integration Cell still
// lists a deployment of id.
func testAccIntegrationCellRuntimeGone(t *testing.T, client *cloudintegration.Client, id string) error {
	t.Helper()
	ic, err := client.AtLocation(cloudintegration.IntegrationCellLocation)
	if err != nil {
		return err
	}
	if _, err := ic.FindRuntimeArtifact(context.Background(), id); !isNotFound(err) {
		return fmt.Errorf("%s is still deployed on the Integration Cell (err %v)", id, err)
	}
	return nil
}

// Generated API artifact: create, relabel in place, list, deploy to the
// Integration Cell, import both, then destroy; afterwards neither the
// artifact nor its deployment exists.
func TestAccAPIArtifact_generatedAndDeployed(t *testing.T) {
	accgate.Require(t, accgate.CloudIntegration)
	t.Setenv("SAP_INTEGRATION_SUITE_ENABLE_UNOFFICIAL", "true")
	pkg, id := testAccName(), testAccName()
	client := testAccCloudIntegrationClient(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if _, err := client.GetAPIArtifact(context.Background(), id, ""); !isNotFound(err) {
				return fmt.Errorf("API artifact %s still exists (err %v)", id, err)
			}
			return testAccIntegrationCellRuntimeGone(t, client, id)
		},
		Steps: []resource.TestStep{
			{
				Config: testAccAPIArtifactConfig(pkg, id, "", testAccAPIArtifactsDataSource),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.test", "version", "1.0.0"),
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.test", "service_type", "REST"),
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.test", "virtual_host", "default"),
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.test", "reusable", "false"),
					resource.TestMatchResourceAttr("sapintegrationsuite_api_artifact.test", "validation_result", regexp.MustCompile("Passed")),
					resource.TestCheckTypeSetElemNestedAttrs("data.sapintegrationsuite_api_artifacts.test", "artifacts.*", map[string]string{
						"artifact_id": id, "location_id": "integrationcell", "service_type": "REST",
					}),
				),
			},
			{
				// SaveAsVersion relabels in place; nothing is replaced.
				Config: testAccAPIArtifactConfig(pkg, id, "1.0.3", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("sapintegrationsuite_api_artifact.test", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.test", "version", "1.0.3"),
			},
			{
				Config: testAccAPIArtifactConfig(pkg, id, "1.0.3", testAccAPIArtifactDeployment),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact_deployment.test", "status", "STARTED"),
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact_deployment.test", "artifact_version", "1.0.3"),
				),
			},
			{
				ResourceName:            "sapintegrationsuite_api_artifact.test",
				ImportState:             true,
				ImportStateIdFunc:       testAccAttrImportID("sapintegrationsuite_api_artifact.test", "id"),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"api_base_path", "url", "save_as_version", "validation_result"},
			},
			{
				ResourceName:            "sapintegrationsuite_api_artifact_deployment.test",
				ImportState:             true,
				ImportStateIdFunc:       testAccAttrImportID("sapintegrationsuite_api_artifact_deployment.test", "id"),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
		},
	})
}

// An API artifact from a bundle (the one SAP generated for another artifact,
// downloaded during the test, so that no tenant content is committed) and a
// reusable API without url.
func TestAccAPIArtifact_fromBundleAndReusable(t *testing.T) {
	accgate.Require(t, accgate.CloudIntegration)
	t.Setenv("SAP_INTEGRATION_SUITE_ENABLE_UNOFFICIAL", "true")
	pkg, id, copyID, reusableID := testAccName(), testAccName(), testAccName(), testAccName()
	client := testAccCloudIntegrationClient(t)
	bundle := filepath.ToSlash(filepath.Join(t.TempDir(), "api.zip"))
	more := fmt.Sprintf(`
resource "sapintegrationsuite_api_artifact" "copy" {
  package_id    = sapintegrationsuite_integration_package.test.id
  artifact_id   = %[1]q
  name          = "tf-acc %[1]s"
  api_base_path = "/%[1]s"
  url           = "https://example.com/tfacc"
  content       = %[3]q
  content_hash  = filesha256(%[3]q)
}

resource "sapintegrationsuite_api_artifact" "reusable" {
  package_id    = sapintegrationsuite_integration_package.test.id
  artifact_id   = %[2]q
  name          = "tf-acc %[2]s"
  service_type  = "REST"
  api_base_path = "/%[2]s"
  reusable      = true
}
`, copyID, reusableID, bundle)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			for _, a := range []string{id, copyID, reusableID} {
				if _, err := client.GetAPIArtifact(context.Background(), a, ""); !isNotFound(err) {
					return fmt.Errorf("API artifact %s still exists (err %v)", a, err)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testAccAPIArtifactConfig(pkg, id, "", ""),
				Check:  resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.test", "version", "1.0.0"),
			},
			{
				PreConfig: func() {
					content, err := client.GetAPIArtifactContent(context.Background(), id)
					if err != nil {
						t.Fatalf("downloading the bundle of %s: %v", id, err)
					}
					if err := os.WriteFile(bundle, content, 0o600); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccAPIArtifactConfig(pkg, id, "", more),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.copy", "service_type", "REST"),
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.copy", "version", "1.0.0"),
					resource.TestMatchResourceAttr("sapintegrationsuite_api_artifact.copy", "validation_result", regexp.MustCompile("Passed")),
					resource.TestCheckResourceAttr("sapintegrationsuite_api_artifact.reusable", "reusable", "true"),
				),
			},
		},
	})
}

// envIntegrationCellFlow is the path to a local integration flow ZIP that SAP
// deploys to the Integration Cell (acceptance.integration_cell_flow in
// .specs/keys.local.json). Without it the Integration Cell test is skipped.
const envIntegrationCellFlow = "SAP_INTEGRATION_SUITE_ACC_INTEGRATION_CELL_FLOW"

// A flow with SAP_ProfileId "integrationcell" goes to the Integration Cell.
// With enable_unofficial the deployment resource follows it there, reads it
// as STARTED and undeploys it there on destroy.
func TestAccIntegrationFlowDeployment_integrationCell(t *testing.T) {
	accgate.Require(t, accgate.CloudIntegration, envIntegrationCellFlow)
	t.Setenv("SAP_INTEGRATION_SUITE_ENABLE_UNOFFICIAL", "true")
	pkg, flow := testAccName(), testAccName()
	content, err := os.ReadFile(os.Getenv(envIntegrationCellFlow))
	if err != nil {
		t.Fatal(err)
	}
	path := testAccArtifactFile(t, content, flow)
	client := testAccCloudIntegrationClient(t)
	// No configuration: SAP gives the flow SAP_ProfileId "integrationcell" by
	// itself. Setting that value through the configuration of the public
	// sample read back "iflmap", and the sample went to Cloud Integration
	// (2026-11-14), so the flow comes from a local file.
	deployment := `
resource "sapintegrationsuite_integration_flow_deployment" "test" {
  package_id   = sapintegrationsuite_integration_package.test.id
  flow_id      = sapintegrationsuite_integration_flow.test.flow_id
  flow_version = sapintegrationsuite_integration_flow.test.version

  timeouts {
    create = "10m"
    delete = "10m"
  }
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			return testAccIntegrationCellRuntimeGone(t, client, flow)
		},
		Steps: []resource.TestStep{
			{
				Config: testAccFlowConfig(pkg, flow, path, deployment),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sapintegrationsuite_integration_flow_deployment.test", "status", "STARTED"),
					func(*terraform.State) error { return testAccRunsOnIntegrationCell(client, flow) },
				),
			},
			{
				// A refresh finds it on the Integration Cell; the plan stays empty.
				Config:   testAccFlowConfig(pkg, flow, path, deployment),
				PlanOnly: true,
			},
		},
	})
}

// testAccRunsOnIntegrationCell fails unless the Integration Cell lists id and
// Cloud Integration does not: otherwise the flow went to Cloud Integration,
// and the test would prove nothing about the Integration Cell.
func testAccRunsOnIntegrationCell(client *cloudintegration.Client, id string) error {
	if _, err := client.GetRuntimeArtifact(context.Background(), id); !isNotFound(err) {
		return fmt.Errorf("%s is deployed in Cloud Integration, not on the Integration Cell (err %v)", id, err)
	}
	ic, err := client.AtLocation(cloudintegration.IntegrationCellLocation)
	if err != nil {
		return err
	}
	_, err = ic.FindRuntimeArtifact(context.Background(), id)
	return err
}
