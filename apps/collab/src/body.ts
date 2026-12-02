import {
  decode,
  encode,
  encodeBlock,
  merge,
  schema,
  splitBlocks,
  splitForMerge,
} from "@baton/editor";
import {
  initProseMirrorDoc,
  updateYFragment,
  yXmlFragmentToProseMirrorRootNode,
} from "@tiptap/y-tiptap";
import { diffIndices } from "node-diff3";
import * as Y from "yjs";

export function markdown(doc: Y.Doc) {
  const root = yXmlFragmentToProseMirrorRootNode(
    doc.getXmlFragment("body"),
    schema,
  );
  const bom = doc.getMap("markdown").get("bom") === true;
  return encode(
    bom ? root.type.create({ ...root.attrs, bom }, root.content) : root,
  );
}

export function patch(doc: Y.Doc, content: string) {
  doc.transact(() => {
    const metadata = doc.getMap("markdown");
    if (content.startsWith("\uFEFF")) {
      if (!metadata.has("bom")) metadata.set("bom", true);
    } else if (metadata.has("bom")) metadata.delete("bom");
    patchBody(doc, content);
  });
}

function patchBody(doc: Y.Doc, content: string) {
  const fragment = doc.getXmlFragment("body");
  const target = decode(content);
  const { doc: current, meta } = initProseMirrorDoc(fragment, schema);
  if (!fragment.length) {
    updateYFragment(doc, fragment, target, meta);
    return;
  }
  // Match top-level blocks before diffing inside them. A positional
  // reconciliation can otherwise turn an unchanged paragraph into a sibling.
  const hunks = diffIndices(
    current.content.content.map(encodeBlock),
    target.content.content.map(encodeBlock),
  );
  doc.transact(() => {
    for (const {
      buffer1: [start, removed],
      buffer2: [offset, added],
    } of hunks.reverse()) {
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
  });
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

export function recover(base: string, direct: string, live: string) {
  const clean = merge(base, direct, live);
  if (clean !== null) return clean;
  // A refused alignment must not be retried with a different matcher. Keep
  // each writer's disputed span intact, in order, and share only outer context.
  const bom = (base.startsWith("\uFEFF") === direct.startsWith("\uFEFF")
    ? live
    : direct
  ).startsWith("\uFEFF")
    ? "\uFEFF"
    : "";
  const text = (source: string) => source.replace(/^\uFEFF/, "");
  const separate = (left: string, right: string) =>
    !left || !right || left.endsWith("\n\n")
      ? left + right
      : left + (left.endsWith("\n") ? "\n" : "\n\n") + right;
  const original = splitForMerge(text(base)),
    left = splitForMerge(text(direct)),
    right = splitForMerge(text(live));
  if (!original || !left || !right)
    return bom + separate(text(direct), text(live));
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
  const disputed = (parts: string[]) =>
    parts.slice(prefix, parts.length - suffix).join("");
  return (
    bom +
    left.slice(0, prefix).join("") +
    separate(
      separate(disputed(left), disputed(right)),
      left.slice(left.length - suffix).join(""),
    )
  );
}

// Empty ProseMirror paragraphs contribute separators, but do not have their
// own stored Markdown block. Associate writers with actual source intervals.
export function blockIndices(doc: Y.Doc): number[][] {
  const root = yXmlFragmentToProseMirrorRootNode(
    doc.getXmlFragment("body"),
    schema,
  );
  const blocks = splitBlocks(encode(root));
  let index = 0,
    blockEnd = blocks[0]?.length ?? 0,
    offset = 0;
  return root.content.content.map((node, i) => {
    const raw = encodeBlock(node),
      end = offset + raw.trimEnd().length;
    const indices: number[] = [];
    while (index < blocks.length && blockEnd <= offset) {
      index++;
      blockEnd += blocks[index]?.length ?? 0;
    }
    if (raw.trim()) {
      for (let j = index, stop = blockEnd; j < blocks.length; j++) {
        indices.push(j);
        if (stop >= end) break;
        stop += blocks[j + 1]?.length ?? 0;
      }
    }
    offset +=
      raw.length + (i < root.childCount - 1 && !raw.endsWith("\n") ? 2 : 0);
    return indices;
  });
}
