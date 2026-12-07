package policy

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/orkestra/internal/registry"
)

// cluster builds a registered cluster for the scheduler to judge.
func cluster(name, status string, cpuMilli int64, memGiB int64, readyNodes int, labels map[string]string) *registry.ClusterInfo {
	return &registry.ClusterInfo{
		Name:                   name,
		Status:                 status,
		Labels:                 labels,
		ReadyNodes:             readyNodes,
		AllocatableCPUMilli:    cpuMilli,
		AllocatableMemoryBytes: memGiB << 30,
	}
}

func labels(pairs ...string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		m[pairs[i]] = pairs[i+1]
	}
	return m
}

func TestValidateRejectsMalformedPolicies(t *testing.T) {
	tests := []struct {
		name   string
		policy Policy
		want   string
	}{
		{"no name", Policy{}, "name is required"},
		{"bad name", Policy{Name: "Web Tier"}, "name"},
		{"negative count", Policy{Name: "web", ClusterCount: -1}, "clusterCount"},
		{"bad selector", Policy{Name: "web", MatchLabels: labels("bad key", "v")}, "matchLabels"},
		{"bad spread label", Policy{Name: "web", SpreadByLabel: "bad label"}, "spreadByLabel"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.Validate()
			if !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("expected ErrInvalidPolicy, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected the error to mention %q, got %v", tc.want, err)
			}
		})
	}
}

func TestValidateAcceptsAWellFormedPolicy(t *testing.T) {
	p := Policy{
		Name:          "web-tier",
		MatchLabels:   labels("tier", "web"),
		ClusterCount:  2,
		SpreadByLabel: "topology.orkestra.io/region",
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}

func TestScheduleRanksByCapacity(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("small", registry.StatusHealthy, 2000, 4, 1, labels("tier", "web")),
		cluster("large", registry.StatusHealthy, 8000, 32, 4, labels("tier", "web")),
		cluster("medium", registry.StatusHealthy, 4000, 16, 2, labels("tier", "web")),
	}

	p := &Policy{Name: "web", MatchLabels: labels("tier", "web"), ClusterCount: 2}
	decision, err := Schedule(p, clusters, Options{})
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}

	if got := strings.Join(decision.Clusters, ","); got != "large,medium" {
		t.Errorf("expected the two largest clusters, got %q", got)
	}
	if decision.Warning != "" {
		t.Errorf("unexpected warning: %q", decision.Warning)
	}

	// Every cluster considered is explained, chosen first.
	if len(decision.Candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %d", len(decision.Candidates))
	}
	if !decision.Candidates[0].Selected || decision.Candidates[0].Cluster != "large" {
		t.Errorf("expected 'large' chosen first, got %+v", decision.Candidates[0])
	}
	if decision.Candidates[2].Selected || decision.Candidates[2].Reason != ReasonCountReached {
		t.Errorf("expected 'small' passed over on count, got %+v", decision.Candidates[2])
	}
}

func TestScheduleBreaksCapacityTiesDeterministically(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("beta", registry.StatusHealthy, 4000, 16, 2, nil),
		cluster("alpha", registry.StatusHealthy, 4000, 16, 2, nil),
	}

	p := &Policy{Name: "any", ClusterCount: 1}
	for i := 0; i < 5; i++ {
		decision, err := Schedule(p, clusters, Options{})
		if err != nil {
			t.Fatalf("Schedule failed: %v", err)
		}
		if decision.Clusters[0] != "alpha" {
			t.Fatalf("expected equal clusters to be broken by name, got %v", decision.Clusters)
		}
	}
}

func TestScheduleSkipsUnhealthyAndMismatchedClusters(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("down", registry.StatusUnhealthy, 16000, 64, 8, labels("tier", "web")),
		cluster("other-tier", registry.StatusHealthy, 8000, 32, 4, labels("tier", "batch")),
		cluster("eligible", registry.StatusHealthy, 2000, 4, 1, labels("tier", "web")),
	}

	p := &Policy{Name: "web", MatchLabels: labels("tier", "web")}
	decision, err := Schedule(p, clusters, Options{})
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}

	if len(decision.Clusters) != 1 || decision.Clusters[0] != "eligible" {
		t.Fatalf("expected only the eligible cluster, got %v", decision.Clusters)
	}

	reasons := map[string]string{}
	for _, c := range decision.Candidates {
		reasons[c.Cluster] = c.Reason
	}
	if reasons["down"] != ReasonUnhealthy {
		t.Errorf("expected the unhealthy cluster to say so, got %q", reasons["down"])
	}
	if reasons["other-tier"] != ReasonLabelMismatch {
		t.Errorf("expected a label mismatch reason, got %q", reasons["other-tier"])
	}
}

func TestScheduleRanksUnprobedClustersLast(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("fresh", registry.StatusUnknown, 16000, 64, 8, nil),
		cluster("probed", registry.StatusHealthy, 2000, 4, 1, nil),
	}

	decision, err := Schedule(&Policy{Name: "any", ClusterCount: 1}, clusters, Options{})
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if decision.Clusters[0] != "probed" {
		t.Errorf("a cluster with a successful health check should win, got %v", decision.Clusters)
	}
}

func TestScheduleHonoursExclusions(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("a", registry.StatusHealthy, 8000, 32, 4, nil),
		cluster("b", registry.StatusHealthy, 4000, 16, 2, nil),
	}

	decision, err := Schedule(&Policy{Name: "any", ClusterCount: 1}, clusters, Options{Exclude: []string{"a"}})
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if len(decision.Clusters) != 1 || decision.Clusters[0] != "b" {
		t.Errorf("expected the excluded cluster to be skipped, got %v", decision.Clusters)
	}
}

func TestScheduleSpreadsByLabel(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("eu-big", registry.StatusHealthy, 8000, 32, 4, labels("region", "eu")),
		cluster("eu-small", registry.StatusHealthy, 6000, 24, 3, labels("region", "eu")),
		cluster("us", registry.StatusHealthy, 4000, 16, 2, labels("region", "us")),
		cluster("nowhere", registry.StatusHealthy, 16000, 64, 8, nil),
	}

	p := &Policy{Name: "spread", ClusterCount: 2, SpreadByLabel: "region"}
	decision, err := Schedule(p, clusters, Options{})
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}

	if got := strings.Join(decision.Clusters, ","); got != "eu-big,us" {
		t.Errorf("expected one cluster per region, got %q", got)
	}

	reasons := map[string]string{}
	for _, c := range decision.Candidates {
		reasons[c.Cluster] = c.Reason
	}
	if reasons["eu-small"] != ReasonSpreadConflict {
		t.Errorf("expected a spread conflict for the second eu cluster, got %q", reasons["eu-small"])
	}
	if reasons["nowhere"] != ReasonMissingSpread {
		t.Errorf("expected the unlabelled cluster to be skipped, got %q", reasons["nowhere"])
	}
}

func TestScheduleWarnsWhenFewerClustersThanRequested(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("only", registry.StatusHealthy, 4000, 16, 2, labels("tier", "web")),
		cluster("down", registry.StatusUnhealthy, 8000, 32, 4, labels("tier", "web")),
	}

	p := &Policy{Name: "web", MatchLabels: labels("tier", "web"), ClusterCount: 3}
	decision, err := Schedule(p, clusters, Options{})
	if err != nil {
		t.Fatalf("a partial placement should succeed, got %v", err)
	}
	if len(decision.Clusters) != 1 {
		t.Fatalf("expected 1 cluster, got %v", decision.Clusters)
	}
	if !strings.Contains(decision.Warning, "only 1 are eligible") {
		t.Errorf("expected a warning about the shortfall, got %q", decision.Warning)
	}
}

func TestScheduleWithoutSelectorUsesEveryCluster(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("a", registry.StatusHealthy, 4000, 16, 2, labels("tier", "web")),
		cluster("b", registry.StatusHealthy, 2000, 8, 1, labels("tier", "batch")),
	}

	decision, err := Schedule(&Policy{Name: "all"}, clusters, Options{})
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if len(decision.Clusters) != 2 {
		t.Errorf("an empty selector should match every cluster, got %v", decision.Clusters)
	}
}

func TestScheduleFailsWhenNothingIsEligible(t *testing.T) {
	clusters := []*registry.ClusterInfo{
		cluster("down", registry.StatusUnhealthy, 8000, 32, 4, labels("tier", "web")),
	}

	decision, err := Schedule(&Policy{Name: "web", MatchLabels: labels("tier", "web")}, clusters, Options{})
	if !errors.Is(err, ErrNoEligibleClusters) {
		t.Fatalf("expected ErrNoEligibleClusters, got %v", err)
	}
	if decision == nil || len(decision.Candidates) != 1 {
		t.Fatalf("the decision should still explain the rejection, got %+v", decision)
	}
}

func TestScheduleRejectsInvalidPolicy(t *testing.T) {
	_, err := Schedule(&Policy{}, nil, Options{})
	if !errors.Is(err, ErrInvalidPolicy) {
		t.Errorf("expected ErrInvalidPolicy, got %v", err)
	}
}

func TestCloneDoesNotShareTheSelector(t *testing.T) {
	p := &Policy{Name: "web", MatchLabels: labels("tier", "web")}
	clone := p.Clone()
	clone.MatchLabels["tier"] = "batch"

	if p.MatchLabels["tier"] != "web" {
		t.Errorf("the original selector was mutated through a clone: %v", p.MatchLabels)
	}
}

func TestDecisionSlicesAreNeverNil(t *testing.T) {
	// Clients read decision.clusters and .candidates as arrays, so an empty
	// decision must serialize as [] rather than null.
	decision, err := Schedule(&Policy{Name: "web", MatchLabels: labels("tier", "web")}, nil, Options{})
	if !errors.Is(err, ErrNoEligibleClusters) {
		t.Fatalf("expected ErrNoEligibleClusters, got %v", err)
	}

	encoded, err := json.Marshal(decision)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	for _, want := range []string{`"clusters":[]`, `"candidates":[]`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("expected %s in %s", want, encoded)
		}
	}
}
