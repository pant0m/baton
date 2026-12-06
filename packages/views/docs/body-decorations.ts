import { authorColor, decode, encode, encodeBlock } from "@baton/editor";
import {
  createDocHeadingSlugger,
  type DocDetail,
  type DocOutlineHeading,
  type DocComment,
} from "@baton/core";
import type { Node } from "@tiptap/pm/model";
import { Decoration, DecorationSet } from "@tiptap/pm/view";

export type Author = NonNullable<DocDetail["block_authors"]>[number];
export type BodyInfo = {
  outline: DocOutlineHeading[];
  attached?: ReadonlySet<string>;
  edited?: ReadonlySet<string>;
};
function leafText(node: Node): string {
  if (node.type.name === "hardBreak") return "\n";
  return node.attrs.label ?? node.attrs.alt ?? node.attrs.value ?? "";
}

export function bodyInfo(doc: Node): BodyInfo {
  const outline: BodyInfo["outline"] = [];
  const slug = createDocHeadingSlugger();
  doc.descendants((node, pos) => {
    if (node.type.name === "heading")
      outline.push({
        text: node.textContent,
        slug: slug(node.textContent),
        line: pos,
        level: node.attrs.level,
      });
  });
  return { outline };
}

export type SelectionAnchor = {
  anchorQuote: string;
  anchorPrefix: string;
  anchorSuffix: string;
};
export function selectionAnchor(
  doc: Node,
  from: number,
  to: number,
): SelectionAnchor {
  return {
    anchorQuote: doc.textBetween(from, to, "\n\n", leafText),
    anchorPrefix: doc.textBetween(0, from, "\n\n", leafText).slice(-40),
    anchorSuffix: doc
      .textBetween(to, doc.content.size, "\n\n", leafText)
      .slice(0, 40),
  };
}

export function blockAuthors(
  doc: Node,
  original: readonly string[],
  authors: readonly (Author | undefined)[],
  local: Author,
) {
  if (!authors.length || authors.length !== original.length) return [];
  const bySource = new Map<string, (Author | undefined)[]>();
  const saved = original.map(block => block.replace(/[\r\n]+$/, ""));
  const edited = doc.content.content.map(node => encodeBlock(node).replace(/[\r\n]+$/, ""));
  const aligned = saved.length === edited.length;
  // Reserve unchanged positions before matching moved blocks by their text.
  saved.forEach((key, index) => {
    if (aligned && key === edited[index]) return;
    if (!bySource.has(key)) bySource.set(key, []);
    bySource.get(key)!.push(authors[index]);
  });
  const result = edited.map((key, index) => {
    if (aligned && key === saved[index]) return authors[index];
    const queue = bySource.get(key);
    return queue && queue.length ? queue.shift() : local;
  });
  const present = result.filter((a): a is Author => Boolean(a));
  return new Set(present.map((a) => a.type + "/" + a.id)).size < 2
    ? []
    : result;
}

type AnchorComment = Pick<
  DocComment,
  "id" | "parentId" | "anchorQuote" | "anchorPrefix" | "anchorSuffix"
> & { resolvedAt?: string | null };

interface MatchedAnchor {
  id: string | null;
  resolvedAt?: string | null;
  from: number;
  to: number;
  edited?: boolean;
}

/**
 * Finds the single span between the quote's saved neighbours when the quote itself no longer
 * occurs. An empty neighbour stands for the start or end of the document.
 */
function editedSpan(text: string, prefix: string, suffix: string, quoteLength: number): [number, number] | undefined {
  if (!prefix && !suffix) return undefined;
  // A rewrite that grows far beyond the original quote is no longer the same passage.
  const limit = quoteLength * 2 + 200;
  let found: [number, number] | undefined;
  for (let i = prefix ? text.indexOf(prefix) : 0; i >= 0; i = prefix ? text.indexOf(prefix, i + 1) : -1) {
    const start = i + prefix.length;
    const end = suffix ? text.indexOf(suffix, start) : text.length;
    if (end <= start || end - start > limit) continue;
    if (found) return undefined;
    found = [start, end];
  }
  return found;
}

function matchAnchorRanges(
  doc: Node,
  anchors: readonly (AnchorComment | (SelectionAnchor & { id: null; parentId: null; resolvedAt?: null }))[],
): MatchedAnchor[] {
  if (!anchors.some((c) => !c.parentId && c.anchorQuote)) return [];
  let text = "";
  const positions: number[] = [];
  let firstBlock = true;
  doc.descendants((node, pos) => {
    const value = node.isText
      ? node.text!
      : node.isLeaf
        ? leafText(node)
        : "";
    if (node.isTextblock || (node.isBlock && value)) {
      if (!firstBlock) {
        text += "\n\n";
        positions.push(-1, -1);
      }
      firstBlock = false;
    }
    text += value;
    // A chip has one ProseMirror position regardless of its label length.
    for (let i = 0; i < value.length; i++)
      positions.push(node.isText ? pos + i : pos);
  });

  const matched: MatchedAnchor[] = [];
  for (const c of anchors) {
    if (c.parentId || !c.anchorQuote) continue;
    let quote = c.anchorQuote;
    if (!text.includes(quote)) {
      // Older discussions selected source Markdown, including formatting.
      if (!encode(doc).includes(quote)) {
        const span = editedSpan(text, c.anchorPrefix, c.anchorSuffix, quote.length);
        const inside = span ? positions.slice(span[0], span[1]).filter(p => p >= 0) : [];
        if (inside.length) matched.push({ id: c.id, resolvedAt: c.resolvedAt, from: inside[0]!, to: inside.at(-1)! + 1, edited: true });
        continue;
      }
      const decoded = decode(quote, doc.type.schema);
      quote = decoded.textBetween(0, decoded.content.size, "\n\n", leafText);
      if (!quote || text.indexOf(quote) !== text.lastIndexOf(quote)) continue;
    }
    let best = -1,
      score = -1;
    for (
      let i = text.indexOf(quote);
      i >= 0;
      i = text.indexOf(quote, i + 1)
    ) {
      let weight = 0;
      for (
        let j = 1;
        j <= c.anchorPrefix.length && text[i - j] === c.anchorPrefix.at(-j);
        j++
      )
        weight++;
      for (
        let j = 0;
        j < c.anchorSuffix.length &&
        text[i + quote.length + j] === c.anchorSuffix[j];
        j++
      )
        weight++;
      if (weight > score) {
        score = weight;
        best = i;
      }
    }
    const from = positions[best],
      last = positions[best + quote.length - 1];
    if (from !== undefined && from >= 0 && last !== undefined && last >= from) {
      matched.push({ id: c.id, resolvedAt: c.resolvedAt, from, to: last + 1 });
    }
  }
  return matched;
}

/**
 * Splits anchored root comments (open or resolved) into those whose passage is still found in
 * `doc` and, among them, those whose quoted text has since been edited.
 */
export function anchoredThreads(
  doc: Node,
  comments: readonly AnchorComment[],
): { attached: Set<string>; edited: Set<string> } {
  const attached = new Set<string>(), edited = new Set<string>();
  for (const match of matchAnchorRanges(doc, comments)) {
    if (!match.id) continue;
    attached.add(match.id);
    if (match.edited) edited.add(match.id);
  }
  return { attached, edited };
}

export function decorations(
  doc: Node,
  authors: readonly (Author | undefined)[],
  comments: readonly AnchorComment[],
  avatar: (a: Author, pos: number) => Decoration,
  tooltip: (a: Author) => string,
  draft?: SelectionAnchor,
  activeThreadId?: string,
) {
  const items: Decoration[] = [];
  doc.forEach((node, pos, index) => {
    const a = authors[index];
    if (!a) return;
    items.push(
      Decoration.node(pos, pos + node.nodeSize, {
        "data-author-id": a.id,
        title: tooltip(a),
        style: `border-left:2px solid ${authorColor(a.id)};padding-left:.65rem`,
      }),
    );
    if (a.id !== authors[index - 1]?.id || a.type !== authors[index - 1]?.type)
      items.push(avatar(a, pos));
  });
  const slug = createDocHeadingSlugger();
  doc.descendants((node, pos) => {
    // Chromium spends seconds finding line breaks inside megabyte-sized words.
    if (node.isTextblock && node.nodeSize > 65536 && node.childCount === 1 &&
        node.firstChild?.isText && /^[a-z0-9_-]+$/i.test(node.firstChild.text!)) {
      items.push(Decoration.node(pos, pos + node.nodeSize, { class: "whitespace-pre overflow-x-auto" }));
    }
    if (node.type.name === "heading")
      items.push(
        Decoration.node(pos, pos + node.nodeSize, {
          id: "doc-heading-" + slug(node.textContent),
        }),
      );
  });
  const anchors = draft?.anchorQuote ? [...comments, { ...draft, id: null, parentId: null, resolvedAt: null }] : comments;
  for (const match of matchAnchorRanges(doc, anchors)) {
    const isActive = Boolean(match.id && activeThreadId && match.id === activeThreadId);
    // Keep resolved threads quiet in the body unless the reader explicitly activates them.
    if (match.id && match.resolvedAt && !isActive) continue;
    items.push(
      Decoration.inline(
        match.from,
        match.to,
        match.id
          ? {
              class: isActive
                ? "cursor-pointer rounded-xs bg-warning-surface underline decoration-solid ring-1 ring-warning-ink/40"
                : "cursor-pointer bg-warning-surface underline decoration-dotted",
              "data-thread": match.id,
              ...(isActive ? { "data-thread-active": "true" } : {}),
            }
          : { class: "bg-warning-surface underline decoration-dotted", "data-thread-draft": "true" },
        { thread: match.id },
      ),
    );
  }
  return DecorationSet.create(doc, items);
}
