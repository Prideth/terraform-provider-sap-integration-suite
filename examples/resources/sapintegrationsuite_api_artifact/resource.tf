# Needs enable_unofficial = true in the provider block: SAP does not document
# the API artifact requests; they are known from the tenant $metadata.

# An API that SAP generates from these attributes. Every change replaces it,
# except save_as_version.
resource "sapintegrationsuite_api_artifact" "sales_orders" {
  package_id    = sapintegrationsuite_integration_package.apis.id
  artifact_id   = "SalesOrders"
  name          = "Sales Orders"
  description   = "Sales order API for partner portals."
  service_type  = "REST"
  api_base_path = "/sales-orders"
  url           = "https://erp.example.com/api/sales-orders"
}

# An API built in the Integration Suite UI and downloaded as a bundle, with
# its policies. SAP writes artifact_id into the bundle's manifest.
resource "sapintegrationsuite_api_artifact" "deliveries" {
  package_id      = sapintegrationsuite_integration_package.apis.id
  artifact_id     = "Deliveries"
  name            = "Deliveries"
  api_base_path   = "/deliveries"
  url             = "https://erp.example.com/api/deliveries"
  content         = "${path.module}/apis/deliveries.zip"
  content_hash    = filesha256("${path.module}/apis/deliveries.zip")
  save_as_version = "1.1.0"
}

# A reusable API for other API artifacts; it has no backend URL of its own.
resource "sapintegrationsuite_api_artifact" "auth_check" {
  package_id    = sapintegrationsuite_integration_package.apis.id
  artifact_id   = "AuthCheck"
  name          = "Authorization check"
  service_type  = "REST"
  api_base_path = "/auth-check"
  reusable      = true
}
