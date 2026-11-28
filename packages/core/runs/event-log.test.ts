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

const piDelta = (seq: number, kind: "message" | "thinking", delta: string) => ev(seq, kind, {
  type: "message_update",
  assistantMessageEvent: { type: kind === "message" ? "text_delta" : "thinking_delta", contentIndex: 0, delta },
});
const delta = (seq: number, kind: "message" | "thinking", value: string) => ev(seq, kind, { type: "delta", delta: value });

describe("normalizeRunEvent", () => {
  test.each<[string, RunEvent, Shape]>([
    ["canonical text delta", delta(1, "message", "Hi"), { kind: "delta", channel: "text", delta: "Hi" }],
    ["canonical thinking delta", delta(1, "thinking", "Hm"), { kind: "delta", channel: "thinking", delta: "Hm" }],
    ["Pi text delta", piDelta(1, "message", "Hi"), { kind: "delta", channel: "text", delta: "Hi" }],
    ["Pi thinking delta", piDelta(1, "thinking", "Hm"), { kind: "delta", channel: "thinking", delta: "Hm" }],
    ["text_delta kind with delta", ev(1, "text_delta", { delta: "a", text: "b" }), { kind: "delta", channel: "text", delta: "a" }],
    ["text_delta kind with text", ev(1, "text_delta", { text: "b" }), { kind: "delta", channel: "text", delta: "b" }],
    ["thinking_delta kind with thinking", ev(1, "thinking_delta", { thinking: "t", text: "x" }),
      { kind: "delta", channel: "thinking", delta: "t" }],
    ["thinking_delta kind with text", ev(1, "thinking_delta", { text: "x" }), { kind: "delta", channel: "thinking", delta: "x" }],
    ["empty canonical delta", delta(1, "message", ""), { kind: "delta", channel: "text", delta: "" }],
  ])("%s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  test("legacy delta types name their channel; non-string deltas are not deltas", () => {
    expect(shape(ev(1, "message", { type: "message_update", assistantMessageEvent: { type: "thinking_delta", delta: "x" } })))
      .toEqual({ kind: "delta", channel: "thinking", delta: "x" });
    expect(shape(ev(1, "message", { type: "thinking_delta", delta: "t" }))).toEqual({ kind: "delta", channel: "thinking", delta: "t" });
    expect(shape(ev(1, "thinking", { type: "text_delta", delta: "x" }))).toEqual({ kind: "delta", channel: "text", delta: "x" });
    expect(shape(ev(1, "thinking", { delta: "untyped" }))).toEqual({ kind: "delta", channel: "thinking", delta: "untyped" });
    expect(shape(ev(1, "message", { type: "message_update", assistantMessageEvent: { type: "text_start" } })))
      .toEqual({ kind: "other" });
    expect(shape(ev(1, "message", { type: "delta", delta: 3 }))).toEqual({ kind: "other" });
    expect(shape(ev(1, "text_delta", { delta: 3 }))).toEqual({ kind: "other" });
  });

  test.each<[string, RunEvent, Shape]>([
    ["canonical turn_end", ev(1, "message", {
      type: "turn_end", texts: ["Final"], thinkings: ["Thought"], unsupported: [{ type: "image" }], error: "Boom",
    }), {
      kind: "turn_end", snapshot: true, unsupported: [{ type: "image" }], error: "Boom",
      blocks: [{ kind: "thinking", text: "Thought" }, { kind: "text", text: "Final" }],
    }],
    ["canonical turn_end without content", ev(1, "message", { type: "turn_end", texts: [], thinkings: [] }),
      { kind: "turn_end", snapshot: true, unsupported: [], error: undefined, blocks: [] }],
    ["Pi message_end", ev(1, "message", { type: "message_end", message: { role: "assistant", errorMessage: "rate limit", content: [
      { type: "thinking", thinking: "Thought" }, { type: "text", text: "Final" }, { type: "future_block", detail: 1 },
    ] } }), {
      kind: "turn_end", snapshot: true, unsupported: [{ type: "future_block", detail: 1 }], error: "rate limit",
      blocks: [{ kind: "thinking", text: "Thought" }, { kind: "text", text: "Final" }],
    }],
    ["bare message_end kind", ev(1, "message_end", { message: { content: [{ type: "text", text: "Final" }] } }),
      { kind: "turn_end", snapshot: true, unsupported: [], error: undefined, blocks: [{ kind: "text", text: "Final" }] }],
    ["message_end with only a text fallback", ev(1, "message_end", { text: "Fallback" }),
      { kind: "turn_end", snapshot: false, unsupported: [], error: undefined, blocks: [{ kind: "text", text: "Fallback" }] }],
    ["message_end without anything", ev(1, "message", { type: "message_end" }),
      { kind: "turn_end", snapshot: false, unsupported: [], error: undefined, blocks: [] }],
  ])("%s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  test.each<[string, RunEvent, Shape]>([
    ["canonical text block", ev(1, "message", { type: "block", text: "Done" }), { kind: "block", channel: "text", text: "Done" }],
    ["canonical thinking block", ev(1, "thinking", { type: "block", text: "Hm" }), { kind: "block", channel: "thinking", text: "Hm" }],
    ["Claude/Codex message", ev(1, "message", { role: "assistant", text: "Done" }), { kind: "block", channel: "text", text: "Done" }],
    ["Claude thinking", ev(1, "thinking", { text: "Hm" }), { kind: "block", channel: "thinking", text: "Hm" }],
    ["empty block", ev(1, "message", { text: "" }), { kind: "other" }],
    ["text on a Pi update", ev(1, "message", { type: "message_update", text: "x" }), { kind: "other" }],
  ])("%s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  const toolBase = { isError: false, partial: false, truncated: false };
  test.each<[string, RunEvent, Shape]>([
    ["canonical tool_start", ev(1, "tool_start", { callId: "c", name: "search", args: { q: 1 } }),
      { ...toolBase, kind: "tool", phase: "start", callId: "c", name: "search", args: { q: 1 } }],
    ["canonical tool_end", ev(1, "tool_end", { callId: "c", result: "ok", isError: true, durationMs: 5, truncated: true }),
      { ...toolBase, kind: "tool", phase: "end", callId: "c", result: "ok", isError: true, truncated: true, durationMs: 5 }],
    ["Pi tool update", ev(1, "tool_update", { type: "tool_execution_update", toolCallId: "c", toolName: "search", partial: true }),
      { ...toolBase, kind: "tool", phase: "update", callId: "c", name: "search", partial: true }],
    ["Claude tool_use", ev(1, "tool_start", { id: "tu", name: "Bash", input: { command: "ls" } }),
      { ...toolBase, kind: "tool", phase: "start", callId: "tu", name: "Bash", args: { command: "ls" } }],
    ["Claude tool_result", ev(1, "tool_end", { tool_use_id: "tu", is_error: true, output: "FAIL" }),
      { ...toolBase, kind: "tool", phase: "end", callId: "tu", result: "FAIL", isError: true }],
    ["tool without a call ID", ev(1, "tool_end", { result: "x" }), { ...toolBase, kind: "tool", phase: "end", result: "x" }],
    ["tool without a payload", ev(1, "tool_start", null), { ...toolBase, kind: "tool", phase: "start" }],
    ["negative duration is dropped", ev(1, "tool_end", { callId: "c", durationMs: -1 }),
      { ...toolBase, kind: "tool", phase: "end", callId: "c" }],
  ])("%s", (_name, event, expected) => {
    expect(shape(event)).toEqual(expected);
  });

  test.each<[string, RunEventPayload]>([
    ["payload flag", { callId: "c", truncated: true }],
    ["result flag", { callId: "c", result: { truncated: true } }],
    ["result details flag", { callId: "c", result: { details: { truncated: true } } }],
    ["payload truncation", { callId: "c", truncation: { truncated: true } }],
    ["Pi result details truncation", { toolCallId: "c", result: { details: { truncation: { truncated: true } } } }],
    ["legacy output flag", { tool_use_id: "c", output: { truncated: true } }],
  ])("detects truncation from the %s", (_name, payload) => {
    expect(normalizeRunEvent(ev(1, "tool_end", payload))).toMatchObject({ kind: "tool", truncated: true });
  });

  test.each([
    ["agent_end", "turn_end", false], ["result", "turn_end", false], ["turn.completed", "turn_end", false],
    ["turn.failed", "turn_end", true], ["agent_settled", "settled", false], ["compacting", "compacting", false],
  ] as const)("legacy %s statuses map to the %s phase", (type, phase, isError) => {
    expect(normalizeRunEvent(ev(1, "status", { type }))).toMatchObject({ kind: "status", phase, isError });
  });

  test("statuses expose phase, retry, abort, subtype, and error flags", () => {
    expect(shape(ev(1, "status", { phase: "turn_end", willRetry: true }))).toEqual({
      kind: "status", phase: "turn_end", subtype: undefined, willRetry: true, aborted: false, isError: false,
    });
    expect(shape(ev(1, "status", { phase: "settled", aborted: true, subtype: "x", isError: true })))
      .toEqual({ kind: "status", phase: "settled", subtype: "x", willRetry: false, aborted: true, isError: true });
    expect(shape(ev(1, "status", { type: "result", subtype: "success", is_error: true }))).toEqual({
      kind: "status", phase: "turn_end", subtype: "success", willRetry: false, aborted: false, isError: true,
    });
    expect(shape(ev(1, "status", null))).toEqual({
      kind: "status", phase: undefined, subtype: undefined, willRetry: false, aborted: false, isError: false,
    });
  });

  test.each<[string, RunEventPayload, string | undefined]>([
    ["string", "Exploded", "Exploded"],
    ["message object", { message: "Exploded", code: 1 }, "Exploded"],
    ["canonical error", { message: "Exploded", code: "omitted" }, "Exploded"],
    ["nested error string", { error: "Nested" }, "Nested"],
    ["nested error object", { error: { message: "Deep" } }, "Deep"],
    ["structured object", { code: 1 }, JSON.stringify({ code: 1 }, null, 2)],
    ["null", null, undefined],
  ])("errors with a %s payload", (_name, payload, message) => {
    expect(shape(ev(1, "error", payload))).toEqual({ kind: "error", message });
  });

  test("unrecognized events are preserved", () => {
    const event = ev(1, "future_event", ["forward-compatible"]);
    expect(normalizeRunEvent(event)).toEqual({ kind: "other", event });
  });

  test("normalizeRunEvents orders events by seq without mutating the input", () => {
    const events = [ev(3, "message", { text: "c" }), ev(1, "message", { text: "a" }), ev(2, "message", { text: "b" })];
    expect(normalizeRunEvents(events).map(({ event }) => event.seq)).toEqual([1, 2, 3]);
    expect(events.map(event => event.seq)).toEqual([3, 1, 2]);
  });
});

describe("assembleRunLog", () => {
  const streamed = (dialect: "canonical" | "pi") => {
    const chunk = dialect === "pi" ? piDelta : delta;
    const final = dialect === "pi"
      ? ev(7, "message", { type: "message_end", message: { content: [
        { type: "thinking", thinking: "Think ahead" }, { type: "text", text: "Final answer" },
      ] } })
      : ev(7, "message", { type: "turn_end", thinkings: ["Think ahead"], texts: ["Final answer"] });
    const tool = dialect === "pi"
      ? [ev(5, "tool_start", { toolCallId: "call", toolName: "search", args: { q: "x" } }),
        ev(6, "tool_end", { toolCallId: "call", isError: false, result: "hits" })]
      : [ev(5, "tool_start", { callId: "call", name: "search", args: { q: "x" } }),
        ev(6, "tool_end", { callId: "call", isError: false, result: "hits" })];
    return [chunk(1, "thinking", "Think "), chunk(2, "thinking", "ahead"), chunk(3, "message", "Draft "),
      chunk(4, "message", "answer"), ...tool, final];
  };

  test.each(["canonical", "pi"] as const)("a %s turn_end replaces streamed deltas once, keeping their keys", dialect => {
    const steps = assembleRunLog(streamed(dialect));
    expect(steps).toEqual([
      { kind: "thinking", text: "Think ahead", seq: 1, key: "block-1", start: at(1), end: at(2) },
      { kind: "text", text: "Final answer", seq: 3, key: "block-3", start: at(3), end: at(4) },
      {
        kind: "tool", seq: 5, observedAt: at(5), name: "search", args: { q: "x" }, result: "hits",
        start: at(5), end: at(6), isError: false, truncated: false,
      },
    ]);
  });

  test("out-of-order events assemble as if they arrived in seq order", () => {
    const events = streamed("canonical");
    expect(assembleRunLog([...events].reverse())).toEqual(assembleRunLog(events));
  });

  test("discrete blocks across tool calls stay separate steps", () => {
    const steps = assembleRunLog([
      ev(1, "thinking", { type: "block", text: "Plan" }),
      ev(2, "message", { type: "block", text: "Looking" }),
      ev(3, "tool_start", { callId: "a", name: "Bash" }),
      ev(4, "tool_end", { callId: "a", result: "ok" }),
      ev(5, "message", { role: "assistant", text: "Done" }),
    ]);
    expect(steps.map(step => (step.kind === "other" ? step.event.kind : step.kind === "tool" ? step.name : step.text)))
      .toEqual(["Plan", "Looking", "Bash", "Done"]);
  });

  test("a streamed turn interrupted by a tool call keeps each final block at its streamed position", () => {
    const steps = assembleRunLog([
      delta(1, "message", "First "),
      ev(2, "tool_start", { callId: "a", name: "Bash" }),
      delta(3, "message", "second"),
      ev(4, "message", { type: "turn_end", texts: ["First.", "Second."], thinkings: [] }),
    ]);
    expect(steps.map(step => (step.kind === "tool" ? step.name : step.kind === "other" ? "?" : [step.text, step.key])))
      .toEqual([["First.", "block-1"], "Bash", ["Second.", "block-3"]]);
  });

  test("unsupported blocks and turn errors become their own steps", () => {
    const steps = assembleRunLog([
      ev(1, "message", { type: "turn_end", texts: ["Answer"], thinkings: [], unsupported: [{ type: "image" }], error: "Cut off" }),
    ]);
    expect(steps).toEqual([
      { kind: "text", text: "Answer", seq: 1, key: "block-1-0", start: at(1), end: at(1) },
      { kind: "other", event: { seq: 1, kind: "unsupported_blocks", payload: [{ type: "image" }], createdAt: at(1) } },
      { kind: "other", event: { seq: 1, kind: "error", payload: "Cut off", createdAt: at(1) } },
    ]);
  });

  test("a tool event without a call ID, an empty message_end, and unknown events stay raw", () => {
    const events = [ev(1, "tool_end", { result: "x" }), ev(2, "message", { type: "message_end" }), ev(3, "future", 1)];
    expect(assembleRunLog(events)).toEqual(events.map(event => ({ kind: "other", event })));
  });

  test("a late tool start fills a finished card without reopening it", () => {
    const [step] = assembleRunLog([
      ev(1, "tool_end", { toolCallId: "late", isError: true, result: "Failed", durationMs: 30 }),
      ev(2, "tool_start", { toolCallId: "late", toolName: "Late", args: { target: 1 } }),
      ev(3, "tool_update", { toolCallId: "late", toolName: "Renamed", args: { target: 2 } }),
    ]);
    expect(step).toEqual({
      kind: "tool", seq: 1, observedAt: at(1), name: "Late", args: { target: 1 }, result: "Failed",
      start: at(2), end: at(1), durationMs: 30, isError: true, truncated: false,
    });
  });

  test("Claude Code and Codex record shapes assemble like Pi ones", () => {
    const steps = assembleRunLog([
      ev(1, "thinking", { text: "Check" }),
      ev(2, "tool_start", { id: "tu", name: "Bash", input: { command: "ls" } }),
      ev(3, "tool_end", { tool_use_id: "tu", is_error: true, output: { details: { truncation: { truncated: true } } } }),
      ev(4, "message", { role: "assistant", text: "Reviewed" }),
    ]);
    expect(steps).toMatchObject([
      { kind: "thinking", text: "Check" },
      { kind: "tool", name: "Bash", args: { command: "ls" }, isError: true, truncated: true },
      { kind: "text", text: "Reviewed" },
    ]);
  });
});

describe("reconstructChatStream", () => {
  test.each(["canonical", "pi"] as const)("%s snapshots replace deltas and later deltas trail", dialect => {
    const chunk = dialect === "pi" ? piDelta : delta;
    const final = dialect === "pi"
      ? ev(5, "message", { type: "message_end", message: { content: [
        { type: "thinking", thinking: "Analyze logs" }, { type: "text", text: "Step one done." },
      ] } })
      : ev(5, "message", { type: "turn_end", thinkings: ["Analyze logs"], texts: ["Step one done."] });
    const stream = reconstructChatStream([
      chunk(1, "thinking", "Analyze "), chunk(2, "thinking", "logs"), chunk(3, "message", "Step "),
      chunk(4, "message", "one"), final, chunk(6, "message", "Step two running"),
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
      ev(3, "status", { type: "agent_settled", aborted: true }),
    ]);
    expect(stream.text).toBe("Partial answer");
    expect(stream.trailingText).toBe("Partial answer");
  });

  test("discrete blocks across tool calls accumulate", () => {
    const stream = reconstructChatStream([
      ev(1, "message", { type: "block", text: "Looking." }),
      ev(2, "tool_start", { callId: "a", name: "Bash" }),
      ev(3, "tool_end", { callId: "a", result: "ok" }),
      ev(4, "message", { role: "assistant", text: "Done." }),
    ]);
    expect(stream.text).toBe("Looking.\n\nDone.");
    expect(stream.tools).toEqual([
      { id: "a", seq: 2, name: "Bash", start: at(2), end: at(3), result: "ok", isError: false, truncated: false },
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
      ev(1, "error", "Plain"), ev(2, "error", { message: "Object" }), ev(3, "error", { code: 7 }), ev(4, "error", null),
      ev(5, "message", { type: "turn_end", texts: [], thinkings: [], error: "Turn failed" }),
    ];
    expect(reconstructChatStream(events, { fallbackErrorLabel: "Unknown" }).errors)
      .toEqual(["Plain", "Object", JSON.stringify({ code: 7 }, null, 2), "Unknown", "Turn failed"]);
  });

  // The same cases as server/pkg/protocol TestReconstructAssistantText, so live and persisted replies never differ.
  const pi = (seq: number, payload: RunEventPayload) => ev(seq, "message", payload);
  test.each<[string, RunEvent[], string]>([
    ["deltas", [delta(1, "message", "Hel"), delta(2, "message", "lo")], "Hello"],
    ["blocks", [ev(1, "message", { type: "block", text: "One" }), ev(2, "message", { type: "block", text: "Two" })], "One\n\nTwo"],
    ["turn end replaces deltas", [delta(1, "message", "draf"), ev(2, "message", { type: "turn_end", texts: ["final"], thinkings: [] })], "final"],
    ["turns", [ev(1, "message", { type: "turn_end", texts: ["a", "b"], thinkings: [] }),
      ev(2, "message", { type: "turn_end", texts: ["c"], thinkings: [] })], "ab\n\nc"],
    ["empty turn", [delta(1, "message", "x"), ev(2, "message", { type: "turn_end", texts: [], thinkings: ["t"] })], ""],
    ["new turn after a turn end", [ev(1, "message", { type: "turn_end", texts: ["Done."], thinkings: [] }), delta(2, "message", "Next")],
      "Done.\n\nNext"],
    ["continuation keeps its whitespace", [
      pi(1, { type: "message_update", assistantMessageEvent: { type: "text_delta", delta: "first" } }),
      pi(2, { type: "message_end", message: { role: "assistant", content: [{ type: "text", text: "first" }] } }),
      pi(3, { type: "message_update", assistantMessageEvent: { type: "text_delta", delta: " second" } }),
    ], "first second"],
    ["deltas before a block", [delta(1, "message", "streamed"), ev(2, "message", { type: "block", text: "block" })], "streamed\n\nblock"],
    ["legacy kinds", [ev(1, "message_end", { message: { role: "assistant", content: [{ type: "text", text: "x" }] } }),
      ev(2, "text_delta", { text: "y" })], "x\n\ny"],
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

  test("a message_end another role sent is not reply text", () => {
    for (const role of ["user", "toolResult"]) {
      for (const event of [
        ev(2, "message", { type: "message_end", message: { role, content: [{ type: "text", text: "Prompt" }] } }),
        ev(2, "message_end", { message: { role, content: [{ type: "text", text: "Prompt" }] } }),
      ]) {
        expect(normalizeRunEvent(event).kind).toBe("other");
        const stream = reconstructChatStream([delta(1, "message", "Reply"), event]);
        expect(stream).toMatchObject({ text: "Reply", completedTexts: [], trailingText: "Reply" });
      }
    }
  });

  test("legacy message_end text fallback replaces trailing deltas", () => {
    const stream = reconstructChatStream([delta(1, "message", "Dra"), ev(2, "message_end", { text: "Draft" })]);
    expect(stream.text).toBe("Draft");
  });

  test.each(sharedFixtures.cases)("matches shared Go/TS protocol fixture: $name", ({ events, reconstructedText, hadActivity }) => {
    const stream = reconstructChatStream(events.map((item, index) => ev(index + 1, item.kind, item.payload)));
    expect(stream.text).toBe(reconstructedText);
    expect(stream.text !== "" || stream.tools.length > 0).toBe(hadActivity);
  });
});
