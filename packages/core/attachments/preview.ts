/** Delimited tables preview as CSV; every other text format previews as plain text. */
export type AttachmentPreviewKind = "text" | "csv";

/**
 * File extensions previewed as plain text. The server previews the same names (attachmentPreviewKind in
 * server/internal/service/attachment_preview.go); a test compares the two lists.
 */
export const textPreviewExtensions: ReadonlySet<string> = new Set([
  "txt", "md", "markdown", "log", "json", "jsonl", "yaml", "yml", "toml", "ini", "conf", "sql",
  "diff", "patch", "sh", "py", "go", "rs", "java", "rb", "c", "h", "cpp", "ts", "tsx",
  "js", "jsx", "mjs", "cjs", "css", "html", "htm", "xml", "svg",
]);
const textNames = new Set(["dockerfile", "makefile"]);

/** How the server previews a file with this name, or `undefined` when it does not preview it. */
export function attachmentPreviewKind(filename: string): AttachmentPreviewKind | undefined {
  const name = filename.trim().toLowerCase();
  const dot = name.lastIndexOf(".");
  const extension = dot >= 0 ? name.slice(dot + 1) : "";
  if (extension === "csv" || extension === "tsv") return "csv";
  if (textPreviewExtensions.has(extension) || textNames.has(name) || name.endsWith("env.example")) return "text";
  return undefined;
}
