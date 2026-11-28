"use client";

import {
  describeRunEventPayload, reconstructChatStream as reconstructRunChatStream, useChatRunEvents,
  type ChatStreamTool, type Member, type ReconstructedChatStream, type Run, type RunEvent,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, StatusDot } from "@baton/ui";
import { useEffect, useMemo, useState } from "react";
import { errorMessage } from "../error-message";
import { format } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { Markdown } from "../issues/markdown";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { formatRunDuration } from "../runs/run-display";

/** The live turn, rebuilt by the shared run event normalizer in `@baton/core`. */
export function reconstructChatStream(events: readonly RunEvent[]): ReconstructedChatStream {
  return reconstructRunChatStream(events, { fallbackErrorLabel: tChats("chatStreamError") });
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
            <pre className="min-w-0 overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-caption">{describeRunEventPayload(tool.args)}</pre>
          </div>
        )}
        {tool.result !== undefined && (
          <div className="grid gap-1">
            <h4 className="text-caption font-medium text-muted">{tChats("chatStreamToolResult")}</h4>
            <pre className="min-w-0 overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-caption">{describeRunEventPayload(tool.result)}</pre>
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
