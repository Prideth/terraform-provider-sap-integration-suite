# Needs enable_unofficial = true in the provider block.

# Deploys the API to the Integration Cell. Referencing the artifact's version
# redeploys after save_as_version, and makes Terraform undeploy before it
# deletes the artifact: SAP's delete does not undeploy.
resource "sapintegrationsuite_api_artifact_deployment" "sales_orders" {
  package_id       = sapintegrationsuite_api_artifact.sales_orders.package_id
  artifact_id      = sapintegrationsuite_api_artifact.sales_orders.artifact_id
  artifact_version = sapintegrationsuite_api_artifact.sales_orders.version
}

# The same API on another virtual host of the Integration Cell, created in
# Monitor > Integrations and APIs > Virtual Host.
resource "sapintegrationsuite_api_artifact_deployment" "deliveries" {
  package_id       = sapintegrationsuite_api_artifact.deliveries.package_id
  artifact_id      = sapintegrationsuite_api_artifact.deliveries.artifact_id
  artifact_version = sapintegrationsuite_api_artifact.deliveries.version
  virtual_host     = "partner-apis"

  timeouts {
    create = "5m"
  }
}
