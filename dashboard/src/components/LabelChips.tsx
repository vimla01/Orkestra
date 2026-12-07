import { labelPairs } from "../labels";

/** Cluster or selector labels as small key=value chips. */
export function LabelChips({ labels, empty = "—" }: { labels?: Record<string, string>; empty?: string }) {
  const pairs = labelPairs(labels);
  if (pairs.length === 0) return <span className="muted">{empty}</span>;

  return (
    <span className="labels">
      {pairs.map(([key, value]) => (
        <span key={key} className="label-chip" title={`${key}=${value}`}>
          <span className="label-key">{key}</span>
          <span className="label-value">{value}</span>
        </span>
      ))}
    </span>
  );
}
