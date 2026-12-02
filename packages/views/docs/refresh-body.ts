import { decode, encodeBlock } from "@baton/editor";
import type { Editor } from "@tiptap/core";
import { diffIndices } from "node-diff3";

// Map selection and history through server edits. Replacing the whole document
// maps every local undo step into the replaced range and drops it.
export function refreshBody(editor: Editor, markdown: string) {
  const { doc, tr } = editor.state;
  const before = doc.content.content;
  const after = decode(markdown, editor.schema).content.content;
  const offsets = [0];
  for (const node of before) offsets.push(offsets.at(-1)! + node.nodeSize);
  const hunks = diffIndices(before.map(encodeBlock), after.map(encodeBlock));
  for (const {buffer1: [i, removed], buffer2: [j, added]} of hunks.reverse()) {
    const shared = Math.min(removed, added);
    tr.replaceWith(offsets[i + shared]!, offsets[i + removed]!, after.slice(j + shared, j + added));
    for (let n = shared - 1; n >= 0; n--) {
      const old = before[i + n]!, next = after[j + n]!, pos = offsets[i + n]!;
      if (old.type !== next.type || old.isLeaf) {
        tr.replaceWith(pos, pos + old.nodeSize, next);
        continue;
      }
      for (const name of Object.keys(next.attrs)) {
        if (old.attrs[name] !== next.attrs[name]) tr.setNodeAttribute(pos, name, next.attrs[name]);
      }
      const start = old.content.findDiffStart(next.content);
      if (start === null) continue;
      const end = old.content.findDiffEnd(next.content)!;
      const overlap = Math.max(0, start - Math.min(end.a, end.b));
      tr.replace(pos + 1 + start, pos + 1 + end.a + overlap, next.slice(start, end.b + overlap));
    }
  }
  if (tr.docChanged) editor.view.dispatch(tr.setMeta("addToHistory", false).setMeta("preventUpdate", true));
}
