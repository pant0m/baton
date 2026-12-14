"use client";

import type { ChatMessage, ChatQueuedAction, Run, Wakeup } from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useId, useState } from "react";
import { t } from "../i18n";
import { chatColumnClass } from "./chat-column";
import { parseMentionText } from "../shared/mention-text";
import { wakeupDescription } from "../shared/wakeup-description";

export function ChatQueuedMessages({
  runs, messages, wakeups, activeRunId, compact, stoppingRunId, queueError, activeStopError, onStop, onEdit,
}: {
  runs: readonly Run[];
  messages: readonly ChatMessage[];
  wakeups?: readonly Wakeup[];
  activeRunId?: string;
  compact: boolean;
  stoppingRunId?: string;
  queueError?: string;
  activeStopError?: string;
  onStop: (runId: string, queuedAction?: ChatQueuedAction) => Promise<boolean>;
  onEdit: () => void;
}) {
  const labelId = useId();
  const [confirmation, setConfirmation] = useState<{ headId: string; activeId: string }>();
  const headId = runs[0]?.id;
  const confirmedTarget = confirmation?.headId === headId && confirmation?.activeId === activeRunId
    ? confirmation
    : undefined;

  if (!runs.length && !queueError) return null;

  const isStopping = stoppingRunId !== undefined;
  const userMessages = new Map(messages.filter(message => message.role === "user").map(message => [message.runId, message]));

  async function edit(runId: string) {
    if (await onStop(runId, "edit")) onEdit();
  }

  async function sendNow(runId: string) {
    if (await onStop(runId)) setConfirmation(undefined);
  }

  return (
    <section
      aria-labelledby={runs.length ? labelId : undefined}
      aria-busy={isStopping || undefined}
      className={`${chatColumnClass(compact)} grid gap-1 pt-2`}
    >
      {runs.length > 0 && (
        <>
          <p id={labelId} className="text-caption font-medium text-muted">{t("chatQueuedCount", { count: runs.length })}</p>
          <ol role="list" className="max-h-32 divide-y divide-divider overflow-y-auto rounded-control border border-divider bg-surface-subtle">
            {runs.map(run => {
              const message = userMessages.get(run.id);
              const isWakeup = run.triggerKind === "wakeup" || Boolean(message?.wakeupId);
              const isAutopilot = !isWakeup && (run.triggerKind === "autopilot" || message?.authorType === "autopilot");
              const wakeup = isWakeup ? wakeups?.find(item => item.id === message?.wakeupId || item.firedRunId === run.id) : undefined;
              const preview = isWakeup
                ? (wakeup
                  ? [wakeupDescription(wakeup), parseMentionText(wakeup.prompt).text.replace(/\s+/gu, " ").trim()].filter(Boolean).join(" · ")
                  : t("wakeupDescriptionCondition"))
                : message && (parseMentionText(message.body).text.replace(/\s+/gu, " ").trim()
                  || message.attachments.map(file => file.filename).join(t("listSeparator")));
              return (
                <li key={run.id} className="flex min-w-0 flex-wrap items-center gap-x-2 px-2 py-0.5">
                  {isWakeup && <Badge tone="info">{t("chatQueuedWakeup")}</Badge>}
                  {isAutopilot && <Badge tone="info">{t("chatQueuedAutopilot")}</Badge>}
                  {run.waitReason === "runtime_offline" && <Badge tone="warning">{t("runWaitRuntimeOffline")}</Badge>}
                  <span className="min-w-0 flex-1 truncate text-caption text-ink" title={preview}>{preview || (!isWakeup && t("chatQueuedMessage"))}</span>
                  <div className="ml-auto flex flex-wrap items-center">
                    {!isWakeup && !isAutopilot && (
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={t("chatQueuedEditLabel")}
                        disabled={isStopping}
                        onClick={() => void edit(run.id)}
                      >
                        {t("edit")}
                      </Button>
                    )}
                    <Button
                      size="sm"
                      variant="ghost"
                      aria-label={t("chatQueuedDeleteLabel")}
                      disabled={isStopping}
                      onClick={() => void onStop(run.id, "delete")}
                    >
                      {t("delete")}
                    </Button>
                    {run.id === headId && activeRunId && (
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={isStopping}
                        onClick={() => setConfirmation({ headId, activeId: activeRunId })}
                      >
                        {t("chatQueuedSendNow")}
                      </Button>
                    )}
                  </div>
                </li>
              );
            })}
          </ol>
        </>
      )}
      {queueError && <Callout tone="warning" role="alert">{queueError}</Callout>}
      {confirmedTarget && (
        <ConfirmDialog
          title={t("chatQueuedSendNowTitle")}
          confirmLabel={t("chatQueuedSendNow")}
          cancelLabel={t("cancel")}
          pending={isStopping}
          error={activeStopError}
          onClose={() => setConfirmation(undefined)}
          onConfirm={() => void sendNow(confirmedTarget.activeId)}
        >
          <p className="text-muted">{t("chatQueuedSendNowWarning")}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
