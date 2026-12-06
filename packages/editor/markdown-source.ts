import { unified } from "unified";
import remarkParse from "remark-parse";
import gfm from "remark-gfm";
import type { Nodes } from "mdast";

export const markdownSource = unified().use(remarkParse).use(gfm);

function containsLiteralAt(node: Nodes, offset: number): boolean {
  const start = node.position?.start.offset;
  const end = node.position?.end.offset;
  if (start === undefined || end === undefined || offset < start || offset >= end) return false;
  if (node.type === "blockquote" || node.type === "code" || node.type === "inlineCode") return true;
  return "children" in node && node.children.some(child => containsLiteralAt(child, offset));
}

export function isMarkdownLiteralAt(source: string, offset: number): boolean {
  return containsLiteralAt(markdownSource.parse(source), offset);
}

export function mentionTermAtCaret(before: string): string | undefined {
  const term = /(?:^|[\s(])@([\p{L}\p{M}\p{N}_.:[\] -]{0,80})$/u.exec(before)?.[1];
  if (term?.startsWith(" ") || term?.includes("  ")) return undefined;
  return term;
}
