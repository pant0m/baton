import { expect, test } from "vitest";
import {
  CLI_KINDS, cliKindLabel, cliKindTone, isKnownCliKind, isProfileCliKind, KNOWN_CLI_KINDS, profileCliKind,
  profileSlugFromCliKind,
} from "./cli-kinds";

test("the registry describes every known CLI kind (all 34 engines) under its own key in exact order", () => {
  expect(KNOWN_CLI_KINDS).toHaveLength(34);
  expect(Object.keys(CLI_KINDS)).toEqual(KNOWN_CLI_KINDS);
  for (const kind of KNOWN_CLI_KINDS) expect(CLI_KINDS[kind].kind).toBe(kind);
});

test("known kinds map to exact product names; unknown kinds pass through unchanged", () => {
  expect(["pi", "claude", "codex", "grok", "praisonai", "kimi", "muse", "another-adapter", ""].map(cliKindLabel))
    .toEqual(["Pi", "Claude Code", "Codex", "Grok", "PraisonAI", "Kimi Code", "Muse Code", "another-adapter", ""]);
});

test("known kinds use semantic tones and unknown kinds stay neutral", () => {
  const tones = KNOWN_CLI_KINDS.map(cliKindTone);
  expect(new Set(tones)).toEqual(new Set(["info", "warning", "success", "accent", "danger"]));
  expect(cliKindTone("another-adapter")).toBe("neutral");
});

test("isKnownCliKind rejects unknown kinds and inherited object keys", () => {
  for (const kind of KNOWN_CLI_KINDS) expect(isKnownCliKind(kind)).toBe(true);
  for (const kind of ["Pi", "prof_custom", "toString", "constructor", "__proto__", ""]) {
    expect(isKnownCliKind(kind)).toBe(false);
  }
  expect(cliKindLabel("toString")).toBe("toString");
});

test("custom runtime profile kinds (prof_<slug>) resolve labels and tones gracefully", () => {
  expect(isProfileCliKind("prof_claude-bedrock")).toBe(true);
  expect(isProfileCliKind("claude")).toBe(false);
  expect(profileCliKind("claude-bedrock")).toBe("prof_claude-bedrock");
  expect(profileSlugFromCliKind("prof_claude-bedrock")).toBe("claude-bedrock");
  expect(profileSlugFromCliKind("prof_")).toBeNull();
  expect(profileSlugFromCliKind("claude")).toBeNull();

  // Without loaded profiles, strips prefix cleanly and assigns accent tone
  expect(cliKindLabel("prof_claude-bedrock")).toBe("claude-bedrock");
  expect(cliKindTone("prof_claude-bedrock")).toBe("accent");

  // With loaded profiles, resolves display name and protocol family tone
  const profiles = [
    {
      slug: "claude-bedrock",
      runtimeKey: "prof_claude-bedrock",
      name: "Claude Bedrock Router",
      protocolFamily: "claude",
    },
  ];
  expect(cliKindLabel("prof_claude-bedrock", profiles)).toBe("Claude Bedrock Router");
  expect(cliKindTone("prof_claude-bedrock", profiles)).toBe("warning");
});
