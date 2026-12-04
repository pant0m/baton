import { expect, test } from "vitest";
import { chatToolDurationMs } from "./chat-tool-duration";

const start = "2026-12-04T10:51:00.000Z";
const end = "2026-12-04T10:51:00.001Z";

test("uses the tool completion event's reported duration", () => {
  const tool = { start, end, durationMs: 4200 };
  expect(chatToolDurationMs(tool)).toBe(4200);
});

test("leaves duration unknown for unmeasured or unfinished tools", () => {
  for (const tool of [
    { start, end },
    { start, end: start },
    { start, end: "2026-12-04T10:51:12.500Z" },
    { start, end, durationMs: 0 },
    { start, end, durationMs: -1000 },
    { start, end, durationMs: Infinity },
    { start, durationMs: 4200 },
  ]) {
    expect(chatToolDurationMs(tool)).toBeUndefined();
  }
});
