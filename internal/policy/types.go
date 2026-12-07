// Package policy implements policy-based scheduling: rather than naming the
// clusters a deployment must run on, a propagation policy declares which
// clusters are eligible (by label) and how many to place on, and the
// scheduler picks them from the registry by current health and capacity.
package policy

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/orkestra/internal/registry"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ErrInvalidPolicy is returned when a policy is not well formed.
var ErrInvalidPolicy = errors.New("invalid policy")

// Policy declares where a deployment should run, without naming clusters.
type Policy struct {
	// Name identifies the policy and is referenced when propagating.
	Name string `json:"name"`

	// Description is optional free text for operators.
	Description string `json:"description,omitempty"`

	// MatchLabels selects eligible clusters: a cluster is eligible only if
	// it carries every one of these labels with the same value. An empty
	// selector matches every registered cluster.
	MatchLabels map[string]string `json:"matchLabels,omitempty"`

	// ClusterCount is how many clusters to place the deployment on. Zero
	// means every eligible cluster.
	ClusterCount int `json:"clusterCount,omitempty"`

	// SpreadByLabel, when set, allows at most one chosen cluster per
	// distinct value of that label, so a deployment can be spread across
	// regions or zones. Clusters without the label cannot be chosen.
	SpreadByLabel string `json:"spreadByLabel,omitempty"`

	// CreatedAt is when the policy was created.
	CreatedAt time.Time `json:"createdAt"`
}

// Clone returns a deep copy, so stored policies are never shared with
// callers who might mutate the selector.
func (p *Policy) Clone() *Policy {
	copied := *p
	copied.MatchLabels = registry.CopyLabels(p.MatchLabels)
	return &copied
}

// Validate reports whether the policy is well formed. Errors wrap
// ErrInvalidPolicy so the API can answer 400 rather than 500.
func (p *Policy) Validate() error {
	var problems []string

	if p.Name == "" {
		problems = append(problems, "name is required")
	} else {
		for _, msg := range validation.IsDNS1123Label(p.Name) {
			problems = append(problems, fmt.Sprintf("name %q: %s", p.Name, msg))
		}
	}

	if err := registry.ValidateLabels(p.MatchLabels); err != nil {
		problems = append(problems, "matchLabels are not valid labels")
	}

	if p.ClusterCount < 0 {
		problems = append(problems, "clusterCount cannot be negative")
	}

	if p.SpreadByLabel != "" {
		for _, msg := range validation.IsQualifiedName(p.SpreadByLabel) {
			problems = append(problems, fmt.Sprintf("spreadByLabel %q: %s", p.SpreadByLabel, msg))
		}
	}

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("%w: %s", ErrInvalidPolicy, strings.Join(problems, "; "))
}

// Matches reports whether a cluster carries every label in the policy's
// selector. A policy with no selector matches every cluster.
func (p *Policy) Matches(cluster *registry.ClusterInfo) bool {
	for key, want := range p.MatchLabels {
		if got, ok := cluster.Labels[key]; !ok || got != want {
			return false
		}
	}
	return true
}
