package registry

import "time"

// Cluster health statuses.
const (
	StatusHealthy   = "Healthy"
	StatusUnhealthy = "Unhealthy"
	StatusUnknown   = "Unknown"
)

// ClusterInfo represents a registered Kubernetes cluster and its health state.
type ClusterInfo struct {
	// Name is the unique identifier for this cluster.
	Name string `json:"name"`

	// KubeconfigPath is the filesystem path to the kubeconfig file.
	// Excluded from API responses for security.
	KubeconfigPath string `json:"-"`

	// Labels describe the cluster (region, tier, environment, ...) and are
	// what propagation policies select on.
	Labels map[string]string `json:"labels,omitempty"`

	// Status is the current health status: "Healthy", "Unhealthy", or "Unknown".
	Status string `json:"status"`

	// RegisteredAt is the timestamp when the cluster was first registered.
	RegisteredAt time.Time `json:"registeredAt"`

	// LastHealthCheck is the timestamp of the most recent health check.
	LastHealthCheck time.Time `json:"lastHealthCheck"`

	// NodeCount is the total number of nodes in the cluster.
	NodeCount int `json:"nodeCount"`

	// ReadyNodes is the number of nodes in a Ready condition.
	ReadyNodes int `json:"readyNodes"`

	// AllocatableCPUMilli is the CPU, in millicores, allocatable across the
	// cluster's Ready nodes. It is what resource-aware scheduling scores on,
	// so capacity on NotReady nodes is deliberately not counted.
	AllocatableCPUMilli int64 `json:"allocatableCpuMilli"`

	// AllocatableMemoryBytes is the memory, in bytes, allocatable across the
	// cluster's Ready nodes.
	AllocatableMemoryBytes int64 `json:"allocatableMemoryBytes"`

	// UnhealthySince is when the cluster most recently turned Unhealthy.
	// It is zero while the cluster is not Unhealthy.
	UnhealthySince time.Time `json:"unhealthySince,omitempty"`

	// Endpoint is the Kubernetes API server URL.
	Endpoint string `json:"endpoint"`
}

// Clone returns a deep copy, so callers can never mutate registry state
// through a returned cluster's label map.
func (c *ClusterInfo) Clone() *ClusterInfo {
	copied := *c
	copied.Labels = CopyLabels(c.Labels)
	return &copied
}

// Health is one health-check result for a cluster.
type Health struct {
	// Status is "Healthy", "Unhealthy", or "Unknown".
	Status string

	// NodeCount and ReadyNodes are the cluster's total and Ready node counts.
	NodeCount  int
	ReadyNodes int

	// AllocatableCPUMilli and AllocatableMemoryBytes are the capacity summed
	// over the Ready nodes.
	AllocatableCPUMilli    int64
	AllocatableMemoryBytes int64
}

// Unreachable is the health of a cluster the control plane could not reach.
func Unreachable() Health {
	return Health{Status: StatusUnhealthy}
}

// CopyLabels returns a copy of labels, or nil if there are none, so stored
// and returned label maps are never shared with the caller.
func CopyLabels(labels map[string]string) map[string]string {
	if len(labels) == 0 {
		return nil
	}
	copied := make(map[string]string, len(labels))
	for k, v := range labels {
		copied[k] = v
	}
	return copied
}
