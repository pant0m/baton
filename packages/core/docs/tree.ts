import type { DocSummary } from "./schema";

export interface DocTreeNode {
  doc: DocSummary;
  children: DocTreeNode[];
  depth: number;
}

function compareDocs(left: DocSummary, right: DocSummary): number {
  if (left.position !== right.position) return left.position - right.position;
  if (left.createdAt !== right.createdAt) return left.createdAt.localeCompare(right.createdAt);
  return left.id.localeCompare(right.id);
}

/** Builds a cycle-safe, position-ordered multi-level tree from flat `DocSummary` items. */
export function buildDocTree(docs: readonly DocSummary[]): DocTreeNode[] {
  const byId = new Map(docs.map((doc) => [doc.id, doc]));
  const childrenByParent = new Map<string | null, DocSummary[]>();

  function wouldCycle(doc: DocSummary): boolean {
    const seen = new Set<string>([doc.id]);
    let cursor = doc.parentId;
    while (cursor !== null) {
      if (seen.has(cursor)) return true;
      seen.add(cursor);
      cursor = byId.get(cursor)?.parentId ?? null;
    }
    return false;
  }

  for (const doc of docs) {
    const effectiveParent =
      doc.parentId !== null && byId.has(doc.parentId) && !wouldCycle(doc) ? doc.parentId : null;
    const bucket = childrenByParent.get(effectiveParent) ?? [];
    bucket.push(doc);
    childrenByParent.set(effectiveParent, bucket);
  }

  for (const bucket of childrenByParent.values()) {
    bucket.sort(compareDocs);
  }

  function visit(parentId: string | null, depth: number, visited: Set<string>): DocTreeNode[] {
    const items = childrenByParent.get(parentId) ?? [];
    return items.flatMap((doc) => {
      if (visited.has(doc.id)) return [];
      const nextVisited = new Set(visited);
      nextVisited.add(doc.id);
      return [{
        doc,
        depth,
        children: visit(doc.id, depth + 1, nextVisited),
      }];
    });
  }

  return visit(null, 0, new Set());
}

/** Collects `docId` and all recursive descendant IDs so move selectors prevent self/descendant cycles. */
export function collectDescendantDocIds(docs: readonly DocSummary[], docId: string): Set<string> {
  const blocked = new Set<string>([docId]);
  let changed = true;
  while (changed) {
    changed = false;
    for (const doc of docs) {
      if (doc.parentId !== null && blocked.has(doc.parentId) && !blocked.has(doc.id)) {
        blocked.add(doc.id);
        changed = true;
      }
    }
  }
  return blocked;
}

/** Returns ancestor trail `[root, ..., parent]` for breadcrumb display. */
export function getDocAncestors(docs: readonly DocSummary[], docId: string): DocSummary[] {
  const byId = new Map(docs.map((doc) => [doc.id, doc]));
  const trail: DocSummary[] = [];
  const seen = new Set<string>([docId]);
  let parentId = byId.get(docId)?.parentId ?? null;
  while (parentId !== null && !seen.has(parentId)) {
    seen.add(parentId);
    const parent = byId.get(parentId);
    if (!parent) break;
    trail.unshift(parent);
    parentId = parent.parentId;
  }
  return trail;
}

export interface DocOutlineHeading {
  level: 1 | 2 | 3;
  text: string;
  slug: string;
  line: number;
}

export function slugifyDocHeadingBase(raw: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replace(/[`*_~[\]()]/gu, "")
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .trim()
    .replace(/\s+/gu, "-");
  return cleaned || "section";
}

export function createDocHeadingSlugger() {
  const counts = new Map<string, number>();
  return (text: string): string => {
    const base = slugifyDocHeadingBase(text);
    const seen = counts.get(base) ?? 0;
    counts.set(base, seen + 1);
    return seen === 0 ? base : `${base}-${seen + 1}`;
  };
}

function stripInlineMarkdown(text: string): string {
  return text
    .replace(/!\[([^\]]*)\]\([^)]*\)/gu, "$1")
    .replace(/\[([^\]]+)\]\([^)]*\)/gu, "$1")
    .replace(/`([^`]+)`/gu, "$1")
    .replace(/(\*\*|__)(.*?)\1/gu, "$2")
    .replace(/(\*|_)(.*?)\1/gu, "$2")
    .replace(/~~(.*?)~~/gu, "$1")
    .replace(/\s+#+\s*$/u, "")
    .trim();
}

/** Extracts `#`, `##`, and `###` Markdown headings outside fenced code blocks. */
export function extractDocOutline(markdown: string): DocOutlineHeading[] {
  const normalized = markdown.replace(/^\uFEFF/u, "");
  const lines = normalized.split(/\r?\n/u);
  const nextSlug = createDocHeadingSlugger();
  const headings: DocOutlineHeading[] = [];
  let fenceMarker: string | null = null;

  lines.forEach((line, index) => {
    const fenceMatch = /^\s*(`{3,}|~{3,})/u.exec(line);
    if (fenceMatch) {
      const marker = fenceMatch[1]!;
      if (fenceMarker === null) {
        fenceMarker = marker;
      } else if (marker[0] === fenceMarker[0] && marker.length >= fenceMarker.length) {
        fenceMarker = null;
      }
      return;
    }
    if (fenceMarker !== null) return;

    const match = /^(#{1,3})\s+(.+)$/u.exec(line);
    if (!match) return;
    const hashes = match[1]!;
    const text = stripInlineMarkdown(match[2]!);
    if (!text) return;
    headings.push({
      level: hashes.length as 1 | 2 | 3,
      text,
      slug: nextSlug(text),
      line: index + 1,
    });
  });

  return headings;
}

/** True when a comment had a non-empty anchored quote that is no longer found in the current document content. */
export function isCommentAnchorDetached(content: string, anchorQuote: string): boolean {
  const quote = anchorQuote.trim();
  if (!quote) return false;
  return !content.includes(anchorQuote) && !content.includes(quote);
}

/** Extracts surrounding prefix and suffix around the selected quote in `content` for backend anchoring. */
export function computeSelectionAnchorContext(
  content: string,
  quote: string,
  contextLength = 40,
): { anchorQuote: string; anchorPrefix: string; anchorSuffix: string } {
  const trimmed = quote.trim();
  if (!trimmed) return { anchorQuote: "", anchorPrefix: "", anchorSuffix: "" };
  const exactIndex = content.indexOf(quote);
  const matchText = exactIndex >= 0 ? quote : trimmed;
  const startIndex = exactIndex >= 0 ? exactIndex : content.indexOf(trimmed);
  if (startIndex < 0) {
    return { anchorQuote: trimmed, anchorPrefix: "", anchorSuffix: "" };
  }
  const prefixStart = Math.max(0, startIndex - contextLength);
  const suffixStart = startIndex + matchText.length;
  const suffixEnd = Math.min(content.length, suffixStart + contextLength);
  return {
    anchorQuote: matchText,
    anchorPrefix: content.slice(prefixStart, startIndex),
    anchorSuffix: content.slice(suffixStart, suffixEnd),
  };
}
