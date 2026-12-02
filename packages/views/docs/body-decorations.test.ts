import { decode, splitBlocks } from "@baton/editor";
import { expect, it } from "vitest";
import { blockAuthors, selectionAnchor } from "./body-decorations";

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
