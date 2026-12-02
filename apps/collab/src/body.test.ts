import { expect, test } from "vitest";
import * as Y from "yjs";
import { patch, markdown, recover } from "./body";
test("structural patch preserves unchanged paragraphs", () => {
  const doc = new Y.Doc();
  patch(doc, "first\n\nmiddle\n\nlast");
  const middle = doc.getXmlFragment("body").get(1);
  patch(doc,"FIRST\n\nmiddle\n\nLAST");
  expect(doc.getXmlFragment("body").get(1)).toBe(middle);
  expect(markdown(doc)).toBe("FIRST\n\nmiddle\n\nLAST");
});
test("overlap keeps both edits and includes untouched context once", () => {
  expect(recover("top\n\nbase\n\nend","top\n\ndirect\n\nend","top\n\nlive\n\nend")).toBe("top\n\ndirect\n\nlive\n\nend");
});
