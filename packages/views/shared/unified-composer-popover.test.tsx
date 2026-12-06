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

test.each([
  ["Use `@foo bar", "` here"],
  ["Use `apply @foo bar", "` here"],
  ["```python\n@foo bar", "\n```"],
  ["~~~\n@foo bar", ""],
])("keeps the mention picker closed inside Markdown code %j", (before, after) => {
  expect(detectComposerTrigger(before + after, before.length, before.length)).toBeUndefined();
});

test.each(["KeyboardIssue ", "KeyboardIssue release", "版本 二", "Alpha Beta QA"])("matches a multi-word mention at the caret: %s", term => {
  const prefix = "See @" + term;
  expect(detectComposerTrigger(prefix + " later", prefix.length, prefix.length)).toEqual({
    kind: "mention", start: 4, end: prefix.length, term,
  });
});
