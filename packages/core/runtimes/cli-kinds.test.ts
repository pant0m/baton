import { expect, test } from "vitest";
import { CLI_KINDS, cliKindLabel, cliKindTone, isKnownCliKind, KNOWN_CLI_KINDS } from "./cli-kinds";

test("the registry describes every known CLI kind under its own key", () => {
  expect(Object.keys(CLI_KINDS).sort()).toEqual([...KNOWN_CLI_KINDS].sort());
  for (const kind of KNOWN_CLI_KINDS) expect(CLI_KINDS[kind].kind).toBe(kind);
});

test("known kinds map to product names; unknown kinds pass through unchanged", () => {
  expect(["pi", "claude", "codex", "grok", "praisonai", "another-adapter", ""].map(cliKindLabel))
    .toEqual(["Pi", "Claude Code", "Codex", "Grok", "PraisonAI", "another-adapter", ""]);
});

test("each known kind has a distinct non-neutral tone and unknown kinds stay neutral", () => {
  const tones = KNOWN_CLI_KINDS.map(cliKindTone);
  expect(tones).toEqual(["info", "warning", "success", "accent", "danger"]);
  expect(new Set(tones).size).toBe(KNOWN_CLI_KINDS.length);
  expect(cliKindTone("another-adapter")).toBe("neutral");
});

test("isKnownCliKind rejects unknown kinds and inherited object keys", () => {
  for (const kind of KNOWN_CLI_KINDS) expect(isKnownCliKind(kind)).toBe(true);
  for (const kind of ["Pi", "toString", "constructor", "__proto__", ""]) expect(isKnownCliKind(kind)).toBe(false);
  expect(cliKindLabel("toString")).toBe("toString");
});
