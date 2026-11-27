import type { RunEvent } from "@baton/core";

export type Payload = RunEvent["payload"];
type BlockContent = { kind: "text" | "thinking"; text: string };
type Block = BlockContent & { seq: number; key: string; start: string; end: string };
type Turn = { kind: "assistant"; blocks: Block[] };
type Tool = {
  kind: "tool"; seq: number; observedAt: string; name?: string; args?: Payload; result?: Payload;
  start?: string; end?: string; durationMs?: number; isError: boolean; truncated: boolean;
};
type Other = { kind: "other"; event: RunEvent };
export type LogStep = Block | Tool | Other;
type LogEntry = Turn | Tool | Other;

export function object(value: Payload | undefined) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : undefined;
}

function assistantBlocks(content: Payload[]) {
  const blocks: BlockContent[] = [];
  const unsupported: Payload[] = [];
  for (const value of content) {
    const block = object(value);
    if (block?.type === "text" && typeof block.text === "string") {
      blocks.push({ kind: "text", text: block.text });
    } else if (block?.type === "thinking" && typeof block.thinking === "string") {
      blocks.push({ kind: "thinking", text: block.thinking });
    } else {
      unsupported.push(value);
    }
  }
  return { blocks, unsupported };
}

export function assembleLog(events: readonly RunEvent[]) {
  const entries: LogEntry[] = [];
  const tools = new Map<string, Tool>();
  let turn: Turn | undefined;
  let lastDelta: Block | undefined;
  for (const event of events) {
    const payload = object(event.payload);
    const update = object(payload?.assistantMessageEvent);
    const blockKind = payload?.type === "message_update" && (
      event.kind === "message" && update?.type === "text_delta" ? "text" :
        event.kind === "thinking" && update?.type === "thinking_delta" ? "thinking" : undefined
    );
    if (blockKind && typeof update?.delta === "string") {
      if (!turn) {
        turn = { kind: "assistant", blocks: [] };
        entries.push(turn);
      }
      if (lastDelta?.kind === blockKind) {
        lastDelta.text += update.delta;
        lastDelta.end = event.createdAt;
      } else {
        lastDelta = {
          kind: blockKind, text: update.delta, seq: event.seq, key: `block-${event.seq}`,
          start: event.createdAt, end: event.createdAt,
        };
        turn.blocks.push(lastDelta);
      }
      continue;
    }
    lastDelta = undefined;
    if (event.kind === "message" && payload?.type === "message_end") {
      const message = object(payload.message);
      const content = message?.content;
      const { blocks: final, unsupported } = assistantBlocks(Array.isArray(content) ? content : []);
      if (final.length > 0) {
        if (!turn) {
          turn = { kind: "assistant", blocks: [] };
          entries.push(turn);
        }
        const streamed = {
          text: turn.blocks.filter(block => block.kind === "text"),
          thinking: turn.blocks.filter(block => block.kind === "thinking"),
        };
        const replaced = new Set(final.map(block => block.kind));
        turn.blocks = [
          ...turn.blocks.filter(block => !replaced.has(block.kind)),
          ...final.map((block, index) => {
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
      const error = message?.errorMessage;
      if (typeof error === "string" && error) {
        entries.push({ kind: "other", event: { ...event, kind: "error", payload: error } });
      }
      if (final.length > 0 || typeof error === "string" || Array.isArray(content)) continue;
    }
    if (event.kind === "status") turn = undefined;
    const callId = payload?.toolCallId;
    if ((event.kind === "tool_start" || event.kind === "tool_update" || event.kind === "tool_end") &&
        payload && typeof callId === "string" && callId) {
      let tool = tools.get(callId);
      if (!tool) {
        tool = { kind: "tool", seq: event.seq, observedAt: event.createdAt, isError: false, truncated: false };
        tools.set(callId, tool);
        entries.push(tool);
      }
      if (typeof payload.toolName === "string" && (!tool.end || tool.name === undefined)) tool.name = payload.toolName;
      if (payload.args !== undefined && (!tool.end || tool.args === undefined)) tool.args = payload.args;
      if (event.kind === "tool_start") tool.start ??= event.createdAt;
      if (event.kind === "tool_end" && !tool.end) {
        tool.end = event.createdAt;
        tool.result = payload.result;
        tool.isError = payload.isError === true;
        if (typeof payload.durationMs === "number" && payload.durationMs >= 0) tool.durationMs = payload.durationMs;
      }
      const result = object(payload.result);
      const details = object(result?.details);
      tool.truncated ||= payload.truncated === true || result?.truncated === true || details?.truncated === true ||
        object(payload.truncation)?.truncated === true || object(details?.truncation)?.truncated === true;
      continue;
    }
    entries.push({ kind: "other", event });
  }
  return entries.flatMap<LogStep>(entry => entry.kind === "assistant" ? entry.blocks : [entry])
    .sort((left, right) => stepSequence(left) - stepSequence(right));
}

function stepSequence(step: LogStep) {
  return step.kind === "other" ? step.event.seq : step.seq;
}
