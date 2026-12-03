"use client";

import {
  hideChatFollowUpMarker, reconstructChatStream as reconstructRunChatStream, useChatRunEvents,
  type Member, type ReconstructedChatStream, type Run, type RunEvent,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, StatusDot } from "@baton/ui";
import { useMemo, useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { RunLogModal } from "../runs/run-log-modal";
import { ChatElapsedTime, ChatToolSteps } from "./chat-tool-steps";
import { ChatMarkdown } from "./chat-markdown";

/** The live turn, rebuilt by the shared run event normalizer in `@baton/core`. */
export function reconstructChatStream(events: readonly RunEvent[]): ReconstructedChatStream {
  return reconstructRunChatStream(events, { fallbackErrorLabel: t("chatStreamError") });
}

export function ChatStreamTurn({
  chatId,
  activeRun,
  agentLabel,
  agent,
  members,
  membersReady = true,
  membersTruncated = false,
  stopError,
  onOpenRunLog,
}: {
  chatId: string;
  activeRun: Run;
  agentLabel: string;
  agent?: { id: string; avatar: string; isChiefOfStaff: boolean };
  members: readonly Member[];
  membersReady?: boolean;
  membersTruncated?: boolean;
  stopError?: string;
  onOpenRunLog?: () => void;
}) {
  const api = useApi();
  const { id: workspaceId, slug } = useWorkspace();
  const [logOpen, setLogOpen] = useState(false);
  const eventsQuery = useChatRunEvents(api, workspaceId, chatId, activeRun.id, {
    enabled: activeRun.status === "claimed" || activeRun.status === "running",
  });
  const stream = useMemo(
    () => reconstructChatStream(eventsQuery.data?.events ?? []),
    [eventsQuery.data?.events],
  );
  const replyText = hideChatFollowUpMarker(stream.text);
  const currentTool = stream.phase === "tool" ? stream.tools.filter(tool => !tool.end && !tool.isError).at(-1) : undefined;
  const statusLabel = currentTool
    ? t("chatStreamProcessing", { name: currentTool.name || t("chatStreamTool") })
    : t(stream.phase === "typing" && replyText ? "chatStreamRunning" : "chatStreamClaimed");

  return (
    <article className="grid w-full max-w-[96%] min-w-0 gap-3 rounded-2xl rounded-bl-sm border border-action/30 bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Avatar name={agentLabel} kind="agent" size="xs" avatar={agent?.avatar} seed={agent?.id ?? activeRun.agentId} isChiefOfStaff={agent?.isChiefOfStaff} />
          <span className="font-medium text-ink">{agentLabel}</span>
          <Badge tone="info">
            <StatusDot tone="busy" pulse />
            <span role="status">{statusLabel}</span>
          </Badge>
          <ChatElapsedTime since={activeRun.startedAt ?? activeRun.claimedAt ?? activeRun.createdAt} showLabel />
        </div>
        <div className="flex items-center gap-1">
          <Button
            variant="ghost"
            size="sm"
            className="min-h-8 gap-1 px-2.5 py-1 text-caption"
            onClick={() => {
              if (onOpenRunLog) onOpenRunLog();
              else setLogOpen(true);
            }}
          >
            <span aria-hidden="true" className="font-mono text-dense">&gt;_</span>
            <span>{t("runFullLog")}</span>
          </Button>
        </div>
      </div>

      {stopError && <Callout tone="warning" role="alert">{stopError}</Callout>}
      {eventsQuery.isError && <Callout tone="warning" role="alert">{errorMessage(eventsQuery.error)}</Callout>}

      {stream.thinking.length > 0 && (
        <details className="min-w-0 rounded-control bg-info-surface px-3 py-2">
          <summary className="cursor-pointer text-caption text-muted">{t("chatStreamThinking")}</summary>
          <pre className="mt-2 min-w-0 whitespace-pre-wrap wrap-anywhere font-mono text-caption text-ink">
            {stream.thinking.join("\n\n")}
          </pre>
        </details>
      )}

      {stream.tools.length > 0 && (
        <ChatToolSteps tools={stream.tools} />
      )}

      {replyText.length > 0 && (
        <ChatMarkdown
          source={replyText}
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
      {!onOpenRunLog && logOpen && (
        <RunLogModal
          runId={activeRun.id}
          chatId={chatId}
          initialRun={activeRun}
          agentId={activeRun.agentId}
          onClose={() => setLogOpen(false)}
        />
      )}
    </article>
  );
}
