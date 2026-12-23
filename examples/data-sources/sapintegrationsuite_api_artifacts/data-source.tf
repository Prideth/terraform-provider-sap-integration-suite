# Needs enable_unofficial = true in the provider block.
data "sapintegrationsuite_api_artifacts" "apis" {
  package_id = "APIs"
}

# Artifact ID -> version, for example to find APIs built in the UI.
output "api_versions" {
  value = { for a in data.sapintegrationsuite_api_artifacts.apis.artifacts : a.artifact_id => a.version }
}
