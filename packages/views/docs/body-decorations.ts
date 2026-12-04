import { authorColor, decode, encode, encodeBlock } from "@baton/editor";
import {
  createDocHeadingSlugger,
  type DocDetail,
  type DocComment,
} from "@baton/core";
import type { Node } from "@tiptap/pm/model";
import { Decoration, DecorationSet } from "@tiptap/pm/view";

export type Author = NonNullable<DocDetail["block_authors"]>[number];
export type BodyInfo = {
  outline: { text: string; level: number; line: number; slug: string }[];
  attached?: ReadonlySet<string>;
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
  original.forEach((block, index) => {
    const key = block.replace(/[\r\n]+$/, "");
    if (!bySource.has(key)) bySource.set(key, []);
    bySource.get(key)!.push(authors[index]);
  });
  const result = doc.content.content.map((node) => {
    const queue = bySource.get(encodeBlock(node).replace(/[\r\n]+$/, ""));
    return queue && queue.length ? queue.shift() : local;
  });
  const present = result.filter((a): a is Author => Boolean(a));
  return new Set(present.map((a) => a.type + "/" + a.id)).size < 2
    ? []
    : result;
}

export function decorations(
  doc: Node,
  authors: readonly (Author | undefined)[],
  comments: readonly Pick<
    DocComment,
    "id" | "parentId" | "anchorQuote" | "anchorPrefix" | "anchorSuffix"
  >[],
  avatar: (a: Author, pos: number) => Decoration,
  tooltip: (a: Author) => string,
  draft?: SelectionAnchor,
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
  const anchors = draft?.anchorQuote ? [...comments, { ...draft, id: null, parentId: null }] : comments;
  if (anchors.some((c) => !c.parentId && c.anchorQuote)) {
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
    for (const c of anchors) {
      if (c.parentId || !c.anchorQuote) continue;
      let quote = c.anchorQuote;
      if (!text.includes(quote)) {
        // Older discussions selected source Markdown, including formatting.
        if (!encode(doc).includes(quote)) continue;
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
      if (from !== undefined && from >= 0 && last !== undefined && last >= from)
        items.push(
          Decoration.inline(from, last + 1, c.id
            ? { class: "cursor-pointer bg-warning-surface underline decoration-dotted", "data-thread": c.id }
            : { class: "bg-warning-surface underline decoration-dotted", "data-thread-draft": "true" },
          { thread: c.id }),
        );
    }
  }
  return DecorationSet.create(doc, items);
}
