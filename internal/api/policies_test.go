package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/orkestra/internal/policy"
	"github.com/orkestra/internal/registry"
)

// doJSON sends a request with an optional JSON body and returns the recorder.
func doJSON(t *testing.T, srv *Server, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()

	var reader *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("failed to encode body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}

	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	newRouter(srv).ServeHTTP(rec, req)
	return rec
}

func TestPolicyCRUD(t *testing.T) {
	srv, _ := setupTestServer(t)

	body := policy.Policy{
		Name:         "web-tier",
		Description:  "web workloads, two biggest clusters",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 2,
	}

	rec := doJSON(t, srv, http.MethodPost, "/api/v1/policies", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created policy.Policy
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if created.CreatedAt.IsZero() {
		t.Error("expected the server to stamp the creation time")
	}

	// Creating the same policy twice is a conflict.
	if rec := doJSON(t, srv, http.MethodPost, "/api/v1/policies", body); rec.Code != http.StatusConflict {
		t.Errorf("expected status 409, got %d: %s", rec.Code, rec.Body.String())
	}

	// PUT replaces it.
	body.ClusterCount = 3
	rec = doJSON(t, srv, http.MethodPut, "/api/v1/policies/web-tier", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, srv, http.MethodGet, "/api/v1/policies/web-tier", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var fetched policy.Policy
	if err := json.NewDecoder(rec.Body).Decode(&fetched); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if fetched.ClusterCount != 3 {
		t.Errorf("expected the replaced policy, got %+v", fetched)
	}

	rec = doJSON(t, srv, http.MethodGet, "/api/v1/policies", nil)
	var list []policy.Policy
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatalf("failed to decode list: %v", err)
	}
	if len(list) != 1 || list[0].Name != "web-tier" {
		t.Errorf("expected one policy in the list, got %+v", list)
	}

	if rec := doJSON(t, srv, http.MethodDelete, "/api/v1/policies/web-tier", nil); rec.Code != http.StatusNoContent {
		t.Errorf("expected status 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, srv, http.MethodGet, "/api/v1/policies/web-tier", nil); rec.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", rec.Code)
	}
	if rec := doJSON(t, srv, http.MethodDelete, "/api/v1/policies/web-tier", nil); rec.Code != http.StatusNotFound {
		t.Errorf("expected status 404 deleting a missing policy, got %d", rec.Code)
	}
}

func TestCreatePolicyRejectsInvalidPolicies(t *testing.T) {
	srv, _ := setupTestServer(t)

	rec := doJSON(t, srv, http.MethodPost, "/api/v1/policies", policy.Policy{Name: "Not A Label"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, srv, http.MethodPost, "/api/v1/policies", policy.Policy{Name: "web", ClusterCount: -1})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected status 400 for a negative count, got %d", rec.Code)
	}
}

func TestPutPolicyRejectsANameMismatch(t *testing.T) {
	srv, _ := setupTestServer(t)

	rec := doJSON(t, srv, http.MethodPut, "/api/v1/policies/web", policy.Policy{Name: "other"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPutPolicyTakesTheNameFromTheURL(t *testing.T) {
	srv, _ := setupTestServer(t)

	rec := doJSON(t, srv, http.MethodPut, "/api/v1/policies/web", policy.Policy{ClusterCount: 1})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var stored policy.Policy
	if err := json.NewDecoder(rec.Body).Decode(&stored); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if stored.Name != "web" {
		t.Errorf("expected the name from the URL, got %q", stored.Name)
	}
}

func TestGetPolicyPlacementExplainsTheChoice(t *testing.T) {
	srv, kubeconfigPath := setupTestServer(t)

	for _, c := range []struct {
		name     string
		labels   map[string]string
		cpuMilli int64
	}{
		{"big", map[string]string{"tier": "web"}, 8000},
		{"small", map[string]string{"tier": "web"}, 2000},
		{"batch", map[string]string{"tier": "batch"}, 16000},
	} {
		if _, err := srv.registry.Register(c.name, kubeconfigPath, c.labels); err != nil {
			t.Fatalf("Register(%q) failed: %v", c.name, err)
		}
		err := srv.registry.UpdateHealth(c.name, registry.Health{
			Status:              registry.StatusHealthy,
			NodeCount:           1,
			ReadyNodes:          1,
			AllocatableCPUMilli: c.cpuMilli,
		})
		if err != nil {
			t.Fatalf("UpdateHealth(%q) failed: %v", c.name, err)
		}
	}

	if _, err := srv.policies.Create(&policy.Policy{
		Name:         "web-tier",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 1,
	}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	rec := doJSON(t, srv, http.MethodGet, "/api/v1/policies/web-tier/placement", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var decision policy.Decision
	if err := json.NewDecoder(rec.Body).Decode(&decision); err != nil {
		t.Fatalf("failed to decode decision: %v", err)
	}
	if len(decision.Clusters) != 1 || decision.Clusters[0] != "big" {
		t.Errorf("expected the largest matching cluster, got %v", decision.Clusters)
	}
	if len(decision.Candidates) != 3 {
		t.Errorf("expected every cluster to be explained, got %d", len(decision.Candidates))
	}
}

func TestGetPolicyPlacementWithNoEligibleClustersIsNotAnError(t *testing.T) {
	srv, _ := setupTestServer(t)

	if _, err := srv.policies.Create(&policy.Policy{
		Name:        "web-tier",
		MatchLabels: map[string]string{"tier": "web"},
	}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	rec := doJSON(t, srv, http.MethodGet, "/api/v1/policies/web-tier/placement", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var decision policy.Decision
	if err := json.NewDecoder(rec.Body).Decode(&decision); err != nil {
		t.Fatalf("failed to decode decision: %v", err)
	}
	if len(decision.Clusters) != 0 || decision.Warning == "" {
		t.Errorf("expected an empty placement with a warning, got %+v", decision)
	}
}

func TestGetPolicyPlacementUnknownPolicy(t *testing.T) {
	srv, _ := setupTestServer(t)

	if rec := doJSON(t, srv, http.MethodGet, "/api/v1/policies/missing/placement", nil); rec.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", rec.Code)
	}
}
