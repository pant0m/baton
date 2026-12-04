"use client";

import {
  paths,
  useIssueWakeups,
  useMarkIssueDuplicateMutation,
  useSetIssueSubscribedMutation,
  wakeupRemainingTime,
  type Agent,
  type IssueDetail,
  type Member,
  type Squad,
  type Status,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, Field, Input, PlusIcon } from "@baton/ui";
import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findMember } from "../shared/actor-directory";
import { errorMessage } from "../shared/error-message";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { statusLabel } from "../shared/status-label";
import { WAKEUP_STATUS_META, wakeupDescription, type WakeupDescriptionNames } from "../shared/wakeup-description";
import { actorLabel, memberName } from "./issue-display";
import { SidebarSection } from "./issue-section";

const WakeupForm = lazy(() => import("./issue-wakeup-form").then(module => ({ default: module.IssueWakeupForm })));
const WakeupDetails = lazy(() => import("./issue-wakeup-details").then(module => ({ default: module.IssueWakeupDetails })));
const remainingLabels = {
  due: "wakeupRemainingDue", days: "wakeupRemainingDays", hours: "wakeupRemainingHours", minutes: "wakeupRemainingMinutes",
} as const;

export function IssueSubscriptionToggle({
  issue,
  members,
  membersReady,
  membersTruncated,
}: {
  issue: IssueDetail;
  members?: readonly Member[];
  membersReady?: boolean;
  membersTruncated?: boolean;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const toggleSubscribe = useSetIssueSubscribedMutation(api, wsId);
  const supported = typeof (api as { setIssueSubscribed?: unknown }).setIssueSubscribed === "function";
  const [listOpen, setListOpen] = useState(false);
  const popoverId = useId();
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!listOpen) return;
    function onPointerDown(event: PointerEvent) {
      if (event.target instanceof Node && !containerRef.current?.contains(event.target)) {
        setListOpen(false);
      }
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setListOpen(false);
    }
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [listOpen]);

  const subscribers = issue.subscriberIds.map(subscriberId => {
    const member = findMember(members, subscriberId);
    const name = memberName(subscriberId, membersReady ? members : undefined, membersTruncated);
    return { id: subscriberId, name, avatar: member?.avatar };
  });

  return (
    <div className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
      {issue.subscribedByAgent && <span className="text-caption text-muted">{t("issueSubscribedByAgent")}</span>}
      {subscribers.length > 0 && (
        <div ref={containerRef} className="relative inline-flex">
          <button
            type="button"
            aria-label={t("issueSubscribersList", { count: subscribers.length })}
            aria-expanded={listOpen}
            aria-controls={listOpen ? popoverId : undefined}
            onClick={() => setListOpen(prev => !prev)}
            className="inline-flex min-h-7 cursor-pointer items-center gap-1.5 rounded-full border border-divider bg-surface px-2 py-0.5 text-caption text-muted transition-colors hover:border-border-strong hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <span className="flex -space-x-1">
              {subscribers.slice(0, 4).map(sub => (
                <Avatar key={sub.id} size="xs" kind="member" name={sub.name} avatar={sub.avatar} seed={sub.id} />
              ))}
            </span>
            <span className="tabular-nums">{subscribers.length}</span>
          </button>
          {listOpen && (
            <div
              id={popoverId}
              role="region"
              aria-label={t("issueSubscribersHeading")}
              className="absolute end-0 top-full z-30 mt-1.5 grid w-56 max-w-[calc(100vw-2rem)] gap-1.5 rounded-panel border border-divider bg-surface p-2.5 shadow-(--shadow-popover)"
            >
              <span className="border-b border-divider pb-1.5 text-caption font-semibold text-ink">
                {t("issueSubscribersHeading")} ({subscribers.length})
              </span>
              <ul className="grid max-h-56 gap-1 overflow-y-auto">
                {subscribers.map(sub => (
                  <li key={sub.id} className="flex min-w-0 items-center gap-2 rounded-control px-1.5 py-1 text-caption text-ink">
                    <Avatar size="xs" kind="member" name={sub.name} avatar={sub.avatar} seed={sub.id} />
                    <span className="truncate">{sub.name}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
      <Button
        variant={issue.subscribed ? "secondary" : "ghost"}
        size="sm"
        aria-pressed={issue.subscribed}
        title={t("issueSubscriberCount", { count: issue.subscriberIds.length })}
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

export function IssueWakeupsSection({ issue, agents, members, squads, statuses }: {
  issue: IssueDetail;
  agents?: readonly Agent[];
  members: readonly Member[];
  squads?: readonly Squad[];
  statuses: readonly Status[];
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const query = useIssueWakeups(api, wsId, issue.id);
  const [open, setOpen] = useState(true);
  const [scheduling, setScheduling] = useState(false);
  const [selectedId, setSelectedId] = useState<string>();
  const wakeups = query.data?.wakeups ?? [];
  const labels = useWorkspaceLabels(wakeups.some(wakeup => wakeup.condition?.type === "issue_label")).data?.labels;
  const pendingCount = wakeups.filter(wakeup => wakeup.status === "pending").length;
  const names: WakeupDescriptionNames = {
    localIssueId: issue.id,
    actorName: (type, id) => actorLabel({ type, id }, members, false, agents, squads),
    labelName: id => labels?.find(label => label.id === id)?.name ?? t("wakeupSpecifiedLabel"),
    statusName: key => statusLabel(statuses.find(status => status.key === key) ?? key),
  };
  const loading = <p role="status" className="text-caption text-muted">{t("loading")}</p>;

  return <SidebarSection
    title={t("issueWakeupsHeading")}
    count={wakeups.length}
    open={open}
    onOpenChange={setOpen}
    status={pendingCount > 0 ? <Badge tone="info">{t("wakeupPendingSummary", { count: pendingCount })}</Badge> : undefined}
    actions={!scheduling ? (
      <Button variant="ghost" size="sm" className="min-h-7 shrink-0 gap-1 px-2 text-caption"
        onClick={() => {
          setOpen(true);
          setScheduling(true);
        }}>
        <span aria-hidden="true" className="[&_svg]:size-3"><PlusIcon /></span>{t("issueWakeupAdd")}
      </Button>
    ) : undefined}
  >
    {scheduling && <Suspense fallback={loading}>
      <WakeupForm issue={issue} agents={agents} members={members} squads={squads} statuses={statuses} onClose={() => setScheduling(false)} />
    </Suspense>}
    {query.isError && <Callout tone="warning" role="alert">{errorMessage(query.error)}</Callout>}
    {query.isSuccess && !wakeups.length && !scheduling && <p className="text-caption text-muted">{t("wakeupEmpty")}</p>}
    {wakeups.length > 0 && <ul className="grid gap-2">
      {wakeups.map(wakeup => {
        const selected = wakeup.id === selectedId;
        const remaining = wakeupRemainingTime(wakeup.fireAt, Date.now());
        const meta = WAKEUP_STATUS_META[wakeup.status];
        return <li key={wakeup.id} data-wakeup-id={wakeup.id} className="min-w-0 rounded-control border border-divider bg-surface-subtle/40">
          <Button variant="ghost" type="button" aria-expanded={selected} aria-controls={selected ? `wakeup-${wakeup.id}` : undefined}
            className="h-auto w-full min-h-9 flex-col items-start gap-1 whitespace-normal px-3 py-2 text-start"
            onClick={() => setSelectedId(selected ? undefined : wakeup.id)}>
            <span className="font-medium wrap-anywhere">{wakeupDescription(wakeup, names)}</span>
            {!selected && <span className="line-clamp-1 wrap-anywhere text-caption font-normal text-muted">{wakeup.prompt}</span>}
            <span className="flex flex-wrap items-center gap-x-1.5 text-caption font-normal text-muted">
              {wakeup.status === "pending"
                ? <>{wakeup.mode === "repeat" ? t("issueWakeupRemainingRepeat", { count: wakeup.fireCount, cap: wakeup.maxFires }) : t("issueWakeupOnce")}
                  <span aria-hidden="true">·</span>{t(remainingLabels[remaining.unit], { count: remaining.count })}</>
                : t(meta.label)}
            </span>
          </Button>
          {selected && <div id={`wakeup-${wakeup.id}`}><Suspense fallback={loading}>
            <WakeupDetails wakeup={wakeup} issueId={issue.id}
              creator={actorLabel({ type: wakeup.createdByType, id: wakeup.createdById }, members, false, agents, squads)}
              agent={actorLabel({ type: "agent", id: wakeup.agentId }, members, false, agents, squads)}
              onDelete={() => setSelectedId(undefined)} />
          </Suspense></div>}
        </li>;
      })}
    </ul>}
  </SidebarSection>;
}
