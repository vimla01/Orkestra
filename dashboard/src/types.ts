// Types mirroring the control plane's JSON API (see internal/registry and
// internal/propagation in the Go code).

export type ClusterHealth = "Healthy" | "Unhealthy" | "Unknown";

export interface Cluster {
  name: string;
  status: ClusterHealth;
  labels?: Record<string, string>;
  registeredAt: string;
  lastHealthCheck: string;
  nodeCount: number;
  readyNodes: number;
  /** Allocatable CPU across Ready nodes, in millicores. */
  allocatableCpuMilli: number;
  /** Allocatable memory across Ready nodes, in bytes. */
  allocatableMemoryBytes: number;
  unhealthySince?: string;
  endpoint: string;
}

/** A propagation policy: which clusters a workload may run on, and how many. */
export interface Policy {
  name: string;
  description?: string;
  matchLabels?: Record<string, string>;
  /** 0 means every matching cluster. */
  clusterCount?: number;
  spreadByLabel?: string;
  createdAt: string;
}

/** One cluster the scheduler considered, with why it was or was not chosen. */
export interface Candidate {
  cluster: string;
  status: ClusterHealth;
  readyNodes: number;
  allocatableCpuMilli: number;
  allocatableMemoryBytes: number;
  rank?: number;
  selected: boolean;
  reason: string;
}

/** The outcome of scheduling a policy over the registered clusters. */
export interface Decision {
  policy: string;
  clusters: string[];
  candidates: Candidate[];
  warning?: string;
  scheduledAt: string;
}

/** A policy together with the placement it would make right now. */
export interface PolicyPlacement {
  policy: Policy;
  decision: Decision | null;
  /** Set when the placement could not be fetched. */
  error?: string;
}

export interface ClusterResult {
  cluster: string;
  action: "Created" | "Updated" | "Failed";
  error?: string;
}

export interface FailoverEvent {
  from: string;
  to: string;
  at: string;
  reason: string;
  /** The policy that chose the replacement, if one did. */
  policy?: string;
  cleanupError?: string;
}

export interface DeploymentRecord {
  namespace: string;
  name: string;
  clusters: string[];
  results: ClusterResult[];
  propagatedAt: string;
  /** The policy that chose the clusters, if they were not named explicitly. */
  policy?: string;
  /** The decision behind the last propagation; later failovers are separate. */
  placement?: Decision;
  failovers?: FailoverEvent[];
}

export interface ClusterStatus {
  cluster: string;
  desiredReplicas: number;
  readyReplicas: number;
  availableReplicas: number;
  updatedReplicas: number;
  ready: boolean;
  error?: string;
}

export interface DeploymentStatus extends DeploymentRecord {
  ready: boolean;
  statuses: ClusterStatus[];
}

/** A snapshot of everything the dashboard shows, fetched together. */
export interface Snapshot {
  clusters: Cluster[];
  deployments: DeploymentStatus[];
  policies: PolicyPlacement[];
  fetchedAt: Date;
}
