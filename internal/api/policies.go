package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/orkestra/internal/policy"
)

// handleCreatePolicy stores a new propagation policy.
func (s *Server) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := decodePolicy(w, r)
	if !ok {
		return
	}

	created, err := s.policies.Create(p)
	if err != nil {
		switch {
		case errors.Is(err, policy.ErrPolicyExists):
			respondError(w, http.StatusConflict, "policy already exists: "+p.Name)
		case errors.Is(err, policy.ErrInvalidPolicy):
			respondError(w, http.StatusBadRequest, err.Error())
		default:
			respondError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	s.logger.WithField("policy", created.Name).Info("Policy created")
	respondJSON(w, http.StatusCreated, created)
}

// handlePutPolicy creates or replaces the named policy, so a policy can be
// applied repeatedly from a script or manifest without checking first.
func (s *Server) handlePutPolicy(w http.ResponseWriter, r *http.Request) {
	name := mux.Vars(r)["name"]

	p, ok := decodePolicy(w, r)
	if !ok {
		return
	}
	if p.Name == "" {
		p.Name = name
	}
	if p.Name != name {
		respondError(w, http.StatusBadRequest, "policy name in the body does not match the URL")
		return
	}

	stored, err := s.policies.Put(p)
	if err != nil {
		if errors.Is(err, policy.ErrInvalidPolicy) {
			respondError(w, http.StatusBadRequest, err.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.logger.WithField("policy", stored.Name).Info("Policy stored")
	respondJSON(w, http.StatusOK, stored)
}

// handleListPolicies returns every stored policy.
func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, s.policies.List())
}

// handleGetPolicy returns one policy by name.
func (s *Server) handleGetPolicy(w http.ResponseWriter, r *http.Request) {
	name := mux.Vars(r)["name"]

	p, err := s.policies.Get(name)
	if err != nil {
		respondError(w, http.StatusNotFound, "policy not found: "+name)
		return
	}
	respondJSON(w, http.StatusOK, p)
}

// handleDeletePolicy removes a policy. Deployments already propagated under
// it keep running where they are.
func (s *Server) handleDeletePolicy(w http.ResponseWriter, r *http.Request) {
	name := mux.Vars(r)["name"]

	if err := s.policies.Delete(name); err != nil {
		respondError(w, http.StatusNotFound, "policy not found: "+name)
		return
	}

	s.logger.WithField("policy", name).Info("Policy deleted")
	w.WriteHeader(http.StatusNoContent)
}

// handleGetPolicyPlacement answers which clusters the policy would choose
// right now, and why each cluster was or was not chosen. It is a dry run: no
// deployment is touched.
//
// A policy that currently matches nothing is not an error here; the decision
// itself carries the explanation, which is what a caller wants to see.
func (s *Server) handleGetPolicyPlacement(w http.ResponseWriter, r *http.Request) {
	name := mux.Vars(r)["name"]

	p, err := s.policies.Get(name)
	if err != nil {
		respondError(w, http.StatusNotFound, "policy not found: "+name)
		return
	}

	decision, err := policy.Schedule(p, s.registry.List(), policy.Options{})
	if errors.Is(err, policy.ErrNoEligibleClusters) {
		decision.Warning = err.Error()
	} else if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	respondJSON(w, http.StatusOK, decision)
}

// decodePolicy reads a policy from the request body, answering 400 on
// malformed JSON. It reports whether decoding succeeded.
func decodePolicy(w http.ResponseWriter, r *http.Request) (*policy.Policy, bool) {
	var p policy.Policy
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return nil, false
	}
	// The creation time is the control plane's to set.
	p.CreatedAt = time.Time{}
	return &p, true
}
