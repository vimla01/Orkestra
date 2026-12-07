import { useState, type FormEvent } from "react";
import { propagate, propagateByPolicy, type PropagateResponse } from "../api";
import type { Cluster, PolicyPlacement } from "../types";
import { LabelChips } from "./LabelChips";
import { Modal } from "./Modal";
import { StatusBadge, healthTone } from "./StatusBadge";

interface Props {
  clusters: Cluster[];
  policies: PolicyPlacement[];
  onClose: () => void;
  onDone: () => void;
}

type Mode = "policy" | "clusters";

export function DeployDialog({ clusters, policies, onClose, onDone }: Props) {
  const [manifest, setManifest] = useState("");
  const [mode, setMode] = useState<Mode>(() => (policies.length > 0 ? "policy" : "clusters"));
  const [selected, setSelected] = useState<string[]>([]);
  const [policyName, setPolicyName] = useState(() => policies[0]?.policy.name ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<PropagateResponse | null>(null);

  const chosenPolicy = policies.find((p) => p.policy.name === policyName);
  const preview = chosenPolicy?.decision?.clusters ?? [];

  const toggle = (name: string) =>
    setSelected((s) => (s.includes(name) ? s.filter((n) => n !== name) : [...s, name]));

  const ready = manifest.trim() !== "" && (mode === "policy" ? policyName !== "" : selected.length > 0);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      if (mode === "policy") {
        setResult(await propagateByPolicy(manifest, policyName));
      } else {
        // Keep the cluster order stable regardless of click order.
        const targets = clusters.map((c) => c.name).filter((n) => selected.includes(n));
        setResult(await propagate(manifest, targets));
      }
      onDone();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  if (result) {
    const failed = result.results.filter((r) => r.action === "Failed").length;
    return (
      <Modal
        title={`Propagated ${result.namespace}/${result.name}`}
        onClose={onClose}
        footer={
          <button className="btn btn-primary" onClick={onClose}>
            Done
          </button>
        }
      >
        {result.policy && (
          <p className="muted">
            Policy <span className="mono">{result.policy}</span> chose{" "}
            <span className="mono">{result.placement?.clusters.join(", ")}</span>.
          </p>
        )}
        {result.placement?.warning && <div className="banner banner-warn">{result.placement.warning}</div>}
        <p className="muted">
          {failed === 0
            ? "Applied to every target cluster. Rollout progress shows on the Deployments page."
            : `${failed} of ${result.results.length} clusters failed. The others were applied.`}
        </p>
        <ul className="result-list">
          {result.results.map((r) => (
            <li key={r.cluster}>
              <span className="mono">{r.cluster}</span>
              <StatusBadge tone={r.action === "Failed" ? "bad" : "ok"} label={r.action} />
              {r.error && <span className="result-error">{r.error}</span>}
            </li>
          ))}
        </ul>
      </Modal>
    );
  }

  return (
    <Modal
      title="New deployment"
      wide
      onClose={onClose}
      footer={
        <>
          <button className="btn" onClick={onClose} type="button">
            Cancel
          </button>
          <button className="btn btn-primary" form="deploy-form" type="submit" disabled={busy || !ready}>
            {busy
              ? "Propagating…"
              : mode === "policy"
                ? `Propagate by ${policyName || "policy"}`
                : `Propagate to ${selected.length || ""} cluster${selected.length === 1 ? "" : "s"}`}
          </button>
        </>
      }
    >
      <form id="deploy-form" className="form deploy-form" onSubmit={submit}>
        <label className="field">
          <span className="field-label">Deployment manifest</span>
          <textarea
            className="mono"
            value={manifest}
            onChange={(e) => setManifest(e.target.value)}
            placeholder={"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: my-app\nspec:\n  ..."}
            spellCheck={false}
            rows={16}
          />
          <span className="field-hint">YAML or JSON for an apps/v1 Deployment. It is created, or updated if it already exists.</span>
        </label>

        <fieldset className="field">
          <legend className="field-label">Placement</legend>
          <div className="segmented" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={mode === "policy"}
              className={`segment ${mode === "policy" ? "segment-on" : ""}`}
              onClick={() => setMode("policy")}
              disabled={policies.length === 0}
            >
              By policy
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === "clusters"}
              className={`segment ${mode === "clusters" ? "segment-on" : ""}`}
              onClick={() => setMode("clusters")}
            >
              Pick clusters
            </button>
          </div>

          {mode === "policy" ? (
            policies.length === 0 ? (
              <p className="muted">No policies defined yet. Create one on the Policies page, or pick clusters by hand.</p>
            ) : (
              <>
                <select className="select" value={policyName} onChange={(e) => setPolicyName(e.target.value)}>
                  {policies.map(({ policy }) => (
                    <option key={policy.name} value={policy.name}>
                      {policy.name}
                    </option>
                  ))}
                </select>

                {chosenPolicy && (
                  <div className="policy-preview">
                    <div className="small">
                      <span className="muted">Selector </span>
                      <LabelChips labels={chosenPolicy.policy.matchLabels} empty="any cluster" />
                    </div>
                    <div className="small">
                      <span className="muted">Would place on </span>
                      {preview.length > 0 ? (
                        <span className="mono">{preview.join(", ")}</span>
                      ) : (
                        <span className="text-warn">nothing eligible right now</span>
                      )}
                    </div>
                    {chosenPolicy.decision?.warning && (
                      <div className="small text-warn">{chosenPolicy.decision.warning}</div>
                    )}
                    <div className="field-hint">
                      The control plane schedules again when you propagate, so the targets reflect cluster health at
                      that moment.
                    </div>
                  </div>
                )}
              </>
            )
          ) : clusters.length === 0 ? (
            <p className="muted">Register a cluster first.</p>
          ) : (
            <div className="cluster-picks">
              {clusters.map((c) => (
                <label key={c.name} className={`pick ${selected.includes(c.name) ? "pick-on" : ""}`}>
                  <input type="checkbox" checked={selected.includes(c.name)} onChange={() => toggle(c.name)} />
                  <span className="pick-name">{c.name}</span>
                  <StatusBadge tone={healthTone(c.status)} label={c.status} />
                </label>
              ))}
            </div>
          )}
        </fieldset>
        {error && <div className="form-error">{error}</div>}
      </form>
    </Modal>
  );
}
