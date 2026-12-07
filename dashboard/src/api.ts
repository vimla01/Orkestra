import type {
  Cluster,
  ClusterResult,
  Decision,
  DeploymentRecord,
  DeploymentStatus,
  Policy,
  PolicyPlacement,
  Snapshot,
} from "./types";

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: {
      Accept: "application/json",
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });

  if (!res.ok) {
    let message = `${res.status} ${res.statusText}`;
    try {
      const data = (await res.json()) as { error?: string };
      if (data.error) message = data.error;
    } catch {
      // Non-JSON error body; keep the status line.
    }
    throw new Error(message);
  }

  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

/**
 * Fetches clusters, policies, deployments, and live per-cluster status for
 * every deployment. Per-item requests run in parallel; a deployment whose
 * status can't be read falls back to its record with every cluster marked
 * errored, and a policy whose placement can't be read keeps its error, so one
 * failure doesn't blank the whole dashboard.
 */
export async function fetchSnapshot(): Promise<Snapshot> {
  const [clusters, records, policies] = await Promise.all([
    request<Cluster[]>("GET", "/api/v1/clusters"),
    request<DeploymentRecord[]>("GET", "/api/v1/deployments"),
    request<Policy[]>("GET", "/api/v1/policies"),
  ]);

  const placements = await Promise.all(
    policies.map(async (policy): Promise<PolicyPlacement> => {
      try {
        return { policy, decision: await fetchPlacement(policy.name) };
      } catch (err) {
        return { policy, decision: null, error: err instanceof Error ? err.message : String(err) };
      }
    }),
  );

  const deployments = await Promise.all(
    records.map(async (record): Promise<DeploymentStatus> => {
      try {
        return await request<DeploymentStatus>("GET", deploymentPath(record.namespace, record.name));
      } catch (err) {
        const error = err instanceof Error ? err.message : String(err);
        return {
          ...record,
          ready: false,
          statuses: record.clusters.map((cluster) => ({
            cluster,
            desiredReplicas: 0,
            readyReplicas: 0,
            availableReplicas: 0,
            updatedReplicas: 0,
            ready: false,
            error,
          })),
        };
      }
    }),
  );

  return { clusters, deployments, policies: placements, fetchedAt: new Date() };
}

function deploymentPath(namespace: string, name: string): string {
  return `/api/v1/deployments/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`;
}

function clusterPath(name: string): string {
  return `/api/v1/clusters/${encodeURIComponent(name)}`;
}

function policyPath(name: string): string {
  return `/api/v1/policies/${encodeURIComponent(name)}`;
}

export function registerCluster(
  name: string,
  kubeconfigPath: string,
  labels?: Record<string, string>,
): Promise<Cluster> {
  return request<Cluster>("POST", "/api/v1/clusters", { name, kubeconfigPath, labels });
}

/** Replaces a cluster's labels; an empty map clears them. */
export function setClusterLabels(name: string, labels: Record<string, string>): Promise<Cluster> {
  return request<Cluster>("PUT", `${clusterPath(name)}/labels`, { labels });
}

export function createPolicy(policy: Policy): Promise<Policy> {
  return request<Policy>("POST", "/api/v1/policies", policy);
}

export function deletePolicy(name: string): Promise<void> {
  return request<void>("DELETE", policyPath(name));
}

/** The clusters a policy would choose right now; nothing is propagated. */
export function fetchPlacement(name: string): Promise<Decision> {
  return request<Decision>("GET", `${policyPath(name)}/placement`);
}

export function deregisterCluster(name: string): Promise<void> {
  return request<void>("DELETE", clusterPath(name));
}

export function checkClusterHealth(name: string): Promise<Cluster> {
  return request<Cluster>("POST", `${clusterPath(name)}/healthcheck`);
}

export interface PropagateResponse {
  namespace: string;
  name: string;
  results: ClusterResult[];
  policy?: string;
  placement?: Decision;
}

export function propagate(manifest: string, clusters: string[]): Promise<PropagateResponse> {
  return request<PropagateResponse>("POST", "/api/v1/deployments", { manifest, clusters });
}

/** Propagates to whichever clusters the named policy chooses. */
export function propagateByPolicy(manifest: string, policy: string): Promise<PropagateResponse> {
  return request<PropagateResponse>("POST", "/api/v1/deployments", { manifest, policy });
}
