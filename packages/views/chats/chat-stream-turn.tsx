"use client";

import {
  reconstructChatStream as reconstructRunChatStream, useChatRunEvents,
  type Member, type ReconstructedChatStream, type Run, type RunEvent,
} from "@baton/core";
import { Button, Callout, hoverRevealClassName } from "@baton/ui";
import { useMemo, useState } from "react";
import { errorMessage } from "../shared/error-message";
import { CLILogo } from "../shared/cli-logo";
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

/**
 * A reply that is still running, laid out like the finished reply it turns into: the steps, then the text, then
 * one status line where the finished reply's meta line will sit, so the text does not move when the turn ends.
 */
export function ChatStreamTurn({
  chatId,
  activeRun,
  cli,
  members,
  membersReady = true,
  membersTruncated = false,
  stopError,
  onOpenRunLog,
}: {
  chatId: string;
  activeRun: Run;
  /** The CLI kind of the runtime running the reply; unknown kinds show the generic mark. */
  cli?: string;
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
  const currentTool = stream.phase === "tool" ? stream.tools.filter(tool => !tool.end && !tool.isError).at(-1) : undefined;
  // Until the CLI sends its first event there is no thinking to report, only a process starting.
  const started = (eventsQuery.data?.events.length ?? 0) > 0;
  const statusLabel = currentTool
    ? t("chatStreamProcessing", { name: currentTool.name || t("chatStreamTool") })
    : t(!started ? "chatStreamStarting" : stream.phase === "typing" && stream.text ? "chatStreamRunning" : "chatStreamClaimed");

  return (
    <article className="group grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1.5 py-1 text-ink">
      {stream.thinking.length > 0 && (
        <details className="min-w-0">
          <summary className="w-fit cursor-pointer rounded-control text-caption text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-action">
            {t("chatStreamThinking")}
          </summary>
          <p className="mt-1.5 min-w-0 whitespace-pre-wrap wrap-anywhere border-s-2 border-divider ps-3 text-caption text-muted">
            {stream.thinking.join("\n\n")}
          </p>
        </details>
      )}

      {stream.tools.length > 0 && (
        <ChatToolSteps tools={stream.tools} />
      )}

      {stream.text.length > 0 && (
        <ChatMarkdown
          source={stream.text}
          slug={slug}
          members={members}
          membersReady={membersReady}
          membersTruncated={membersTruncated}
        />
      )}

      {stopError && <Callout tone="warning" role="alert">{stopError}</Callout>}
      {eventsQuery.isError && <Callout tone="warning" role="alert">{errorMessage(eventsQuery.error)}</Callout>}
      {stream.errors.map((message, index) => (
        <Callout key={index} tone="warning" role="alert">{message}</Callout>
      ))}

      <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
        <CLILogo cli={cli ?? ""} size="sm" className="motion-safe:animate-pulse" />
        <span role="status">{statusLabel}</span>
        <span aria-hidden="true">·</span>
        <ChatElapsedTime since={activeRun.startedAt ?? activeRun.claimedAt ?? activeRun.createdAt} />
        <Button
          variant="ghost"
          size="sm"
          className={hoverRevealClassName}
          onClick={() => {
            if (onOpenRunLog) onOpenRunLog();
            else setLogOpen(true);
          }}
        >
          {t("runFullLog")}
        </Button>
      </div>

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
