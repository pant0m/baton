"use client";

import { useChatRunEvents, type Member, type Run, type RunEvent } from "@baton/core";
import { Avatar, Badge, Button, Callout, StatusDot } from "@baton/ui";
import { useEffect, useMemo, useState } from "react";
import { errorMessage } from "../error-message";
import { format } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { Markdown } from "../issues/markdown";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { formatRunDuration } from "../runs/run-display";

type Payload = RunEvent["payload"];

export interface ChatStreamTool {
  id: string;
  seq: number;
  name?: string;
  args?: Payload;
  result?: Payload;
  start?: string;
  end?: string;
  durationMs?: number;
  isError: boolean;
  truncated: boolean;
}

export interface ReconstructedChatStream {
  text: string;
  thinking: string[];
  tools: ChatStreamTool[];
  errors: string[];
}

function asObject(value: Payload | undefined): Record<string, Payload> | undefined {
  return value && typeof value === "object" && !Array.isArray(value)
    ? value as Record<string, Payload>
    : undefined;
}

function describePayload(value: Payload): string {
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

function extractMessageEndBlocks(payload: Record<string, Payload>): {
  texts: string[];
  thinkings: string[];
  errorMessage?: string;
  hasContentArray: boolean;
} {
  const message = asObject(payload.message);
  const content = message?.content;
  const errorMessage = typeof message?.errorMessage === "string" && message.errorMessage
    ? message.errorMessage
    : undefined;
  const texts: string[] = [];
  const thinkings: string[] = [];
  if (Array.isArray(content)) {
    for (const item of content) {
      const block = asObject(item);
      if (block?.type === "text" && typeof block.text === "string" && block.text.length > 0) {
        texts.push(block.text);
      } else if (block?.type === "thinking" && typeof block.thinking === "string" && block.thinking.length > 0) {
        thinkings.push(block.thinking);
      }
    }
    return { texts, thinkings, errorMessage, hasContentArray: true };
  }
  if (typeof payload.text === "string" && payload.text.length > 0) {
    texts.push(payload.text);
  }
  return { texts, thinkings, errorMessage, hasContentArray: false };
}

// Reconstructs live assistant text strictly from finalized message_end snapshots plus
// trailing text_delta chunks emitted after the last message_end so deltas never double-render.
export function reconstructChatStream(events: readonly RunEvent[]): ReconstructedChatStream {
  const ordered = [...events].sort((left, right) => left.seq - right.seq);
  const completedTexts: string[] = [];
  const completedThinkings: string[] = [];
  let trailingText = "";
  let trailingThinking = "";
  const toolMap = new Map<string, ChatStreamTool>();
  const tools: ChatStreamTool[] = [];
  const errors: string[] = [];

  for (const event of ordered) {
    const payload = asObject(event.payload);
    const update = asObject(payload?.assistantMessageEvent);

    if (event.kind === "message" && payload?.type === "message_update" && update?.type === "text_delta" && typeof update.delta === "string") {
      trailingText += update.delta;
      continue;
    }
    if (event.kind === "text_delta" && payload) {
      const chunk = typeof payload.delta === "string" ? payload.delta : typeof payload.text === "string" ? payload.text : undefined;
      if (chunk !== undefined) {
        trailingText += chunk;
        continue;
      }
    }

    if (event.kind === "thinking" && payload?.type === "message_update" && update?.type === "thinking_delta" && typeof update.delta === "string") {
      trailingThinking += update.delta;
      continue;
    }
    if (event.kind === "thinking_delta" && payload) {
      const chunk = typeof payload.delta === "string"
        ? payload.delta
        : typeof payload.thinking === "string"
          ? payload.thinking
          : typeof payload.text === "string"
            ? payload.text
            : undefined;
      if (chunk !== undefined) {
        trailingThinking += chunk;
        continue;
      }
    }

    if ((event.kind === "message" && payload?.type === "message_end") || event.kind === "message_end") {
      if (payload) {
        const { texts, thinkings, errorMessage, hasContentArray } = extractMessageEndBlocks(payload);
        if (texts.length > 0) {
          completedTexts.push(texts.join(""));
          trailingText = "";
        } else if (hasContentArray) {
          trailingText = "";
        }
        if (thinkings.length > 0) {
          completedThinkings.push(thinkings.join("\n"));
          trailingThinking = "";
        } else if (hasContentArray) {
          trailingThinking = "";
        }
        if (errorMessage) {
          errors.push(errorMessage);
        }
      }
      continue;
    }

    if (event.kind === "message" && typeof payload?.text === "string" && payload.text.length > 0) {
      completedTexts.push(payload.text);
      trailingText = "";
      continue;
    }
    if (event.kind === "thinking" && typeof payload?.text === "string" && payload.text.length > 0) {
      completedThinkings.push(payload.text);
      trailingThinking = "";
      continue;
    }

    if (event.kind === "tool_start" || event.kind === "tool_update" || event.kind === "tool_end") {
      const rawCallId = payload?.toolCallId ?? payload?.id ?? payload?.tool_use_id;
      const callId = typeof rawCallId === "string" && rawCallId
        ? rawCallId
        : `tool-${event.seq}`;
      let tool = toolMap.get(callId);
      if (!tool) {
        tool = { id: callId, seq: event.seq, isError: false, truncated: false };
        toolMap.set(callId, tool);
        tools.push(tool);
      }
      if (payload) {
        const rawName = payload.toolName ?? payload.name;
        if (typeof rawName === "string" && rawName && (!tool.end || tool.name === undefined)) {
          tool.name = rawName;
        }
        const rawArgs = payload.args !== undefined ? payload.args : payload.input;
        if (rawArgs !== undefined && (!tool.end || tool.args === undefined)) {
          tool.args = rawArgs;
        }
        if (event.kind === "tool_start") {
          tool.start ??= event.createdAt;
        }
        if (event.kind === "tool_end" && !tool.end) {
          tool.end = event.createdAt;
          tool.result = payload.result !== undefined ? payload.result : payload.output;
          tool.isError = payload.isError === true || payload.is_error === true;
          if (typeof payload.durationMs === "number" && payload.durationMs >= 0) {
            tool.durationMs = payload.durationMs;
          }
        }
        const result = asObject(tool.result);
        const details = asObject(result?.details);
        tool.truncated ||= payload.truncated === true
          || result?.truncated === true
          || details?.truncated === true
          || asObject(payload.truncation)?.truncated === true
          || asObject(details?.truncation)?.truncated === true;
      }
      continue;
    }

    if (event.kind === "error") {
      if (typeof event.payload === "string" && event.payload) {
        errors.push(event.payload);
      } else if (typeof payload?.message === "string" && payload.message) {
        errors.push(payload.message);
      } else if (event.payload !== null) {
        errors.push(describePayload(event.payload));
      } else {
        errors.push(tChats("chatStreamError"));
      }
    }
  }

  const allTexts = trailingText.length > 0 ? [...completedTexts, trailingText] : completedTexts;
  const allThinkings = trailingThinking.length > 0 ? [...completedThinkings, trailingThinking] : completedThinkings;

  return {
    text: allTexts.join("\n\n"),
    thinking: allThinkings,
    tools,
    errors,
  };
}

function StreamToolCard({ tool }: { tool: ChatStreamTool }) {
  const duration = tool.durationMs ?? (tool.start && tool.end ? Date.parse(tool.end) - Date.parse(tool.start) : undefined);
  return (
    <details className="min-w-0 rounded-control border border-divider bg-canvas px-3 py-2">
      <summary className="cursor-pointer wrap-anywhere">
        <span className="inline-flex flex-wrap items-center gap-2 align-middle text-caption">
          <span className="font-medium text-ink">{tool.name || tChats("chatStreamTool")}</span>
          <Badge tone={tool.isError ? "danger" : tool.end ? "success" : "info"}>
            {!tool.end && !tool.isError && <StatusDot tone="busy" pulse />}
            {tChats(tool.isError ? "chatStreamToolError" : tool.end ? "chatStreamToolCompleted" : "chatStreamToolRunning")}
          </Badge>
          {duration !== undefined && duration >= 0 && (
            <span className="text-muted tabular-nums">{formatRunDuration(duration)}</span>
          )}
        </span>
      </summary>
      <div className="mt-2 grid gap-2">
        {tool.truncated && <p className="text-caption text-muted">{tChats("chatStreamToolTruncated")}</p>}
        {tool.args !== undefined && (
          <div className="grid gap-1">
            <h4 className="text-caption font-medium text-muted">{tChats("chatStreamToolArgs")}</h4>
            <pre className="min-w-0 overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-caption">{describePayload(tool.args)}</pre>
          </div>
        )}
        {tool.result !== undefined && (
          <div className="grid gap-1">
            <h4 className="text-caption font-medium text-muted">{tChats("chatStreamToolResult")}</h4>
            <pre className="min-w-0 overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-caption">{describePayload(tool.result)}</pre>
          </div>
        )}
      </div>
    </details>
  );
}

function ElapsedTime({ since }: { since: string }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, []);
  const seconds = Math.max(0, Math.floor((now - Date.parse(since)) / 1_000));
  // The turn is a live region; a ticking clock inside it must not be announced every second.
  return (
    <span aria-live="off" className="text-caption text-muted tabular-nums">
      {format(tChats("chatTurnElapsed"), { duration: formatRunDuration(seconds * 1_000) })}
    </span>
  );
}

export function ChatStreamTurn({
  chatId,
  activeRun,
  agentLabel,
  members,
  membersReady = true,
  membersTruncated = false,
  stopping,
  stopError,
  onStop,
}: {
  chatId: string;
  activeRun: Run;
  agentLabel: string;
  members: readonly Member[];
  membersReady?: boolean;
  membersTruncated?: boolean;
  stopping: boolean;
  stopError?: string;
  onStop: () => void;
}) {
  const api = useApi();
  const { id: workspaceId, slug } = useWorkspace();
  const eventsQuery = useChatRunEvents(api, workspaceId, chatId, activeRun.id, {
    enabled: activeRun.status === "claimed" || activeRun.status === "running",
  });
  const stream = useMemo(
    () => reconstructChatStream(eventsQuery.data?.events ?? []),
    [eventsQuery.data?.events],
  );
  const statusLabel = activeRun.status === "running"
    ? tChats("chatStreamRunning")
    : tChats("chatStreamClaimed");

  return (
    <article aria-live="polite" className="grid w-full max-w-[96%] min-w-0 gap-3 rounded-2xl rounded-bl-sm border border-action/30 bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Avatar name={agentLabel} kind="agent" size="xs" />
          <span className="font-medium text-ink">{agentLabel}</span>
          <Badge tone="info">
            <StatusDot tone="busy" pulse />
            {statusLabel}
          </Badge>
          <ElapsedTime since={activeRun.startedAt ?? activeRun.claimedAt ?? activeRun.createdAt} />
        </div>
        <Button variant="ghost" className="min-h-8 px-2.5 py-1 text-caption" loading={stopping} onClick={onStop}>
          {tChats("chatStop")}
        </Button>
      </div>

      {stopError && <Callout tone="warning" role="alert">{stopError}</Callout>}
      {eventsQuery.isError && <Callout tone="warning" role="alert">{errorMessage(eventsQuery.error)}</Callout>}

      {stream.thinking.length > 0 && (
        <details className="min-w-0 rounded-control bg-info-surface px-3 py-2">
          <summary className="cursor-pointer text-caption text-muted">{tChats("chatStreamThinking")}</summary>
          <pre className="mt-2 min-w-0 whitespace-pre-wrap wrap-anywhere font-mono text-caption text-ink">
            {stream.thinking.join("\n\n")}
          </pre>
        </details>
      )}

      {stream.tools.length > 0 && (
        <div className="grid min-w-0 gap-2">
          {stream.tools.map(tool => <StreamToolCard key={tool.id} tool={tool} />)}
        </div>
      )}

      {stream.text.length > 0 && (
        <Markdown
          source={stream.text}
          slug={slug}
          members={members}
          membersReady={membersReady}
          membersTruncated={membersTruncated}
        />
      )}

      {stream.errors.length > 0 && (
        <div className="grid gap-2">
          {stream.errors.map((message, index) => (
            <Callout key={index} tone="warning" role="alert">{message}</Callout>
          ))}
        </div>
      )}
    </article>
  );
}
