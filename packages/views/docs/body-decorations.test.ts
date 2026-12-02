import { decode, splitBlocks } from "@baton/editor";
import { expect, it } from "vitest";
import { blockAuthors, decorations, selectionAnchor } from "./body-decorations";

it("anchors the selected occurrence of repeated marked text", () => {
  const doc = decode("first **quote** here\n\nsecond *quote* there");
  let from = 0;
  doc.descendants((n, pos) => {
    if (n.text === "quote") from = pos;
  });
  expect(selectionAnchor(doc, from, from + 5)).toEqual({
    anchorQuote: "quote",
    anchorPrefix: "first quote here\n\nsecond ",
    anchorSuffix: " there",
  });
});
it("suppresses single-author and mismatched block metadata", () => {
  const source = "first\n\nsecond",
    member = {
      id: "m",
      type: "member" as const,
      updated_at: "2026-12-02T00:00:00Z",
    };
  expect(
    blockAuthors(decode(source), splitBlocks(source), [member, member], member),
  ).toEqual([]);
  expect(
    blockAuthors(decode(source), splitBlocks(source), [member], member),
  ).toEqual([]);
});

it("highlights a discussion selection spanning a mention and a hard break", () => {
  const doc = decode("see [Atlas](mention://doc/atlas)  \nnext");
  const from = 1,
    to = doc.content.size - 1;
  const selection = selectionAnchor(doc, from, to);
  expect(selection.anchorQuote).toBe("see Atlas\nnext");
  const highlights = decorations(
    doc,
    [],
    [{ id: "thread", parentId: null, ...selection }],
    () => {
      throw new Error("unexpected avatar");
    },
    () => "",
  ).find();
  expect(highlights.map(({ from, to }) => [from, to])).toEqual([[from, to]]);
});
