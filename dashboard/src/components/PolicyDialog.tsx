import { useState, type FormEvent } from "react";
import { createPolicy } from "../api";
import { parseLabels } from "../labels";
import { Modal } from "./Modal";

interface Props {
  onClose: () => void;
  onDone: (message: string) => void;
}

/** Form for a new propagation policy: selector, how many clusters, spread. */
export function PolicyDialog({ onClose, onDone }: Props) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [match, setMatch] = useState("");
  const [count, setCount] = useState("");
  const [spreadBy, setSpreadBy] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const policy = await createPolicy({
        name: name.trim(),
        description: description.trim() || undefined,
        matchLabels: parseLabels(match),
        clusterCount: count.trim() ? Number(count) : 0,
        spreadByLabel: spreadBy.trim() || undefined,
        createdAt: "",
      });
      onDone(`Policy ${policy.name} created`);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  };

  return (
    <Modal
      title="New propagation policy"
      onClose={onClose}
      footer={
        <>
          <button className="btn" onClick={onClose} type="button">
            Cancel
          </button>
          <button className="btn btn-primary" form="policy-form" type="submit" disabled={busy || !name.trim()}>
            {busy ? "Creating…" : "Create policy"}
          </button>
        </>
      }
    >
      <form id="policy-form" className="form" onSubmit={submit}>
        <label className="field">
          <span className="field-label">Name</span>
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. web-tier" />
          <span className="field-hint">Lowercase letters, numbers and dashes.</span>
        </label>

        <label className="field">
          <span className="field-label">
            Description <span className="muted">(optional)</span>
          </span>
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="What this policy is for"
          />
        </label>

        <label className="field">
          <span className="field-label">
            Cluster selector <span className="muted">(optional)</span>
          </span>
          <input className="mono" value={match} onChange={(e) => setMatch(e.target.value)} placeholder="tier=web, env=prod" />
          <span className="field-hint">
            Clusters must carry every label listed. Leave empty to consider every registered cluster.
          </span>
        </label>

        <div className="field-row">
          <label className="field">
            <span className="field-label">Clusters</span>
            <input
              type="number"
              min={0}
              value={count}
              onChange={(e) => setCount(e.target.value)}
              placeholder="0"
            />
            <span className="field-hint">How many to place on. 0 or empty means every matching cluster.</span>
          </label>

          <label className="field">
            <span className="field-label">
              Spread by label <span className="muted">(optional)</span>
            </span>
            <input className="mono" value={spreadBy} onChange={(e) => setSpreadBy(e.target.value)} placeholder="region" />
            <span className="field-hint">At most one cluster per value, so a workload spans regions or zones.</span>
          </label>
        </div>

        {error && <div className="form-error">{error}</div>}
      </form>
    </Modal>
  );
}
