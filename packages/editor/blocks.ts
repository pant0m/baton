import { unified } from "unified";
import remarkParse from "remark-parse";
import gfm from "remark-gfm";
import stringify from "remark-stringify";
import type { Root } from "mdast";

export const markdown = unified().use(remarkParse).use(gfm).use(stringify);
export function sourceBlocks(source: string, tree: Root): string[] {
  if (!tree.children.length) return source ? [source] : [];
  const starts = [0];
  let end = 0;
  for (const [i, node] of tree.children.entries()) {
    const pos = node.position!.start;
    const start = pos.offset! - pos.column + 1;
    // Some setext/definition parses report overlapping AST positions.
    // Preserve their union as one raw node with a real source range.
    if (i && start >= end && start > starts[starts.length - 1]!)
      starts.push(start);
    end = Math.max(end, node.position!.end.offset!);
  }
  return starts.map((start, i) => source.slice(start, starts[i + 1]));
}
export function splitBlocks(source: string) {
  const bom = source.startsWith("\uFEFF");
  const text = bom ? source.slice(1) : source;
  const parts = sourceBlocks(text, markdown.parse(text));
  if (bom) parts[0] = "\uFEFF" + (parts[0] ?? "");
  return parts;
}
export function authorColor(id: string) {
  let hash = 0;
  for (const char of id)
    hash = (Math.imul(31, hash) + char.charCodeAt(0)) >>> 0;
  return `hsl(${hash % 360} 55% 42%)`;
}
