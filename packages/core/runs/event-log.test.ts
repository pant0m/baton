import { readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";
import {
  assembleRunLog, joinReplySegments, normalizeRunEvent, normalizeRunEvents, reconstructChatStream, type RunEventPayload,
} from "./event-log";
import type { RunEvent } from "./schema";

interface SharedRunEventFixture {
  cases: {
    name: string;
    events: { kind: string; payload: RunEventPayload }[];
    reconstructedText: string;
    hadActivity: boolean;
  }[];
}

const sharedFixtures = JSON.parse(
  readFileSync(new URL("../../../server/pkg/protocol/testdata/runevent_cases.json", import.meta.url), "utf8"),
) as SharedRunEventFixture;

const at = (second: number) => `2026-11-28T00:00:${String(second).padStart(2, "0")}Z`;
const ev = (seq: number, kind: string, payload: RunEventPayload, createdAt = at(seq)): RunEvent =>
  ({ seq, kind, payload, createdAt });

type Shape = Record<string, unknown>;

/** The normalized event without its source event, for comparing dialects. */
function shape(event: RunEvent): Shape {
  const normalized: Shape = { ...normalizeRunEvent(event) };
  delete normalized.event;
  return normalized;
}

const delta = (seq: number, kind: "message" | "thinking", value: string) => ev(seq, kind, { type: "delta", delta: value });
const block = (seq: number, kind: "message" | "thinking", value: string) => ev(seq, kind, { type: "block", text: value });
const turnEnd = (seq: number, texts: string[], thinkings: string[] = [], extra: Record<string, RunEventPayload> = {}) =>
  ev(seq, "message", { type: "turn_end", texts, thinkings, ...extra });

describe("normalizeRunEvent", () => {
  test.each<[string, RunEvent, Shape]>([
    ["text delta", delta(1, "message", "Hi"), { kind: "delta", channel: "text", delta: "Hi" }],
    ["thinking delta", delta(1, "thinking", "Hm"), { kind: "delta", channel: "thinking", delta: "Hm" }],
    ["empty delta", delta(1, "message", ""), { kind: "delta", channel: "text", delta: "" }],
    ["text block", block(1, "message", "Done"), { kind: "block", channel: "text", text: "Done" }],
    ["thinking block", block(1, "thinking", "Hm"), { kind: "block", channel: "thinking", text: "Hm" }],
  ])("decodes a canonical %s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  test.each<[string, RunEvent, Shape]>([
    ["turn_end", turnEnd(1, ["Final"], ["Thought"], { unsupported: [{ type: "image" }], error: "Boom" }), {
      kind: "turn_end", unsupported: [{ type: "image" }], error: "Boom",
      blocks: [{ kind: "thinking", text: "Thought" }, { kind: "text", text: "Final" }],
    }],
    ["turn_end without content", turnEnd(1, []), { kind: "turn_end", unsupported: [], error: undefined, blocks: [] }],
    ["turn_end with non-string entries", ev(1, "message", { type: "turn_end", texts: ["a", 1], thinkings: null }),
      { kind: "turn_end", unsupported: [], error: undefined, blocks: [{ kind: "text", text: "a" }] }],
  ])("decodes a canonical %s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  const toolBase = { isError: false, partial: false, truncated: false, redacted: false };
  test.each<[string, RunEvent, Shape]>([
    ["tool_start", ev(1, "tool_start", { callId: "c", name: "search", args: { q: 1 } }),
      { ...toolBase, kind: "tool", phase: "start", callId: "c", name: "search", args: { q: 1 } }],
    ["tool_update", ev(1, "tool_update", { callId: "c", name: "search", partial: true }),
      { ...toolBase, kind: "tool", phase: "update", callId: "c", name: "search", partial: true }],
    ["tool_end", ev(1, "tool_end", { callId: "c", result: "ok", isError: true, durationMs: 5, truncated: true }),
      { ...toolBase, kind: "tool", phase: "end", callId: "c", result: "ok", isError: true, truncated: true, durationMs: 5 }],
    ["tool_end with a null result", ev(1, "tool_end", { callId: "c", result: null }),
      { ...toolBase, kind: "tool", phase: "end", callId: "c", result: null }],
    ["tool without a call ID", ev(1, "tool_end", { result: "x" }), { ...toolBase, kind: "tool", phase: "end", result: "x" }],
    ["tool without a payload", ev(1, "tool_start", null), { ...toolBase, kind: "tool", phase: "start" }],
    ["tool with a negative duration", ev(1, "tool_end", { callId: "c", durationMs: -1 }),
      { ...toolBase, kind: "tool", phase: "end", callId: "c" }],
  ])("decodes a canonical %s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  test("a raw Grok thought recorded as an unclassified event reads as a thinking delta", () => {
    expect(shape(ev(1, "other", { type: "thought", data: "read the task first" })))
      .toEqual({ kind: "delta", channel: "thinking", delta: "read the task first" });
    expect(shape(ev(2, "other", { type: "thought" }))).toEqual({ kind: "other" });
    expect(shape(ev(3, "other", { type: "future_postamble", data: "kept raw" }))).toEqual({ kind: "other" });
  });

  test("statuses expose phase, retry, abort, subtype, and error flags", () => {
    expect(shape(ev(1, "status", { phase: "turn_end", willRetry: true }))).toEqual({
      kind: "status", phase: "turn_end", subtype: undefined, willRetry: true, aborted: false, isError: false,
    });
    expect(shape(ev(1, "status", { phase: "settled", aborted: true, subtype: "x", isError: true })))
      .toEqual({ kind: "status", phase: "settled", subtype: "x", willRetry: false, aborted: true, isError: true });
    expect(shape(ev(1, "status", null))).toEqual({
      kind: "status", phase: undefined, subtype: undefined, willRetry: false, aborted: false, isError: false,
    });
  });

  test.each<[string, RunEventPayload, string | undefined]>([
    ["canonical error", { message: "Exploded", code: "omitted" }, "Exploded"],
    ["message without a code", { message: "Exploded" }, "Exploded"],
    ["structured object without a message", { code: "omitted" }, JSON.stringify({ code: "omitted" }, null, 2)],
    ["empty message", { message: "" }, JSON.stringify({ message: "" }, null, 2)],
    ["null", null, undefined],
  ])("errors with a %s payload", (_name, payload, message) => {
    expect(shape(ev(1, "error", payload))).toEqual({ kind: "error", message });
  });

  // Migration 037_normalize_run_events rewrote every stored row, so engine dialects never reach the browser. Should
  // one slip through, it stays visible as a raw event instead of being reinterpreted.
  test.each<[string, RunEvent]>([
    ["an untyped message", ev(1, "message", { role: "assistant", text: "Done" })],
    ["an untyped delta", ev(1, "thinking", { delta: "untyped" })],
    ["a non-string delta", ev(1, "message", { type: "delta", delta: 3 })],
    ["an empty block", block(1, "message", "")],
    ["a thinking turn_end", ev(1, "thinking", { type: "turn_end", texts: ["x"], thinkings: [] })],
    ["an engine message_update", ev(1, "message", { type: "message_update", text: "x" })],
    ["an engine message_end", ev(1, "message", { type: "message_end", text: "x" })],
    ["a legacy delta kind", ev(1, "text_delta", { delta: "x" })],
    ["a legacy message_end kind", ev(1, "message_end", { text: "x" })],
    ["a future event kind", ev(1, "future_event", ["forward-compatible"])],
  ])("%s falls through to other", (_name, event) => {
    expect(normalizeRunEvent(event)).toEqual({ kind: "other", event });
  });

  test("a tool call whose details the server withheld keeps its name, status and duration", () => {
    expect(shape(ev(1, "tool_end", { callId: "c", name: "shell", isError: true, durationMs: 9, redacted: true })))
      .toEqual({ ...toolBase, kind: "tool", phase: "end", callId: "c", name: "shell", isError: true, durationMs: 9, redacted: true });
  });

  test("tool and status events read only canonical fields", () => {
    expect(shape(ev(1, "tool_end", { id: "c", input: { q: 1 }, output: "x", is_error: true, truncation: { truncated: true } })))
      .toEqual({ ...toolBase, kind: "tool", phase: "end" });
    expect(shape(ev(1, "status", { type: "result", is_error: true }))).toEqual({
      kind: "status", phase: undefined, subtype: undefined, willRetry: false, aborted: false, isError: false,
    });
  });

  test("normalizeRunEvents orders events by seq without mutating the input", () => {
    const events = [block(3, "message", "c"), block(1, "message", "a"), block(2, "message", "b")];
    expect(normalizeRunEvents(events).map(({ event }) => event.seq)).toEqual([1, 2, 3]);
    expect(events.map(event => event.seq)).toEqual([3, 1, 2]);
  });
});

describe("assembleRunLog", () => {
  const streamed = () => [
    delta(1, "thinking", "Think "), delta(2, "thinking", "ahead"), delta(3, "message", "Draft "),
    delta(4, "message", "answer"),
    ev(5, "tool_start", { callId: "call", name: "search", args: { q: "x" } }),
    ev(6, "tool_end", { callId: "call", isError: false, result: "hits" }),
    turnEnd(7, ["Final answer"], ["Think ahead"]),
  ];

  test("a turn_end replaces streamed deltas once, keeping their keys", () => {
    expect(assembleRunLog(streamed())).toEqual([
      { kind: "thinking", text: "Think ahead", seq: 1, key: "block-1", start: at(1), end: at(2) },
      { kind: "text", text: "Final answer", seq: 3, key: "block-3", start: at(3), end: at(4) },
      {
        kind: "tool", seq: 5, observedAt: at(5), name: "search", args: { q: "x" }, result: "hits",
        start: at(5), end: at(6), isError: false, truncated: false, redacted: false,
      },
    ]);
  });

  test("out-of-order events assemble as if they arrived in seq order", () => {
    const events = streamed();
    expect(assembleRunLog([...events].reverse())).toEqual(assembleRunLog(events));
  });

  test("discrete blocks across tool calls stay separate steps", () => {
    const steps = assembleRunLog([
      block(1, "thinking", "Plan"),
      block(2, "message", "Looking"),
      ev(3, "tool_start", { callId: "a", name: "Bash" }),
      ev(4, "tool_end", { callId: "a", result: "ok", truncated: true }),
      block(5, "message", "Done"),
    ]);
    expect(steps.map(step => (step.kind === "other" ? step.event.kind : step.kind === "tool" ? step.name : step.text)))
      .toEqual(["Plan", "Looking", "Bash", "Done"]);
    expect(steps[2]).toMatchObject({ kind: "tool", truncated: true });
  });

  test("a streamed turn interrupted by a tool call keeps each final block at its streamed position", () => {
    const steps = assembleRunLog([
      delta(1, "message", "First "),
      ev(2, "tool_start", { callId: "a", name: "Bash" }),
      delta(3, "message", "second"),
      turnEnd(4, ["First.", "Second."]),
    ]);
    expect(steps.map(step => (step.kind === "tool" ? step.name : step.kind === "other" ? "?" : [step.text, step.key])))
      .toEqual([["First.", "block-1"], "Bash", ["Second.", "block-3"]]);
  });

  test("unsupported blocks and turn errors become their own steps", () => {
    const steps = assembleRunLog([turnEnd(1, ["Answer"], [], { unsupported: [{ type: "image" }], error: "Cut off" })]);
    expect(steps).toEqual([
      { kind: "text", text: "Answer", seq: 1, key: "block-1-0", start: at(1), end: at(1) },
      { kind: "other", event: { seq: 1, kind: "unsupported_blocks", payload: [{ type: "image" }], createdAt: at(1) } },
      { kind: "other", event: { seq: 1, kind: "error", payload: "Cut off", createdAt: at(1) } },
    ]);
  });

  test("an empty turn_end adds no step", () => {
    expect(assembleRunLog([delta(1, "message", "x"), turnEnd(2, [])]))
      .toEqual([{ kind: "text", text: "x", seq: 1, key: "block-1", start: at(1), end: at(1) }]);
  });

  test("a tool event without a call ID, an unmigrated shape, and unknown events stay raw", () => {
    const events = [ev(1, "tool_end", { result: "x" }), ev(2, "message", { type: "message_end" }), ev(3, "future", 1)];
    expect(assembleRunLog(events)).toEqual(events.map(event => ({ kind: "other", event })));
  });

  test("a late tool start fills a finished card without reopening it", () => {
    const [step] = assembleRunLog([
      ev(1, "tool_end", { callId: "late", isError: true, result: "Failed", durationMs: 30 }),
      ev(2, "tool_start", { callId: "late", name: "Late", args: { target: 1 } }),
      ev(3, "tool_update", { callId: "late", name: "Renamed", args: { target: 2 } }),
    ]);
    expect(step).toEqual({
      kind: "tool", seq: 1, observedAt: at(1), name: "Late", args: { target: 1 }, result: "Failed",
      start: at(2), end: at(1), durationMs: 30, isError: true, truncated: false, redacted: false,
    });
  });
});

describe("withheld tool details", () => {
  const withheld = [
    ev(1, "tool_start", { callId: "c", name: "shell", redacted: true }),
    ev(2, "tool_end", { callId: "c", name: "shell", durationMs: 4, redacted: true }),
  ];

  test("mark the run log card and carry no input or output", () => {
    expect(assembleRunLog(withheld)).toEqual([{
      kind: "tool", seq: 1, observedAt: at(1), name: "shell", start: at(1), end: at(2), durationMs: 4,
      isError: false, truncated: false, redacted: true,
    }]);
  });

  test("mark the live chat tool", () => {
    expect(reconstructChatStream(withheld).tools).toEqual([
      { id: "c", seq: 1, name: "shell", start: at(1), end: at(2), durationMs: 4, isError: false, truncated: false, redacted: true },
    ]);
  });
});

describe("reconstructChatStream", () => {
  test("updates the live phase as reasoning, tools and reply text take turns", () => {
    const events = [
      delta(1, "message", "I'll check."),
      ev(2, "tool_start", { callId: "read", name: "Read" }),
      ev(3, "tool_end", { callId: "read", result: "ok" }),
      delta(4, "thinking", "Working through the result"),
      block(5, "message", "Done."),
    ];
    expect(events.map((_, index) => reconstructChatStream(events.slice(0, index + 1)).phase))
      .toEqual(["typing", "tool", "thinking", "thinking", "typing"]);
  });

  test("snapshots replace deltas and later deltas trail", () => {
    const stream = reconstructChatStream([
      delta(1, "thinking", "Analyze "), delta(2, "thinking", "logs"), delta(3, "message", "Step "),
      delta(4, "message", "one"), turnEnd(5, ["Step one done."], ["Analyze logs"]), delta(6, "message", "Step two running"),
    ]);
    expect(stream).toMatchObject({
      text: "Step one done.\n\nStep two running",
      completedTexts: ["Step one done."],
      trailingText: "Step two running",
      thinking: ["Analyze logs"],
    });
  });

  test("out-of-order events reconstruct in seq order", () => {
    const stream = reconstructChatStream([delta(2, "message", "world"), delta(1, "message", "hello ")]);
    expect(stream.text).toBe("hello world");
  });

  test("a cancelled turn keeps the partial text it streamed", () => {
    const stream = reconstructChatStream([
      delta(1, "message", "Partial "), delta(2, "message", "answer"),
      ev(3, "status", { phase: "settled", aborted: true }),
    ]);
    expect(stream.text).toBe("Partial answer");
    expect(stream.trailingText).toBe("Partial answer");
  });

  test("discrete blocks across tool calls accumulate", () => {
    const stream = reconstructChatStream([
      ev(1, "message", { type: "block", text: "Looking." }),
      ev(2, "tool_start", { callId: "a", name: "Bash" }),
      ev(3, "tool_end", { callId: "a", result: "ok" }),
      block(4, "message", "Done."),
    ]);
    expect(stream.text).toBe("Looking.\n\nDone.");
    expect(stream.tools).toEqual([
      { id: "a", seq: 2, name: "Bash", start: at(2), end: at(3), result: "ok", isError: false, truncated: false, redacted: false },
    ]);
  });

  test("text still streaming before a discrete block stays as its own segment", () => {
    const stream = reconstructChatStream([delta(1, "message", "Streamed"), ev(2, "message", { type: "block", text: "Block" })]);
    expect(stream.completedTexts).toEqual(["Streamed", "Block"]);
    expect(stream.text).toBe("Streamed\n\nBlock");
  });

  test("tools without a call ID get a card per event", () => {
    const stream = reconstructChatStream([ev(1, "tool_start", { name: "A" }), ev(2, "tool_end", null)]);
    expect(stream.tools.map(tool => [tool.id, tool.name])).toEqual([["tool-1", "A"], ["tool-2", undefined]]);
  });

  test("errors use the reported message, a structured fallback, or the fallback label", () => {
    const events = [
      ev(1, "error", { message: "Plain", code: "omitted" }), ev(2, "error", { message: "Object" }), ev(3, "error", { code: 7 }),
      ev(4, "error", null),
      ev(5, "message", { type: "turn_end", texts: [], thinkings: [], error: "Turn failed" }),
    ];
    expect(reconstructChatStream(events, { fallbackErrorLabel: "Unknown" }).errors)
      .toEqual(["Plain", "Object", JSON.stringify({ code: 7 }, null, 2), "Unknown", "Turn failed"]);
  });

  // The same cases as server/pkg/protocol TestReconstructAssistantText, so live and persisted replies never differ.
  test.each<[string, RunEvent[], string]>([
    ["deltas", [delta(1, "message", "Hel"), delta(2, "message", "lo")], "Hello"],
    ["blocks", [ev(1, "message", { type: "block", text: "One" }), ev(2, "message", { type: "block", text: "Two" })], "One\n\nTwo"],
    ["turn end replaces deltas", [delta(1, "message", "draf"), ev(2, "message", { type: "turn_end", texts: ["final"], thinkings: [] })], "final"],
    ["turns", [ev(1, "message", { type: "turn_end", texts: ["a", "b"], thinkings: [] }),
      ev(2, "message", { type: "turn_end", texts: ["c"], thinkings: [] })], "ab\n\nc"],
    ["empty turn", [delta(1, "message", "x"), ev(2, "message", { type: "turn_end", texts: [], thinkings: ["t"] })], ""],
    ["new turn after a turn end", [ev(1, "message", { type: "turn_end", texts: ["Done."], thinkings: [] }), delta(2, "message", "Next")],
      "Done.\n\nNext"],
    ["continuation keeps its whitespace", [delta(1, "message", "first"), turnEnd(2, ["first"]), delta(3, "message", " second")],
      "first second"],
    ["deltas before a block", [delta(1, "message", "streamed"), ev(2, "message", { type: "block", text: "block" })], "streamed\n\nblock"],
  ])("matches the server reconstruction: %s", (_name, events, text) => {
    expect(reconstructChatStream(events).text).toBe(text);
  });

  test("segments get a blank line only when no whitespace already separates them", () => {
    expect(joinReplySegments([])).toBe("");
    expect(joinReplySegments(["Hello", " world"])).toBe("Hello world");
    expect(joinReplySegments(["First paragraph.", "Second paragraph."])).toBe("First paragraph.\n\nSecond paragraph.");
    expect(joinReplySegments(["List:\n", "- item", "\tindented"])).toBe("List:\n- item\tindented");
    // Go's unicode.IsSpace: U+0085 and U+3000 separate, U+FEFF does not.
    expect(joinReplySegments(["a\u0085", "b", "\u3000c", "\ufeffd"])).toBe("a\u0085b\u3000c\n\n\ufeffd");
  });

  test("an empty turn_end clears text and thinking still streaming", () => {
    const stream = reconstructChatStream([delta(1, "message", "Dra"), delta(2, "thinking", "Hm"), turnEnd(3, [])]);
    expect(stream).toMatchObject({ text: "", completedTexts: [], trailingText: "", thinking: [] });
  });

  test.each(sharedFixtures.cases)("matches shared Go/TS protocol fixture: $name", ({ events, reconstructedText, hadActivity }) => {
    const stream = reconstructChatStream(events.map((item, index) => ev(index + 1, item.kind, item.payload)));
    expect(stream.text).toBe(reconstructedText);
    expect(stream.text !== "" || stream.tools.length > 0).toBe(hadActivity);
  });
});
