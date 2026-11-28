import type { RunEvent } from "./schema";

/**
 * The single frontend reader for run event payloads. Engines report the same facts in different dialects
 * (Pi RPC frames, Claude Code and Codex stream records, Grok's streaming JSON) and older runs keep whatever
 * dialect they were recorded in. `normalizeRunEvent` maps both the canonical wire schema and every legacy
 * shape onto one discriminated union; the run log and the live chat turn are both built from it.
 */

export type RunEventPayload = RunEvent["payload"];
export type RunEventPayloadObject = { [key: string]: RunEventPayload };
export type RunEventChannel = "text" | "thinking";

export interface RunEventContentBlock {
  kind: RunEventChannel;
  text: string;
}

interface Normalized<K extends string> {
  kind: K;
  event: RunEvent;
}

/** A streamed chunk appended to the open block of its channel. */
export interface NormalizedDelta extends Normalized<"delta"> {
  channel: RunEventChannel;
  delta: string;
}

/** The finalized content of an assistant turn; it supersedes the chunks streamed for that turn. */
export interface NormalizedTurnEnd extends Normalized<"turn_end"> {
  /** Recognized blocks in reported order; legacy snapshots may include empty blocks. */
  blocks: RunEventContentBlock[];
  /** Content blocks no reader recognizes, kept so they stay visible. */
  unsupported: RunEventPayload[];
  error?: string;
  /** True when the event carried an authoritative content list, so channels it omits had no content. */
  snapshot: boolean;
}

/** A completed block appended to the turn without replacing earlier blocks. */
export interface NormalizedBlock extends Normalized<"block"> {
  channel: RunEventChannel;
  text: string;
}

export type ToolPhase = "start" | "update" | "end";

export interface NormalizedTool extends Normalized<"tool"> {
  phase: ToolPhase;
  /** The engine's call ID, absent when the event did not report one. */
  callId?: string;
  name?: string;
  args?: RunEventPayload;
  result?: RunEventPayload;
  isError: boolean;
  partial: boolean;
  truncated: boolean;
  durationMs?: number;
}

export interface NormalizedStatus extends Normalized<"status"> {
  phase?: string;
  subtype?: string;
  willRetry: boolean;
  aborted: boolean;
  isError: boolean;
}

export interface NormalizedError extends Normalized<"error"> {
  /** A readable message, or undefined when the engine reported no detail at all. */
  message?: string;
}

export type NormalizedOther = Normalized<"other">;

export type NormalizedRunEvent =
  | NormalizedDelta
  | NormalizedTurnEnd
  | NormalizedBlock
  | NormalizedTool
  | NormalizedStatus
  | NormalizedError
  | NormalizedOther;

export function payloadObject(value: RunEventPayload | undefined): RunEventPayloadObject | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value : undefined;
}

export function describeRunEventPayload(value: RunEventPayload): string {
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

const nonEmpty = (value: RunEventPayload | undefined) =>
  typeof value === "string" && value.length > 0 ? value : undefined;
const text = (value: RunEventPayload | undefined) => (typeof value === "string" ? value : undefined);
const strings = (value: RunEventPayload | undefined) =>
  Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];

const channelOf = (kind: string): RunEventChannel | undefined =>
  kind === "message" ? "text" : kind === "thinking" ? "thinking" : undefined;

const toolPhases = new Map<string, ToolPhase>([["tool_start", "start"], ["tool_update", "update"], ["tool_end", "end"]]);
/** Payload types whose `text` is not a finished block of its own. */
const nonBlockTypes = new Set<RunEventPayload | undefined>([
  "delta", "turn_end", "message_update", "message_end", "text_delta", "thinking_delta",
]);
/** Status types older adapters stored, by the canonical phase they stand for. */
const legacyStatusPhases = new Map<RunEventPayload | undefined, string>([
  ["agent_end", "turn_end"], ["result", "turn_end"], ["turn.completed", "turn_end"], ["turn.failed", "turn_end"],
  ["agent_settled", "settled"],
]);

/** Legacy delta types; the type, not the event kind, names the channel. */
const deltaChannels = new Map<RunEventPayload | undefined, RunEventChannel>([
  ["text_delta", "text"], ["thinking_delta", "thinking"],
]);

function delta(event: RunEvent, payload: RunEventPayloadObject | undefined): NormalizedDelta | undefined {
  const make = (channel: RunEventChannel | undefined, chunk: string | undefined): NormalizedDelta | undefined =>
    channel && chunk !== undefined ? { kind: "delta", event, channel, delta: chunk } : undefined;
  const channel = channelOf(event.kind);
  if (channel && payload) {
    if (payload.type === "delta") return make(channel, text(payload.delta));
    if (payload.type === "message_update") {
      const update = payloadObject(payload.assistantMessageEvent);
      return make(deltaChannels.get(update?.type), text(update?.delta));
    }
    if (deltaChannels.has(payload.type)) return make(deltaChannels.get(payload.type), text(payload.delta));
    if (payload.type === undefined) return make(channel, text(payload.delta));
  }
  if (event.kind === "text_delta" && payload) return make("text", text(payload.delta) ?? text(payload.text));
  if (event.kind === "thinking_delta" && payload) {
    return make("thinking", text(payload.delta) ?? text(payload.thinking) ?? text(payload.text));
  }
  return undefined;
}

function turnEnd(event: RunEvent, payload: RunEventPayloadObject): NormalizedTurnEnd | undefined {
  if (event.kind === "message" && payload.type === "turn_end") {
    return {
      kind: "turn_end", event, snapshot: true,
      blocks: [
        ...strings(payload.thinkings).map(value => ({ kind: "thinking" as const, text: value })),
        ...strings(payload.texts).map(value => ({ kind: "text" as const, text: value })),
      ],
      unsupported: Array.isArray(payload.unsupported) ? payload.unsupported : [],
      error: nonEmpty(payload.error),
    };
  }
  if (!((event.kind === "message" && payload.type === "message_end") || event.kind === "message_end")) return undefined;
  const message = payloadObject(payload.message);
  // A message another role ended (the user's prompt echoed back, a tool result) is not reply text.
  if (typeof message?.role === "string" && message.role !== "assistant") return undefined;
  const content = message?.content;
  const error = nonEmpty(message?.errorMessage);
  const blocks: RunEventContentBlock[] = [];
  const unsupported: RunEventPayload[] = [];
  if (Array.isArray(content)) {
    for (const item of content) {
      const block = payloadObject(item);
      if (block?.type === "text" && typeof block.text === "string") blocks.push({ kind: "text", text: block.text });
      else if (block?.type === "thinking" && typeof block.thinking === "string") {
        blocks.push({ kind: "thinking", text: block.thinking });
      } else unsupported.push(item);
    }
    return { kind: "turn_end", event, snapshot: true, blocks, unsupported, error };
  }
  const fallback = nonEmpty(payload.text);
  if (fallback !== undefined) blocks.push({ kind: "text", text: fallback });
  return { kind: "turn_end", event, snapshot: false, blocks, unsupported, error };
}

function tool(event: RunEvent, phase: ToolPhase, payload: RunEventPayloadObject | undefined): NormalizedTool {
  if (!payload) return { kind: "tool", event, phase, isError: false, partial: false, truncated: false };
  const callId = nonEmpty(payload.callId) ?? nonEmpty(payload.toolCallId) ?? nonEmpty(payload.id) ??
    nonEmpty(payload.tool_use_id);
  const name = nonEmpty(payload.name) ?? nonEmpty(payload.toolName);
  const args = payload.args !== undefined ? payload.args : payload.input;
  const result = payload.result !== undefined ? payload.result : payload.output;
  const resultObject = payloadObject(result);
  const details = payloadObject(resultObject?.details);
  const truncated = payload.truncated === true || resultObject?.truncated === true || details?.truncated === true ||
    payloadObject(payload.truncation)?.truncated === true || payloadObject(details?.truncation)?.truncated === true;
  const durationMs = typeof payload.durationMs === "number" && payload.durationMs >= 0 ? payload.durationMs : undefined;
  return {
    kind: "tool", event, phase,
    ...(callId === undefined ? {} : { callId }),
    ...(name === undefined ? {} : { name }),
    ...(args === undefined ? {} : { args }),
    ...(result === undefined ? {} : { result }),
    isError: payload.isError === true || payload.is_error === true,
    partial: payload.partial === true,
    truncated,
    ...(durationMs === undefined ? {} : { durationMs }),
  };
}

function errorMessage(payload: RunEventPayload): string | undefined {
  if (typeof payload === "string" && payload) return payload;
  const object = payloadObject(payload);
  const message = nonEmpty(object?.message) ?? nonEmpty(object?.error) ?? nonEmpty(payloadObject(object?.error)?.message);
  if (message !== undefined) return message;
  return payload === null ? undefined : describeRunEventPayload(payload);
}

export function normalizeRunEvent(event: RunEvent): NormalizedRunEvent {
  const payload = payloadObject(event.payload);
  const streamed = delta(event, payload);
  if (streamed) return streamed;
  const final = payload && turnEnd(event, payload);
  if (final) return final;
  const channel = channelOf(event.kind);
  const discrete = channel && !nonBlockTypes.has(payload?.type) ? nonEmpty(payload?.text) : undefined;
  if (channel && discrete !== undefined) return { kind: "block", event, channel, text: discrete };
  const phase = toolPhases.get(event.kind);
  if (phase) return tool(event, phase, payload);
  if (event.kind === "status") {
    return {
      kind: "status", event,
      phase: nonEmpty(payload?.phase) ?? legacyStatusPhases.get(payload?.type) ?? nonEmpty(payload?.type),
      subtype: text(payload?.subtype),
      willRetry: payload?.willRetry === true,
      aborted: payload?.aborted === true,
      isError: payload?.isError === true || payload?.is_error === true || payload?.type === "turn.failed",
    };
  }
  if (event.kind === "error") return { kind: "error", event, message: errorMessage(event.payload) };
  return { kind: "other", event };
}

const bySeq = (events: readonly RunEvent[]) => [...events].sort((left, right) => left.seq - right.seq);

export function normalizeRunEvents(events: readonly RunEvent[]): NormalizedRunEvent[] {
  return bySeq(events).map(normalizeRunEvent);
}

interface ToolState {
  name?: string;
  args?: RunEventPayload;
  result?: RunEventPayload;
  start?: string;
  end?: string;
  durationMs?: number;
  isError: boolean;
  truncated: boolean;
}

/** Folds one tool event into its card. A late start or update fills gaps but never reopens a finished call. */
function applyTool(state: ToolState, update: NormalizedTool) {
  if (update.name !== undefined && (!state.end || state.name === undefined)) state.name = update.name;
  if (update.args !== undefined && (!state.end || state.args === undefined)) state.args = update.args;
  if (update.phase === "start") state.start ??= update.event.createdAt;
  if (update.phase === "end" && !state.end) {
    state.end = update.event.createdAt;
    state.result = update.result;
    state.isError = update.isError;
    if (update.durationMs !== undefined) state.durationMs = update.durationMs;
  }
  state.truncated ||= update.truncated;
}

// ---------------------------------------------------------------------------------------------------------------
// Run log

export interface LogBlock extends RunEventContentBlock {
  seq: number;
  key: string;
  start: string;
  end: string;
}

export interface LogTool extends ToolState {
  kind: "tool";
  seq: number;
  observedAt: string;
}

export interface LogOther {
  kind: "other";
  event: RunEvent;
}

export type LogStep = LogBlock | LogTool | LogOther;

type AssistantTurn = { kind: "assistant"; blocks: LogBlock[] };
type LogEntry = AssistantTurn | LogTool | LogOther;

const stepSequence = (step: LogStep) => (step.kind === "other" ? step.event.seq : step.seq);

/** Builds the run detail timeline: assistant blocks, one card per tool call, and every other event as-is. */
export function assembleRunLog(events: readonly RunEvent[]): LogStep[] {
  const entries: LogEntry[] = [];
  const tools = new Map<string, LogTool>();
  let turn: AssistantTurn | undefined;
  let lastDelta: LogBlock | undefined;

  const openTurn = () => {
    if (!turn) {
      turn = { kind: "assistant", blocks: [] };
      entries.push(turn);
    }
    return turn;
  };

  for (const normalized of normalizeRunEvents(events)) {
    const { event } = normalized;
    if (normalized.kind === "delta") {
      const blocks = openTurn().blocks;
      if (lastDelta?.kind === normalized.channel) {
        lastDelta.text += normalized.delta;
        lastDelta.end = event.createdAt;
      } else {
        lastDelta = {
          kind: normalized.channel, text: normalized.delta, seq: event.seq, key: `block-${event.seq}`,
          start: event.createdAt, end: event.createdAt,
        };
        blocks.push(lastDelta);
      }
      continue;
    }
    lastDelta = undefined;

    if (normalized.kind === "turn_end") {
      const { blocks: final, unsupported, error, snapshot } = normalized;
      if (final.length > 0) {
        const current = openTurn();
        const streamed = {
          text: current.blocks.filter(block => block.kind === "text"),
          thinking: current.blocks.filter(block => block.kind === "thinking"),
        };
        const replaced = new Set(final.map(block => block.kind));
        current.blocks = [
          ...current.blocks.filter(block => !replaced.has(block.kind)),
          ...final.map((block, index) => {
            // A final block takes over the position and key of the streamed block it supersedes.
            const previous = streamed[block.kind].shift();
            return {
              ...block,
              seq: previous?.seq ?? event.seq,
              key: previous?.key ?? `block-${event.seq}-${index}`,
              start: previous?.start ?? event.createdAt,
              end: previous?.end ?? event.createdAt,
            };
          }),
        ];
      }
      if (unsupported.length) {
        entries.push({ kind: "other", event: { ...event, kind: "unsupported_blocks", payload: unsupported } });
      }
      turn = undefined;
      if (error) entries.push({ kind: "other", event: { ...event, kind: "error", payload: error } });
      if (!final.length && !error && !snapshot) entries.push({ kind: "other", event });
      continue;
    }

    if (normalized.kind === "block") {
      openTurn().blocks.push({
        kind: normalized.channel, text: normalized.text, seq: event.seq, key: `block-${event.seq}`,
        start: event.createdAt, end: event.createdAt,
      });
      continue;
    }

    if (normalized.kind === "status") turn = undefined;
    if (normalized.kind === "tool" && normalized.callId !== undefined) {
      let step = tools.get(normalized.callId);
      if (!step) {
        step = { kind: "tool", seq: event.seq, observedAt: event.createdAt, isError: false, truncated: false };
        tools.set(normalized.callId, step);
        entries.push(step);
      }
      applyTool(step, normalized);
      continue;
    }
    entries.push({ kind: "other", event });
  }
  return entries.flatMap<LogStep>(entry => (entry.kind === "assistant" ? entry.blocks : [entry]))
    .sort((left, right) => stepSequence(left) - stepSequence(right));
}

// ---------------------------------------------------------------------------------------------------------------
// Live chat turn

export interface ChatStreamTool extends ToolState {
  id: string;
  seq: number;
}

export interface ReconstructedChatStream {
  /** Every finished text segment followed by the text still streaming, joined by {@link joinReplySegments}. */
  text: string;
  completedTexts: string[];
  /** Text streamed since the last finished segment; empty once a snapshot supersedes it. */
  trailingText: string;
  thinking: string[];
  tools: ChatStreamTool[];
  errors: string[];
}

export interface ReconstructChatStreamOptions {
  /** Shown for an error event that carries no detail at all. */
  fallbackErrorLabel?: string;
}

// Unicode White_Space, the set Go's unicode.IsSpace tests; JavaScript's \s differs (it has U+FEFF, lacks U+0085).
const leadingSpace = /^\p{White_Space}/u;
const trailingSpace = /\p{White_Space}$/u;

/**
 * Joins reply text segments the way the server's protocol.ReconstructAssistantText does, so live and persisted
 * replies are byte-identical: a blank line separates two segments unless whitespace already ends the text so far
 * or starts the next segment, as when a delta continues the previous text.
 */
export function joinReplySegments(segments: readonly string[]): string {
  let joined = "";
  for (const segment of segments) {
    if (joined !== "" && !trailingSpace.test(joined) && !leadingSpace.test(segment)) joined += "\n\n";
    joined += segment;
  }
  return joined;
}

/**
 * Rebuilds the live chat turn from finished snapshots plus the chunks streamed after the last one, so streamed
 * text is never rendered twice. A cancelled turn keeps whatever partial text it streamed.
 */
export function reconstructChatStream(
  events: readonly RunEvent[],
  { fallbackErrorLabel = "Run error" }: ReconstructChatStreamOptions = {},
): ReconstructedChatStream {
  const completedTexts: string[] = [];
  const completedThinkings: string[] = [];
  let trailingText = "";
  let trailingThinking = "";
  const toolMap = new Map<string, ChatStreamTool>();
  const tools: ChatStreamTool[] = [];
  const errors: string[] = [];

  for (const normalized of normalizeRunEvents(events)) {
    const { event } = normalized;
    switch (normalized.kind) {
      case "delta":
        if (normalized.channel === "text") trailingText += normalized.delta;
        else trailingThinking += normalized.delta;
        break;
      case "turn_end": {
        const texts = normalized.blocks.filter(block => block.kind === "text" && block.text).map(block => block.text);
        const thinkings = normalized.blocks.filter(block => block.kind === "thinking" && block.text)
          .map(block => block.text);
        if (texts.length > 0) completedTexts.push(texts.join(""));
        if (texts.length > 0 || normalized.snapshot) trailingText = "";
        if (thinkings.length > 0) completedThinkings.push(thinkings.join("\n"));
        if (thinkings.length > 0 || normalized.snapshot) trailingThinking = "";
        if (normalized.error) errors.push(normalized.error);
        break;
      }
      case "block":
        // A block was never streamed, so text still streaming before it is a finished block of its own.
        if (normalized.channel === "text") {
          if (trailingText) completedTexts.push(trailingText);
          completedTexts.push(normalized.text);
          trailingText = "";
        } else {
          if (trailingThinking) completedThinkings.push(trailingThinking);
          completedThinkings.push(normalized.text);
          trailingThinking = "";
        }
        break;
      case "tool": {
        const id = normalized.callId ?? `tool-${event.seq}`;
        let card = toolMap.get(id);
        if (!card) {
          card = { id, seq: event.seq, isError: false, truncated: false };
          toolMap.set(id, card);
          tools.push(card);
        }
        applyTool(card, normalized);
        break;
      }
      case "error":
        errors.push(normalized.message ?? fallbackErrorLabel);
        break;
    }
  }

  const allTexts = trailingText ? [...completedTexts, trailingText] : completedTexts;
  return {
    text: joinReplySegments(allTexts),
    completedTexts,
    trailingText,
    thinking: trailingThinking ? [...completedThinkings, trailingThinking] : completedThinkings,
    tools,
    errors,
  };
}
