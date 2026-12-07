import { Fragment, useState } from "react";
import type { PolicyPlacement, Snapshot } from "../types";
import { deletePolicy } from "../api";
import { formatCPU, formatMemory, formatTime } from "../format";
import { PageHeader } from "../components/PageHeader";
import { LabelChips } from "../components/LabelChips";
import { StatusBadge, healthTone } from "../components/StatusBadge";
import { ChevronIcon, PlusIcon, TrashIcon } from "../components/Icons";
import { PolicyDialog } from "../components/PolicyDialog";
import { Modal } from "../components/Modal";

interface Props {
  snapshot: Snapshot;
  refresh: () => void;
  notify: (tone: "ok" | "bad", message: string) => void;
}

/** "2" or "all matching" for a policy's cluster count. */
function describeCount(count: number | undefined): string {
  return count && count > 0 ? String(count) : "all matching";
}

export function Policies({ snapshot, refresh, notify }: Props) {
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState<PolicyPlacement | null>(null);
  const [open, setOpen] = useState<string | null>(null);

  const deploymentsUsing = (name: string) => snapshot.deployments.filter((d) => d.policy === name);

  const remove = async (name: string) => {
    try {
      await deletePolicy(name);
      notify("ok", `Policy ${name} deleted`);
      refresh();
    } catch (err) {
      notify("bad", err instanceof Error ? err.message : String(err));
    } finally {
      setRemoving(null);
    }
  };

  return (
    <>
      <PageHeader
        title="Policies"
        subtitle="Declare where workloads may run; Orkestra picks the clusters by label, health and capacity."
        actions={
          <button className="btn btn-primary" onClick={() => setCreating(true)}>
            <PlusIcon size={16} /> New policy
          </button>
        }
      />

      <section className="panel panel-flush">
        {snapshot.policies.length === 0 ? (
          <p className="empty">
            No policies yet. A policy lets you deploy by intent — "two biggest clusters with tier=web" — instead of
            naming clusters.
          </p>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th aria-label="Expand" />
                  <th>Name</th>
                  <th>Selector</th>
                  <th>Clusters</th>
                  <th>Spread by</th>
                  <th>Would place on</th>
                  <th>In use</th>
                  <th>Created</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {snapshot.policies.map((entry) => {
                  const { policy, decision, error } = entry;
                  const isOpen = open === policy.name;
                  const inUse = deploymentsUsing(policy.name).length;
                  return (
                    <Fragment key={policy.name}>
                      <tr className="clickable" onClick={() => setOpen(isOpen ? null : policy.name)} aria-expanded={isOpen}>
                        <td className="expand-cell">
                          <ChevronIcon size={16} className={`chevron ${isOpen ? "chevron-open" : ""}`} />
                        </td>
                        <td>
                          <div className="strong">{policy.name}</div>
                          {policy.description && <div className="muted small">{policy.description}</div>}
                        </td>
                        <td>
                          <LabelChips labels={policy.matchLabels} empty="any cluster" />
                        </td>
                        <td>{describeCount(policy.clusterCount)}</td>
                        <td className="mono muted">{policy.spreadByLabel || "—"}</td>
                        <td>
                          {error ? (
                            <span className="text-bad small">{error}</span>
                          ) : decision && decision.clusters.length > 0 ? (
                            <div className="chips">
                              {decision.clusters.map((c) => (
                                <span key={c} className="chip chip-ok">
                                  <span className="chip-label">{c}</span>
                                </span>
                              ))}
                            </div>
                          ) : (
                            <span className="text-warn small">nothing eligible</span>
                          )}
                        </td>
                        <td>{inUse}</td>
                        <td className="muted">{formatTime(policy.createdAt)}</td>
                        <td>
                          <div className="row-actions">
                            <button
                              className="icon-btn icon-btn-danger"
                              onClick={(e) => {
                                e.stopPropagation();
                                setRemoving(entry);
                              }}
                              aria-label={`Delete ${policy.name}`}
                            >
                              <TrashIcon size={16} />
                            </button>
                          </div>
                        </td>
                      </tr>

                      {isOpen && (
                        <tr className="detail-row">
                          <td />
                          <td colSpan={8}>
                            <div className="detail">
                              {decision?.warning && <div className="banner banner-warn">{decision.warning}</div>}
                              {decision && decision.candidates.length > 0 ? (
                                <>
                                  <table className="table table-inner">
                                    <thead>
                                      <tr>
                                        <th>Cluster</th>
                                        <th>Chosen</th>
                                        <th>Health</th>
                                        <th>Nodes</th>
                                        <th>CPU</th>
                                        <th>Memory</th>
                                        <th>Why</th>
                                      </tr>
                                    </thead>
                                    <tbody>
                                      {decision.candidates.map((c) => (
                                        <tr key={c.cluster} className={c.selected ? "row-chosen" : ""}>
                                          <td className="mono">{c.cluster}</td>
                                          <td>
                                            {c.selected ? (
                                              <StatusBadge tone="ok" label={c.rank ? `#${c.rank}` : "yes"} />
                                            ) : (
                                              <span className="muted">—</span>
                                            )}
                                          </td>
                                          <td>
                                            <StatusBadge tone={healthTone(c.status)} label={c.status} />
                                          </td>
                                          <td>{c.readyNodes}</td>
                                          <td>{formatCPU(c.allocatableCpuMilli)}</td>
                                          <td>{formatMemory(c.allocatableMemoryBytes)}</td>
                                          <td className="muted small">{c.reason}</td>
                                        </tr>
                                      ))}
                                    </tbody>
                                  </table>
                                  <p className="muted small">
                                    Ranked by allocatable CPU, then memory, then ready nodes. Clusters whose health has
                                    never been checked rank behind ones that answered.
                                  </p>
                                </>
                              ) : (
                                <p className="empty">
                                  No clusters to judge yet. Register a cluster and give it labels this policy selects on.
                                </p>
                              )}
                            </div>
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {creating && (
        <PolicyDialog
          onClose={() => setCreating(false)}
          onDone={(message) => {
            setCreating(false);
            notify("ok", message);
            refresh();
          }}
        />
      )}

      {removing && (
        <Modal
          title={`Delete ${removing.policy.name}?`}
          onClose={() => setRemoving(null)}
          footer={
            <>
              <button className="btn" onClick={() => setRemoving(null)}>
                Cancel
              </button>
              <button className="btn btn-danger" onClick={() => remove(removing.policy.name)}>
                Delete policy
              </button>
            </>
          }
        >
          <p>
            Deployments already propagated under <span className="mono">{removing.policy.name}</span> keep running where
            they are.
          </p>
          {deploymentsUsing(removing.policy.name).length > 0 && (
            <p className="text-warn">
              {deploymentsUsing(removing.policy.name).length} deployment
              {deploymentsUsing(removing.policy.name).length === 1 ? "" : "s"} were placed by this policy. Without it,
              failover falls back to choosing the healthy cluster with the most capacity, which may ignore the selector
              you set here.
            </p>
          )}
        </Modal>
      )}
    </>
  );
}
