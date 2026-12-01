"use client";

import {
  paths,
  useCreateIssueWakeupMutation,
  useDeleteWakeupMutation,
  useIssueWakeups,
  useMarkIssueDuplicateMutation,
  useSetIssueSubscribedMutation,
  useUpdateWakeupMutation,
  type Agent,
  type IssueDetail,
  type Wakeup,
  type WakeupStatus,
} from "@baton/core";
import { Badge, Button, Callout, Field, Input, PlusIcon, Select, Textarea, type BadgeTone } from "@baton/ui";
import { useId, useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { IssueTime } from "./issue-display";

export type WakeupPreset = "15m" | "30m" | "1h" | "4h" | "custom";

export const WAKEUP_PRESETS: readonly { value: WakeupPreset; minutes?: number; label: MessageKey }[] = [
  { value: "15m", minutes: 15, label: "wakeupDelay15m" },
  { value: "30m", minutes: 30, label: "wakeupDelay30m" },
  { value: "1h", minutes: 60, label: "wakeupDelay1h" },
  { value: "4h", minutes: 240, label: "wakeupDelay4h" },
  { value: "custom", label: "wakeupCustomTime" },
];

export const WAKEUP_STATUS_META: Record<WakeupStatus, { label: MessageKey; tone: BadgeTone }> = {
  pending: { label: "wakeupStatusPending", tone: "info" },
  fired: { label: "wakeupStatusFired", tone: "success" },
  cancelled: { label: "wakeupStatusCancelled", tone: "neutral" },
  failed: { label: "wakeupStatusFailed", tone: "danger" },
  unknown: { label: "wakeupStatusPending", tone: "neutral" },
};

export function toDatetimeLocalValue(iso: string): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${dt.getFullYear()}-${pad(dt.getMonth() + 1)}-${pad(dt.getDate())}T${pad(dt.getHours())}:${pad(dt.getMinutes())}`;
}

export function plusThirtyMinutesIso(fireAtIso: string): string {
  const currentMs = Date.parse(fireAtIso);
  const baseMs = Number.isFinite(currentMs) ? Math.max(Date.now(), currentMs) : Date.now();
  return new Date(baseMs + 30 * 60 * 1000).toISOString();
}

export function IssueSubscriptionSection({ issue }: { issue: IssueDetail }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const toggleSubscribe = useSetIssueSubscribedMutation(api, wsId);
  const supported = typeof (api as { setIssueSubscribed?: unknown }).setIssueSubscribed === "function";

  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider/80 bg-surface-subtle/40 px-3 py-2">
      <span className="text-caption text-muted tabular-nums">
        {t("issueSubscriberCount", { count: issue.subscriberIds.length })}
      </span>
      <Button
        variant={issue.subscribed ? "secondary" : "ghost"}
        size="sm"
        aria-pressed={issue.subscribed}
        loading={toggleSubscribe.isPending}
        disabled={!supported}
        onClick={() => {
          toggleSubscribe.reset();
          toggleSubscribe.mutate({ id: issue.id, subscribed: !issue.subscribed });
        }}
      >
        {t(issue.subscribed ? "issueSubscribedAction" : "issueSubscribeAction")}
      </Button>
      {toggleSubscribe.isError && (
        <p role="alert" className="w-full text-caption text-error">
          {errorMessage(toggleSubscribe.error)}
        </p>
      )}
    </div>
  );
}

export function IssueDuplicateSection({ issue }: { issue: IssueDetail }) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const heading = useId();
  const markDuplicate = useMarkIssueDuplicateMutation(api, wsId);
  const [editing, setEditing] = useState(false);
  const [targetDraft, setTargetDraft] = useState("");
  const [error, setError] = useState<string>();
  const supported = typeof (api as { markIssueDuplicate?: unknown }).markIssueDuplicate === "function";

  const duplicateIdentifier = issue.duplicateOfIdentifier ?? issue.duplicateOfId;

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    const cleaned = targetDraft.trim().replace(/^#+/u, "").trim();
    if (!cleaned || markDuplicate.isPending) return;
    setError(undefined);
    try {
      await markDuplicate.mutateAsync({ id: issue.id, duplicateOf: cleaned });
      setTargetDraft("");
      setEditing(false);
    } catch (cause) {
      setError(errorMessage(cause));
    }
  }

  async function handleClear() {
    if (markDuplicate.isPending) return;
    setError(undefined);
    try {
      await markDuplicate.mutateAsync({ id: issue.id, duplicateOf: null });
    } catch (cause) {
      setError(errorMessage(cause));
    }
  }

  return (
    <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
      <div className="flex items-center justify-between gap-2">
        <h3 id={heading} className="text-control font-medium text-ink">
          {t("issueDuplicateHeading")}
        </h3>
        {!issue.duplicateOfId && !editing && (
          <Button
            variant="ghost"
            size="sm"
            disabled={!supported}
            className="min-h-7 px-2 text-caption"
            onClick={() => {
              setError(undefined);
              setEditing(true);
            }}
          >
            {t("issueMarkDuplicateButton")}
          </Button>
        )}
      </div>

      {issue.duplicateOfId && duplicateIdentifier && (
        <div
          data-duplicate-banner={duplicateIdentifier}
          className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-warning-ink/30 bg-warning-surface/70 px-2.5 py-2 text-caption"
        >
          <IssueHoverCard identifier={duplicateIdentifier} slug={slug}>
            <NavigationLink
              variant="title"
              href={paths.issue(slug, duplicateIdentifier)}
              className="font-medium text-warning-ink!"
            >
              {t("issueDuplicateBanner", { identifier: duplicateIdentifier })}
            </NavigationLink>
          </IssueHoverCard>
          <Button
            variant="ghost"
            size="sm"
            loading={markDuplicate.isPending}
            disabled={!supported}
            onClick={() => void handleClear()}
          >
            {t("issueDuplicateClear")}
          </Button>
        </div>
      )}

      {editing && (
        <form onSubmit={event => void handleSubmit(event)} className="grid gap-2">
          <Field label={t("issueDuplicateInputLabel")} error={error}>
            {props => (
              <Input
                {...props}
                autoFocus
                placeholder={t("issueDuplicateInputPlaceholder")}
                disabled={markDuplicate.isPending}
                value={targetDraft}
                onChange={event => {
                  setTargetDraft(event.currentTarget.value);
                  setError(undefined);
                }}
              />
            )}
          </Field>
          <div className="flex flex-wrap gap-1.5">
            <Button
              type="submit"
              size="sm"
              loading={markDuplicate.isPending}
              disabled={!targetDraft.trim()}
            >
              {t("issueDuplicateConfirm")}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={markDuplicate.isPending}
              onClick={() => {
                setEditing(false);
                setTargetDraft("");
                setError(undefined);
              }}
            >
              {t("cancel")}
            </Button>
          </div>
        </form>
      )}

      {!editing && error && <Callout tone="warning" role="alert">{error}</Callout>}
    </section>
  );
}

export function WakeupItemCard({
  wakeup,
  slug,
  onReschedule30m,
  onRescheduleCustom,
  onCancel,
  onDelete,
  busy,
}: {
  wakeup: Wakeup;
  slug: string;
  onReschedule30m: () => void;
  onRescheduleCustom: (fireAtIso: string) => void;
  onCancel: () => void;
  onDelete: () => void;
  busy: boolean;
}) {
  const meta = WAKEUP_STATUS_META[wakeup.status] ?? WAKEUP_STATUS_META.unknown;
  const [editingTime, setEditingTime] = useState(false);
  const [customLocal, setCustomLocal] = useState(() => toDatetimeLocalValue(wakeup.fireAt));

  function saveCustom(event: React.FormEvent) {
    event.preventDefault();
    const parsedMs = Date.parse(customLocal);
    if (!Number.isFinite(parsedMs)) return;
    onRescheduleCustom(new Date(parsedMs).toISOString());
    setEditingTime(false);
  }

  return (
    <li
      data-wakeup-id={wakeup.id}
      className="grid gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption"
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <Badge tone={meta.tone}>{t(meta.label)}</Badge>
        <span className="text-muted">
          <IssueTime value={wakeup.fireAt} />
        </span>
      </div>

      <p className="text-ink line-clamp-2 wrap-anywhere">{wakeup.prompt}</p>

      {wakeup.failureReason && (
        <p className="text-danger-ink wrap-anywhere">{wakeup.failureReason}</p>
      )}

      {wakeup.firedRunId && (
        <div>
          <NavigationLink href={paths.run(slug, wakeup.firedRunId)}>
            {t("wakeupOpenFiredRun")}
          </NavigationLink>
        </div>
      )}

      {editingTime && wakeup.status === "pending" ? (
        <form onSubmit={saveCustom} className="grid gap-1.5 pt-1">
          <Input
            type="datetime-local"
            aria-label={t("wakeupCustomTimeLabel")}
            value={customLocal}
            disabled={busy}
            onChange={event => setCustomLocal(event.currentTarget.value)}
          />
          <div className="flex flex-wrap gap-1">
            <Button type="submit" size="sm" loading={busy} disabled={!customLocal}>
              {t("wakeupRescheduleSave")}
            </Button>
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => setEditingTime(false)}>
              {t("cancel")}
            </Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-wrap items-center gap-1 pt-0.5">
          {wakeup.status === "pending" ? (
            <>
              <Button variant="secondary" size="sm" disabled={busy} className="min-h-6 px-2 text-dense" onClick={onReschedule30m}>
                {t("wakeupReschedule30m")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className="min-h-6 px-2 text-dense"
                onClick={() => {
                  setCustomLocal(toDatetimeLocalValue(wakeup.fireAt));
                  setEditingTime(true);
                }}
              >
                {t("wakeupRescheduleCustom")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className="min-h-6 px-2 text-dense text-danger-ink! hover:bg-danger-surface!"
                onClick={onCancel}
              >
                {t("wakeupCancel")}
              </Button>
            </>
          ) : (
            <Button
              variant="ghost"
              size="sm"
              disabled={busy}
              className="min-h-6 px-2 text-dense"
              onClick={onDelete}
            >
              {t("wakeupDelete")}
            </Button>
          )}
        </div>
      )}
    </li>
  );
}

export function IssueWakeupsSection({
  issueId,
  agents,
  hasAgentAssignee = true,
}: {
  issueId: string;
  agents?: readonly Agent[];
  hasAgentAssignee?: boolean;
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const heading = useId();
  const wakeupsQuery = useIssueWakeups(api, wsId, issueId);
  const createWakeup = useCreateIssueWakeupMutation(api, wsId);
  const updateWakeup = useUpdateWakeupMutation(api, wsId);
  const deleteWakeup = useDeleteWakeupMutation(api, wsId);

  const [scheduling, setScheduling] = useState(false);
  const [preset, setPreset] = useState<WakeupPreset>("30m");
  const [customTime, setCustomTime] = useState("");
  const [agentId, setAgentId] = useState("");
  const [prompt, setPrompt] = useState("");
  const [formError, setFormError] = useState<string>();

  const supported = typeof (api as { createIssueWakeup?: unknown }).createIssueWakeup === "function";
  const wakeups = wakeupsQuery.data?.wakeups ?? [];
  const pendingCount = wakeups.filter(w => w.status === "pending").length;
  const activeAgents = (agents ?? []).filter(agent => agent.archivedAt === null);
  const effectiveAgentId = !hasAgentAssignee && !agentId && activeAgents.length > 0
    ? activeAgents[0]!.id
    : agentId;
  const mutationBusy = createWakeup.isPending || updateWakeup.isPending || deleteWakeup.isPending;

  async function handleCreate(event: React.FormEvent) {
    event.preventDefault();
    const trimmedPrompt = prompt.trim();
    if (!trimmedPrompt) {
      setFormError(t("wakeupPromptRequired"));
      return;
    }
    const chosenPreset = WAKEUP_PRESETS.find(item => item.value === preset);
    let fireAt: string | undefined;
    let delayMinutes: number | undefined = chosenPreset?.minutes;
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
        issueId,
        input: {
          prompt: trimmedPrompt,
          ...(fireAt !== undefined ? { fireAt } : {}),
          ...(delayMinutes !== undefined ? { delayMinutes } : {}),
          ...(effectiveAgentId ? { agentId: effectiveAgentId } : {}),
        },
      });
      setPrompt("");
      setCustomTime("");
      setScheduling(false);
    } catch (cause) {
      setFormError(errorMessage(cause));
    }
  }

  return (
    <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          <h3 id={heading} className="text-control font-medium text-ink">
            {t("issueWakeupsHeading")}
          </h3>
          {pendingCount > 0 && (
            <Badge tone="info">{t("wakeupPendingSummary", { count: pendingCount })}</Badge>
          )}
        </div>
        {!scheduling && (
          <Button
            variant="ghost"
            size="sm"
            disabled={!supported}
            className="min-h-7 gap-1 px-2 text-caption"
            onClick={() => {
              setFormError(undefined);
              setScheduling(true);
            }}
          >
            <span aria-hidden="true" className="[&_svg]:size-3"><PlusIcon /></span>
            <span>{t("wakeupScheduleButton")}</span>
          </Button>
        )}
      </div>

      {scheduling && (
        <form onSubmit={event => void handleCreate(event)} className="grid gap-2.5 rounded-control border border-divider bg-surface-subtle/40 p-2.5">
          <div className="flex flex-wrap gap-1" role="group" aria-label={t("wakeupScheduleButton")}>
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
                    : "border-divider bg-surface text-muted hover:text-ink"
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

          {activeAgents.length > 0 && (
            <Field label={t("issueWakeupsAgentLabel")}>
              {props => (
                <Select
                  {...props}
                  value={effectiveAgentId}
                  disabled={createWakeup.isPending}
                  onChange={event => setAgentId(event.currentTarget.value)}
                >
                  {hasAgentAssignee && <option value="">{t("issueWakeupsAgentDefault")}</option>}
                  {activeAgents.map(agent => (
                    <option key={agent.id} value={agent.id}>
                      {agent.name}
                    </option>
                  ))}
                </Select>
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
            <Button
              variant="ghost"
              size="sm"
              disabled={createWakeup.isPending}
              onClick={() => {
                setScheduling(false);
                setFormError(undefined);
              }}
            >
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
              slug={slug}
              busy={mutationBusy}
              onReschedule30m={() => {
                updateWakeup.mutate({
                  id: wakeup.id,
                  issueId,
                  input: { fireAt: plusThirtyMinutesIso(wakeup.fireAt) },
                });
              }}
              onRescheduleCustom={fireAt => {
                updateWakeup.mutate({
                  id: wakeup.id,
                  issueId,
                  input: { fireAt },
                });
              }}
              onCancel={() => {
                updateWakeup.mutate({
                  id: wakeup.id,
                  issueId,
                  input: { status: "cancelled" },
                });
              }}
              onDelete={() => {
                deleteWakeup.mutate({ id: wakeup.id, issueId });
              }}
            />
          ))}
        </ul>
      ) : (
        wakeupsQuery.isSuccess && !scheduling && (
          <p className="text-caption text-muted">{t("wakeupEmpty")}</p>
        )
      )}

      {(updateWakeup.isError || deleteWakeup.isError) && (
        <Callout tone="warning" role="alert">
          {errorMessage(updateWakeup.error ?? deleteWakeup.error)}
        </Callout>
      )}
    </section>
  );
}
