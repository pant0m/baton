import { describe, expect, test } from "vitest";
import {
  findHighlightRanges,
  isExactWorkspaceIdentifier,
  parseSearchScope,
  partitionCancelled,
  scoreRow,
  scoreText,
} from "./command-palette-matching";

describe("parseSearchScope", () => {
  test("recognizes >, #, and @ scope prefixes", () => {
    expect(parseSearchScope("> dark")).toEqual({ scope: "commands", text: "dark" });
    expect(parseSearchScope(">")).toEqual({ scope: "commands", text: "" });
    expect(parseSearchScope("  #ACM-12 ")).toEqual({ scope: "issues", text: "ACM-12" });
    expect(parseSearchScope("@alice")).toEqual({ scope: "people", text: "alice" });
    expect(parseSearchScope("login flow")).toEqual({ scope: "all", text: "login flow" });
  });
});

describe("isExactWorkspaceIdentifier", () => {
  test("matches full workspace identifiers and rejects partials", () => {
    expect(isExactWorkspaceIdentifier("ACM-12", "ACM")).toBe(true);
    expect(isExactWorkspaceIdentifier("acm-42", "ACM")).toBe(true);
    expect(isExactWorkspaceIdentifier("ACM-", "ACM")).toBe(false);
    expect(isExactWorkspaceIdentifier("ACM-0", "ACM")).toBe(false);
    expect(isExactWorkspaceIdentifier("OTH-12", "ACM")).toBe(false);
    expect(isExactWorkspaceIdentifier("ACM-12", undefined)).toBe(false);
  });
});

describe("scoreText and scoreRow", () => {
  test("ranks exact > prefix > word boundary > substring", () => {
    const exact = scoreText("Inbox", "inbox");
    const prefix = scoreText("Inbox Settings", "inbox");
    const word = scoreText("My Inbox", "inbox");
    const sub = scoreText("Uninboxable", "inbox");
    expect(exact).toBeGreaterThan(prefix);
    expect(prefix).toBeGreaterThan(word);
    expect(word).toBeGreaterThan(sub);
    expect(sub).toBeGreaterThan(0);
    expect(scoreText("Projects", "xyz")).toBe(0);
  });

  test("matches multi-term queries across label and prefix-only keywords", () => {
    expect(scoreRow("打开快捷对话", ["chat", "quick", "对话"], "quick chat")).toBeGreaterThan(0);
    // Single-letter keyword noise is avoided when keyword is not matched at prefix with >= 2 chars.
    expect(scoreRow("Projects", ["kanban"], "n")).toBe(0);
    expect(scoreRow("Projects", ["kanban"], "kan")).toBeGreaterThan(0);
  });
});

describe("findHighlightRanges", () => {
  test("finds case-insensitive merged code-point ranges for query terms", () => {
    expect(findHighlightRanges("Fix PKCE Redirect", "pkce")).toEqual([[4, 8]]);
    expect(findHighlightRanges("Alice Bob", "bob alice")).toEqual([[0, 5], [6, 9]]);
    expect(findHighlightRanges("Atlas", "")).toEqual([]);
  });
});

describe("partitionCancelled", () => {
  test("moves cancelled items to the bottom unless exact match", () => {
    const items = [
      { id: "1", name: "Old Atlas", cancelled: true },
      { id: "2", name: "Atlas Core", cancelled: false },
      { id: "3", name: "Atlas", cancelled: true },
    ];
    const sorted = partitionCancelled(items, i => i.cancelled, i => i.name.toLowerCase() === "atlas");
    expect(sorted.map(i => i.id)).toEqual(["2", "3", "1"]);
  });
});
