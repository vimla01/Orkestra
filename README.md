# Orkestra

A Karmada-inspired multi-cluster orchestration platform for managing and monitoring workloads across multiple Kubernetes clusters from a single control plane.

[![Go](https://img.shields.io/badge/Go-1.21+-00ADD8?logo=go)](https://go.dev/)
[![Kubernetes](https://img.shields.io/badge/Kubernetes-orchestration-326CE5?logo=kubernetes)](https://kubernetes.io/)
[![Status](https://img.shields.io/badge/status-in%20development-yellow)]()

## Overview

Running workloads across multiple Kubernetes clusters introduces real operational pain: clusters need to be registered and tracked individually, deployments must be manually propagated to each one, and there's no single place to see overall health. **Orkestra** solves this by acting as a lightweight, Karmada-style control plane that sits above your existing clusters - registering them, propagating deployments, monitoring health, and automatically moving workloads off clusters that fail.

This project was built to explore the internals of multi-cluster Kubernetes management: how propagation, health aggregation, and failover actually work under the hood, rather than just consuming an existing tool.

## Features

- **Cluster Registration** - Onboard clusters by kubeconfig. Connectivity is verified at registration, and the API server endpoint is recorded. Clusters carry labels (region, tier, environment) that scheduling selects on.
- **Policy-Based Scheduling** - Define a *propagation policy* - "two clusters with `tier=web`, one per region" - and deploy by intent instead of naming clusters. The scheduler filters by label and health, ranks the rest by allocatable CPU and memory, and explains every cluster it chose or passed over.
- **Deployment Propagation** - Apply one Deployment manifest to any set of member clusters in parallel, named explicitly or chosen by a policy. Targets are validated up front, so a typo never causes a partial rollout; per-cluster results are reported individually.
- **Live Rollout Status** - Query ready / up-to-date / available replicas for a deployment on every cluster it runs on, with an overall Ready verdict.
- **Health Monitoring** - Clusters are polled continuously for node readiness and allocatable capacity. Each check is bounded by a timeout so one unresponsive cluster can't stall the rest.
- **Automatic Failover** - When a cluster stays Unhealthy past a grace period, its deployments are moved elsewhere. A deployment placed by a policy is *rescheduled through that policy*, so the replacement still satisfies its selector and spread; otherwise the replacement is the healthy cluster with the most capacity. The new copy is applied *before* the old one is removed, and every move is recorded.
- **Persistent State** - Registered clusters with their labels, propagation policies, propagation records and failover history are saved atomically to disk and restored on restart.
- **Live Dashboard** - A React UI showing cluster health and labels, policies with a live preview of the clusters each would choose, a deployment-by-cluster topology grid, per-cluster rollout status, and failover history. It refreshes every few seconds and is served by the control plane itself.
- **CLI + REST API** - Everything is available over a JSON API, and the `orkestra` CLI is a thin client for it.
- **Direct Kubernetes API Integration** - Built on client-go, not by shelling out to `kubectl`.

## Demo

Run the whole story locally on three [kind](https://kind.sigs.k8s.io/) clusters: register them with labels, define a policy, let it place nginx on two of them, kill one, and watch Orkestra reschedule through the same policy.

```bash
make demo-up     # create kind clusters orkestra-a, -b, -c (~1 min)
make demo        # run the end-to-end walkthrough (open http://localhost:8080 to watch)
make demo-down   # delete everything
```

Condensed shape of `make demo` (cluster ranking depends on your machine, so the
chosen clusters can differ):

```
==> Defining a propagation policy: two web clusters, one per region
Policy web-tier
  selector:     tier=web
  clusters:     2
  spread by:    region

Would place on: orkestra-a, orkestra-b

CLUSTER      CHOSEN   STATUS    NODES   CPU   MEMORY   REASON
orkestra-a   ✅       Healthy   1       8.0   15.3Gi   Selected
orkestra-b   ✅       Healthy   1       8.0   15.3Gi   Selected
orkestra-c            Healthy   1       8.0   15.3Gi   The policy's cluster count was already met

==> Propagating examples/nginx-deployment.yaml by policy
Policy web-tier chose: orkestra-a, orkestra-b
Deployment default/web:
  ✅ orkestra-a   Created
  ✅ orkestra-b   Created

==> Simulating an outage: stopping orkestra-a
NAME         STATUS      NODES   LABELS                        ENDPOINT                  LAST CHECK
orkestra-a   Unhealthy   0/0     region=eu-west,tier=web       https://127.0.0.1:40307   2026-10-01 01:06:04
orkestra-b   Healthy     1/1     region=us-east,tier=web       https://127.0.0.1:34075   2026-10-01 01:06:04
orkestra-c   Healthy     1/1     region=ap-south,tier=web      https://127.0.0.1:34861   2026-10-01 01:06:04

==> Waiting out the 15s grace period for failover
    ✔ Orkestra rescheduled web off orkestra-a through policy web-tier

Deployment default/web: Ready
Placed by policy web-tier

CLUSTER      READY   UP-TO-DATE   AVAILABLE   STATUS
orkestra-c   2/2     2            2           Ready
orkestra-b   2/2     2            2           Ready

Failovers:
  2026-10-01 01:06:19  orkestra-a -> orkestra-c (cluster unhealthy since 2026-10-01T01:06:04+05:30) [rescheduled by policy web-tier]
```

The demo clusters' kubeconfigs are written to `.demo/`; your `~/.kube/config` is not modified.

## Architecture

```
                    ┌──────────────────────────┐
     orkestra CLI ─▶│   Orkestra Control Plane │
     Dashboard  ───▶│  ┌─────────────────────┐ │
                    │  │  Cluster Registry   │ │
                    │  ├─────────────────────┤ │
                    │  │  Policy Scheduler   │ │
                    │  ├─────────────────────┤ │
                    │  │  Propagation Engine │ │
                    │  ├─────────────────────┤ │
                    │  │  Health Aggregator  │ │
                    │  ├─────────────────────┤ │
                    │  │ Failover Controller │ │
                    │  ├─────────────────────┤ │
                    │  │  State Store (JSON) │ │
                    │  └─────────────────────┘ │
                    └────────────┬─────────────┘
                                 │ Kubernetes API (client-go)
              ┌──────────────────┼──────────────────┐
              ▼                  ▼                  ▼
       ┌────────────┐     ┌────────────┐     ┌────────────┐
       │ Cluster A  │     │ Cluster B  │     │ Cluster C  │
       └────────────┘     └────────────┘     └────────────┘
```

| Component | Package | Responsibility |
|---|---|---|
| Cluster Registry | [`internal/registry`](internal/registry) | Thread-safe store of member clusters, their labels, health and capacity |
| Policy Scheduler | [`internal/policy`](internal/policy) | Propagation policies, and the scheduler that turns one into a set of target clusters |
| Propagation Engine | [`internal/propagation`](internal/propagation) | Parses manifests, applies them to clusters in parallel (create-or-update), tracks rollout status |
| Health Aggregator | [`internal/health`](internal/health) | Polls each cluster's nodes and marks it Healthy / Unhealthy |
| Failover Controller | [`internal/propagation`](internal/propagation/failover.go) | Moves deployments off clusters that stay Unhealthy past the grace period |
| State Store | [`internal/store`](internal/store) | Atomic JSON persistence and restore on startup |
| REST API | [`internal/api`](internal/api) | HTTP interface over all of the above |
| CLI | [`cmd/orkestra`](cmd/orkestra), [`internal/client`](internal/client) | `orkestra` command; a thin client of the REST API |
| Dashboard | [`dashboard/`](dashboard) | React + TypeScript UI polling the REST API; built to `dashboard/dist` and served at `/` |

**How scheduling decides:** a policy's selector first filters the registry to clusters carrying every `matchLabels` pair; clusters that are Unhealthy are dropped, and ones that have never answered a health check stay eligible but rank last (otherwise no rollout would be possible in the first seconds after a restart). The rest are ranked by allocatable CPU, then memory, then ready nodes, then name - the last tiebreak makes the choice deterministic. The top `clusterCount` are chosen, or all of them when it is zero; with `spreadByLabel` set, at most one cluster per distinct value of that label is chosen, and clusters lacking the label cannot be chosen at all. Fewer eligible clusters than requested is not an error: the rollout proceeds and the decision carries a warning. Zero eligible clusters is, and nothing is applied.

**How failover decides:** a cluster becomes eligible for eviction once it has been Unhealthy for `gracePeriodSeconds` (so brief blips don't cause flapping). A deployment that was placed by a policy is rescheduled through that policy, with the clusters it already runs on excluded, so the replacement still honours the selector and spread. If the policy cannot place it anywhere, nothing moves - ignoring the policy could put the workload on a cluster it deliberately excludes. A deployment propagated to named clusters, or one whose policy has since been deleted, falls back to the Healthy cluster with the most capacity. If applying to the replacement fails, nothing changes and it is retried on the next cycle. Removing the old copy is best effort, since the failed cluster is usually unreachable; failures are recorded on the failover event.

## Tech Stack

| Layer | Technology |
|---|---|
| Control Plane | Go, client-go |
| Dashboard | React, TypeScript, Vite |
| Multi-cluster orchestration model | Karmada-inspired design |
| Container orchestration | Kubernetes |
| Local environment | kind, Docker |

## Getting Started

### Prerequisites
- Go 1.21+
- Node.js 20+ (only to build the dashboard)
- One or more Kubernetes clusters (or Docker + kind for the demo)

### Build and run

```bash
git clone https://github.com/<your-username>/orkestra.git
cd orkestra

make build                                    # -> bin/orkestra
make dashboard                                # -> dashboard/dist (optional)
./bin/orkestra serve --config config.yaml     # start the control plane
```

Open http://localhost:8080 for the dashboard. Without `make dashboard` the API and CLI work as normal.

### Using the CLI

The CLI talks to the control plane at `http://localhost:8080` by default; override with `--server` or `ORKESTRA_SERVER`.

```bash
# Register member clusters, labelled for scheduling
./bin/orkestra cluster register --name cluster-a --kubeconfig ~/.kube/config-a --labels tier=web,region=eu-west
./bin/orkestra cluster register --name cluster-b --kubeconfig ~/.kube/config-b --labels tier=web,region=us-east
./bin/orkestra cluster label cluster-b --labels tier=web,region=us-east,env=prod
./bin/orkestra cluster list

# Propagate to named clusters, and watch it roll out
./bin/orkestra deploy --file examples/nginx-deployment.yaml --clusters cluster-a,cluster-b
./bin/orkestra deployment list
./bin/orkestra deployment status web --namespace default
```

Or let a policy choose the clusters:

```bash
# Two web clusters, at most one per region, biggest first
./bin/orkestra policy create --name web-tier --match tier=web --count 2 --spread-by region

# Dry run: which clusters would it choose right now, and why not the others?
./bin/orkestra policy show web-tier

./bin/orkestra deploy --file examples/nginx-deployment.yaml --policy web-tier
```

`policy show` is a dry run - it never propagates anything - so it is the quickest way to see why a cluster is or isn't being chosen.

The kubeconfig path is read by the server, so it must exist on the machine running `orkestra serve`.

### Configuration

```yaml
server:
  port: 8080
  dashboardDir: dashboard/dist  # built dashboard to serve at "/"; empty = API only

health:
  pollIntervalSeconds: 30     # how often clusters are health-checked

failover:
  enabled: true
  gracePeriodSeconds: 60      # how long a cluster must stay Unhealthy before failover

storage:
  path: data/orkestra.json    # leave empty to keep state in memory only

log:
  level: info
```

### REST API

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/v1/health` | Control plane liveness |
| `POST` | `/api/v1/clusters` | Register a cluster: `{"name", "kubeconfigPath", "labels"?}` |
| `GET` | `/api/v1/clusters` | List clusters with health, labels and capacity |
| `GET` | `/api/v1/clusters/{name}` | Get one cluster |
| `PUT` | `/api/v1/clusters/{name}/labels` | Replace a cluster's labels: `{"labels": {...}}` |
| `DELETE` | `/api/v1/clusters/{name}` | Deregister a cluster |
| `POST` | `/api/v1/clusters/{name}/healthcheck` | Run a health check now |
| `POST` | `/api/v1/policies` | Create a policy (409 if the name is taken) |
| `GET` | `/api/v1/policies` | List policies |
| `GET` | `/api/v1/policies/{name}` | Get one policy |
| `PUT` | `/api/v1/policies/{name}` | Create or replace a policy |
| `DELETE` | `/api/v1/policies/{name}` | Delete a policy |
| `GET` | `/api/v1/policies/{name}/placement` | Dry run: the clusters it would choose now, and why |
| `POST` | `/api/v1/deployments` | Propagate: `{"manifest": "<yaml>"}` plus either `"clusters": [...]` or `"policy": "<name>"` |
| `GET` | `/api/v1/deployments` | List propagation records (including the placement and failover history) |
| `GET` | `/api/v1/deployments/{namespace}/{name}` | Live rollout status per cluster |

A policy is JSON:

```json
{
  "name": "web-tier",
  "description": "web workloads, spread across regions",
  "matchLabels": { "tier": "web" },
  "clusterCount": 2,
  "spreadByLabel": "region"
}
```

Propagating by a policy that currently matches no usable cluster answers `409`, and nothing is applied; an unknown policy answers `404`.

### Development

```bash
make test            # go test -race ./...
make lint            # go vet ./...
make dashboard-dev   # dashboard with hot reload on :5173, proxying /api to :8080
```

## Limitations

These are known and deliberate for the current scope:

- Only `apps/v1` Deployments are propagated.
- Policies are evaluated when you propagate and during failover. Editing a policy, or labelling a cluster so that it newly matches, does not re-place deployments that are already running - propagate again to apply it.
- Deployments do not move back automatically when a failed cluster recovers.
- If a failed cluster comes back before its old copy could be removed, that copy keeps running until removed manually (the failover record notes this).
- Re-propagating a deployment to a different set of clusters does not remove it from clusters dropped from the list.
- There is no authentication on the API; run it on a trusted network.

## Roadmap

- [x] Deployment propagation with per-cluster status
- [x] Failover and re-propagation on cluster health degradation
- [x] Persistent control plane state
- [x] React dashboard with live cluster and deployment topology
- [x] Deploy and manage clusters and policies from the dashboard
- [x] Policy-based scheduling (resource-aware placement across clusters)
- [ ] Cleanup of orphaned copies when a failed cluster recovers
- [ ] Metrics export (Prometheus integration)
- [ ] Multi-tenancy support
- [ ] Helm chart for Orkestra control-plane deployment

## Why This Project

Multi-cluster management tools like Karmada and Rancher exist, but their internals are large and dense. Orkestra was built as a focused re-implementation of the core ideas - cluster registration, propagation, health aggregation, policy-based placement, and failover - to deeply understand the distributed-systems and Kubernetes API mechanics involved, rather than treating multi-cluster orchestration as a black box.
