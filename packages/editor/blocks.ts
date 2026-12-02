import { unified } from "unified";
import remarkParse from "remark-parse";
import gfm from "remark-gfm";
import stringify from "remark-stringify";
import type { Root } from "mdast";

export const markdown = unified().use(remarkParse).use(gfm).use(stringify);
export function sourceBlocks(source: string, tree: Root): string[] {
  // Goldmark's configured block parser treats reference definitions as
  // paragraph lines and CR as a line ending only when followed by LF.
  // Mask just these delimiters for boundary detection, keeping UTF-16 offsets.
  const delimiters = source
    .replace(/^( {0,3})\[(?=[^\]\n]+\]:)/gm, "$1x")
    .replace(/\r(?!\n)/g, "x");
  if (delimiters !== source) tree = markdown.parse(delimiters);
  if (!tree.children.length) return source ? [source] : [];
  const starts = tree.children.map(
    (n) =>
      source.lastIndexOf(
        "\n",
        Math.max(0, (n.position?.start.offset ?? 0) - 1),
      ) + 1,
  );
  starts[0] = 0;
  return starts.map((start, i) => source.slice(start, starts[i + 1]));
}
export function splitBlocks(source: string) {
  return sourceBlocks(source, markdown.parse(source));
}
export function authorColor(id: string) {
  let hash = 0;
  for (const char of id)
    hash = (Math.imul(31, hash) + char.charCodeAt(0)) >>> 0;
  return `hsl(${hash % 360} 55% 42%)`;
}
