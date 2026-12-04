import { expect, test } from "vitest";
import { detectComposerTrigger } from "./unified-composer-popover";

test.each([
  ["> /brainstorming", ""],
  ["> Quoted text\n/brainstorming", ""],
  ["```md\n/brainstorming", "\n```"],
  ["~~~\n/brainstorming", ""],
  ["    /brainstorming", ""],
  ["Use `the command /brainstorming", "` here"],
])("does not offer skills inside Markdown quote or code %j", (before, after) => {
  expect(detectComposerTrigger(before + after, before.length, before.length, { allowSkill: true })).toBeUndefined();
});

test("offers skills on an ordinary line after a Markdown quote", () => {
  const draft = "> Quoted text\n\nLet's plan /brainstorming";
  expect(detectComposerTrigger(draft, draft.length, draft.length, { allowSkill: true })).toEqual({
    kind: "skill", start: draft.indexOf("/"), end: draft.length, term: "brainstorming",
  });
});
