import {
  decode,
  encode,
  encodeBlock,
  merge,
  schema,
  splitBlocks,
} from "@baton/editor";
import {
  initProseMirrorDoc,
  updateYFragment,
  yXmlFragmentToProseMirrorRootNode,
} from "@tiptap/y-tiptap";
import { diff3Merge, diffIndices } from "node-diff3";
import * as Y from "yjs";

export function markdown(doc: Y.Doc) {
  return encode(
    yXmlFragmentToProseMirrorRootNode(doc.getXmlFragment("body"), schema),
  );
}

export function patch(doc: Y.Doc, content: string) {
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

// Both editors may include a checkpointed insertion, with the solo draft
// continuing at the same position. Recognize that common insertion before
// falling back to keeping two versions of an ambiguous block.
function includesInsertion(base: string, checkpoint: string, draft: string) {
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
  const clean = merge(base, direct, live);
  if (clean !== null) return clean;
  const blocks = diff3Merge(
    splitBlocks(direct),
    splitBlocks(base),
    splitBlocks(live),
  ).flatMap((region) => {
    if (region.ok) return region.ok;
    const { a, b, o } = region.conflict;
    if (a.length !== o.length || b.length !== o.length) return [...a, ...b];
    return o.flatMap((original, i) => {
      const directBlock = a[i]!,
        liveBlock = b[i]!;
      if (directBlock === original) return [liveBlock];
      if (
        liveBlock === original ||
        directBlock === liveBlock ||
        includesInsertion(original, liveBlock, directBlock)
      )
        return [directBlock];
      if (includesInsertion(original, directBlock, liveBlock))
        return [liveBlock];
      return [directBlock, liveBlock];
    });
  });
  return blocks
    .map((block, i) =>
      i < blocks.length - 1 && !block.endsWith("\n\n")
        ? block.replace(/\n*$/, "\n\n")
        : block,
    )
    .join("");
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
