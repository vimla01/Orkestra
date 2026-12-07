package policy

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// ErrPolicyNotFound is returned when no policy with the given name exists.
var ErrPolicyNotFound = errors.New("policy not found")

// ErrPolicyExists is returned by Create when the name is already taken.
var ErrPolicyExists = errors.New("policy already exists")

// Store is a thread-safe collection of propagation policies.
type Store struct {
	mu       sync.RWMutex
	policies map[string]*Policy

	// onChange, if set, is called after a policy is created, replaced or
	// deleted, outside the lock.
	onChange func()
}

// NewStore creates an empty policy store.
func NewStore() *Store {
	return &Store{policies: make(map[string]*Policy)}
}

// SetOnChange sets a callback invoked after every change to the stored
// policies, e.g. to persist them. It must be called before the store is
// used concurrently.
func (s *Store) SetOnChange(fn func()) {
	s.onChange = fn
}

// notifyChange invokes the onChange callback if one is set. Callers must not
// hold s.mu, since the callback may read the store.
func (s *Store) notifyChange() {
	if s.onChange != nil {
		s.onChange()
	}
}

// Restore loads previously saved policies, replacing any with the same name.
// Invalid policies are skipped and reported, so one bad entry in a state
// file cannot stop the control plane from starting.
func (s *Store) Restore(policies []*Policy) []error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var problems []error
	for _, p := range policies {
		if err := p.Validate(); err != nil {
			problems = append(problems, err)
			continue
		}
		s.policies[p.Name] = p.Clone()
	}
	return problems
}

// Create stores a new policy. It returns ErrPolicyExists if the name is
// taken, so creating never silently overwrites an existing placement.
func (s *Store) Create(p *Policy) (*Policy, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}

	stored := p.Clone()
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = time.Now()
	}

	s.mu.Lock()
	if _, exists := s.policies[stored.Name]; exists {
		s.mu.Unlock()
		return nil, fmt.Errorf("policy %q: %w", stored.Name, ErrPolicyExists)
	}
	s.policies[stored.Name] = stored
	result := stored.Clone()
	s.mu.Unlock()

	s.notifyChange()
	return result, nil
}

// Put stores a policy, replacing any policy of the same name. The original
// creation time is kept, so replacing a policy does not look like a new one.
func (s *Store) Put(p *Policy) (*Policy, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}

	stored := p.Clone()

	s.mu.Lock()
	if existing, ok := s.policies[stored.Name]; ok {
		stored.CreatedAt = existing.CreatedAt
	} else if stored.CreatedAt.IsZero() {
		stored.CreatedAt = time.Now()
	}
	s.policies[stored.Name] = stored
	result := stored.Clone()
	s.mu.Unlock()

	s.notifyChange()
	return result, nil
}

// Get returns a copy of the named policy.
func (s *Store) Get(name string) (*Policy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := s.policies[name]
	if !ok {
		return nil, fmt.Errorf("%q: %w", name, ErrPolicyNotFound)
	}
	return p.Clone(), nil
}

// List returns a copy of every policy, sorted by name.
func (s *Store) List() []*Policy {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*Policy, 0, len(s.policies))
	for _, p := range s.policies {
		result = append(result, p.Clone())
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// Delete removes a policy. Deployments already propagated under it keep
// running on their current clusters.
func (s *Store) Delete(name string) error {
	s.mu.Lock()
	if _, ok := s.policies[name]; !ok {
		s.mu.Unlock()
		return fmt.Errorf("%q: %w", name, ErrPolicyNotFound)
	}
	delete(s.policies, name)
	s.mu.Unlock()

	s.notifyChange()
	return nil
}
