package client

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orkestra/internal/api"
	"github.com/orkestra/internal/health"
	"github.com/orkestra/internal/policy"
	"github.com/orkestra/internal/propagation"
	"github.com/orkestra/internal/registry"
	"github.com/sirupsen/logrus"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
)

const testKubeconfig = `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://localhost:6443
  name: test-cluster
contexts:
- context:
    cluster: test-cluster
    user: test-user
  name: test-context
current-context: test-context
users:
- name: test-user
  user:
    token: test-token
`

const testManifest = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
      - name: web
        image: nginx:1.25
`

// newTestClient starts a real API server backed by one fake cluster client
// and returns a Client pointed at it, plus a kubeconfig path to register.
func newTestClient(t *testing.T) (*Client, string) {
	t.Helper()

	kubeconfigPath := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kubeconfigPath, []byte(testKubeconfig), 0600); err != nil {
		t.Fatalf("failed to write kubeconfig: %v", err)
	}

	cs := fake.NewSimpleClientset()
	factory := func(string) (kubernetes.Interface, error) { return cs, nil }

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	reg := registry.NewRegistry(factory)
	policies := policy.NewStore()
	srv := api.NewServer(0, reg,
		health.NewAggregator(reg, factory, 0, logger),
		propagation.NewEngine(reg, policies, factory, logger),
		policies,
		logger)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	return New(ts.URL + "/"), kubeconfigPath
}

func TestClusterRoundTrip(t *testing.T) {
	c, kubeconfig := newTestClient(t)

	cluster, err := c.RegisterCluster("cluster-a", kubeconfig, map[string]string{"region": "eu-west"})
	if err != nil {
		t.Fatalf("RegisterCluster failed: %v", err)
	}
	if cluster.Endpoint != "https://localhost:6443" {
		t.Errorf("unexpected endpoint %q", cluster.Endpoint)
	}
	if cluster.Labels["region"] != "eu-west" {
		t.Errorf("expected the registered labels back, got %v", cluster.Labels)
	}

	relabelled, err := c.SetClusterLabels("cluster-a", map[string]string{"tier": "gold"})
	if err != nil {
		t.Fatalf("SetClusterLabels failed: %v", err)
	}
	if _, stale := relabelled.Labels["region"]; stale || relabelled.Labels["tier"] != "gold" {
		t.Errorf("expected labels to be replaced, got %v", relabelled.Labels)
	}

	clusters, err := c.ListClusters()
	if err != nil {
		t.Fatalf("ListClusters failed: %v", err)
	}
	if len(clusters) != 1 || clusters[0].Name != "cluster-a" {
		t.Errorf("expected [cluster-a], got %+v", clusters)
	}
}

func TestServerErrorMessageIsReturned(t *testing.T) {
	c, kubeconfig := newTestClient(t)

	if _, err := c.RegisterCluster("dup", kubeconfig, nil); err != nil {
		t.Fatalf("RegisterCluster failed: %v", err)
	}
	_, err := c.RegisterCluster("dup", kubeconfig, nil)
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Errorf("expected the server's conflict message, got %v", err)
	}
}

func TestDeploymentRoundTrip(t *testing.T) {
	c, kubeconfig := newTestClient(t)
	if _, err := c.RegisterCluster("cluster-a", kubeconfig, nil); err != nil {
		t.Fatalf("RegisterCluster failed: %v", err)
	}

	resp, err := c.Propagate(testManifest, []string{"cluster-a"})
	if err != nil {
		t.Fatalf("Propagate failed: %v", err)
	}
	if resp.Name != "web" || len(resp.Results) != 1 || resp.Results[0].Action != propagation.ActionCreated {
		t.Errorf("unexpected propagate response: %+v", resp)
	}

	records, err := c.ListDeployments()
	if err != nil {
		t.Fatalf("ListDeployments failed: %v", err)
	}
	if len(records) != 1 {
		t.Errorf("expected 1 record, got %d", len(records))
	}

	status, err := c.DeploymentStatus("default", "web")
	if err != nil {
		t.Fatalf("DeploymentStatus failed: %v", err)
	}
	if len(status.Statuses) != 1 || status.Statuses[0].Cluster != "cluster-a" {
		t.Errorf("unexpected status: %+v", status)
	}

	if _, err := c.DeploymentStatus("default", "missing"); err == nil {
		t.Error("expected error for unknown deployment")
	}
}

func TestUnreachableServer(t *testing.T) {
	c := New("http://127.0.0.1:1")
	_, err := c.ListClusters()
	if err == nil || !strings.Contains(err.Error(), "cannot reach Orkestra server") {
		t.Errorf("expected a helpful connection error, got %v", err)
	}
}

func TestPolicyRoundTrip(t *testing.T) {
	c, kubeconfig := newTestClient(t)

	if _, err := c.RegisterCluster("cluster-a", kubeconfig, map[string]string{"tier": "web"}); err != nil {
		t.Fatalf("RegisterCluster failed: %v", err)
	}

	created, err := c.CreatePolicy(&policy.Policy{
		Name:         "web-tier",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 1,
	})
	if err != nil {
		t.Fatalf("CreatePolicy failed: %v", err)
	}
	if created.Name != "web-tier" {
		t.Errorf("unexpected policy %+v", created)
	}

	policies, err := c.ListPolicies()
	if err != nil {
		t.Fatalf("ListPolicies failed: %v", err)
	}
	if len(policies) != 1 {
		t.Fatalf("expected one policy, got %+v", policies)
	}

	replaced, err := c.PutPolicy(&policy.Policy{Name: "web-tier", ClusterCount: 2})
	if err != nil {
		t.Fatalf("PutPolicy failed: %v", err)
	}
	if replaced.ClusterCount != 2 {
		t.Errorf("policy not replaced: %+v", replaced)
	}

	// The cluster has not been health-checked yet, so it is still eligible
	// but ranked behind any probed cluster.
	decision, err := c.PolicyPlacement("web-tier")
	if err != nil {
		t.Fatalf("PolicyPlacement failed: %v", err)
	}
	if len(decision.Clusters) != 1 || decision.Clusters[0] != "cluster-a" {
		t.Errorf("unexpected placement %+v", decision)
	}

	if err := c.DeletePolicy("web-tier"); err != nil {
		t.Fatalf("DeletePolicy failed: %v", err)
	}
	if _, err := c.GetPolicy("web-tier"); err == nil {
		t.Error("expected an error for a deleted policy")
	}
}

func TestPropagateByPolicy(t *testing.T) {
	c, kubeconfig := newTestClient(t)

	if _, err := c.RegisterCluster("cluster-a", kubeconfig, map[string]string{"tier": "web"}); err != nil {
		t.Fatalf("RegisterCluster failed: %v", err)
	}
	if _, err := c.CreatePolicy(&policy.Policy{
		Name:        "web-tier",
		MatchLabels: map[string]string{"tier": "web"},
	}); err != nil {
		t.Fatalf("CreatePolicy failed: %v", err)
	}

	resp, err := c.PropagateByPolicy(testManifest, "web-tier")
	if err != nil {
		t.Fatalf("PropagateByPolicy failed: %v", err)
	}
	if resp.Policy != "web-tier" || resp.Placement == nil {
		t.Fatalf("expected the policy and placement in the response, got %+v", resp)
	}
	if len(resp.Results) != 1 || resp.Results[0].Cluster != "cluster-a" {
		t.Errorf("unexpected results %+v", resp.Results)
	}

	records, err := c.ListDeployments()
	if err != nil {
		t.Fatalf("ListDeployments failed: %v", err)
	}
	if len(records) != 1 || records[0].Policy != "web-tier" {
		t.Errorf("expected the record to name the policy, got %+v", records)
	}
}
