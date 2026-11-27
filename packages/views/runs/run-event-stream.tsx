import type { RunEvent } from "@baton/core";
import { Badge } from "@baton/ui";
import { useMemo } from "react";
import { t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { IssueTime } from "../issues/issue-display";
import { formatRunDuration } from "./run-display";

type Payload = RunEvent["payload"];
type Block = { kind: "text" | "thinking"; text: string };
type Turn = { kind: "assistant"; seq: number; blocks: Block[] };
type Tool = {
  kind: "tool"; seq: number; name?: string; args?: Payload; result?: Payload;
  start?: string; end?: string; durationMs?: number; isError: boolean; truncated: boolean;
};
type Other = { kind: "other"; event: RunEvent };
type LogEntry = Turn | Tool | Other;

function object(value: Payload | undefined) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : undefined;
}

function assistantBlocks(content: Payload[]) {
  const blocks: Block[] = [];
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

function assembleLog(events: readonly RunEvent[]) {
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
        turn = { kind: "assistant", seq: event.seq, blocks: [] };
        entries.push(turn);
      }
      if (lastDelta?.kind === blockKind) lastDelta.text += update.delta;
      else {
        lastDelta = { kind: blockKind, text: update.delta };
        turn.blocks.push(lastDelta);
      }
      continue;
    }
    lastDelta = undefined;
    if (event.kind === "message" && payload?.type === "message_end") {
      const message = object(payload.message);
      const content = message?.content;
      const { blocks: final, unsupported } = assistantBlocks(Array.isArray(content) ? content : []);
      if (turn && final.length > 0) {
        const replaced = new Set(final.map(block => block.kind));
        turn.blocks = [...turn.blocks.filter(block => !replaced.has(block.kind)), ...final];
      } else if (final.length > 0) {
        entries.push({ kind: "assistant", seq: event.seq, blocks: final });
      }
      if (unsupported.length) {
        entries.push({ kind: "other", event: { ...event, payload: unsupported } });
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
        tool = { kind: "tool", seq: event.seq, isError: false, truncated: false };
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
  return entries;
}

function LogText({ value }: { value: string }) {
  return <pre className="min-w-0 whitespace-pre-wrap wrap-anywhere font-mono text-caption">{value}</pre>;
}

function describePayload(value: Payload) {
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

function ToolCard({ tool }: { tool: Tool }) {
  const duration = tool.durationMs ?? (tool.start && tool.end ? Date.parse(tool.end) - Date.parse(tool.start) : undefined);
  return <details className="min-w-0 rounded-control border border-divider px-3 py-2">
    <summary className="cursor-pointer wrap-anywhere">
      <span className="inline-flex flex-wrap items-center gap-2 align-middle">
        <span className="font-medium">{tool.name || t("runTool")}</span>
        <Badge>{t(tool.isError ? "runToolError" : tool.end ? "runToolCompleted" : "runToolRunning")}</Badge>
        {duration !== undefined && duration >= 0 &&
          <span className="text-caption text-muted">{formatRunDuration(duration)}</span>}
      </span>
    </summary>
    <div className="mt-2 grid gap-3">
      {tool.truncated && <p className="text-caption text-muted">{t("runToolTruncated")}</p>}
      {tool.args !== undefined && <div className="grid gap-1">
        <h3 className="text-caption font-medium">{t("runToolArguments")}</h3>
        <LogText value={describePayload(tool.args)} />
      </div>}
      {tool.result !== undefined && <div className="grid gap-1">
        <h3 className="text-caption font-medium">{t("runToolResult")}</h3>
        <LogText value={describePayload(tool.result)} />
      </div>}
    </div>
  </details>;
}

function runEventKindLabel(kind: string) {
  switch (kind) {
    case "error": return t("runLogError");
    case "status": return tCollab("runEventStatus");
    case "message": return tCollab("runEventMessage");
    case "thinking": return tCollab("runEventThinking");
    case "tool_start":
    case "tool_update":
    case "tool_end":
      return tCollab("runEventTool");
    default:
      return tCollab("runEventOther");
  }
}

function OtherEvent({ event }: { event: RunEvent }) {
  const payload = object(event.payload);
  const status = event.kind === "status" && (
    payload?.type === "agent_end" ? t(payload.willRetry === true ? "runStatusRetrying" : "runStatusAgentEnded") :
      payload?.type === "agent_settled" ? t(payload.aborted === true ? "runStatusAborted" : "runStatusSettled") : undefined
  );
  return <div className="grid gap-1 rounded-control bg-info-surface p-3">
    <div className="flex flex-wrap justify-between gap-2 text-caption text-muted">
      <span className="wrap-anywhere">{status || runEventKindLabel(event.kind)}</span>
      <IssueTime value={event.createdAt} />
    </div>
    {event.kind === "error" && typeof payload?.message === "string"
      ? <p className="whitespace-pre-wrap break-words">{payload.message}</p>
      : !status && event.payload !== null && <LogText value={describePayload(event.payload)} />}
  </div>;
}

export function RunEventStream({ events }: { events: readonly RunEvent[] }) {
  const entries = useMemo(() => assembleLog(events), [events]);
  if (!entries.length) return <p className="text-muted">{t("runLogsEmpty")}</p>;
  return <ol className="grid min-w-0 gap-3">
    {entries.map(entry => entry.kind === "other" ? <li key={`${entry.kind}-${entry.event.kind}-${entry.event.seq}`}><OtherEvent event={entry.event} /></li> :
      <li key={`${entry.kind}-${entry.seq}`} className="min-w-0">
        {entry.kind === "tool" ? <ToolCard tool={entry} /> :
          <div className="grid gap-2">
            {entry.blocks.map((block, index) => block.kind === "thinking"
              ? <details className="rounded-control bg-info-surface px-3 py-2" key={index}>
                <summary className="cursor-pointer text-caption text-muted">{t("runThinking")}</summary>
                <LogText value={block.text} />
              </details>
              : <LogText key={index} value={block.text} />)}
          </div>}
      </li>)}
  </ol>;
}
