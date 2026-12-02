import { describe, expect, it } from "vitest";
import cases from "../../server/internal/docmerge/testdata/cases.json";
import { decode, encode, merge, splitBlocks, authorColor, schema } from "./index";

describe("shared document fixtures", () => {
  for (const [input, blocks] of cases.split) it("maps source blocks: " + String(input).slice(0, 24), () => {
    const source = String(input);
    expect(splitBlocks(source)).toEqual(blocks);
    const doc = decode(source);
    expect(doc.childCount).toBe(Math.max(1, blocks!.length));
    expect(encode(doc)).toBe(source);
  });
  for (const row of cases.merge) it("merges the shared case " + cases.merge.indexOf(row), () => {
    expect(merge(row[0]!, row[1]!, row[2]!)).toBe(row[3]);
  });
});

it("keeps nested rich content and untouched source when another paragraph changes", () => {
  const links = ["doc","issue","project","workflow","agent","squad","member"].map(k => '[name](mention://' + k + '/id)').join(" ");
  const source = "# Head\n\n- list\n  1. nested\n\n     ```js\n     <b>\n     ```\n\n* [x] task\n\n> **bold** *italic* ~~gone~~ `x`\n\n| col |\n|---|\n| **value** |\n\n" + links + "\n\n![img](attachment://id)\n\n---\n\ntext <i>raw</i>\n\n```mermaid\ngraph TD\n```\n\nend";
  const doc = decode(source);
  expect(encode(doc)).toBe(source);
  const types = new Set<string>();
  doc.descendants(n => { types.add(n.type.name); n.marks.forEach(m => types.add(m.type.name)); });
  for (const type of ["heading","bulletList","orderedList","taskItem","codeBlock","blockquote","table","bold","italic","strike","code","link","image","horizontalRule"]) expect(types.has(type), type).toBe(true);
  const edited = doc.replace(doc.content.size - 4, doc.content.size - 1, schema.node("paragraph", null, schema.text("END")).slice(0));
  expect(encode(edited)).toBe(source.slice(0,-3) + "END");
});
it("assigns a stable cursor colour", () => {
  expect(authorColor("a")).toBe(authorColor("a"));
  expect(authorColor("b")).not.toBe(authorColor("a"));
});
