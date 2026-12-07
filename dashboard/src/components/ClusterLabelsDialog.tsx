import { useState, type FormEvent } from "react";
import { setClusterLabels } from "../api";
import { labelsToInput, parseLabels } from "../labels";
import type { Cluster } from "../types";
import { Modal } from "./Modal";

interface Props {
  cluster: Cluster;
  onClose: () => void;
  onDone: (message: string) => void;
}

/** Replaces a cluster's labels, which is what policies select on. */
export function ClusterLabelsDialog({ cluster, onClose, onDone }: Props) {
  const [input, setInput] = useState(() => labelsToInput(cluster.labels));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const updated = await setClusterLabels(cluster.name, parseLabels(input));
      const count = Object.keys(updated.labels ?? {}).length;
      onDone(count === 0 ? `Labels cleared on ${cluster.name}` : `Labels updated on ${cluster.name}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  };

  return (
    <Modal
      title={`Labels on ${cluster.name}`}
      onClose={onClose}
      footer={
        <>
          <button className="btn" onClick={onClose} type="button">
            Cancel
          </button>
          <button className="btn btn-primary" form="labels-form" type="submit" disabled={busy}>
            {busy ? "Saving…" : "Save labels"}
          </button>
        </>
      }
    >
      <form id="labels-form" className="form" onSubmit={submit}>
        <label className="field">
          <span className="field-label">Labels</span>
          <input
            autoFocus
            className="mono"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder="tier=web, region=eu-west"
          />
          <span className="field-hint">
            These replace the cluster's current labels; an empty field clears them. Policies that select on a label you
            remove will stop choosing this cluster.
          </span>
        </label>
        {error && <div className="form-error">{error}</div>}
      </form>
    </Modal>
  );
}
