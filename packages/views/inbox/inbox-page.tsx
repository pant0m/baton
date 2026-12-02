"use client";

import {
  inboxQueryOptions,
  paths,
  useArchiveInboxItemMutation,
  useMarkAllInboxReadMutation,
  useMarkInboxReadMutation,
  useMarkInboxUnreadMutation,
  useSnoozeInboxItemMutation,
  useUnarchiveInboxItemMutation,
  useUnsnoozeInboxItemMutation,
  type InboxItem,
  type InboxTab,
} from "@baton/core";
import { Badge, Button, Callout, EmptyState, InboxIcon, Menu, SegmentedControl, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatDateTime, formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";

const tabMeta: Record<InboxTab, { label: MessageKey; emptyTitle: MessageKey; emptyDesc: MessageKey }> = {
  inbox: {
    label: "inboxTabInbox",
    emptyTitle: "inboxEmptyInboxTitle",
    emptyDesc: "inboxEmptyInboxDesc",
  },
  snoozed: {
    label: "inboxTabSnoozed",
    emptyTitle: "inboxEmptySnoozedTitle",
    emptyDesc: "inboxEmptySnoozedDesc",
  },
  archived: {
    label: "inboxTabArchived",
    emptyTitle: "inboxEmptyArchivedTitle",
    emptyDesc: "inboxEmptyArchivedDesc",
  },
};

const kindMeta: Record<string, { label: MessageKey; tone: BadgeTone }> = {
  doc_mentioned: { label: "docInboxMention", tone: "info" },
  doc_comment: { label: "docTabComments", tone: "neutral" },
  issue_assigned: { label: "inboxKindIssueAssigned", tone: "info" },
  comment_mention: { label: "inboxKindCommentMention", tone: "accent" },
  review_requested: { label: "inboxKindReviewRequested", tone: "warning" },
  run_completed: { label: "inboxKindRunCompleted", tone: "success" },
  run_failed: { label: "inboxKindRunFailed", tone: "danger" },
  run_failover: { label: "inboxKindRunFailover", tone: "warning" },
  pr_linked: { label: "inboxKindPrLinked", tone: "info" },
  pr_merged: { label: "inboxKindPrMerged", tone: "success" },
  autopilot_triggered: { label: "inboxKindAutopilotTriggered", tone: "neutral" },
  autopilot: { label: "inboxKindAutopilotTriggered", tone: "neutral" },
};

function formatRelativeTime(iso: string, now = Date.now()): string {
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return iso;
  const diffSec = Math.max(0, Math.floor((now - ts) / 1000));
  if (diffSec < 60) return t("inboxRelativeJustNow");
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return t("inboxRelativeMinutes", { count: diffMin });
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) return t("inboxRelativeHours", { count: diffHour });
  const diffDay = Math.floor(diffHour / 24);
  if (diffDay < 30) return t("inboxRelativeDays", { count: diffDay });
  return formatDateTimeShort(iso);
}

function computeSnoozeUntil(preset: "1h" | "3h" | "tomorrow" | "nextWeek"): string {
  const now = new Date();
  if (preset === "1h") return new Date(now.getTime() + 60 * 60 * 1000).toISOString();
  if (preset === "3h") return new Date(now.getTime() + 3 * 60 * 60 * 1000).toISOString();
  if (preset === "tomorrow") {
    const next = new Date(now);
    next.setDate(next.getDate() + 1);
    next.setHours(9, 0, 0, 0);
    return next.toISOString();
  }
  const nextWeek = new Date(now);
  nextWeek.setDate(nextWeek.getDate() + 7);
  nextWeek.setHours(9, 0, 0, 0);
  return nextWeek.toISOString();
}

export function InboxPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const [tab, setTab] = useState<InboxTab>("inbox");

  const query = useQuery(inboxQueryOptions(api, workspace.id, tab));
  const markRead = useMarkInboxReadMutation(api, workspace.id);
  const markUnread = useMarkInboxUnreadMutation(api, workspace.id);
  const markAllRead = useMarkAllInboxReadMutation(api, workspace.id);
  const archive = useArchiveInboxItemMutation(api, workspace.id);
  const unarchive = useUnarchiveInboxItemMutation(api, workspace.id);
  const snooze = useSnoozeInboxItemMutation(api, workspace.id);
  const unsnooze = useUnsnoozeInboxItemMutation(api, workspace.id);

  const items = query.data?.items;
  const unreadCount = query.data?.unreadCount ?? 0;
  const copy = tabMeta[tab];
  const actionError =
    markRead.error ??
    markUnread.error ??
    markAllRead.error ??
    archive.error ??
    unarchive.error ??
    snooze.error ??
    unsnooze.error;

  function resetErrors() {
    markRead.reset();
    markUnread.reset();
    markAllRead.reset();
    archive.reset();
    unarchive.reset();
    snooze.reset();
    unsnooze.reset();
  }

  return (
    <section className="mx-auto grid w-full max-w-5xl min-w-0 gap-5">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div className="grid min-w-0 gap-1">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-title font-semibold tracking-tight text-ink">{t("inboxTitle")}</h1>
            {unreadCount > 0 && (
              <Badge tone="info">{t("inboxUnreadBadge", { count: unreadCount })}</Badge>
            )}
          </div>
          <p className="text-control text-muted">{t("inboxIntro")}</p>
        </div>
        {unreadCount > 0 && (
          <Button
            variant="secondary"
            size="sm"
            loading={markAllRead.isPending}
            onClick={() => {
              resetErrors();
              markAllRead.mutate();
            }}
          >
            {t("inboxMarkAllRead")}
          </Button>
        )}
      </header>

      <SegmentedControl
        label={t("inboxTabsLabel")}
        value={tab}
        onChange={setTab}
        className="justify-self-start"
        options={(["inbox", "snoozed", "archived"] as const).map((key) => ({
          value: key,
          label: t(tabMeta[key].label),
          count: key === "inbox" && unreadCount > 0 ? unreadCount : undefined,
        }))}
      />

      <LoadFeedback queries={[query]} />

      {actionError && (
        <Callout tone="warning" role="alert">
          {errorMessage(actionError)}
        </Callout>
      )}

      {items && items.length === 0 && (
        <EmptyState
          icon={<InboxIcon />}
          title={t(copy.emptyTitle)}
          description={t(copy.emptyDesc)}
        />
      )}

      {items && items.length > 0 && (
        <ul
          aria-label={t(copy.label)}
          className="divide-y divide-divider/80 overflow-hidden rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)"
        >
          {items.map((item) => (
            <InboxRow
              key={item.id}
              item={item}
              tab={tab}
              slug={workspace.slug}
              busy={
                (markRead.isPending && markRead.variables === item.id) ||
                (markUnread.isPending && markUnread.variables === item.id) ||
                (archive.isPending && archive.variables === item.id) ||
                (unarchive.isPending && unarchive.variables === item.id) ||
                (snooze.isPending && snooze.variables?.id === item.id) ||
                (unsnooze.isPending && unsnooze.variables === item.id)
              }
              onMarkRead={() => {
                resetErrors();
                markRead.mutate(item.id);
              }}
              onMarkUnread={() => {
                resetErrors();
                markUnread.mutate(item.id);
              }}
              onArchive={() => {
                resetErrors();
                archive.mutate(item.id);
              }}
              onUnarchive={() => {
                resetErrors();
                unarchive.mutate(item.id);
              }}
              onSnooze={(snoozedUntil) => {
                resetErrors();
                snooze.mutate({ id: item.id, snoozedUntil });
              }}
              onUnsnooze={() => {
                resetErrors();
                unsnooze.mutate(item.id);
              }}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

function InboxRow({
  item,
  tab,
  slug,
  busy,
  onMarkRead,
  onMarkUnread,
  onArchive,
  onUnarchive,
  onSnooze,
  onUnsnooze,
}: {
  item: InboxItem;
  tab: InboxTab;
  slug: string;
  busy: boolean;
  onMarkRead: () => void;
  onMarkUnread: () => void;
  onArchive: () => void;
  onUnarchive: () => void;
  onSnooze: (snoozedUntil: string) => void;
  onUnsnooze: () => void;
}) {
  const unread = !item.readAt;
  const kind = kindMeta[item.kind] ?? { label: "inboxKindDefault" as const, tone: "neutral" as const };
  const issueRef = item.issueIdentifier || item.issueId;
  const target = item.details?.doc_id ? paths.doc(slug, item.details.doc_id) + "?thread=" + encodeURIComponent(item.details.root_id ?? "") : issueRef ? paths.issue(slug, issueRef) : undefined;
  const displayTitle = item.issueTitle || item.title || item.issueIdentifier || t(kind.label);

  return (
    <li
      data-inbox-item-id={item.id}
      data-unread={unread ? "true" : "false"}
      className={`group flex min-w-0 flex-col gap-2 px-4 py-3 transition-colors hover:bg-surface-subtle/50 sm:flex-row sm:items-start sm:justify-between sm:gap-4 ${
        unread ? "bg-info-surface/20" : ""
      }`}
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5">
        <span
          aria-label={unread ? t("inboxUnreadIndicator") : undefined}
          aria-hidden={unread ? undefined : true}
          className={`mt-2 size-2 shrink-0 rounded-full ${unread ? "bg-action" : "bg-transparent"}`}
        />
        <div className="grid min-w-0 flex-1 gap-1">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Badge tone={kind.tone}>{t(kind.label)}</Badge>
            {target ? (
              <NavigationLink
                variant="title"
                href={target}
                onClick={() => {
                  if (unread) onMarkRead();
                }}
                className="inline-flex min-w-0 max-w-full items-center gap-1.5 text-[13.5px] leading-5"
              >
                {item.issueIdentifier && (
                  <span className="shrink-0 rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-caption font-normal tabular-nums text-muted ring-1 ring-inset ring-divider">
                    {item.issueIdentifier}
                  </span>
                )}
                <span className={`truncate ${unread ? "font-semibold text-ink" : "font-medium text-ink/90"}`}>
                  {displayTitle}
                </span>
              </NavigationLink>
            ) : (
              <span className={`truncate text-[13.5px] leading-5 ${unread ? "font-semibold text-ink" : "font-medium text-ink/90"}`}>
                {displayTitle}
              </span>
            )}
          </div>

          {item.body && (
            <p className="line-clamp-2 text-caption leading-5 text-muted wrap-anywhere">
              {item.details?.reply_notice === "failed" ? t("docReplyFailed") : item.details?.reply_notice === "empty" ? t("docReplyEmpty") : stripMarkdownPreview(item.body)}
            </p>
          )}

          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-caption text-muted">
            {item.actorName && <span className="font-medium text-ink/80">{item.actorName}</span>}
            <time dateTime={item.createdAt} title={formatDateTime(item.createdAt)} className="tabular-nums">
              {formatRelativeTime(item.createdAt)}
            </time>
            {tab === "snoozed" && item.snoozedUntil && (
              <Badge tone="neutral">
                {t("inboxSnoozedUntil", { time: formatDateTimeShort(item.snoozedUntil) })}
              </Badge>
            )}
          </div>
        </div>
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-1 self-end sm:self-center">
        {tab === "inbox" && (
          <>
            <Button
              variant="ghost"
              size="sm"
              disabled={busy}
              onClick={unread ? onMarkRead : onMarkUnread}
            >
              {t(unread ? "inboxMarkRead" : "inboxMarkUnread")}
            </Button>
            <Menu
              label={t("inboxSnooze")}
              align="end"
              triggerClassName="min-h-7 px-2 py-1 text-caption"
              items={[
                { id: "1h", label: t("inboxSnooze1h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("1h")) },
                { id: "3h", label: t("inboxSnooze3h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("3h")) },
                { id: "tomorrow", label: t("inboxSnoozeTomorrow"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("tomorrow")) },
                { id: "nextWeek", label: t("inboxSnoozeNextWeek"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("nextWeek")) },
              ]}
            />
            <Button variant="ghost" size="sm" disabled={busy} onClick={onArchive}>
              {t("inboxArchive")}
            </Button>
          </>
        )}
        {tab === "snoozed" && (
          <Button variant="secondary" size="sm" disabled={busy} onClick={onUnsnooze}>
            {t("inboxUnsnooze")}
          </Button>
        )}
        {tab === "archived" && (
          <Button variant="secondary" size="sm" disabled={busy} onClick={onUnarchive}>
            {t("inboxUnarchive")}
          </Button>
        )}
      </div>
    </li>
  );
}
