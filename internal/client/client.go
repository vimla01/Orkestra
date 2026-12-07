// Package client is a thin HTTP client for the Orkestra control plane API,
// used by the CLI so that commands act on the running server's state.
package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/orkestra/internal/api"
	"github.com/orkestra/internal/policy"
	"github.com/orkestra/internal/propagation"
	"github.com/orkestra/internal/registry"
)

// requestTimeout stays above the server's 15s write timeout so the server,
// not the client, decides when a slow request has failed.
const requestTimeout = 20 * time.Second

// Client talks to an Orkestra control plane over its REST API.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// New creates a Client for the control plane at baseURL,
// e.g. "http://localhost:8080".
func New(baseURL string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: requestTimeout},
	}
}

// RegisterCluster registers a cluster with the control plane. The kubeconfig
// path is read by the server, so it must be valid on the server's filesystem.
func (c *Client) RegisterCluster(name, kubeconfigPath string, labels map[string]string) (*registry.ClusterInfo, error) {
	var cluster registry.ClusterInfo
	body := api.RegisterClusterRequest{Name: name, KubeconfigPath: kubeconfigPath, Labels: labels}
	if err := c.do(http.MethodPost, "/api/v1/clusters", body, &cluster); err != nil {
		return nil, err
	}
	return &cluster, nil
}

// SetClusterLabels replaces a registered cluster's labels.
func (c *Client) SetClusterLabels(name string, labels map[string]string) (*registry.ClusterInfo, error) {
	var cluster registry.ClusterInfo
	path := "/api/v1/clusters/" + url.PathEscape(name) + "/labels"
	if err := c.do(http.MethodPut, path, api.SetClusterLabelsRequest{Labels: labels}, &cluster); err != nil {
		return nil, err
	}
	return &cluster, nil
}

// ListClusters returns all registered clusters.
func (c *Client) ListClusters() ([]registry.ClusterInfo, error) {
	var clusters []registry.ClusterInfo
	if err := c.do(http.MethodGet, "/api/v1/clusters", nil, &clusters); err != nil {
		return nil, err
	}
	return clusters, nil
}

// CreatePolicy stores a new propagation policy.
func (c *Client) CreatePolicy(p *policy.Policy) (*policy.Policy, error) {
	var created policy.Policy
	if err := c.do(http.MethodPost, "/api/v1/policies", p, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

// PutPolicy creates or replaces a policy by name.
func (c *Client) PutPolicy(p *policy.Policy) (*policy.Policy, error) {
	var stored policy.Policy
	if err := c.do(http.MethodPut, policyPath(p.Name), p, &stored); err != nil {
		return nil, err
	}
	return &stored, nil
}

// ListPolicies returns every stored policy.
func (c *Client) ListPolicies() ([]policy.Policy, error) {
	var policies []policy.Policy
	if err := c.do(http.MethodGet, "/api/v1/policies", nil, &policies); err != nil {
		return nil, err
	}
	return policies, nil
}

// GetPolicy returns one policy by name.
func (c *Client) GetPolicy(name string) (*policy.Policy, error) {
	var p policy.Policy
	if err := c.do(http.MethodGet, policyPath(name), nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// DeletePolicy removes a policy.
func (c *Client) DeletePolicy(name string) error {
	return c.do(http.MethodDelete, policyPath(name), nil, nil)
}

// PolicyPlacement returns the clusters a policy would choose right now,
// without propagating anything.
func (c *Client) PolicyPlacement(name string) (*policy.Decision, error) {
	var decision policy.Decision
	if err := c.do(http.MethodGet, policyPath(name)+"/placement", nil, &decision); err != nil {
		return nil, err
	}
	return &decision, nil
}

// policyPath builds the API path for one policy.
func policyPath(name string) string {
	return "/api/v1/policies/" + url.PathEscape(name)
}

// Propagate sends a deployment manifest to be applied to the named clusters.
func (c *Client) Propagate(manifest string, clusters []string) (*api.PropagateResponse, error) {
	return c.propagate(api.PropagateRequest{Manifest: manifest, Clusters: clusters})
}

// PropagateByPolicy sends a deployment manifest to be applied to whichever
// clusters the named policy chooses.
func (c *Client) PropagateByPolicy(manifest, policyName string) (*api.PropagateResponse, error) {
	return c.propagate(api.PropagateRequest{Manifest: manifest, Policy: policyName})
}

// propagate posts a propagation request.
func (c *Client) propagate(body api.PropagateRequest) (*api.PropagateResponse, error) {
	var resp api.PropagateResponse
	if err := c.do(http.MethodPost, "/api/v1/deployments", body, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListDeployments returns every recorded propagation.
func (c *Client) ListDeployments() ([]propagation.Record, error) {
	var records []propagation.Record
	if err := c.do(http.MethodGet, "/api/v1/deployments", nil, &records); err != nil {
		return nil, err
	}
	return records, nil
}

// DeploymentStatus returns a deployment's live rollout state per cluster.
func (c *Client) DeploymentStatus(namespace, name string) (*propagation.DeploymentStatus, error) {
	var status propagation.DeploymentStatus
	path := "/api/v1/deployments/" + url.PathEscape(namespace) + "/" + url.PathEscape(name)
	if err := c.do(http.MethodGet, path, nil, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

// do sends a JSON request and decodes a successful JSON response into out.
// Non-2xx responses are returned as errors carrying the server's message.
func (c *Client) do(method, path string, in, out interface{}) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("failed to encode request: %w", err)
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("failed to build request: %w", err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach Orkestra server at %s (is `orkestra serve` running?): %w", c.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(resp.Body).Decode(&apiErr) == nil && apiErr.Error != "" {
			return fmt.Errorf("%s", apiErr.Error)
		}
		return fmt.Errorf("server returned %s", resp.Status)
	}

	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}
	return nil
}
