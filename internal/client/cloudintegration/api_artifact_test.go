package cloudintegration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const apiArtifactEntity = `{"d":{"Id":"SalesOrders","Version":"1.0.0","LocationId":"integrationcell","Url":null,
	"ApiBasePath":null,"ServiceType":"REST","VirtualHost":"default","IsReusableAPI":false,"PackageId":"APIs",
	"Name":"Sales Orders","Description":"Orders"}}`

// The create sends the fields a tenant required, with LocationId defaulted to
// the Integration Cell and the content base64-encoded, then reads back.
func TestCreateAPIArtifact_SendsWhatTheTenantRequiresAndReadsBack(t *testing.T) {
	var body map[string]any
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(raw)
			return
		}
		_, _ = w.Write([]byte(apiArtifactEntity))
	}))
	defer server.Close()

	a, err := New(http.DefaultClient, server.URL).CreateAPIArtifact(context.Background(), APIArtifactCreate{
		ID: "SalesOrders", Name: "Sales Orders", PackageID: "APIs", ServiceType: "REST",
		APIBasePath: "/sales-orders", URL: "https://erp.example.com",
	}, []byte("zip"))
	if err != nil {
		t.Fatal(err)
	}
	if body["LocationId"] != "integrationcell" || body["ArtifactContent"] != "emlw" || body["ApiBasePath"] != "/sales-orders" {
		t.Errorf("create body = %v", body)
	}
	if _, sent := body["IsReusableAPI"]; sent {
		t.Errorf("IsReusableAPI false must be left out: %v", body)
	}
	want := []string{
		"POST /api/v1/APIDesigntimeArtifacts",
		"GET /api/v1/APIDesigntimeArtifacts(Id='SalesOrders',Version='active')",
	}
	if len(requests) != 2 || requests[0] != want[0] || requests[1] != want[1] {
		t.Errorf("requests = %v, want %v", requests, want)
	}
	if a.Version != "1.0.0" || a.ServiceType != "REST" || a.APIBasePath != "" {
		t.Errorf("artifact = %+v", a)
	}
}

func TestAPIArtifactFunctions_UseTheMetadataParameters(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/v1/ValidateAPIDesigntimeArtifact":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte("Check execution result: Passed"))
		case "/api/v1/DeployAPIDesigntimeArtifact":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte("3fa84088-4e6b-4abc-54bb-560d1e198402"))
		case "/api/v1/APIDesigntimeArtifactSaveAsVersion":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/IntegrationPackages('APIs')/APIDesigntimeArtifacts":
			_, _ = w.Write([]byte(`{"d":{"results":[]}}`))
		default:
			_, _ = w.Write([]byte(apiArtifactEntity))
		}
	}))
	defer server.Close()
	c := New(http.DefaultClient, server.URL)
	ctx := context.Background()

	result, err := c.ValidateAPIArtifact(ctx, "SalesOrders", "1.0.0")
	if err != nil || !APIArtifactValidationPassed(result) {
		t.Errorf("validate = %q, %v", result, err)
	}
	task, err := c.DeployAPIArtifact(ctx, "SalesOrders", "1.0.0", "partner-apis")
	if err != nil || task != "3fa84088-4e6b-4abc-54bb-560d1e198402" {
		t.Errorf("deploy task = %q, %v", task, err)
	}
	if _, err := c.DeployAPIArtifact(ctx, "SalesOrders", "1.0.0", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveAPIArtifactAsVersion(ctx, "SalesOrders", "1.0.3"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListPackageAPIArtifacts(ctx, "APIs"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /api/v1/ValidateAPIDesigntimeArtifact?Id='SalesOrders'&Version='1.0.0'",
		"POST /api/v1/DeployAPIDesigntimeArtifact?Id='SalesOrders'&Version='1.0.0'&VirtualHost='partner-apis'",
		"POST /api/v1/DeployAPIDesigntimeArtifact?Id='SalesOrders'&Version='1.0.0'",
		"POST /api/v1/APIDesigntimeArtifactSaveAsVersion?Id='SalesOrders'&SaveAsVersion='1.0.3'",
		"GET /api/v1/APIDesigntimeArtifacts(Id='SalesOrders',Version='active')",
		"GET /api/v1/IntegrationPackages('APIs')/APIDesigntimeArtifacts",
	}
	if len(got) != len(want) {
		t.Fatalf("requests = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("request %d = %s, want %s", i, got[i], want[i])
		}
	}
}

// Under the Integration Cell's root only the list shows a deployment.
func TestFindRuntimeArtifact_ReadsTheList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/location/integrationcell/api/v1/IntegrationRuntimeArtifacts" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"d":{"results":[{"Id":"SalesOrders","Version":"1.0.0","Type":"REST_API","Status":"STARTED"}]}}`))
	}))
	defer server.Close()
	ic, err := New(http.DefaultClient, server.URL).AtLocation(IntegrationCellLocation)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ic.FindRuntimeArtifact(context.Background(), "SalesOrders")
	if err != nil || a.Status != StatusStarted || a.Type != "REST_API" {
		t.Errorf("artifact = %+v, %v", a, err)
	}
	_, err = ic.FindRuntimeArtifact(context.Background(), "Missing")
	if apiErr, ok := err.(interface{ IsNotFound() bool }); !ok || !apiErr.IsNotFound() {
		t.Errorf("missing deployment: err = %v, want a 404", err)
	}
}

func TestFunctionResultText_ReadsBothForms(t *testing.T) {
	if got := functionResultText([]byte(`{"d":{"ValidateAPIDesigntimeArtifact":"Check execution result: Passed"}}`)); got != "Check execution result: Passed" {
		t.Errorf("JSON form: %q", got)
	}
	if got := functionResultText([]byte("  Check execution result: Passed\n")); got != "Check execution result: Passed" {
		t.Errorf("text form: %q", got)
	}
}
