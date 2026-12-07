package propagation

import (
	"context"
	"errors"
	"testing"

	"github.com/orkestra/internal/policy"
	"github.com/orkestra/internal/registry"
)

// label applies labels to an already registered cluster.
func label(t *testing.T, env *testEnv, cluster string, labels map[string]string) {
	t.Helper()
	if _, err := env.registry.SetLabels(cluster, labels); err != nil {
		t.Fatalf("SetLabels(%s) failed: %v", cluster, err)
	}
}

// definePolicy stores a policy or fails the test.
func definePolicy(t *testing.T, env *testEnv, p *policy.Policy) {
	t.Helper()
	if _, err := env.policies.Create(p); err != nil {
		t.Fatalf("Create(%s) failed: %v", p.Name, err)
	}
}

func TestPropagateByPolicyAppliesToTheChosenClusters(t *testing.T) {
	env := newTestEnv(t, "web-big", "web-small", "batch")
	label(t, env, "web-big", map[string]string{"tier": "web"})
	label(t, env, "web-small", map[string]string{"tier": "web"})
	label(t, env, "batch", map[string]string{"tier": "batch"})

	setCapacity(t, env, "web-big", 8000)
	setCapacity(t, env, "web-small", 2000)
	setCapacity(t, env, "batch", 16000)

	definePolicy(t, env, &policy.Policy{
		Name:         "web-tier",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 1,
	})

	results, decision, err := env.engine.PropagateByPolicy(context.Background(), mustParse(t), "web-tier")
	if err != nil {
		t.Fatalf("PropagateByPolicy failed: %v", err)
	}

	if len(decision.Clusters) != 1 || decision.Clusters[0] != "web-big" {
		t.Fatalf("expected the largest web cluster, got %v", decision.Clusters)
	}
	if len(results) != 1 || results[0].Cluster != "web-big" || results[0].Action != ActionCreated {
		t.Fatalf("unexpected results: %+v", results)
	}
	if !hasDeployment(env, "web-big") {
		t.Error("expected the deployment on web-big")
	}
	if hasDeployment(env, "batch") || hasDeployment(env, "web-small") {
		t.Error("the deployment should only be on the chosen cluster")
	}

	// The record remembers the policy and the decision behind it.
	record, err := env.engine.Get("default", "nginx")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if record.Policy != "web-tier" {
		t.Errorf("expected the policy on the record, got %q", record.Policy)
	}
	if record.Placement == nil || len(record.Placement.Candidates) != 3 {
		t.Errorf("expected the placement decision on the record, got %+v", record.Placement)
	}
}

func TestPropagateByPolicyRejectsUnknownPolicy(t *testing.T) {
	env := newTestEnv(t, "a")

	_, _, err := env.engine.PropagateByPolicy(context.Background(), mustParse(t), "missing")
	if !errors.Is(err, policy.ErrPolicyNotFound) {
		t.Fatalf("expected ErrPolicyNotFound, got %v", err)
	}
	if hasDeployment(env, "a") {
		t.Error("nothing should have been applied")
	}
}

func TestPropagateByPolicyAppliesNothingWhenNoClusterIsEligible(t *testing.T) {
	env := newTestEnv(t, "a")
	setHealth(t, env, "a", registry.StatusUnhealthy, 0)
	definePolicy(t, env, &policy.Policy{Name: "any"})

	_, _, err := env.engine.PropagateByPolicy(context.Background(), mustParse(t), "any")
	if !errors.Is(err, policy.ErrNoEligibleClusters) {
		t.Fatalf("expected ErrNoEligibleClusters, got %v", err)
	}
	if hasDeployment(env, "a") {
		t.Error("nothing should have been applied to an unhealthy cluster")
	}
	if _, err := env.engine.Get("default", "nginx"); !errors.Is(err, ErrDeploymentNotFound) {
		t.Error("a failed placement should not be recorded")
	}
}

func TestFailoverReschedulesThroughThePolicy(t *testing.T) {
	env := newTestEnv(t, "web-a", "web-b", "batch-big")
	label(t, env, "web-a", map[string]string{"tier": "web"})
	label(t, env, "web-b", map[string]string{"tier": "web"})
	label(t, env, "batch-big", map[string]string{"tier": "batch"})

	definePolicy(t, env, &policy.Policy{
		Name:         "web-tier",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 1,
	})

	setCapacity(t, env, "web-a", 4000)
	setCapacity(t, env, "web-b", 2000)
	// The batch cluster has far more capacity, but the policy excludes it.
	setCapacity(t, env, "batch-big", 64000)

	if _, _, err := env.engine.PropagateByPolicy(context.Background(), mustParse(t), "web-tier"); err != nil {
		t.Fatalf("PropagateByPolicy failed: %v", err)
	}

	setHealth(t, env, "web-a", registry.StatusUnhealthy, 0)

	events := env.engine.ReconcileFailover(context.Background(), 0)
	if len(events) != 1 {
		t.Fatalf("expected one failover, got %+v", events)
	}
	if events[0].To != "web-b" {
		t.Errorf("expected the policy to keep the workload on a web cluster, got %q", events[0].To)
	}
	if events[0].Policy != "web-tier" {
		t.Errorf("expected the event to name the policy, got %q", events[0].Policy)
	}
	if hasDeployment(env, "batch-big") {
		t.Error("failover must not place the workload outside the policy's selector")
	}
}

func TestFailoverStaysPutWhenThePolicyCannotPlaceIt(t *testing.T) {
	env := newTestEnv(t, "web-a", "batch-big")
	label(t, env, "web-a", map[string]string{"tier": "web"})
	label(t, env, "batch-big", map[string]string{"tier": "batch"})

	definePolicy(t, env, &policy.Policy{
		Name:         "web-tier",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 1,
	})
	setCapacity(t, env, "web-a", 4000)
	setCapacity(t, env, "batch-big", 64000)

	if _, _, err := env.engine.PropagateByPolicy(context.Background(), mustParse(t), "web-tier"); err != nil {
		t.Fatalf("PropagateByPolicy failed: %v", err)
	}

	setHealth(t, env, "web-a", registry.StatusUnhealthy, 0)

	if events := env.engine.ReconcileFailover(context.Background(), 0); len(events) != 0 {
		t.Fatalf("expected no failover: the only eligible cluster is down, got %+v", events)
	}
	if hasDeployment(env, "batch-big") {
		t.Error("the workload must not land on a cluster the policy excludes")
	}

	record, _ := env.engine.Get("default", "nginx")
	if len(record.Clusters) != 1 || record.Clusters[0] != "web-a" {
		t.Errorf("targets should be unchanged, got %v", record.Clusters)
	}
}

func TestFailoverFallsBackToCapacityWhenThePolicyIsDeleted(t *testing.T) {
	env := newTestEnv(t, "web-a", "batch-big")
	label(t, env, "web-a", map[string]string{"tier": "web"})
	label(t, env, "batch-big", map[string]string{"tier": "batch"})

	definePolicy(t, env, &policy.Policy{
		Name:         "web-tier",
		MatchLabels:  map[string]string{"tier": "web"},
		ClusterCount: 1,
	})
	setCapacity(t, env, "web-a", 4000)
	setCapacity(t, env, "batch-big", 64000)

	if _, _, err := env.engine.PropagateByPolicy(context.Background(), mustParse(t), "web-tier"); err != nil {
		t.Fatalf("PropagateByPolicy failed: %v", err)
	}

	if err := env.policies.Delete("web-tier"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	setHealth(t, env, "web-a", registry.StatusUnhealthy, 0)

	events := env.engine.ReconcileFailover(context.Background(), 0)
	if len(events) != 1 || events[0].To != "batch-big" {
		t.Fatalf("expected a capacity-based failover to batch-big, got %+v", events)
	}
	if events[0].Policy != "" {
		t.Errorf("a fallback failover should not claim a policy, got %q", events[0].Policy)
	}
}
