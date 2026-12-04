// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest";
import { clearDocDrafts, readDocDrafts, removeDocDraft, writeDocDrafts } from "@baton/core";

afterEach(() => localStorage.clear());

it("isolates drafts by workspace, reader, document and tab, and only deletes the saved version", () => {
  const key = "workspace/reader/doc";
  const first = { revision: 2, title: "shared", content: "first" };
  const second = { ...first, content: "second" };
  writeDocDrafts(localStorage, key, "tab-1", [first]);
  writeDocDrafts(localStorage, key, "tab-2", [second]);
  expect(readDocDrafts(localStorage, key)).toEqual(expect.arrayContaining([first, second]));
  for (const other of ["workspace/reader/other", "workspace/other/doc", "other/reader/doc"]) {
    expect(readDocDrafts(localStorage, other)).toEqual([]);
  }
  writeDocDrafts(localStorage, key, "tab-1", [{ ...first, content: "continued" }]);
  removeDocDraft(localStorage, key, first);
  writeDocDrafts(localStorage, key, "tab-2", []);
  expect(readDocDrafts(localStorage, key).map(d => d.content)).toEqual(["continued"]);
});

it("preserves existing drafts if the shared storage budget is exhausted", () => {
  const draft = { revision: 1, title: "draft", content: "keep" };
  writeDocDrafts(localStorage, "w/u/a", "tab", [draft]);
  expect(() => writeDocDrafts(localStorage, "w/u/b", "tab", [{ ...draft, content: "x".repeat(4 * 1024 * 1024) }])).toThrow();
  expect(readDocDrafts(localStorage, "w/u/a")).toEqual([draft]);
});

it("clears all tab drafts for a deleted document without touching other documents", () => {
  const target = { revision: 1, title: "Delete me", content: "draft" };
  const sibling = { revision: 1, title: "Keep me", content: "keep" };
  writeDocDrafts(localStorage, "w/u/doc-del", "tab-1", [target]);
  writeDocDrafts(localStorage, "w/u/doc-del", "tab-2", [target]);
  writeDocDrafts(localStorage, "w/u/doc-keep", "tab-1", [sibling]);

  clearDocDrafts(localStorage, "w/u/doc-del");

  expect(readDocDrafts(localStorage, "w/u/doc-del")).toEqual([]);
  expect(readDocDrafts(localStorage, "w/u/doc-keep")).toEqual([sibling]);
});
