import type { DocFolder, DocSummary } from "./schema";

export interface DocTreeNode {
  doc: DocSummary;
  children: DocTreeNode[];
  depth: number;
}

export interface DocFolderTreeNode {
  folder: DocFolder;
  subfolders: DocFolderTreeNode[];
  docs: DocTreeNode[];
  depth: number;
}

export interface DocKnowledgeTree {
  folders: DocFolderTreeNode[];
  rootDocs: DocTreeNode[];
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

function compareFolders(left: DocFolder, right: DocFolder): number {
  if (left.position !== right.position) return left.position - right.position;
  if (left.createdAt !== right.createdAt) return left.createdAt.localeCompare(right.createdAt);
  return left.id.localeCompare(right.id);
}

function shiftDocTreeDepth(nodes: readonly DocTreeNode[], delta: number): DocTreeNode[] {
  if (delta === 0) return [...nodes];
  return nodes.map((node) => ({
    ...node,
    depth: node.depth + delta,
    children: shiftDocTreeDepth(node.children, delta),
  }));
}

/** Builds a combined cycle-safe tree of nested folders and documents. */
export function buildDocKnowledgeTree(
  folders: readonly DocFolder[],
  docs: readonly DocSummary[],
): DocKnowledgeTree {
  const folderById = new Map(folders.map((folder) => [folder.id, folder]));
  const subfoldersByParent = new Map<string | null, DocFolder[]>();

  function folderWouldCycle(folder: DocFolder): boolean {
    const seen = new Set<string>([folder.id]);
    let cursor = folder.parentId;
    while (cursor !== null) {
      if (seen.has(cursor)) return true;
      seen.add(cursor);
      cursor = folderById.get(cursor)?.parentId ?? null;
    }
    return false;
  }

  for (const folder of folders) {
    const effectiveParent =
      folder.parentId !== null && folderById.has(folder.parentId) && !folderWouldCycle(folder)
        ? folder.parentId
        : null;
    const bucket = subfoldersByParent.get(effectiveParent) ?? [];
    bucket.push(folder);
    subfoldersByParent.set(effectiveParent, bucket);
  }
  for (const bucket of subfoldersByParent.values()) {
    bucket.sort(compareFolders);
  }

  const docRoots = buildDocTree(docs);
  const docsByFolder = new Map<string | null, DocTreeNode[]>();
  for (const rootNode of docRoots) {
    const fid = rootNode.doc.folderId;
    const key = fid !== null && folderById.has(fid) ? fid : null;
    const bucket = docsByFolder.get(key) ?? [];
    bucket.push(rootNode);
    docsByFolder.set(key, bucket);
  }

  function visitFolder(parentId: string | null, depth: number, visited: Set<string>): DocFolderTreeNode[] {
    const items = subfoldersByParent.get(parentId) ?? [];
    return items.flatMap((folder) => {
      if (visited.has(folder.id)) return [];
      const nextVisited = new Set(visited);
      nextVisited.add(folder.id);
      return [{
        folder,
        depth,
        subfolders: visitFolder(folder.id, depth + 1, nextVisited),
        docs: shiftDocTreeDepth(docsByFolder.get(folder.id) ?? [], depth + 1),
      }];
    });
  }

  return {
    folders: visitFolder(null, 0, new Set()),
    rootDocs: docsByFolder.get(null) ?? [],
  };
}

/** Collects `folderId` and all recursive descendant folder IDs so move selectors prevent cycles. */
export function collectDescendantFolderIds(folders: readonly DocFolder[], folderId: string): Set<string> {
  const blocked = new Set<string>([folderId]);
  let changed = true;
  while (changed) {
    changed = false;
    for (const folder of folders) {
      if (folder.parentId !== null && blocked.has(folder.parentId) && !blocked.has(folder.id)) {
        blocked.add(folder.id);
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
  level: 1 | 2 | 3 | 4 | 5 | 6;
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

/** Extracts ATX Markdown headings outside fenced code blocks. */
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

    const match = /^(#{1,6})\s+(.+)$/u.exec(line);
    if (!match) return;
    const hashes = match[1]!;
    const text = stripInlineMarkdown(match[2]!);
    if (!text) return;
    headings.push({
      level: hashes.length as DocOutlineHeading["level"],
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
