package cloudintegration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	v2 "github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/odata/v2"
)

// apiDesigntimeArtifactsEntitySet holds the API artifacts of SAP's API-centric
// integration, which run on the Integration Cell. It appeared in a tenant's
// $metadata in November 2026; SAP documents none of its requests. Everything
// below follows tenant probes of 2026-11-14 (.specs PENDING #79, #80).
const apiDesigntimeArtifactsEntitySet = "APIDesigntimeArtifacts"

// APIArtifact is the wire representation of an APIDesigntimeArtifacts
// entity. The timestamps and the user fields SAP fills are left out, and so
// is ArtifactContent: a read never returns the bundle, which is the media
// resource ($value).
//
// A read returns ApiBasePath and Url as null even when the create sent them
// and the create answer echoed them (tenant, 2026-11-14), so callers must not
// treat a null here as drift.
type APIArtifact struct {
	ID            string `json:"Id"`
	Version       string `json:"Version,omitempty"`
	PackageID     string `json:"PackageId,omitempty"`
	Name          string `json:"Name,omitempty"`
	Description   string `json:"Description,omitempty"`
	ShortText     string `json:"ShortText,omitempty"`
	LocationID    string `json:"LocationId,omitempty"`
	ServiceType   string `json:"ServiceType,omitempty"`
	APIBasePath   string `json:"ApiBasePath,omitempty"`
	URL           string `json:"Url,omitempty"`
	VirtualHost   string `json:"VirtualHost,omitempty"`
	APIState      string `json:"ApiState,omitempty"`
	APIProvider   string `json:"ApiProvider,omitempty"`
	RelativeURL   string `json:"RelativeUrl,omitempty"`
	APIVersion    string `json:"ApiVersion,omitempty"`
	IsReusableAPI bool   `json:"IsReusableAPI"`
}

// APIArtifactCreate is the create body. SAP names its required fields one
// 400 at a time: ServiceType ("Accepted values are: REST, SOAP, OData"),
// LocationId (the runtime, "integrationcell"), ApiBasePath and Url; a
// reusable API needs ApiBasePath but no Url. Without content SAP generates
// the whole bundle (OpenAPI definition and the flow behind it). With content
// it writes the artifact ID into the bundle's MANIFEST, whatever
// Bundle-SymbolicName the upload had; a bundle without SAP's generated flow
// is refused with INVALID_API_ARTIFACT_NO_INTEGRATION_FLOW.
type APIArtifactCreate struct {
	ID            string `json:"Id"`
	Name          string `json:"Name"`
	PackageID     string `json:"PackageId"`
	Description   string `json:"Description,omitempty"`
	LocationID    string `json:"LocationId"`
	ServiceType   string `json:"ServiceType,omitempty"`
	APIBasePath   string `json:"ApiBasePath,omitempty"`
	URL           string `json:"Url,omitempty"`
	VirtualHost   string `json:"VirtualHost,omitempty"`
	IsReusableAPI bool   `json:"IsReusableAPI,omitempty"`
	Content       string `json:"ArtifactContent,omitempty"`
}

// IntegrationCellLocation is the location ID of the Integration Cell, both
// as the LocationId of an API artifact and as the runtime location under
// which its deployments are listed (/location/integrationcell/api/v1).
const IntegrationCellLocation = "integrationcell"

// API artifact service types the create accepts, as SAP's 400 names them.
var APIArtifactServiceTypes = []string{"REST", "SOAP", "OData"}

func apiArtifactPath(id, version string) (string, error) {
	key, err := designtimeArtifactKey(id, version)
	if err != nil {
		return "", err
	}
	return v2.BuildPath(apiDesigntimeArtifactsEntitySet, key, ""), nil
}

// ListPackageAPIArtifacts lists the API artifacts of a package. The entity
// set itself answers a list with 501; only the package navigation lists.
func (c *Client) ListPackageAPIArtifacts(ctx context.Context, packageID string) ([]APIArtifact, error) {
	return v2.GetAllPages[APIArtifact](ctx, c.odata,
		v2.BuildPath(integrationPackagesEntitySet, v2.KeyPredicate(packageID), "")+"/"+apiDesigntimeArtifactsEntitySet)
}

// GetAPIArtifact reads an API artifact. version "active" (or empty) reads
// the current version; SAP answers it with the real version number.
func (c *Client) GetAPIArtifact(ctx context.Context, id, version string) (*APIArtifact, error) {
	if version == "" {
		version = activeVersion
	}
	path, err := apiArtifactPath(id, version)
	if err != nil {
		return nil, err
	}
	body, err := c.odata.Get(ctx, path)
	if err != nil {
		return nil, err
	}
	var a APIArtifact
	if err := v2.DecodeEntity(body, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// GetAPIArtifactContent downloads the bundle ($value) of the active version.
func (c *Client) GetAPIArtifactContent(ctx context.Context, id string) ([]byte, error) {
	path, err := apiArtifactPath(id, activeVersion)
	if err != nil {
		return nil, err
	}
	content, err := c.odata.Get(ctx, path+"/$value")
	if err != nil {
		return nil, fmt.Errorf("cloudintegration: reading the API artifact bundle: %w", err)
	}
	return content, nil
}

// CreateAPIArtifact creates an API artifact, from content when it is not
// empty, and reads it back: the create answer echoes the request, while the
// read shows what SAP stored.
func (c *Client) CreateAPIArtifact(ctx context.Context, create APIArtifactCreate, content []byte) (*APIArtifact, error) {
	if len(content) > 0 {
		create.Content = base64.StdEncoding.EncodeToString(content)
	}
	if create.LocationID == "" {
		create.LocationID = IntegrationCellLocation
	}
	payload, err := json.Marshal(create)
	if err != nil {
		return nil, fmt.Errorf("cloudintegration: encoding API artifact: %w", err)
	}
	if _, err := c.odata.Post(ctx, apiDesigntimeArtifactsEntitySet, payload); err != nil {
		return nil, err
	}
	return c.GetAPIArtifact(ctx, create.ID, activeVersion)
}

// There is no UpdateAPIArtifact: every update a tenant was offered (PUT with
// name and content, content alone, description, base path and virtual host,
// name alone; MERGE; PATCH) answered 501 "Not implemented" and changed
// nothing (2026-11-14). A changed artifact has to be created anew.

// SaveAPIArtifactAsVersion gives an API artifact an explicit version. Like a
// value mapping, an API artifact has one version: a tenant answered 200 with
// an empty body and relabeled it, the MANIFEST's Bundle-Version included,
// even to a lower number; the old number then answered 404.
func (c *Client) SaveAPIArtifactAsVersion(ctx context.Context, id, version string) (*APIArtifact, error) {
	return saveAsVersion(ctx, c, "APIDesigntimeArtifactSaveAsVersion", id, version,
		func() (*APIArtifact, error) { return c.GetAPIArtifact(ctx, id, activeVersion) })
}

// ValidateAPIArtifact runs SAP's checks on an API artifact version and
// returns SAP's result text. A tenant answered 202 "Check execution result:
// Passed" for artifacts created with and without content.
func (c *Client) ValidateAPIArtifact(ctx context.Context, id, version string) (string, error) {
	path := fmt.Sprintf("ValidateAPIDesigntimeArtifact?Id='%s'&Version='%s'", v2.EscapeLiteral(id), v2.EscapeLiteral(version))
	body, err := c.odata.Post(ctx, path, nil)
	if err != nil {
		return "", err
	}
	return functionResultText(body), nil
}

// APIArtifactValidationPassed reports whether a validation result says the
// checks passed.
func APIArtifactValidationPassed(result string) bool {
	return strings.Contains(strings.ToLower(result), "passed")
}

// DeleteAPIArtifact deletes an API artifact. Deleting does not undeploy it:
// a deployment kept running after its design-time artifact was deleted
// (tenant, 2026-11-14).
func (c *Client) DeleteAPIArtifact(ctx context.Context, id string) error {
	path, err := apiArtifactPath(id, activeVersion)
	if err != nil {
		return err
	}
	return c.odata.Delete(ctx, path)
}

// DeployAPIArtifact deploys an API artifact version to the Integration Cell
// and returns the task to follow in BuildAndDeployStatus. virtualHost may be
// empty; a tenant then deployed to the default virtual host. An unknown
// virtual host answered 500 "internal error", an unknown version 404.
func (c *Client) DeployAPIArtifact(ctx context.Context, id, version, virtualHost string) (taskID string, err error) {
	path := fmt.Sprintf("DeployAPIDesigntimeArtifact?Id='%s'&Version='%s'", v2.EscapeLiteral(id), v2.EscapeLiteral(version))
	if virtualHost != "" {
		path += fmt.Sprintf("&VirtualHost='%s'", v2.EscapeLiteral(virtualHost))
	}
	body, err := c.odata.Post(ctx, path, nil)
	if err != nil {
		return "", err
	}
	return deployTaskID(body), nil
}

// functionResultText reads the Edm.String result of a function import, as
// bare text or in the OData JSON form {"d": {"<function>": "..."}}.
func functionResultText(body []byte) string {
	var wrapped struct {
		D map[string]json.RawMessage `json:"d"`
	}
	if json.Unmarshal(body, &wrapped) == nil {
		for _, raw := range wrapped.D {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				return s
			}
		}
	}
	return strings.TrimSpace(string(body))
}
