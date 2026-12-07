import { describe, expect, it } from "vitest";
import { composerInputLimit } from "./chat-composer-height";

describe("composerInputLimit", () => {
  it("grows to 384px but never past half of the chat's height", () => {
    expect(composerInputLimit({ surface: 1000, transcript: 700, input: 52, compact: false })).toBe(384);
    expect(composerInputLimit({ surface: 600, transcript: 400, input: 52, compact: false })).toBe(300);
  });

  it("leaves the messages of the quick chat window at least half of its height", () => {
    // Header, chat details and the composer's own controls take 200px besides the input.
    expect(composerInputLimit({ surface: 600, transcript: 348, input: 52, compact: true })).toBe(100);
    expect(composerInputLimit({ surface: 600, transcript: 300, input: 100, compact: true })).toBe(100);
    // A crowded window still keeps the input usable.
    expect(composerInputLimit({ surface: 400, transcript: 100, input: 52, compact: true })).toBe(52);
  });

  it("falls back to the full limit before the chat has a height", () => {
    expect(composerInputLimit({ surface: 0, transcript: 0, input: 0, compact: true })).toBe(384);
  });
});
