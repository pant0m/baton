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

// Choose the largest UTF-8 byte overlap for each displayed editor block.
export function authorsForBlocks<T extends { start?: number; end?: number }>(
  source: string,
  ranges: readonly T[],
) {
  let offset = 0,
    cursor = 0;
  const encoder = new TextEncoder();
  return splitBlocks(source).map((block) => {
    const start = offset;
    offset += encoder.encode(block).length;
    while (cursor < ranges.length && (ranges[cursor]!.end ?? 0) <= start)
      cursor++;
    let author: T | undefined,
      width = 0;
    for (
      let i = cursor;
      i < ranges.length && (ranges[i]!.start ?? Infinity) < offset;
      i++
    ) {
      const range = ranges[i]!,
        overlap = Math.min(range.end!, offset) - Math.max(range.start!, start);
      if (overlap > width) {
        author = range;
        width = overlap;
      }
    }
    return author;
  });
}
