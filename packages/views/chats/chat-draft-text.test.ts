import { describe, expect, it } from "vitest";
import { appendDraftBlock } from "./chat-draft-text";

describe("appendDraftBlock", () => {
  it("takes the block as the whole draft when the draft is empty or blank", () => {
    expect(appendDraftBlock("", "Check the logs.")).toBe("Check the logs.");
    expect(appendDraftBlock("  \n", "Check the logs.")).toBe("Check the logs.");
  });

  it("appends the block as a new paragraph after an existing draft", () => {
    expect(appendDraftBlock("Only the frontend.", "Check the logs.")).toBe("Only the frontend.\n\nCheck the logs.");
    expect(appendDraftBlock("Only the frontend.\n\n", "Check the logs.")).toBe("Only the frontend.\n\nCheck the logs.");
  });
});
