"use client";

import {
  chatQueryOptions,
  paths,
  runQueryOptions,
  type Agent,
  type DocComment,
} from "@baton/core";
import { Avatar, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";

type PendingThreadRun = {
  key: string;
  chatId: string | null;
  runId: string | null;
};

export function pendingThreadRuns(
  threadComments: readonly DocComment[],
): PendingThreadRun[] {
  const repliedRunIds = new Set(
    threadComments
      .filter((c) => c.authorType === "agent" && c.runId)
      .map((c) => c.runId!),
  );
  const byKey = new Map<string, PendingThreadRun>();
  for (const comment of threadComments) {
    if (comment.authorType === "agent") continue;
    if (!comment.chatId && !comment.runId) continue;
    if (comment.runId && repliedRunIds.has(comment.runId)) continue;
    const key = comment.chatId ? `chat:${comment.chatId}` : `run:${comment.runId}`;
    byKey.set(key, {
      key,
      chatId: comment.chatId,
      runId: comment.runId,
    });
  }
  return Array.from(byKey.values());
}

export function formatElapsedSeconds(
  startIso: string | null | undefined,
  nowMs: number,
): string {
  const parsed = startIso ? Date.parse(startIso) : Number.NaN;
  const seconds = Number.isNaN(parsed)
    ? 0
    : Math.max(0, Math.floor((nowMs - parsed) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  const rem = seconds % 60;
  return `${minutes}m ${String(rem).padStart(2, "0")}s`;
}

function ThreadRunCard({
  chatId,
  runId,
  slug,
  agents,
}: {
  chatId: string | null;
  runId: string | null;
  slug: string;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const workspace = useWorkspace();

  const chatQuery = useQuery({
    ...chatQueryOptions(api, workspace.id, chatId ?? ""),
    enabled: Boolean(chatId),
    retry: false,
  });
  const runQuery = useQuery({
    ...runQueryOptions(api, workspace.id, runId ?? ""),
    enabled: !chatId && Boolean(runId),
    retry: false,
  });

  const activeRun = chatId
    ? chatQuery.data?.activeRun ?? null
    : runQuery.data ?? null;
  const isActive =
    activeRun !== null &&
    (activeRun.status === "queued" ||
      activeRun.status === "claimed" ||
      activeRun.status === "running");

  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (!isActive) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [isActive]);

  if (!isActive || !activeRun) return null;

  const agentId = activeRun.agentId || chatQuery.data?.chat.agentId || "";
  const agent = agents?.find((item) => item.id === agentId);
  const displayName = agent?.name ?? agentId;
  const statusLabel =
    activeRun.status === "running"
      ? t("docThreadAgentRunning")
      : t("docThreadAgentStarting");
  const elapsed = formatElapsedSeconds(
    activeRun.startedAt ?? activeRun.createdAt,
    nowMs,
  );
  const logsHref = chatId
    ? paths.chat(slug, chatId, { runId: activeRun.id })
    : paths.run(slug, activeRun.id);

  return (
    <div
      role="status"
      aria-live="polite"
      data-thread-run-status={activeRun.status}
      className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-info-surface/45 px-2.5 py-2 text-caption"
    >
      <div className="flex min-w-0 items-center gap-2">
        <Avatar
          kind="agent"
          name={displayName}
          avatar={agent?.avatar}
          seed={agentId}
          size="xs"
        />
        <span className="truncate font-medium text-ink">{displayName}</span>
        <span className="inline-flex items-center gap-1 text-dense text-info-ink">
          <StatusDot tone="busy" pulse />
          <span>{statusLabel}</span>
          <span className="font-mono tabular-nums text-muted">{elapsed}</span>
        </span>
      </div>
      <NavigationLink
        href={logsHref}
        className="text-dense font-medium text-info-ink no-underline! hover:underline!"
      >
        {t("docThreadViewRunLogs")}
      </NavigationLink>
    </div>
  );
}

export function DocThreadRunStatus({
  threadComments,
  slug,
  agents,
}: {
  threadComments: readonly DocComment[];
  slug: string;
  agents?: readonly Agent[];
}) {
  const pending = pendingThreadRuns(threadComments);
  if (pending.length === 0) return null;
  return (
    <div className="grid gap-1.5">
      {pending.map((item) => (
        <ThreadRunCard
          key={item.key}
          chatId={item.chatId}
          runId={item.runId}
          slug={slug}
          agents={agents}
        />
      ))}
    </div>
  );
}
