package registry

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/orkestra/internal/k8s"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

// ErrClusterExists is returned by Register when a cluster with the given
// name is already present in the registry.
var ErrClusterExists = errors.New("cluster already registered")

// ErrInvalidLabels is returned when cluster labels are not valid Kubernetes
// label keys and values.
var ErrInvalidLabels = errors.New("invalid cluster labels")

// Registry is a thread-safe in-memory store of registered Kubernetes clusters.
type Registry struct {
	mu            sync.RWMutex
	clusters      map[string]*ClusterInfo
	clientFactory func(string) (kubernetes.Interface, error)

	// onChange, if set, is called after a cluster is registered or
	// deregistered, outside the lock.
	onChange func()
}

// NewRegistry creates a new Registry with the given client factory.
// The clientFactory function receives a kubeconfig path and returns a
// kubernetes.Interface that can communicate with the target cluster.
func NewRegistry(clientFactory func(string) (kubernetes.Interface, error)) *Registry {
	return &Registry{
		clusters:      make(map[string]*ClusterInfo),
		clientFactory: clientFactory,
	}
}

// SetOnChange sets a callback invoked after every registration,
// deregistration or label change, e.g. to persist the registry. Health
// updates do not trigger it. It must be called before the registry is used
// concurrently.
func (r *Registry) SetOnChange(fn func()) {
	r.onChange = fn
}

// notifyChange invokes the onChange callback if one is set. Callers must
// not hold r.mu, since the callback may read the registry.
func (r *Registry) notifyChange() {
	if r.onChange != nil {
		r.onChange()
	}
}

// ValidateLabels checks that every label is a valid Kubernetes label key and
// value, so a policy's selector can rely on well-formed labels.
func ValidateLabels(labels map[string]string) error {
	var problems []string
	for k, v := range labels {
		for _, msg := range validation.IsQualifiedName(k) {
			problems = append(problems, fmt.Sprintf("key %q: %s", k, msg))
		}
		for _, msg := range validation.IsValidLabelValue(v) {
			problems = append(problems, fmt.Sprintf("value of %q: %s", k, msg))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("%w: %s", ErrInvalidLabels, strings.Join(problems, "; "))
}

// Restore loads previously registered clusters without contacting them, so
// the control plane can start even while some clusters are down. Health
// state is reset to Unknown until the next health check. Clusters whose
// name is already registered are skipped.
func (r *Registry) Restore(clusters []*ClusterInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, c := range clusters {
		if _, exists := r.clusters[c.Name]; exists {
			continue
		}
		r.clusters[c.Name] = &ClusterInfo{
			Name:           c.Name,
			KubeconfigPath: c.KubeconfigPath,
			Labels:         CopyLabels(c.Labels),
			Status:         StatusUnknown,
			RegisteredAt:   c.RegisteredAt,
			Endpoint:       c.Endpoint,
		}
	}
}

// Register adds a new cluster to the registry.
//
// It validates the labels, validates that the kubeconfig file exists, uses
// the client factory to verify basic connectivity (ServerVersion), and
// extracts the API server endpoint from the kubeconfig. The initial status is
// set to "Unknown". Labels are optional and describe the cluster for
// policy-based placement.
func (r *Registry) Register(name, kubeconfigPath string, labels map[string]string) (*ClusterInfo, error) {
	if err := ValidateLabels(labels); err != nil {
		return nil, err
	}

	// Check for duplicate registration up front, without holding the lock
	// across the network calls below.
	r.mu.RLock()
	_, exists := r.clusters[name]
	r.mu.RUnlock()
	if exists {
		return nil, fmt.Errorf("cluster %q: %w", name, ErrClusterExists)
	}

	// Validate that the kubeconfig file exists on disk.
	if _, err := os.Stat(kubeconfigPath); err != nil {
		return nil, fmt.Errorf("kubeconfig file not found: %w", err)
	}

	// Verify connectivity by building a clientset and calling ServerVersion.
	client, err := r.clientFactory(kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create client for cluster %q: %w", name, err)
	}
	if _, err := client.Discovery().ServerVersion(); err != nil {
		return nil, fmt.Errorf("failed to connect to cluster %q: %w", name, err)
	}

	// Extract the API server endpoint from the kubeconfig.
	endpoint, err := k8s.GetServerEndpoint(kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to extract endpoint for cluster %q: %w", name, err)
	}

	info := &ClusterInfo{
		Name:           name,
		KubeconfigPath: kubeconfigPath,
		Labels:         CopyLabels(labels),
		Status:         StatusUnknown,
		RegisteredAt:   time.Now(),
		Endpoint:       endpoint,
	}

	r.mu.Lock()
	if _, exists := r.clusters[name]; exists {
		r.mu.Unlock()
		return nil, fmt.Errorf("cluster %q: %w", name, ErrClusterExists)
	}
	r.clusters[name] = info
	infoCopy := info.Clone()
	r.mu.Unlock()

	r.notifyChange()
	return infoCopy, nil
}

// Deregister removes a cluster from the registry.
// Returns an error if the cluster is not found.
func (r *Registry) Deregister(name string) error {
	r.mu.Lock()
	if _, exists := r.clusters[name]; !exists {
		r.mu.Unlock()
		return fmt.Errorf("cluster %q not found", name)
	}
	delete(r.clusters, name)
	r.mu.Unlock()

	r.notifyChange()
	return nil
}

// SetLabels replaces a registered cluster's labels, so placement can be
// changed without re-registering the cluster. Passing no labels clears them.
func (r *Registry) SetLabels(name string, labels map[string]string) (*ClusterInfo, error) {
	if err := ValidateLabels(labels); err != nil {
		return nil, err
	}

	r.mu.Lock()
	info, exists := r.clusters[name]
	if !exists {
		r.mu.Unlock()
		return nil, fmt.Errorf("cluster %q not found", name)
	}
	info.Labels = CopyLabels(labels)
	infoCopy := info.Clone()
	r.mu.Unlock()

	r.notifyChange()
	return infoCopy, nil
}

// Get returns the ClusterInfo for the named cluster.
// Returns an error if the cluster is not found.
func (r *Registry) Get(name string) (*ClusterInfo, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	info, exists := r.clusters[name]
	if !exists {
		return nil, fmt.Errorf("cluster %q not found", name)
	}
	return info.Clone(), nil
}

// List returns a snapshot copy of all registered clusters, sorted by name.
func (r *Registry) List() []*ClusterInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]*ClusterInfo, 0, len(r.clusters))
	for _, info := range r.clusters {
		result = append(result, info.Clone())
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// UpdateHealth records a health-check result for a registered cluster. The
// LastHealthCheck timestamp is set to the current time, and UnhealthySince
// records when the cluster entered the Unhealthy state.
func (r *Registry) UpdateHealth(name string, h Health) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	info, exists := r.clusters[name]
	if !exists {
		return fmt.Errorf("cluster %q not found", name)
	}

	switch {
	case h.Status != StatusUnhealthy:
		info.UnhealthySince = time.Time{}
	case info.Status != StatusUnhealthy:
		info.UnhealthySince = time.Now()
	}

	info.Status = h.Status
	info.NodeCount = h.NodeCount
	info.ReadyNodes = h.ReadyNodes
	info.AllocatableCPUMilli = h.AllocatableCPUMilli
	info.AllocatableMemoryBytes = h.AllocatableMemoryBytes
	info.LastHealthCheck = time.Now()
	return nil
}
