import { decode, encode, merge, schema, splitBlocks } from "@baton/editor";
import { initProseMirrorDoc, updateYFragment, yXmlFragmentToProseMirrorRootNode } from "@tiptap/y-tiptap";
import { diff3Merge } from "node-diff3";
import * as Y from "yjs";

export function markdown(doc: Y.Doc) {
  return encode(yXmlFragmentToProseMirrorRootNode(doc.getXmlFragment("body"), schema));
}

export function patch(doc: Y.Doc, content: string) {
  const fragment = doc.getXmlFragment("body");
  const {meta} = initProseMirrorDoc(fragment, schema);
  updateYFragment(doc, fragment, decode(content), meta);
}

export function recover(base: string, direct: string, live: string) {
  const clean = merge(base, direct, live);
  if (clean !== null) return clean;
  const blocks = diff3Merge(splitBlocks(direct), splitBlocks(base), splitBlocks(live))
    .flatMap(region => region.ok ?? [...region.conflict.a, ...region.conflict.b]);
  return blocks.map((block,i) => i < blocks.length-1 && !block.endsWith("\n\n") ? block.replace(/\n*$/, "\n\n") : block).join("");
}
