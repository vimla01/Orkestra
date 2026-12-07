package registry

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
)

// minimalKubeconfig is a valid kubeconfig YAML that points at localhost:6443.
const minimalKubeconfig = `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://localhost:6443
    insecure-skip-tls-verify: true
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
    token: fake-token
`

// writeTempKubeconfig writes a minimal kubeconfig file into a temporary
// directory and returns the file path.
func writeTempKubeconfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "kubeconfig")
	if err := os.WriteFile(path, []byte(minimalKubeconfig), 0600); err != nil {
		t.Fatalf("failed to write temp kubeconfig: %v", err)
	}
	return path
}

// mockClientFactory returns a fake clientset regardless of the kubeconfig path.
func mockClientFactory(_ string) (kubernetes.Interface, error) {
	return fake.NewSimpleClientset(), nil
}

func TestRegister(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	info, err := r.Register("cluster-a", kubeconfig, nil)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if info.Name != "cluster-a" {
		t.Errorf("expected name %q, got %q", "cluster-a", info.Name)
	}
	if info.Status != "Unknown" {
		t.Errorf("expected status %q, got %q", "Unknown", info.Status)
	}
	if info.Endpoint != "https://localhost:6443" {
		t.Errorf("expected endpoint %q, got %q", "https://localhost:6443", info.Endpoint)
	}
}

func TestRegisterDuplicate(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("dup", kubeconfig, nil); err != nil {
		t.Fatalf("first Register failed: %v", err)
	}

	_, err := r.Register("dup", kubeconfig, nil)
	if err == nil {
		t.Fatal("expected error when registering duplicate cluster, got nil")
	}
}

func TestDeregister(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("to-remove", kubeconfig, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if err := r.Deregister("to-remove"); err != nil {
		t.Fatalf("Deregister failed: %v", err)
	}

	_, err := r.Get("to-remove")
	if err == nil {
		t.Fatal("expected error after deregistering cluster, got nil")
	}
}

func TestDeregisterNotFound(t *testing.T) {
	r := NewRegistry(mockClientFactory)

	err := r.Deregister("nonexistent")
	if err == nil {
		t.Fatal("expected error when deregistering non-existent cluster, got nil")
	}
}

func TestGet(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("get-me", kubeconfig, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	info, err := r.Get("get-me")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}

	if info.Name != "get-me" {
		t.Errorf("expected name %q, got %q", "get-me", info.Name)
	}
	if info.KubeconfigPath != kubeconfig {
		t.Errorf("expected kubeconfigPath %q, got %q", kubeconfig, info.KubeconfigPath)
	}
	if info.Endpoint != "https://localhost:6443" {
		t.Errorf("expected endpoint %q, got %q", "https://localhost:6443", info.Endpoint)
	}
	if info.RegisteredAt.IsZero() {
		t.Error("expected RegisteredAt to be set")
	}
}

func TestGetNotFound(t *testing.T) {
	r := NewRegistry(mockClientFactory)

	_, err := r.Get("missing")
	if err == nil {
		t.Fatal("expected error when getting non-existent cluster, got nil")
	}
}

func TestList(t *testing.T) {
	r := NewRegistry(mockClientFactory)

	names := []string{"alpha", "beta", "gamma"}
	for _, name := range names {
		kubeconfig := writeTempKubeconfig(t)
		if _, err := r.Register(name, kubeconfig, nil); err != nil {
			t.Fatalf("Register(%q) failed: %v", name, err)
		}
	}

	list := r.List()
	if len(list) != 3 {
		t.Fatalf("expected 3 clusters, got %d", len(list))
	}

	// Verify all names are present.
	found := make(map[string]bool)
	for _, info := range list {
		found[info.Name] = true
	}
	for _, name := range names {
		if !found[name] {
			t.Errorf("cluster %q not found in list", name)
		}
	}
}

func TestUpdateHealth(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("health-test", kubeconfig, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if err := r.UpdateHealth("health-test", Health{Status: StatusHealthy, NodeCount: 5, ReadyNodes: 4}); err != nil {
		t.Fatalf("UpdateHealth failed: %v", err)
	}

	info, err := r.Get("health-test")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}

	if info.Status != "Healthy" {
		t.Errorf("expected status %q, got %q", "Healthy", info.Status)
	}
	if info.NodeCount != 5 {
		t.Errorf("expected nodeCount 5, got %d", info.NodeCount)
	}
	if info.ReadyNodes != 4 {
		t.Errorf("expected readyNodes 4, got %d", info.ReadyNodes)
	}
	if info.LastHealthCheck.IsZero() {
		t.Error("expected LastHealthCheck to be set")
	}
}

func TestUpdateHealthTracksUnhealthySince(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("flaky", kubeconfig, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if err := r.UpdateHealth("flaky", Health{Status: StatusUnhealthy, NodeCount: 1}); err != nil {
		t.Fatalf("UpdateHealth failed: %v", err)
	}
	first, _ := r.Get("flaky")
	if first.UnhealthySince.IsZero() {
		t.Fatal("expected UnhealthySince to be set when turning Unhealthy")
	}

	// Staying Unhealthy must not reset the timer.
	if err := r.UpdateHealth("flaky", Health{Status: StatusUnhealthy, NodeCount: 1}); err != nil {
		t.Fatalf("UpdateHealth failed: %v", err)
	}
	second, _ := r.Get("flaky")
	if !second.UnhealthySince.Equal(first.UnhealthySince) {
		t.Errorf("UnhealthySince changed from %v to %v while still Unhealthy", first.UnhealthySince, second.UnhealthySince)
	}

	// Recovering clears it.
	if err := r.UpdateHealth("flaky", Health{Status: StatusHealthy, NodeCount: 1, ReadyNodes: 1}); err != nil {
		t.Fatalf("UpdateHealth failed: %v", err)
	}
	recovered, _ := r.Get("flaky")
	if !recovered.UnhealthySince.IsZero() {
		t.Errorf("expected UnhealthySince cleared on recovery, got %v", recovered.UnhealthySince)
	}
}

func TestRestore(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)
	if _, err := r.Register("existing", kubeconfig, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	changed := false
	r.SetOnChange(func() { changed = true })

	r.Restore([]*ClusterInfo{
		{Name: "restored", KubeconfigPath: "/nonexistent/kubeconfig", Status: StatusHealthy, ReadyNodes: 3},
		{Name: "existing", KubeconfigPath: "/other"},
	})

	info, err := r.Get("restored")
	if err != nil {
		t.Fatalf("restored cluster missing: %v", err)
	}
	if info.Status != StatusUnknown || info.ReadyNodes != 0 {
		t.Errorf("expected health reset to Unknown, got %+v", info)
	}

	existing, _ := r.Get("existing")
	if existing.KubeconfigPath != kubeconfig {
		t.Error("Restore overwrote an already-registered cluster")
	}
	if changed {
		t.Error("Restore should not trigger the change callback")
	}
}

func TestRegisterStoresLabels(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	labels := map[string]string{"region": "eu-west", "tier": "gold"}
	info, err := r.Register("labelled", kubeconfig, labels)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if info.Labels["region"] != "eu-west" || info.Labels["tier"] != "gold" {
		t.Errorf("labels not stored: %v", info.Labels)
	}

	// Mutating the caller's map or the returned copy must not change the
	// registry's own state.
	labels["region"] = "mutated"
	info.Labels["tier"] = "mutated"

	stored, err := r.Get("labelled")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if stored.Labels["region"] != "eu-west" || stored.Labels["tier"] != "gold" {
		t.Errorf("registry labels were mutated through a copy: %v", stored.Labels)
	}
}

func TestRegisterRejectsInvalidLabels(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	_, err := r.Register("bad", kubeconfig, map[string]string{"not a key": "v"})
	if !errors.Is(err, ErrInvalidLabels) {
		t.Fatalf("expected ErrInvalidLabels, got %v", err)
	}
	if _, err := r.Get("bad"); err == nil {
		t.Error("cluster should not have been registered with invalid labels")
	}
}

func TestSetLabelsReplacesAndClears(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("relabel", kubeconfig, map[string]string{"region": "eu-west"}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	changed := 0
	r.SetOnChange(func() { changed++ })

	info, err := r.SetLabels("relabel", map[string]string{"tier": "gold"})
	if err != nil {
		t.Fatalf("SetLabels failed: %v", err)
	}
	if _, stale := info.Labels["region"]; stale {
		t.Errorf("old labels should be replaced, got %v", info.Labels)
	}
	if info.Labels["tier"] != "gold" {
		t.Errorf("new label missing: %v", info.Labels)
	}
	if changed != 1 {
		t.Errorf("expected one change notification, got %d", changed)
	}

	cleared, err := r.SetLabels("relabel", nil)
	if err != nil {
		t.Fatalf("SetLabels(nil) failed: %v", err)
	}
	if len(cleared.Labels) != 0 {
		t.Errorf("expected labels to be cleared, got %v", cleared.Labels)
	}

	if _, err := r.SetLabels("relabel", map[string]string{"": "v"}); !errors.Is(err, ErrInvalidLabels) {
		t.Errorf("expected ErrInvalidLabels, got %v", err)
	}
	if _, err := r.SetLabels("missing", nil); err == nil {
		t.Error("expected an error for an unknown cluster")
	}
}

func TestUpdateHealthRecordsCapacity(t *testing.T) {
	r := NewRegistry(mockClientFactory)
	kubeconfig := writeTempKubeconfig(t)

	if _, err := r.Register("capacity", kubeconfig, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	err := r.UpdateHealth("capacity", Health{
		Status:                 StatusHealthy,
		NodeCount:              2,
		ReadyNodes:             2,
		AllocatableCPUMilli:    3500,
		AllocatableMemoryBytes: 8 << 30,
	})
	if err != nil {
		t.Fatalf("UpdateHealth failed: %v", err)
	}

	info, err := r.Get("capacity")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if info.AllocatableCPUMilli != 3500 || info.AllocatableMemoryBytes != 8<<30 {
		t.Errorf("capacity not recorded: %+v", info)
	}
}
