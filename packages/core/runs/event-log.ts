import type { RunEvent } from "./schema";

/**
 * The single frontend reader for run event payloads. Engine adapters translate their own stream dialects (Pi RPC
 * frames, Claude Code and Codex stream records, Grok's streaming JSON) into the canonical `RunEvent` contract before
 * anything is stored, and migration `037_normalize_run_events` rewrote every older row, so this decoder reads only
 * that contract. Any other shape is kept as an `other` event so it stays visible instead of being guessed at.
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

/** A streamed chunk appended to the open block of its channel: `{"type":"delta","delta":"..."}`. */
export interface NormalizedDelta extends Normalized<"delta"> {
  channel: RunEventChannel;
  delta: string;
}

/**
 * The finalized content of an assistant turn, `{"type":"turn_end","texts":[...],"thinkings":[...]}`. It supersedes
 * every chunk streamed for that turn, so channels it leaves empty had no content.
 */
export interface NormalizedTurnEnd extends Normalized<"turn_end"> {
  /** Thinking blocks first, then text blocks, in reported order. */
  blocks: RunEventContentBlock[];
  /** Content blocks the adapter could not translate, kept so they stay visible. */
  unsupported: RunEventPayload[];
  error?: string;
}

/** A completed block appended to the turn without replacing earlier blocks: `{"type":"block","text":"..."}`. */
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
  /** The server withheld the call's inputs and outputs from this reader under the agent's privacy setting. */
  redacted: boolean;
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

/** Decodes a `message` or `thinking` event: a delta, a block, or (on `message` only) a turn end. */
function textEvent(
  event: RunEvent, channel: RunEventChannel, payload: RunEventPayloadObject | undefined,
): NormalizedDelta | NormalizedBlock | NormalizedTurnEnd | undefined {
  switch (payload?.type) {
    case "delta": {
      const chunk = text(payload.delta);
      return chunk === undefined ? undefined : { kind: "delta", event, channel, delta: chunk };
    }
    case "block": {
      const block = nonEmpty(payload.text);
      return block === undefined ? undefined : { kind: "block", event, channel, text: block };
    }
    case "turn_end":
      if (channel !== "text") return undefined;
      return {
        kind: "turn_end", event,
        blocks: [
          ...strings(payload.thinkings).map(value => ({ kind: "thinking" as const, text: value })),
          ...strings(payload.texts).map(value => ({ kind: "text" as const, text: value })),
        ],
        unsupported: Array.isArray(payload.unsupported) ? payload.unsupported : [],
        error: nonEmpty(payload.error),
      };
    default:
      return undefined;
  }
}

function tool(event: RunEvent, phase: ToolPhase, payload: RunEventPayloadObject | undefined): NormalizedTool {
  const callId = nonEmpty(payload?.callId);
  const name = nonEmpty(payload?.name);
  const args = payload?.args;
  const result = payload?.result;
  const durationMs = typeof payload?.durationMs === "number" && payload.durationMs >= 0 ? payload.durationMs : undefined;
  return {
    kind: "tool", event, phase,
    ...(callId === undefined ? {} : { callId }),
    ...(name === undefined ? {} : { name }),
    ...(args === undefined ? {} : { args }),
    ...(result === undefined ? {} : { result }),
    isError: payload?.isError === true,
    partial: payload?.partial === true,
    truncated: payload?.truncated === true,
    redacted: payload?.redacted === true,
    ...(durationMs === undefined ? {} : { durationMs }),
  };
}

/** `{"message":"...","code":"..."}`; a payload without a message is shown as-is, and `null` carries no detail. */
function errorMessage(payload: RunEventPayload): string | undefined {
  const message = nonEmpty(payloadObject(payload)?.message);
  if (message !== undefined) return message;
  return payload === null ? undefined : describeRunEventPayload(payload);
}

export function normalizeRunEvent(event: RunEvent): NormalizedRunEvent {
  const payload = payloadObject(event.payload);
  const channel = channelOf(event.kind);
  if (channel) return textEvent(event, channel, payload) ?? { kind: "other", event };
  const phase = toolPhases.get(event.kind);
  if (phase) return tool(event, phase, payload);
  if (event.kind === "status") {
    return {
      kind: "status", event,
      phase: nonEmpty(payload?.phase),
      subtype: text(payload?.subtype),
      willRetry: payload?.willRetry === true,
      aborted: payload?.aborted === true,
      isError: payload?.isError === true,
    };
  }
  if (event.kind === "error") return { kind: "error", event, message: errorMessage(event.payload) };
  // Execution sides that do not map Grok's reasoning chunks record them raw; they are still thinking.
  if (event.kind === "other" && payload?.type === "thought") {
    const chunk = text(payload.data);
    if (chunk !== undefined) return { kind: "delta", event, channel: "thinking", delta: chunk };
  }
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
  redacted: boolean;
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
  state.redacted ||= update.redacted;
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
      const { blocks: final, unsupported, error } = normalized;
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
        step = { kind: "tool", seq: event.seq, observedAt: event.createdAt, isError: false, truncated: false, redacted: false };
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
  phase: "thinking" | "tool" | "typing";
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
  const openTools = new Set<string>();
  let phase: ReconstructedChatStream["phase"] = "thinking";
  const errors: string[] = [];

  for (const normalized of normalizeRunEvents(events)) {
    const { event } = normalized;
    switch (normalized.kind) {
      case "delta":
        if (normalized.channel === "text") trailingText += normalized.delta;
        else trailingThinking += normalized.delta;
        if (normalized.delta) phase = normalized.channel === "text" ? "typing" : "thinking";
        break;
      case "turn_end": {
        const texts = normalized.blocks.filter(block => block.kind === "text" && block.text).map(block => block.text);
        const thinkings = normalized.blocks.filter(block => block.kind === "thinking" && block.text)
          .map(block => block.text);
        // The snapshot supersedes everything streamed in its turn, even a channel it reports as empty.
        if (texts.length > 0) completedTexts.push(texts.join(""));
        if (thinkings.length > 0) completedThinkings.push(thinkings.join("\n"));
        trailingText = "";
        trailingThinking = "";
        phase = texts.length ? "typing" : openTools.size ? "tool" : "thinking";
        if (normalized.error) errors.push(normalized.error);
        break;
      }
      case "block":
        phase = normalized.channel === "text" ? "typing" : "thinking";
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
          card = { id, seq: event.seq, isError: false, truncated: false, redacted: false };
          toolMap.set(id, card);
          tools.push(card);
        }
        applyTool(card, normalized);
        if (card.end || card.isError) openTools.delete(id);
        else openTools.add(id);
        phase = openTools.size ? "tool" : "thinking";
        break;
      }
      case "error":
        errors.push(normalized.message ?? fallbackErrorLabel);
        break;
    }
  }

  const allTexts = trailingText ? [...completedTexts, trailingText] : completedTexts;
  return {
    phase,
    text: joinReplySegments(allTexts),
    completedTexts,
    trailingText,
    thinking: trailingThinking ? [...completedThinkings, trailingThinking] : completedThinkings,
    tools,
    errors,
  };
}
