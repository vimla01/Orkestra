/**
 * Label maps are typed in the UI as "key=value, key2=value2". Parsing is
 * deliberately forgiving about spacing but strict about shape, so a typo is
 * reported here rather than coming back as a 400 from the control plane.
 */
export function parseLabels(input: string): Record<string, string> {
  const labels: Record<string, string> = {};
  for (const raw of input.split(",")) {
    const pair = raw.trim();
    if (!pair) continue;

    const at = pair.indexOf("=");
    const key = at < 0 ? "" : pair.slice(0, at).trim();
    const value = at < 0 ? "" : pair.slice(at + 1).trim();
    if (!key) throw new Error(`"${pair}" must be in key=value form`);
    if (key in labels) throw new Error(`label "${key}" is given more than once`);
    labels[key] = value;
  }
  return labels;
}

/** Renders a label map back into the "key=value, ..." input form. */
export function labelsToInput(labels: Record<string, string> | undefined): string {
  return labelPairs(labels)
    .map(([k, v]) => `${k}=${v}`)
    .join(", ");
}

/** Label entries sorted by key, so chips keep a stable order between polls. */
export function labelPairs(labels: Record<string, string> | undefined): [string, string][] {
  return Object.entries(labels ?? {}).sort(([a], [b]) => a.localeCompare(b));
}
