// First user-perceived character of the workspace name, for the decorative monogram.
export function monogramOf(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "?";
  const first = typeof Intl.Segmenter === "function"
    ? new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(trimmed)[Symbol.iterator]().next().value?.segment
    : [...trimmed][0];
  return (first ?? "?").toLocaleUpperCase();
}
