package policy

import (
	"errors"
	"testing"
	"time"
)

func webPolicy() *Policy {
	return &Policy{Name: "web", MatchLabels: labels("tier", "web"), ClusterCount: 2}
}

func TestCreateAndGet(t *testing.T) {
	s := NewStore()

	changed := 0
	s.SetOnChange(func() { changed++ })

	created, err := s.Create(webPolicy())
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if created.CreatedAt.IsZero() {
		t.Error("the store should stamp the creation time")
	}
	if changed != 1 {
		t.Errorf("expected one change notification, got %d", changed)
	}

	got, err := s.Get("web")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.ClusterCount != 2 || got.MatchLabels["tier"] != "web" {
		t.Errorf("policy not stored as given: %+v", got)
	}

	// Stored policies are copies: mutating one must not change the store.
	got.MatchLabels["tier"] = "batch"
	again, _ := s.Get("web")
	if again.MatchLabels["tier"] != "web" {
		t.Errorf("store state was mutated through a returned policy: %v", again.MatchLabels)
	}
}

func TestCreateRejectsDuplicatesAndInvalidPolicies(t *testing.T) {
	s := NewStore()

	if _, err := s.Create(webPolicy()); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := s.Create(webPolicy()); !errors.Is(err, ErrPolicyExists) {
		t.Errorf("expected ErrPolicyExists, got %v", err)
	}
	if _, err := s.Create(&Policy{}); !errors.Is(err, ErrInvalidPolicy) {
		t.Errorf("expected ErrInvalidPolicy, got %v", err)
	}
}

func TestPutReplacesAndKeepsTheCreationTime(t *testing.T) {
	s := NewStore()

	created, err := s.Create(webPolicy())
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	replacement := &Policy{Name: "web", ClusterCount: 3, CreatedAt: time.Now().Add(time.Hour)}
	stored, err := s.Put(replacement)
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if !stored.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("replacing a policy should keep its creation time, got %v", stored.CreatedAt)
	}
	if stored.ClusterCount != 3 || len(stored.MatchLabels) != 0 {
		t.Errorf("policy not replaced: %+v", stored)
	}

	// Put also creates.
	if _, err := s.Put(&Policy{Name: "fresh"}); err != nil {
		t.Fatalf("Put on a new name failed: %v", err)
	}
	if _, err := s.Get("fresh"); err != nil {
		t.Errorf("Put should create a missing policy: %v", err)
	}
}

func TestListIsSortedByName(t *testing.T) {
	s := NewStore()
	for _, name := range []string{"web", "batch", "edge"} {
		if _, err := s.Create(&Policy{Name: name}); err != nil {
			t.Fatalf("Create(%q) failed: %v", name, err)
		}
	}

	var names []string
	for _, p := range s.List() {
		names = append(names, p.Name)
	}
	if len(names) != 3 || names[0] != "batch" || names[1] != "edge" || names[2] != "web" {
		t.Errorf("expected policies sorted by name, got %v", names)
	}
}

func TestDelete(t *testing.T) {
	s := NewStore()
	if _, err := s.Create(webPolicy()); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	if err := s.Delete("web"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := s.Get("web"); !errors.Is(err, ErrPolicyNotFound) {
		t.Errorf("expected ErrPolicyNotFound, got %v", err)
	}
	if err := s.Delete("web"); !errors.Is(err, ErrPolicyNotFound) {
		t.Errorf("expected ErrPolicyNotFound on a second delete, got %v", err)
	}
}

func TestRestoreSkipsInvalidPolicies(t *testing.T) {
	s := NewStore()

	problems := s.Restore([]*Policy{
		webPolicy(),
		{Name: "Not A Label"},
	})

	if len(problems) != 1 {
		t.Fatalf("expected one reported problem, got %v", problems)
	}
	if len(s.List()) != 1 {
		t.Errorf("the valid policy should still be restored, got %d", len(s.List()))
	}
}
