"use client";

import { useCreateChatWakeupMutation, useDeleteWakeupMutation, useUpdateWakeupMutation, type Agent, type Member, type Wakeup } from "@baton/core";
import { ArrowDownIcon, Badge, Button, Callout, PlusIcon } from "@baton/ui";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import {
  plusThirtyMinutesIso, WakeupItemCard,
} from "../shared/wakeup-item-card";
import { WakeupForm } from "../shared/wakeup-form";
import { wakeupDescription } from "../shared/wakeup-description";
import { chatErrorMessage } from "./chat-composer";
import { chatColumnClass } from "./chat-column";
import { chatWakeupReported, ChatWakeupStatus, ChatWakeupTime } from "./chat-wakeup-status";

export function ChatWaitingBar({ chatId, archived, compact, scheduling, setScheduling, agents, members, wakeups = [], reportedRunIds, queryError }: {
  chatId: string;
  compact: boolean;
  agents?: readonly Agent[];
  members: readonly Member[];
  archived: boolean;
  scheduling: boolean;
  setScheduling: (open: boolean) => void;
  wakeups?: Wakeup[];
  reportedRunIds: ReadonlySet<string>;
  queryError: Error | null;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createWakeup = useCreateChatWakeupMutation(api, workspace.id);
  const updateWakeup = useUpdateWakeupMutation(api, workspace.id);
  const deleteWakeup = useDeleteWakeupMutation(api, workspace.id);

  const [open, setOpen] = useState(false);
  const supported = typeof (api as { createChatWakeup?: unknown }).createChatWakeup === "function";
  const pendingWakeups = wakeups.filter(w => w.status === "pending");
  const nextPending = pendingWakeups.sort((a, b) => Date.parse(a.fireAt) - Date.parse(b.fireAt))[0];
  const latestReported = wakeups.filter(wakeup => chatWakeupReported(wakeup, reportedRunIds))
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))[0];
  const current = nextPending ?? latestReported;
  const panelId = useId();
  const expanded = open || scheduling;
  // The interval editor shows its own save errors next to its input.
  const updateError = updateWakeup.variables?.input.intervalMinutes === undefined ? updateWakeup.error : null;
  const mutationBusy = createWakeup.isPending || updateWakeup.isPending || deleteWakeup.isPending;

  if (!wakeups.length && !queryError && (!scheduling || archived || !supported)) return null;

  return (
    <div
      role="region"
      aria-label={t("chatWakeupsBannerLabel")}
      data-chat-wakeups={chatId}
      className="shrink-0 border-b border-divider/80 bg-surface-subtle/40 py-1.5 text-caption"
    >
      <div className={`${chatColumnClass(compact)} flex flex-wrap items-center justify-between gap-2`}>
        {wakeups.length > 0 && (
          <Button variant="ghost" size="sm" className="h-auto min-h-6 min-w-0 max-w-full justify-start flex-wrap gap-x-2 gap-y-1 whitespace-normal px-2 py-1 text-start text-caption"
            aria-expanded={expanded} aria-controls={expanded ? panelId : undefined}
            onClick={() => {
              if (expanded) setScheduling(false);
              setOpen(!expanded);
            }}
          >
            <span className="min-w-0 wrap-anywhere">{current
              ? current.summary || wakeupDescription(current)
              : t("chatWakeupsBannerLabel")}</span>
            {current && <ChatWakeupStatus wakeup={current} reported={current === latestReported} />}
            {nextPending && <ChatWakeupTime wakeup={nextPending} />}
            {pendingWakeups.length > 1 && <Badge tone="info">{t("wakeupPendingSummary", { count: pendingWakeups.length })}</Badge>}
            <span className={expanded ? "rotate-180" : undefined}><ArrowDownIcon /></span>
          </Button>
        )}
        <div className="flex items-center gap-1.5">
          {!archived && supported && (
            <Button
              variant="ghost"
              size="sm"
              className="min-h-6 gap-1 px-2 text-dense"
              onClick={() => {
                setOpen(true);
                setScheduling(!scheduling);
              }}
            >
              <span aria-hidden="true" className="[&_svg]:size-3"><PlusIcon /></span>
              <span>{t("wakeupScheduleButton")}</span>
            </Button>
          )}
        </div>
      </div>

      {queryError && <div className={chatColumnClass(compact)}><Callout tone="warning" role="alert">{chatErrorMessage(queryError)}</Callout></div>}
      {expanded && (
        <div id={panelId} className={`${chatColumnClass(compact)} mt-2 grid max-h-[40dvh] gap-2.5 overflow-y-auto pb-1.5`}>
          {scheduling && !archived && supported && (
            <WakeupForm agents={agents} members={members} busy={createWakeup.isPending}
              onCreate={input => createWakeup.mutateAsync({ chatId, input })}
              onClose={() => { setScheduling(false); setOpen(true); }} />
          )}

          {wakeups.length > 0 ? (
            <ul className="grid gap-2">
              {wakeups.map(wakeup => (
                <WakeupItemCard
                  key={wakeup.id}
                  wakeup={wakeup}
                  slug={workspace.slug}
                  busy={mutationBusy}
                  onRetry={() => updateWakeup.mutate({ id: wakeup.id, chatId, input: { status: "pending" } })}
                  onReschedule30m={() => {
                    updateWakeup.mutate({
                      id: wakeup.id,
                      chatId,
                      input: { fireAt: plusThirtyMinutesIso(wakeup.fireAt) },
                    });
                  }}
                  onUpdate={async input => {
                    await updateWakeup.mutateAsync({ id: wakeup.id, chatId, input });
                  }}
                  onCancel={() => {
                    updateWakeup.mutate({
                      id: wakeup.id,
                      chatId,
                      input: { status: "cancelled" },
                    });
                  }}
                  onDelete={() => {
                    deleteWakeup.mutate({ id: wakeup.id, chatId });
                  }}
                />
              ))}
            </ul>
          ) : (
            !scheduling && <p className="text-caption text-muted">{t("wakeupEmpty")}</p>
          )}

          {(updateError || deleteWakeup.isError) && (
            <Callout tone="warning" role="alert">
              {chatErrorMessage(updateError ?? deleteWakeup.error)}
            </Callout>
          )}
        </div>
      )}
    </div>
  );
}
