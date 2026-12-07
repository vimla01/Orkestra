package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/orkestra/internal/policy"
	"github.com/orkestra/internal/propagation"
)

// maxDeployBodyBytes caps the size of a propagation request body.
const maxDeployBodyBytes = 1 << 20

// PropagateRequest is the JSON body for propagating a deployment. Exactly
// one of Clusters and Policy must be given.
type PropagateRequest struct {
	// Manifest is a Deployment manifest in YAML or JSON.
	Manifest string `json:"manifest"`

	// Clusters lists the registered clusters to propagate to.
	Clusters []string `json:"clusters,omitempty"`

	// Policy names a propagation policy that chooses the clusters instead.
	Policy string `json:"policy,omitempty"`
}

// PropagateResponse reports the outcome of a propagation on each cluster.
type PropagateResponse struct {
	Namespace string                      `json:"namespace"`
	Name      string                      `json:"name"`
	Results   []propagation.ClusterResult `json:"results"`

	// Policy and Placement are set when a policy chose the clusters, and
	// explain why each cluster was or was not part of the rollout.
	Policy    string           `json:"policy,omitempty"`
	Placement *policy.Decision `json:"placement,omitempty"`
}

// handlePropagateDeployment applies a deployment to the requested clusters.
// It responds 200 once every cluster has been attempted; callers must check
// the per-cluster results, since some clusters may have failed.
func (s *Server) handlePropagateDeployment(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDeployBodyBytes)

	var req PropagateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if req.Manifest == "" {
		respondError(w, http.StatusBadRequest, "manifest is required")
		return
	}
	if req.Policy != "" && len(req.Clusters) > 0 {
		respondError(w, http.StatusBadRequest, "give either clusters or policy, not both")
		return
	}
	if req.Policy == "" && len(req.Clusters) == 0 {
		respondError(w, http.StatusBadRequest, "clusters or policy is required")
		return
	}

	deployment, err := propagation.ParseDeployment([]byte(req.Manifest))
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Detach from the inbound request so a client disconnect can't abort a
	// rollout halfway; the engine bounds each cluster with its own timeout.
	ctx := context.WithoutCancel(r.Context())

	response := PropagateResponse{Namespace: deployment.Namespace, Name: deployment.Name}

	var results []propagation.ClusterResult
	if req.Policy != "" {
		var decision *policy.Decision
		results, decision, err = s.engine.PropagateByPolicy(ctx, deployment, req.Policy)
		response.Policy = req.Policy
		response.Placement = decision
	} else {
		results, err = s.engine.Propagate(ctx, deployment, req.Clusters)
	}
	if err != nil {
		respondPropagateError(w, err)
		return
	}

	response.Results = results
	respondJSON(w, http.StatusOK, response)
}

// respondPropagateError maps a failed propagation to a status code: an
// unknown policy is a 404, a policy that cannot currently be satisfied is a
// 409, and a bad target list is a 400.
func respondPropagateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, policy.ErrPolicyNotFound):
		respondError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, policy.ErrNoEligibleClusters):
		respondError(w, http.StatusConflict, err.Error())
	default:
		respondError(w, http.StatusBadRequest, err.Error())
	}
}

// handleListDeployments returns every recorded propagation.
func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, s.engine.List())
}

// handleGetDeploymentStatus returns a propagated deployment's live rollout
// state on each of its target clusters.
func (s *Server) handleGetDeploymentStatus(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	namespace, name := vars["namespace"], vars["name"]

	status, err := s.engine.Status(r.Context(), namespace, name)
	if errors.Is(err, propagation.ErrDeploymentNotFound) {
		respondError(w, http.StatusNotFound, "deployment not found: "+namespace+"/"+name)
		return
	}
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	respondJSON(w, http.StatusOK, status)
}
