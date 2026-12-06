import { describe, expect, it } from "vitest";
import { formatMarkdownQuote } from "./annotations";

describe("formatMarkdownQuote", () => {
  it("quotes every line of a trimmed selection", () => {
    expect(formatMarkdownQuote("  First line\nSecond line\n")).toBe("> First line\n> Second line");
  });

  it("keeps quoted mentions from addressing anyone", () => {
    expect(formatMarkdownQuote("Ask [@Reviewer](mention://agent/agent-1) or @alice"))
      .toBe("> Ask \\@Reviewer or \\@alice");
  });

  it("returns an empty string for a blank selection", () => {
    expect(formatMarkdownQuote(" \n ")).toBe("");
  });
});
