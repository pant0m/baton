"use client";

import { useCreateChatWakeupMutation, useDeleteWakeupMutation, useUpdateWakeupMutation, type Wakeup } from "@baton/core";
import { ArrowDownIcon, Badge, Button, Callout, Field, Input, PlusIcon, Textarea } from "@baton/ui";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import {
  plusThirtyMinutesIso, WAKEUP_PRESETS, WakeupItemCard, type WakeupPreset,
} from "../shared/wakeup-item-card";
import { wakeupDescription } from "../shared/wakeup-description";
import { chatErrorMessage } from "./chat-composer";
import { chatWakeupReported, ChatWakeupStatus, ChatWakeupTime } from "./chat-wakeup-status";

export function ChatWaitingBar({ chatId, archived, scheduling, setScheduling, wakeups = [], reportedRunIds, queryError }: {
  chatId: string;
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
  const [preset, setPreset] = useState<WakeupPreset>("30m");
  const [customTime, setCustomTime] = useState("");
  const [prompt, setPrompt] = useState("");
  const [formError, setFormError] = useState<string>();

  const supported = typeof (api as { createChatWakeup?: unknown }).createChatWakeup === "function";
  const pendingWakeups = wakeups.filter(w => w.status === "pending");
  const nextPending = pendingWakeups.sort((a, b) => Date.parse(a.fireAt) - Date.parse(b.fireAt))[0];
  const latestReported = wakeups.filter(wakeup => chatWakeupReported(wakeup, reportedRunIds))
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))[0];
  const current = nextPending ?? latestReported;
  const panelId = useId();
  const expanded = open || scheduling;
  const mutationBusy = createWakeup.isPending || updateWakeup.isPending || deleteWakeup.isPending;

  if (!wakeups.length && !queryError && (!scheduling || archived || !supported)) return null;

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    const trimmed = prompt.trim();
    if (!trimmed) {
      setFormError(t("wakeupPromptRequired"));
      return;
    }
    const chosen = WAKEUP_PRESETS.find(item => item.value === preset);
    let fireAt: string | undefined;
    let delayMinutes: number | undefined = chosen?.minutes;
    if (preset === "custom") {
      const parsedMs = Date.parse(customTime);
      if (!Number.isFinite(parsedMs)) {
        setFormError(t("wakeupTimeRequired"));
        return;
      }
      fireAt = new Date(parsedMs).toISOString();
      delayMinutes = undefined;
    }
    setFormError(undefined);
    try {
      await createWakeup.mutateAsync({
        chatId,
        input: {
          prompt: trimmed,
          ...(fireAt !== undefined ? { fireAt } : {}),
          ...(delayMinutes !== undefined ? { delayMinutes } : {}),
        },
      });
      setPrompt("");
      setCustomTime("");
      setScheduling(false);
      setOpen(true);
    } catch (cause) {
      setFormError(chatErrorMessage(cause));
    }
  }

  return (
    <div
      role="region"
      aria-label={t("chatWakeupsBannerLabel")}
      data-chat-wakeups={chatId}
      className="shrink-0 border-b border-divider/80 bg-surface-subtle/40 px-4 py-1.5 text-caption"
    >
      <div className="mx-auto flex max-w-3xl flex-wrap items-center justify-between gap-2">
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
                setFormError(undefined);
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

      {queryError && <Callout tone="warning" role="alert">{chatErrorMessage(queryError)}</Callout>}
      {expanded && (
        <div id={panelId} className="mx-auto mt-2 grid max-h-[40dvh] max-w-3xl gap-2.5 overflow-y-auto pb-1.5">
          {scheduling && !archived && supported && (
            <form onSubmit={event => void handleSubmit(event)} className="grid gap-2 rounded-control border border-divider bg-surface p-2.5">
              <div className="flex flex-wrap gap-1">
                {WAKEUP_PRESETS.map(option => (
                  <button
                    key={option.value}
                    type="button"
                    aria-pressed={preset === option.value}
                    onClick={() => {
                      setPreset(option.value);
                      setFormError(undefined);
                    }}
                    className={`cursor-pointer rounded-full border px-2 py-0.5 text-dense transition-colors ${
                      preset === option.value
                        ? "border-action/50 bg-info-surface font-medium text-info-ink"
                        : "border-divider bg-surface-subtle text-muted hover:text-ink"
                    }`}
                  >
                    {t(option.label)}
                  </button>
                ))}
              </div>
              {preset === "custom" && (
                <Field label={t("wakeupCustomTimeLabel")}>
                  {props => (
                    <Input
                      {...props}
                      type="datetime-local"
                      value={customTime}
                      disabled={createWakeup.isPending}
                      onChange={event => {
                        setCustomTime(event.currentTarget.value);
                        setFormError(undefined);
                      }}
                    />
                  )}
                </Field>
              )}
              <Field label={t("wakeupPromptLabel")} error={formError}>
                {props => (
                  <Textarea
                    {...props}
                    rows={2}
                    placeholder={t("wakeupPromptPlaceholder")}
                    disabled={createWakeup.isPending}
                    value={prompt}
                    onChange={event => {
                      setPrompt(event.currentTarget.value);
                      setFormError(undefined);
                    }}
                  />
                )}
              </Field>
              <div className="flex flex-wrap gap-1.5">
                <Button type="submit" size="sm" loading={createWakeup.isPending}>
                  {t("wakeupSubmit")}
                </Button>
                <Button variant="ghost" size="sm" disabled={createWakeup.isPending} onClick={() => setScheduling(false)}>
                  {t("cancel")}
                </Button>
              </div>
            </form>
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
                  onReschedule={async input => {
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

          {(updateWakeup.isError || deleteWakeup.isError) && (
            <Callout tone="warning" role="alert">
              {chatErrorMessage(updateWakeup.error ?? deleteWakeup.error)}
            </Callout>
          )}
        </div>
      )}
    </div>
  );
}
