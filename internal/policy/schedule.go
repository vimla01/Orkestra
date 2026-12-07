package policy

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/orkestra/internal/registry"
)

// ErrNoEligibleClusters is returned when a policy selects no cluster that
// can currently take the workload.
var ErrNoEligibleClusters = errors.New("no eligible clusters")

// Reasons recorded on each candidate, explaining the placement.
const (
	ReasonSelected       = "Selected"
	ReasonLabelMismatch  = "Cluster labels do not match the policy selector"
	ReasonUnhealthy      = "Cluster is Unhealthy"
	ReasonExcluded       = "Cluster is excluded from this placement"
	ReasonMissingSpread  = "Cluster has no value for the spread label"
	ReasonSpreadConflict = "Another cluster with the same spread label value was chosen"
	ReasonCountReached   = "The policy's cluster count was already met"
)

// Options tunes a single scheduling run.
type Options struct {
	// Exclude names clusters that must not be chosen, such as the cluster a
	// deployment is being moved off during failover.
	Exclude []string
}

// Candidate is one cluster the scheduler considered, with the capacity it
// was judged on and why it was or was not chosen.
type Candidate struct {
	Cluster                string `json:"cluster"`
	Status                 string `json:"status"`
	ReadyNodes             int    `json:"readyNodes"`
	AllocatableCPUMilli    int64  `json:"allocatableCpuMilli"`
	AllocatableMemoryBytes int64  `json:"allocatableMemoryBytes"`

	// Rank is the candidate's 1-based position in the capacity ranking, or
	// 0 for a cluster that was never ranked because it was filtered out.
	Rank int `json:"rank,omitempty"`

	Selected bool   `json:"selected"`
	Reason   string `json:"reason"`
}

// Decision is the outcome of scheduling a policy over the registry.
type Decision struct {
	// Policy is the name of the policy that produced this decision.
	Policy string `json:"policy"`

	// Clusters are the chosen target clusters, best capacity first.
	Clusters []string `json:"clusters"`

	// Candidates lists every cluster considered, chosen or not, so a
	// placement can be explained after the fact.
	Candidates []Candidate `json:"candidates"`

	// Warning is set when the policy could be satisfied only partially,
	// e.g. fewer eligible clusters than the requested cluster count.
	Warning string `json:"warning,omitempty"`

	// ScheduledAt is when the decision was made.
	ScheduledAt time.Time `json:"scheduledAt"`
}

// Schedule chooses the clusters a policy's workload should run on.
//
// Clusters that are Unhealthy, excluded, or do not match the selector are
// filtered out first. The rest are ranked by usable capacity - allocatable
// CPU, then memory, then Ready nodes, then name so the result is
// deterministic - with Healthy clusters ahead of ones not yet probed. The
// top ClusterCount are chosen, or all of them when the count is zero. A
// policy with SpreadByLabel takes at most one cluster per distinct value of
// that label.
//
// It returns ErrNoEligibleClusters if nothing can be chosen. Choosing fewer
// clusters than requested is not an error: the decision carries a warning,
// so a rollout proceeds on the capacity that exists.
func Schedule(p *Policy, clusters []*registry.ClusterInfo, opts Options) (*Decision, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}

	excluded := make(map[string]bool, len(opts.Exclude))
	for _, name := range opts.Exclude {
		excluded[name] = true
	}

	// Both slices start empty rather than nil so the JSON always carries
	// arrays: a client can read decision.clusters.length without a guard.
	decision := &Decision{
		Policy:      p.Name,
		Clusters:    []string{},
		Candidates:  []Candidate{},
		ScheduledAt: time.Now(),
	}

	// Filter: keep the clusters that could take the workload, and record
	// why each of the others was passed over.
	var eligible []*registry.ClusterInfo
	for _, c := range clusters {
		switch {
		case !p.Matches(c):
			decision.reject(c, ReasonLabelMismatch)
		case excluded[c.Name]:
			decision.reject(c, ReasonExcluded)
		case c.Status == registry.StatusUnhealthy:
			decision.reject(c, ReasonUnhealthy)
		case p.SpreadByLabel != "" && c.Labels[p.SpreadByLabel] == "":
			decision.reject(c, ReasonMissingSpread)
		default:
			eligible = append(eligible, c)
		}
	}

	if len(eligible) == 0 {
		sortCandidates(decision.Candidates)
		return decision, fmt.Errorf("policy %q: %w", p.Name, ErrNoEligibleClusters)
	}

	sortByCapacity(eligible)

	// Choose: walk the ranking, honouring the spread constraint and the
	// cluster count.
	want := p.ClusterCount
	if want == 0 {
		want = len(eligible)
	}
	usedSpreadValues := make(map[string]bool)

	for i, c := range eligible {
		candidate := newCandidate(c)
		candidate.Rank = i + 1

		switch {
		case len(decision.Clusters) >= want:
			candidate.Reason = ReasonCountReached
		case p.SpreadByLabel != "" && usedSpreadValues[c.Labels[p.SpreadByLabel]]:
			candidate.Reason = ReasonSpreadConflict
		default:
			candidate.Selected = true
			candidate.Reason = ReasonSelected
			decision.Clusters = append(decision.Clusters, c.Name)
			if p.SpreadByLabel != "" {
				usedSpreadValues[c.Labels[p.SpreadByLabel]] = true
			}
		}

		decision.Candidates = append(decision.Candidates, candidate)
	}

	if len(decision.Clusters) == 0 {
		sortCandidates(decision.Candidates)
		return decision, fmt.Errorf("policy %q: %w", p.Name, ErrNoEligibleClusters)
	}

	if p.ClusterCount > 0 && len(decision.Clusters) < p.ClusterCount {
		decision.Warning = fmt.Sprintf("policy %q wants %d clusters but only %d are eligible",
			p.Name, p.ClusterCount, len(decision.Clusters))
	}

	sortCandidates(decision.Candidates)
	return decision, nil
}

// reject records a cluster that was filtered out before ranking.
func (d *Decision) reject(c *registry.ClusterInfo, reason string) {
	candidate := newCandidate(c)
	candidate.Reason = reason
	d.Candidates = append(d.Candidates, candidate)
}

// newCandidate captures the cluster state a placement was judged on.
func newCandidate(c *registry.ClusterInfo) Candidate {
	return Candidate{
		Cluster:                c.Name,
		Status:                 c.Status,
		ReadyNodes:             c.ReadyNodes,
		AllocatableCPUMilli:    c.AllocatableCPUMilli,
		AllocatableMemoryBytes: c.AllocatableMemoryBytes,
	}
}

// sortByCapacity orders clusters best-first: probed clusters ahead of ones
// whose health is still Unknown, then by allocatable CPU, memory and Ready
// nodes, and finally by name so equal clusters keep a stable order.
func sortByCapacity(clusters []*registry.ClusterInfo) {
	sort.Slice(clusters, func(i, j int) bool {
		a, b := clusters[i], clusters[j]
		if healthy(a) != healthy(b) {
			return healthy(a)
		}
		if a.AllocatableCPUMilli != b.AllocatableCPUMilli {
			return a.AllocatableCPUMilli > b.AllocatableCPUMilli
		}
		if a.AllocatableMemoryBytes != b.AllocatableMemoryBytes {
			return a.AllocatableMemoryBytes > b.AllocatableMemoryBytes
		}
		if a.ReadyNodes != b.ReadyNodes {
			return a.ReadyNodes > b.ReadyNodes
		}
		return a.Name < b.Name
	})
}

// healthy reports whether a cluster's last health check succeeded. A cluster
// that has not been probed yet is eligible but ranked behind one that has.
func healthy(c *registry.ClusterInfo) bool {
	return c.Status == registry.StatusHealthy
}

// sortCandidates puts the chosen clusters first in rank order, then the rest
// by name, so the decision reads as an explanation.
func sortCandidates(candidates []Candidate) {
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.Selected != b.Selected {
			return a.Selected
		}
		if a.Selected && b.Selected {
			return a.Rank < b.Rank
		}
		return a.Cluster < b.Cluster
	})
}
