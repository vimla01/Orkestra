package api

import "github.com/gorilla/mux"

// registerRoutes configures all API routes on the provided mux router.
func registerRoutes(s *Server, r *mux.Router) {
	// Health endpoint.
	r.HandleFunc("/api/v1/health", s.handleHealth).Methods("GET")

	// Cluster management endpoints.
	r.HandleFunc("/api/v1/clusters", s.handleRegisterCluster).Methods("POST")
	r.HandleFunc("/api/v1/clusters", s.handleListClusters).Methods("GET")
	r.HandleFunc("/api/v1/clusters/{name}", s.handleGetCluster).Methods("GET")
	r.HandleFunc("/api/v1/clusters/{name}", s.handleDeregisterCluster).Methods("DELETE")
	r.HandleFunc("/api/v1/clusters/{name}/labels", s.handleSetClusterLabels).Methods("PUT")

	// On-demand health check endpoint.
	r.HandleFunc("/api/v1/clusters/{name}/healthcheck", s.handleTriggerHealthCheck).Methods("POST")

	// Propagation policy endpoints.
	r.HandleFunc("/api/v1/policies", s.handleCreatePolicy).Methods("POST")
	r.HandleFunc("/api/v1/policies", s.handleListPolicies).Methods("GET")
	r.HandleFunc("/api/v1/policies/{name}", s.handleGetPolicy).Methods("GET")
	r.HandleFunc("/api/v1/policies/{name}", s.handlePutPolicy).Methods("PUT")
	r.HandleFunc("/api/v1/policies/{name}", s.handleDeletePolicy).Methods("DELETE")

	// Dry run: the clusters a policy would choose right now.
	r.HandleFunc("/api/v1/policies/{name}/placement", s.handleGetPolicyPlacement).Methods("GET")

	// Deployment propagation endpoints.
	r.HandleFunc("/api/v1/deployments", s.handlePropagateDeployment).Methods("POST")
	r.HandleFunc("/api/v1/deployments", s.handleListDeployments).Methods("GET")
	r.HandleFunc("/api/v1/deployments/{namespace}/{name}", s.handleGetDeploymentStatus).Methods("GET")
}
