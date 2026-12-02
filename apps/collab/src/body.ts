import {
  decode,
  encodeParts,
  encodeBlock,
  compose,
  schema,
} from "@baton/editor";
import {
  initProseMirrorDoc,
  updateYFragment,
  yXmlFragmentToProseMirrorRootNode,
} from "@tiptap/y-tiptap";
import { diffIndices } from "node-diff3";
import * as Y from "yjs";

export function parts(doc: Y.Doc) {
  const root = yXmlFragmentToProseMirrorRootNode(
    doc.getXmlFragment("body"),
    schema,
  );
  const bom = doc.getMap("markdown").get("bom") === true;
  return encodeParts(
    bom ? root.type.create({ ...root.attrs, bom }, root.content) : root,
  );
}

export function markdown(doc: Y.Doc) {
  return parts(doc).join("");
}

export function patch(doc: Y.Doc, content: string): Set<string> {
  let replaced = new Set<string>();
  doc.transact(() => {
    const metadata = doc.getMap("markdown");
    if (content.startsWith("\uFEFF")) {
      if (!metadata.has("bom")) metadata.set("bom", true);
    } else if (metadata.has("bom")) metadata.delete("bom");
    replaced = patchBody(doc, content);
  });
  return replaced;
}

function itemKey(node: Y.XmlElement | Y.XmlText | Y.XmlHook | undefined) {
  const id = node?._item?.id;
  return id ? id.client + "/" + id.clock : undefined;
}

function patchBody(doc: Y.Doc, content: string): Set<string> {
  const replaced = new Set<string>();
  const fragment = doc.getXmlFragment("body");
  const target = decode(content);
  const { doc: current, meta } = initProseMirrorDoc(fragment, schema);
  if (!fragment.length) {
    updateYFragment(doc, fragment, target, meta);
    return replaced;
  }
  const withoutTrailingSeparator = (
    node: (typeof current.content.content)[number],
  ) => encodeBlock(node).replace(/[\r\n]+$/, "");
  // Match top-level blocks before diffing inside them. A positional
  // reconciliation can otherwise turn an unchanged paragraph into a sibling.
  const hunks = diffIndices(
    current.content.content.map(withoutTrailingSeparator),
    target.content.content.map(withoutTrailingSeparator),
  );
  doc.transact(() => {
    for (const {
      buffer1: [start, removed],
      buffer2: [offset, added],
    } of hunks.reverse()) {
      for (let i = 0; i < removed; i++) {
        const key = itemKey(fragment.get(start + i));
        if (key) replaced.add(key);
      }
      const shared = Math.min(removed, added);
      for (let i = 0; i < shared; i++) {
        const previous = fragment.get(start + i),
          next = target.child(offset + i);
        if (
          previous instanceof Y.XmlElement &&
          previous.nodeName === next.type.name
        ) {
          updateYFragment(doc, previous, next, meta);
        } else {
          fragment.delete(start + i, 1);
          insertBlocks(start + i, offset + i, 1);
        }
      }
      if (removed > shared) fragment.delete(start + shared, removed - shared);
      if (added > shared)
        insertBlocks(start + shared, offset + shared, added - shared);
    }
    // A preserved CRDT node may have shifted or changed trailing separators.
    // Its source metadata must refer to this patch before encoding.
    fragment.toArray().forEach((node, i) => {
      if (node instanceof Y.XmlElement) {
        const attrs = target.child(i).attrs;
        for (const key of [
          "source",
          "sourceStart",
          "originalContent",
          "leadingBom",
        ] as const) {
          if (node.getAttribute(key) !== attrs[key])
            node.setAttribute(key, attrs[key]);
        }
      }
    });
  });
  return replaced;
  function insertBlocks(index: number, offset: number, count: number) {
    const scratch = new Y.Doc();
    const part = scratch.getXmlFragment("body");
    updateYFragment(
      scratch,
      part,
      schema.node(
        "doc",
        null,
        target.content.content.slice(offset, offset + count),
      ),
      { mapping: new Map(), isOMark: new Map() },
    );
    fragment.insert(
      index,
      part.toArray().map((node) => {
        if (!(node instanceof Y.XmlElement))
          throw new Error("invalid top-level editor node");
        return node.clone();
      }),
    );
    scratch.destroy();
  }
}

// Both editors may include a checkpointed insertion, with the solo draft
// continuing at the same position. Recognize that common insertion before
// falling back to keeping two versions of an ambiguous block.
function includesInsertion(base: string, checkpoint: string, draft: string) {
  if (!base.trim()) return false;
  let start = 0;
  while (start < base.length && base[start] === checkpoint[start]) start++;
  const suffix = base.slice(start);
  if (checkpoint.length <= base.length || !checkpoint.endsWith(suffix))
    return false;
  const inserted = checkpoint.slice(start, checkpoint.length - suffix.length);
  return (
    draft.startsWith(base.slice(0, start)) &&
    draft.endsWith(suffix) &&
    draft.slice(start, draft.length - suffix.length).includes(inserted)
  );
}

export function recover(base: string, direct: string, live: string) {
  return compose(base, direct, live, recoverGap)!;
}

function recoverGap(original: string[], left: string[], right: string[]) {
  // Keep existing byte-identical outer context once when a repeated chunk
  // cannot serve as an anchor. This never certifies a successful merge.
  const separate = (a: string, b: string) =>
    !a || !b || a.endsWith("\n\n")
      ? a + b
      : a + (a.endsWith("\n") ? "\n" : "\n\n") + b;
  let prefix = 0,
    suffix = 0;
  const shortest = Math.min(original.length, left.length, right.length);
  while (
    prefix < shortest &&
    original[prefix] === left[prefix] &&
    original[prefix] === right[prefix]
  )
    prefix++;
  while (
    prefix + suffix < shortest &&
    original.at(-1 - suffix) === left.at(-1 - suffix) &&
    original.at(-1 - suffix) === right.at(-1 - suffix)
  )
    suffix++;
  const origSpan = original.slice(prefix, original.length - suffix),
    leftSpan = left.slice(prefix, left.length - suffix),
    rightSpan = right.slice(prefix, right.length - suffix);
  const middle =
    origSpan.length === 1 && leftSpan.length === 1 && rightSpan.length === 1
      ? includesInsertion(origSpan[0]!, rightSpan[0]!, leftSpan[0]!)
        ? leftSpan[0]!
        : includesInsertion(origSpan[0]!, leftSpan[0]!, rightSpan[0]!)
          ? rightSpan[0]!
          : separate(leftSpan[0]!, rightSpan[0]!)
      : separate(leftSpan.join(""), rightSpan.join(""));
  return (
    left.slice(0, prefix).join("") +
    separate(middle, left.slice(left.length - suffix).join(""))
  );
}

export function writerRanges(doc: Y.Doc) {
  let offset = 0;
  return parts(doc).map((part) => {
    const start = offset;
    offset += Buffer.byteLength(part);
    return { start, end: offset };
  });
}

export function validateBody(body: string) {
  if (/[\uD800-\uDFFF]/u.test(body) || body.includes("\0")) return "rejected";
  return Buffer.byteLength(body) > 2 << 20 ? "document_limit" : null;
}
