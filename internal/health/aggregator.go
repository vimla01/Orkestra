package health

import (
	"context"
	"fmt"
	"time"

	"github.com/orkestra/internal/registry"
	"github.com/sirupsen/logrus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// checkClusterTimeout bounds how long a single cluster's health check may
// run, so one unresponsive cluster can't stall the rest of a poll cycle.
const checkClusterTimeout = 10 * time.Second

// Aggregator continuously monitors the health of registered Kubernetes clusters
// by polling node status and updating the registry with health information.
type Aggregator struct {
	registry      *registry.Registry
	clientFactory func(string) (kubernetes.Interface, error)
	interval      time.Duration
	logger        *logrus.Logger
}

// NewAggregator creates a new Aggregator with the given dependencies.
func NewAggregator(
	registry *registry.Registry,
	clientFactory func(string) (kubernetes.Interface, error),
	interval time.Duration,
	logger *logrus.Logger,
) *Aggregator {
	return &Aggregator{
		registry:      registry,
		clientFactory: clientFactory,
		interval:      interval,
		logger:        logger,
	}
}

// Start begins the periodic health polling loop. It runs in a goroutine and
// polls all registered clusters on each tick of the configured interval.
// The loop stops when the context is cancelled.
func (a *Aggregator) Start(ctx context.Context) {
	a.logger.WithField("interval", a.interval).Info("Starting health aggregator")

	go func() {
		ticker := time.NewTicker(a.interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				a.logger.Info("Stopping health aggregator")
				return
			case <-ticker.C:
				a.pollAll(ctx)
			}
		}
	}()
}

// pollAll iterates over all registered clusters and checks their health.
func (a *Aggregator) pollAll(ctx context.Context) {
	clusters := a.registry.List()
	for _, cluster := range clusters {
		a.checkCluster(ctx, cluster)
	}
}

// CheckCluster performs an on-demand health check for the named cluster.
// It retrieves the cluster from the registry, builds a clientset, lists nodes,
// counts total and Ready nodes, and updates the registry with the result.
func (a *Aggregator) CheckCluster(ctx context.Context, name string) error {
	cluster, err := a.registry.Get(name)
	if err != nil {
		return fmt.Errorf("cluster %q not found in registry: %w", name, err)
	}

	a.checkCluster(ctx, cluster)
	return nil
}

// checkCluster performs the actual health check for a single cluster.
func (a *Aggregator) checkCluster(ctx context.Context, cluster *registry.ClusterInfo) {
	logger := a.logger.WithField("cluster", cluster.Name)

	ctx, cancel := context.WithTimeout(ctx, checkClusterTimeout)
	defer cancel()

	clientset, err := a.clientFactory(cluster.KubeconfigPath)
	if err != nil {
		logger.WithError(err).Error("Failed to create client for cluster")
		if updateErr := a.registry.UpdateHealth(cluster.Name, registry.Unreachable()); updateErr != nil {
			logger.WithError(updateErr).Error("Failed to update health status")
		}
		return
	}

	nodeList, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		logger.WithError(err).Error("Failed to list nodes for cluster")
		if updateErr := a.registry.UpdateHealth(cluster.Name, registry.Unreachable()); updateErr != nil {
			logger.WithError(updateErr).Error("Failed to update health status")
		}
		return
	}

	health := summarize(nodeList.Items)

	if err := a.registry.UpdateHealth(cluster.Name, health); err != nil {
		logger.WithError(err).Error("Failed to update health status")
		return
	}

	logger.WithFields(logrus.Fields{
		"totalNodes":     health.NodeCount,
		"readyNodes":     health.ReadyNodes,
		"allocatableCPU": health.AllocatableCPUMilli,
		"allocatableMem": health.AllocatableMemoryBytes,
		"status":         health.Status,
	}).Debug("Health check completed")
}

// summarize turns a cluster's node list into a health result. A cluster with
// no Ready node is Unhealthy, and only Ready nodes contribute capacity,
// since pods cannot be scheduled onto the others.
func summarize(nodes []corev1.Node) registry.Health {
	h := registry.Health{Status: registry.StatusHealthy, NodeCount: len(nodes)}

	for _, node := range nodes {
		if !isNodeReady(node) {
			continue
		}
		h.ReadyNodes++
		h.AllocatableCPUMilli += node.Status.Allocatable.Cpu().MilliValue()
		h.AllocatableMemoryBytes += node.Status.Allocatable.Memory().Value()
	}

	if h.ReadyNodes == 0 {
		h.Status = registry.StatusUnhealthy
	}
	return h
}

// isNodeReady reports whether a node has the Ready condition set to True.
func isNodeReady(node corev1.Node) bool {
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}
