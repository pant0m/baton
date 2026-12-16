"use client";

import {
  agentsQueryOptions,
  inboxQueryOptions,
  membersQueryOptions,
  myReviewsQuery,
  paths,
  statusesQueryOptions,
  useArchiveAllInboxMutation,
  useArchiveInboxItemMutation,
  useMarkAllInboxReadMutation,
  useMarkInboxReadMutation,
  useMarkInboxUnreadMutation,
  squadsQueryOptions,
  useSetIssueSubscribedMutation,
  useSnoozeInboxItemMutation,
  useUnarchiveInboxItemMutation,
  useUnsnoozeInboxItemMutation,
  type InboxItem,
  type InboxTab,
  type Status,
} from "@baton/core";
import { Badge, Button, Callout, CheckIcon, EmptyState, InboxIcon, inlineRevealClassName, Menu, SegmentedControl, type BadgeTone, type MenuAnchor, type MenuItem } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";
import { snoozeMenuItems, type InboxActionsProps } from "./inbox-actions";
import type { InboxDeparture } from "./inbox-issue-pane";
import { formatDateTime, formatDateTimeShort, formatRelativeTime, t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { TasksShell } from "../shared/tasks-shell";
import { runFailureBody } from "../shared/run-failure-message";
import { isGlobalChordPending, shouldIgnorePageShortcut } from "../shared/shortcut-guard";
import { stripMarkdownPreview, type MentionNames } from "../shared/markdown-preview";
import { useInboxActionBarHidden } from "../shared/inbox-action-bar-preference";
import { statusKeyLabel, statusLabel } from "../shared/status-label";

const InboxTriagePanel = lazy(() => import("./inbox-triage-panel"));
const InboxIssuePane = lazy(() => import("./inbox-issue-pane"));
const InboxSnoozeDialog = lazy(() => import("./inbox-snooze-dialog"));
const InboxArchiveAllDialog = lazy(() => import("./inbox-archive-all-dialog"));

const MyReviewsPage = lazy(() =>
  import("../issues/my-reviews-page").then(({ MyReviewsPage }) => ({ default: MyReviewsPage })),
);

const tabMeta: Record<InboxTab, { label: MessageKey; emptyTitle: MessageKey; emptyDesc?: MessageKey }> = {
  inbox: {
    label: "inboxTabInbox",
    emptyTitle: "inboxEmptyInboxTitle",
  },
  snoozed: {
    label: "inboxTabSnoozed",
    emptyTitle: "inboxEmptySnoozedTitle",
  },
  archived: {
    label: "archived",
    emptyTitle: "inboxEmptyArchivedTitle",
  },
};

const kindMeta: Record<string, { label: MessageKey; tone: BadgeTone }> = {
  message_issue_draft: { label: "messageDraftInbox", tone: "info" },
  doc_mentioned: { label: "docInboxMention", tone: "info" },
  doc_comment: { label: "docTabComments", tone: "neutral" },
  app_connection_required: { label: "appConnectionNotice", tone: "warning" },
  issue_assigned: { label: "inboxKindIssueAssigned", tone: "info" },
  issue_reminder: { label: "inboxKindIssueReminder", tone: "info" },
  issue_created_on_behalf: { label: "inboxKindIssueCreatedOnBehalf", tone: "info" },
  comment_mention: { label: "inboxKindCommentMention", tone: "accent" },
  review_requested: { label: "inboxKindReviewRequested", tone: "warning" },
  issue_blocked: { label: "inboxKindIssueBlocked", tone: "warning" },
  run_completed: { label: "inboxKindRunCompleted", tone: "success" },
  squad_report: { label: "inboxKindSquadReport", tone: "success" },
  run_failed: { label: "inboxKindRunFailed", tone: "danger" },
  run_failover: { label: "inboxKindRunFailover", tone: "warning" },
  pr_linked: { label: "inboxKindPrLinked", tone: "info" },
  pr_merged: { label: "inboxKindPrMerged", tone: "success" },
  autopilot_triggered: { label: "inboxKindAutopilotTriggered", tone: "neutral" },
  autopilot: { label: "inboxKindAutopilotTriggered", tone: "neutral" },
  project_issue_added: { label: "inboxKindProjectIssueAdded", tone: "info" },
  project_issue_status_changed: { label: "inboxKindProjectIssueStatusChanged", tone: "info" },
  project_issue_assignee_changed: { label: "inboxKindProjectIssueAssigneeChanged", tone: "info" },
  project_status_changed: { label: "inboxKindProjectStatusChanged", tone: "info" },
  project_archived: { label: "inboxKindProjectArchived", tone: "warning" },
  project_restored: { label: "inboxKindProjectRestored", tone: "success" },
};

const settledDraftMeta: Record<string, { label: MessageKey; tone: BadgeTone }> = {
  created: { label: "messageDraftInboxCreated", tone: "success" },
  discarded: { label: "messageDraftInboxDiscarded", tone: "neutral" },
  expired: { label: "messageDraftInboxExpired", tone: "neutral" },
};

function inboxKindMeta(item: InboxItem) {
  const settled = item.kind === "message_issue_draft" && item.details?.draft_status ? settledDraftMeta[item.details.draft_status] : undefined;
  return settled ?? kindMeta[item.kind] ?? { label: "inboxKindDefault" as const, tone: "neutral" as const };
}

/** A row stands for an issue, whose latest notification can change while it is open. */
function rowKey(item: InboxItem) {
  return item.issueId ?? item.id;
}

function inboxTargetLabel(item: InboxItem) {
  return t(item.kind === "app_connection_required" ? "appOpenApps" : "inboxOpenItem");
}

function inboxItemTarget(slug: string, item: InboxItem) {
  if (item.kind === "message_issue_draft" && item.details?.draft_id && !item.issueIdentifier) return paths.messageDraft(slug, item.details.draft_id);
  if (item.kind === "app_connection_required" && item.details?.app_id) return paths.apps(slug) + "?app=" + encodeURIComponent(item.details.app_id);
  const doc = item.details?.doc_id;
  if (doc) {
    const path = paths.doc(slug, doc);
    return item.details?.root_id ? path + "?thread=" + encodeURIComponent(item.details.root_id) : path;
  }
  const issue = item.issueIdentifier || item.issueId;
  if (issue) return paths.issue(slug, issue);
  if (item.details?.project_id) return paths.project(slug, item.details.project_id);
  if (item.details?.run_id) return paths.run(slug, item.details.run_id);
}

export function InboxPage() {
  useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const publicUrl = usePublicServerUrl();
  const { pathname, search, push, replace } = useNavigation();
  const requestedTab = new URLSearchParams(search).get("tab");
  // Reviews come from workflow steps a guest never reviews.
  const guest = useIsGuest();
  const showingReviews = !guest && requestedTab === "reviews";
  const tab = requestedTab === "snoozed" || requestedTab === "archived" ? requestedTab : "inbox";
  const [selection, setSelection] = useState<{ key: string; index: number; tab: InboxTab; item: InboxItem }>();
  const [snoozeRequest, setSnoozeRequest] = useState(0);
  const [snoozePicker, setSnoozePicker] = useState<string>();
  // Undo steps of this visit, newest last; Z takes them back one at a time.
  const [undoSteps, setUndoSteps] = useState<UndoableAction[]>([]);
  const lastAction = undoSteps.at(-1);
  const [archiveAllRequest, setArchiveAllRequest] = useState<{ tab: Exclude<InboxTab, "archived">; ids: string[] }>();
  const contextMenuSeq = useRef(0);
  const [contextMenu, setContextMenu] = useState<{ seq: number; itemId: string; anchor: MenuAnchor; tab: InboxTab } | null>(null);
  const root = useRef<HTMLElement>(null);
  const selectionButtons = useRef(new Map<string, HTMLButtonElement>());
  // Rows the member removed here; the next row opens in their place. Other departures keep the issue open.
  const leaving = useRef(new Set<string>());
  // A row to focus once it is open and rendered: a key, or true for whichever row is open.
  const pendingFocus = useRef<string | true>(undefined);
  const barHidden = useInboxActionBarHidden();

  if (selection && (showingReviews || selection.tab !== tab)) {
    setSelection(undefined);
    setSnoozeRequest(0);
  }
  if (contextMenu && (showingReviews || contextMenu.tab !== tab)) {
    setContextMenu(null);
  }
  if (archiveAllRequest && (showingReviews || archiveAllRequest.tab !== tab)) {
    setArchiveAllRequest(undefined);
  }

  const reviews = useQuery({ ...myReviewsQuery(api, workspace.id, me.user.id), enabled: !guest });
  const reviewsCount = reviews.data?.reviews.length ?? 0;
  const query = useQuery(inboxQueryOptions(api, workspace.id, tab));
  const markRead = useMarkInboxReadMutation(api, workspace.id);
  const markUnread = useMarkInboxUnreadMutation(api, workspace.id);
  const markAllRead = useMarkAllInboxReadMutation(api, workspace.id);
  const archive = useArchiveInboxItemMutation(api, workspace.id);
  const archiveAll = useArchiveAllInboxMutation(api, workspace.id);
  const unarchive = useUnarchiveInboxItemMutation(api, workspace.id);
  const snooze = useSnoozeInboxItemMutation(api, workspace.id);
  const unsnooze = useUnsnoozeInboxItemMutation(api, workspace.id);
  const setSubscribed = useSetIssueSubscribedMutation(api, workspace.id);

  const statuses = useQuery(statusesQueryOptions(api, workspace.id));
  const items = query.data?.items;
  const mentionNames = useMentionNames(items);
  const selectedIndex = selection && items ? items.findIndex(item => rowKey(item) === selection.key) : -1;
  const departed = selection && items && selectedIndex < 0 && tab === "inbox" && selection.item.issueId &&
    !leaving.current.has(selection.key) ? selection.item : undefined;
  const index = selectedIndex < 0 && selection && items ? Math.min(selection.index, items.length - 1) : selectedIndex;
  const selected = departed ?? items?.[index];
  // When the open item leaves the list, the item that takes its place stays open even if the list changes again.
  if (selection && selected && !departed && (selectedIndex < 0 || selection.item !== selected)) {
    setSelection({ key: rowKey(selected), index, tab: selection.tab, item: selected });
  }
  const snoozedRows = useQuery({ ...inboxQueryOptions(api, workspace.id, "snoozed"), enabled: Boolean(departed) });
  const snoozedRow = departed && snoozedRows.data?.items.find(row => row.issueId === departed.issueId);
  const departure: InboxDeparture | undefined = departed && { snoozedUntil: snoozedRow ? snoozedRow.snoozedUntil ?? undefined : undefined };
  const unreadCount = query.data?.unreadCount ?? 0;
  const copy = tabMeta[tab];
  const actionError =
    markRead.error ??
    markUnread.error ??
    markAllRead.error ??
    archive.error ??
    archiveAll.error ??
    unarchive.error ??
    snooze.error ??
    unsnooze.error ??
    setSubscribed.error;

  function resetErrors() {
    markRead.reset();
    markUnread.reset();
    markAllRead.reset();
    archive.reset();
    archiveAll.reset();
    unarchive.reset();
    snooze.reset();
    unsnooze.reset();
    setSubscribed.reset();
  }

  function openItem(item: InboxItem) {
    if (!item.unread || markRead.isPending) return;
    resetErrors();
    markRead.mutate(item.id);
  }

  function pendingOn(item: InboxItem) {
    return {
      reading: markRead.isPending && markRead.variables === item.id,
      acting: (markUnread.isPending && markUnread.variables === item.id) ||
        (archive.isPending && archive.variables === item.id) ||
        (unarchive.isPending && unarchive.variables === item.id) ||
        (snooze.isPending && snooze.variables?.id === item.id) ||
        (unsnooze.isPending && unsnooze.variables === item.id) ||
        (setSubscribed.isPending && setSubscribed.variables?.id === item.issueId),
    };
  }

  function actions(item: InboxItem): InboxActionsProps {
    const leave = () => leaving.current.add(rowKey(item));
    const pending = pendingOn(item);
    return {
      tab,
      unread: item.unread,
      busy: pending.reading || pending.acting,
      onToggleRead: () => {
        resetErrors();
        (item.unread ? markRead : markUnread).mutate(item.id);
      },
      onArchive: () => {
        resetErrors();
        leave();
        if (tab === "archived") unarchive.mutate(item.id);
        else recordUndo(archive.mutateAsync(item.id), { tab, kind: "archive", item });
      },
      onSnooze: snoozedUntil => {
        setSnoozeRequest(0);
        resetErrors();
        leave();
        recordUndo(snooze.mutateAsync({ id: item.id, snoozedUntil }), { tab, kind: "snooze", item, until: snoozedUntil });
      },
      onPickSnooze: () => {
        setSnoozeRequest(0);
        resetErrors();
        setSnoozePicker(item.id);
      },
      onUnsnooze: () => {
        resetErrors();
        leave();
        unsnooze.mutate(item.id);
      },
      onUnsubscribeArchive: item.subscribed && item.issueId && !item.assignedToMe && tab !== "archived" ? () => {
        resetErrors();
        leave();
        const issueId = item.issueId ?? "";
        recordUndo(setSubscribed.mutateAsync({ id: issueId, subscribed: false }).then(() => archive.mutateAsync(item.id)),
          { tab, kind: "unsubscribe", item });
      } : undefined,
    };
  }

  const undoing = unarchive.isPending || unsnooze.isPending || setSubscribed.isPending;

  function recordUndo(request: Promise<void>, done: UndoableAction) {
    void request.then(() => setUndoSteps(steps => [...steps, done]), () => {});
  }

  function undo() {
    const step = lastAction;
    if (!step || undoing) return;
    const { kind, item, tab: origin } = step;
    resetErrors();
    const request = kind === "archive" ? unarchive.mutateAsync(item.id)
      : kind === "snooze" ? unsnooze.mutateAsync(item.id)
        : setSubscribed.mutateAsync({ id: item.issueId ?? "", subscribed: true }).then(() => unarchive.mutateAsync(item.id));
    void request.then(() => {
      setUndoSteps(steps => steps.filter(entry => entry !== step));
      leaving.current.delete(rowKey(item));
      // The restored item is open again only where it came back to.
      if (origin === tab) {
        setSelection({ key: rowKey(item), index: 0, tab, item });
        pendingFocus.current = rowKey(item);
      }
    }, () => {});
  }

  /** Brings back the open issue that left the inbox while the member was on it. */
  function restoreDeparted() {
    if (!departed || undoing) return;
    resetErrors();
    void (snoozedRow ? unsnooze.mutateAsync(snoozedRow.id) : unarchive.mutateAsync(departed.id)).then(() => {}, () => {});
  }

  function openNextAfterDeparture() {
    if (!selection || !items) return;
    leaving.current.add(selection.key);
    const next = items[Math.min(selection.index, items.length - 1)];
    if (next) select(next, Math.min(selection.index, items.length - 1));
    else setSelection(undefined);
  }

  function select(item: InboxItem, nextIndex: number) {
    setSnoozeRequest(0);
    setSelection({ key: rowKey(item), index: nextIndex, tab, item });
  }

  function closePreview() {
    if (selected) selectionButtons.current.get(rowKey(selected))?.focus();
    setSnoozeRequest(0);
    setSelection(undefined);
  }

  function openContextMenu(item: InboxItem, point?: MenuAnchor["point"]) {
    const trigger = selectionButtons.current.get(rowKey(item));
    if (!trigger) return;
    contextMenuSeq.current += 1;
    setContextMenu({ seq: contextMenuSeq.current, itemId: item.id, anchor: { trigger, point }, tab });
  }

  const onShortcut = useEffectEvent((event: KeyboardEvent) => {
    if (shouldIgnorePageShortcut(event, { allowShift: true }) || isGlobalChordPending()) return;
    const target = event.target;
    if (target instanceof Element && target.closest('[role="menu"]')) return;
    if (target instanceof HTMLElement && target !== document.body && !root.current?.contains(target)) return;
    const key = event.key.toLowerCase();
    if (key === "escape" && selected) {
      event.preventDefault();
      closePreview();
      return;
    }
    if (event.shiftKey && key !== "e") return;
    if (key === "z" && (departed || lastAction)) {
      event.preventDefault();
      if (departed) restoreDeparted();
      else undo();
      return;
    }
    if (key === "e" && departed && !event.shiftKey) {
      event.preventDefault();
      openNextAfterDeparture();
      return;
    }
    if (!items?.length) return;
    if (key === "j" || key === "k" || key === "arrowdown" || key === "arrowup") {
      event.preventDefault();
      const forward = key === "j" || key === "arrowdown";
      const nextIndex = forward ? Math.min(index + 1, items.length - 1) : index < 0 ? items.length - 1 : Math.max(0, index - 1);
      const item = items[nextIndex];
      if (!item) return;
      select(item, nextIndex);
      selectionButtons.current.get(rowKey(item))?.focus();
      return;
    }
    if (!selected || departed) return;
    const controls = actions(selected);
    // Opening a row marks it read in the background; that must not swallow the next triage key.
    const { reading, acting } = pendingOn(selected);
    if (acting || (reading && key === "u")) return;
    if (key === "enter") {
      const control = target instanceof Element ? target.closest("a, button, summary") : null;
      if (control && control !== selectionButtons.current.get(rowKey(selected))) return;
      const path = inboxItemTarget(workspace.slug, selected);
      if (!path) return;
      event.preventDefault();
      openItem(selected);
      push(path);
    } else if (key === "e" && event.shiftKey) {
      if (!controls.onUnsubscribeArchive) return;
      event.preventDefault();
      controls.onUnsubscribeArchive();
    } else if (key === "e" || key === "u" || (key === "h" && tab === "inbox")) {
      event.preventDefault();
      if (key === "e") controls.onArchive();
      if (key === "u") controls.onToggleRead();
      // Without the floating bar there is no snooze menu to open, so H asks for the time.
      if (key === "h" && selected.issueId && barHidden) controls.onPickSnooze();
      else if (key === "h") setSnoozeRequest(request => request + 1);
    }
  });

  const selectedKey = selected && rowKey(selected);
  const readOpened = useEffectEvent(() => {
    // Opening a row reads it, including the row that opens after the last one was handled. The row stays
    // until it is archived or snoozed; rows opened in the snoozed tab keep coming back unread.
    if (selected && !departed && tab === "inbox") openItem(selected);
  });
  useEffect(() => {
    if (selectedKey) readOpened();
  }, [selectedKey]);
  useEffect(() => {
    // Archiving or snoozing removes the focused control; keep keyboard triage on the item that is now open.
    const focused = document.activeElement;
    if (selectedKey && (!focused || focused === document.body)) selectionButtons.current.get(selectedKey)?.focus();
  }, [selectedKey]);
  useEffect(() => {
    const wanted = pendingFocus.current;
    if (!wanted || !selectedKey || (wanted !== true && wanted !== selectedKey)) return;
    const button = selectionButtons.current.get(selectedKey);
    if (!button) return;
    pendingFocus.current = undefined;
    button.focus();
  });

  useEffect(() => {
    if (showingReviews) return;
    function handle(event: KeyboardEvent) {
      onShortcut(event);
    }
    window.addEventListener("keydown", handle);
    return () => window.removeEventListener("keydown", handle);
  }, [showingReviews]);

  const issueOpen = Boolean(selected?.issueId);
  const split = useRef<HTMLDivElement>(null);
  useFillWindowBelow(split, issueOpen);

  return (
    <TasksShell activeSection="inbox">
    <section ref={root} className={`mx-auto grid w-full min-w-0 gap-5 ${issueOpen ? "" : selected ? "max-w-6xl" : "max-w-5xl"}`}>
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
          <h1 className="text-title font-semibold tracking-tight text-ink">{t("inboxTitle")}</h1>
          {!showingReviews && unreadCount > 0 && (
            <Badge tone="info">{t("inboxUnreadBadge", { count: unreadCount })}</Badge>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {!showingReviews && unreadCount > 0 && (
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
          {!showingReviews && tab !== "archived" && Boolean(items?.length) && (
            <Button
              variant="secondary"
              size="sm"
              disabled={archiveAll.isPending}
              onClick={() => {
                resetErrors();
                setArchiveAllRequest({ tab, ids: items?.map(item => item.id) ?? [] });
              }}
            >
              {t("inboxArchiveAll")}
            </Button>
          )}
        </div>
      </header>

      <SegmentedControl
        label={t("inboxTabsLabel")}
        value={showingReviews ? "reviews" : tab}
        onChange={value => {
          const params = new URLSearchParams(search);
          if (value === "inbox") params.delete("tab");
          else params.set("tab", value);
          const suffix = params.toString();
          replace(suffix ? `${pathname}?${suffix}` : pathname);
          setSelection(undefined);
          setSnoozeRequest(0);
        }}
        className="max-w-full justify-self-start"
        options={[
          { value: "inbox", label: t(tabMeta.inbox.label), count: unreadCount || undefined },
          ...(guest ? [] : [{ value: "reviews", label: t("myReviews"), count: reviewsCount || undefined }]),
          { value: "snoozed", label: t(tabMeta.snoozed.label) },
          { value: "archived", label: t(tabMeta.archived.label) },
        ]}
      />

      {showingReviews ? (
        <Suspense fallback={<LoadFeedback pending queries={[]} />}>
          <MyReviewsPage embedded />
        </Suspense>
      ) : <>
        <LoadFeedback queries={[query]} />

        {actionError && (
          <Callout tone="warning" role="alert">
            {errorMessage(actionError)}
          </Callout>
        )}

        {lastAction && !(tab === "inbox" && items?.length === 0) && <UndoNotice action={lastAction} busy={undoing} onUndo={undo} />}

        {items && items.length === 0 && !departed && (tab === "inbox" ? (
          <EmptyState
            icon={<CheckIcon />}
            title={t(copy.emptyTitle)}
            description={lastAction && undoNoticeText(lastAction)}
            action={lastAction && <UndoButton busy={undoing} onUndo={undo} />}
          />
        ) : (
          <EmptyState
            icon={<InboxIcon />}
            title={t(copy.emptyTitle)}
            description={copy.emptyDesc && t(copy.emptyDesc)}
          />
        ))}

        {items && (items.length > 0 || departed) && (
          <div ref={split} className={`grid min-w-0 items-start gap-3 ${issueOpen ? SPLIT_LAYOUT
            : selected ? "lg:grid-cols-[minmax(0,1fr)_minmax(0,0.9fr)]" : ""}`}>
            {selected?.issueId && <div className="min-w-0 lg:relative lg:order-last lg:h-full lg:overflow-y-auto lg:overscroll-contain">
              <Suspense fallback={<p role="status" className="p-4 text-control text-muted transition-opacity delay-150 duration-(--duration-overlay) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">{t("loading")}</p>}>
                <InboxIssuePane item={selected} issueId={selected.issueId} controls={actions(selected)} departure={departure}
                  showBar={!barHidden} snoozeRequest={snoozeRequest} restoring={undoing}
                  onBack={closePreview} onNext={openNextAfterDeparture} onRestore={restoreDeparted} />
              </Suspense>
            </div>}
            {selected && !selected.issueId && <div className="min-w-0 lg:order-last lg:sticky lg:top-4">
              <Suspense fallback={<p role="status" className="p-4 text-control text-muted transition-opacity delay-150 duration-(--duration-overlay) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">{t("loading")}</p>}>
                <InboxTriagePanel item={selected} target={inboxItemTarget(workspace.slug, selected)} targetLabel={inboxTargetLabel(selected)} onClose={closePreview}
                  onOpen={() => openItem(selected)}>
                  <InboxActions key={selected.id} {...actions(selected)} inPreview snoozeRequest={snoozeRequest} />
                </InboxTriagePanel>
              </Suspense>
            </div>}
            {items.length > 0 && <ul aria-label={t(copy.label)}
              className={`divide-y divide-divider/80 rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card) ${issueOpen ? "max-lg:hidden lg:relative lg:max-h-full lg:overflow-y-auto lg:overscroll-contain" : ""}`}>
            {items.map((item, itemIndex) => (
              <InboxRow
                key={item.id}
                item={item}
                actions={actions(item)}
                target={inboxItemTarget(workspace.slug, item)}
                split={Boolean(selected)}
                selected={selectedKey === rowKey(item)}
                statuses={statuses.data?.statuses}
                mentionNames={mentionNames}
                onSelect={() => selectedKey === rowKey(item) ? closePreview() : select(item, itemIndex)}
                onOpen={() => openItem(item)}
                onContextMenu={point => openContextMenu(item, point)}
                register={element => {
                  if (element) selectionButtons.current.set(rowKey(item), element);
                  else selectionButtons.current.delete(rowKey(item));
                }}
              />
            ))}
            </ul>}
          </div>
        )}
        {(() => {
          const contextItem = contextMenu ? items?.find(item => item.id === contextMenu.itemId) : undefined;
          if (!contextMenu || !contextItem) return null;
          const controls = actions(contextItem);
          const target = inboxItemTarget(workspace.slug, contextItem);
          const menuItems: MenuItem[] = [
            ...(target ? [{
              id: "open-new-tab",
              label: t("openInNewTab"),
              onSelect: () => {
                openItem(contextItem);
                const base = publicUrl || (typeof window !== "undefined" ? window.location.origin : "");
                window.open(base ? `${base}${target}` : target, "_blank", "noopener,noreferrer");
              },
            }] : []),
            ...(tab !== "archived" ? [{
              id: "toggle-read",
              label: t(controls.unread ? "inboxMarkRead" : "inboxMarkUnread"),
              disabled: controls.busy,
              separatorBefore: Boolean(target),
              onSelect: controls.onToggleRead,
            }] : []),
            ...(tab === "inbox" ? [{
              id: "snooze",
              label: t("inboxSnooze"),
              disabled: controls.busy,
              submenu: snoozeMenuItems(controls, "snooze:"),
            }] : []),
            ...(tab === "snoozed" ? [{
              id: "unsnooze",
              label: t("inboxUnsnooze"),
              disabled: controls.busy,
              separatorBefore: true,
              onSelect: controls.onUnsnooze,
            }] : []),
            {
              id: "archive",
              label: t(tab === "archived" ? "inboxUnarchive" : "inboxArchive"),
              disabled: controls.busy,
              separatorBefore: tab === "archived" && Boolean(target),
              onSelect: controls.onArchive,
            },
            ...(controls.onUnsubscribeArchive ? [{
              id: "unsubscribe-archive",
              label: t("inboxUnsubscribeArchive"),
              disabled: controls.busy,
              onSelect: controls.onUnsubscribeArchive,
            }] : []),
          ];
          return (
            <Menu
              key={contextMenu.seq}
              label={t("inboxContextMenu")}
              anchor={contextMenu.anchor}
              panelClassName="w-48"
              items={menuItems}
              onDismiss={() => setContextMenu(null)}
            />
          );
        })()}
        {snoozePicker && <Suspense fallback={null}>
          <InboxSnoozeDialog
            busy={snooze.isPending}
            error={snooze.error && snooze.variables?.id === snoozePicker ? errorMessage(snooze.error) : undefined}
            onClose={() => setSnoozePicker(undefined)}
            onSnooze={snoozedUntil => {
              resetErrors();
              const item = items?.find(row => row.id === snoozePicker);
              const request = snooze.mutateAsync({ id: snoozePicker, snoozedUntil });
              void request.then(() => {
                setSnoozePicker(undefined);
                pendingFocus.current = true;
              }, () => {});
              if (item) recordUndo(request, { tab, kind: "snooze", item, until: snoozedUntil });
            }}
          />
        </Suspense>}
        {archiveAllRequest && <Suspense fallback={null}>
          <InboxArchiveAllDialog
            count={archiveAllRequest.ids.length}
            pending={archiveAll.isPending}
            error={archiveAll.error ? errorMessage(archiveAll.error) : undefined}
            onClose={() => {
              archiveAll.reset();
              setArchiveAllRequest(undefined);
            }}
            onConfirm={() => {
              archiveAll.mutateAsync(archiveAllRequest).then(() => {
                setArchiveAllRequest(undefined);
                setSelection(undefined);
                // Archive all cannot be undone, and an older step would bring back one row of the many.
                setUndoSteps([]);
              }, () => {});
            }}
          />
        </Suspense>}
        {/* Keyboard hints only where a keyboard is likely, and only when there are rows to act on. */}
        {items && (items.length > 0 || departed) &&
          <p className={`hidden text-caption text-muted md:block ${issueOpen ? "lg:hidden" : ""}`}>{t("inboxShortcuts")}</p>}
      </>}
    </section>
    </TasksShell>
  );
}

// With an issue open on a wide window the list and the issue each scroll within the window, below the tabs. Both
// scrollers are positioned so absolutely placed content inside them (screen reader text) cannot lengthen the page.
const SPLIT_LAYOUT = "lg:grid-cols-[minmax(16rem,22rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)] "
  + "lg:h-[calc(100dvh-var(--inbox-split-top,0px)-var(--shell-bottom-inset,0px)-1rem)] lg:mb-[calc(-1*var(--inbox-split-tail,0px))]";

/**
 * Measures where the split view starts on the page, and the page padding below it, so it fills the rest of the window
 * without the page scrolling as a whole.
 */
function useFillWindowBelow(ref: RefObject<HTMLElement | null>, enabled: boolean) {
  useLayoutEffect(() => {
    const element = ref.current;
    if (!enabled || !element) return;
    const page = element.closest("main");
    const update = () => {
      element.style.setProperty("--inbox-split-top", `${element.getBoundingClientRect().top + window.scrollY}px`);
      const tail = page ? Number.parseFloat(getComputedStyle(page).paddingBottom) || 0 : 0;
      element.style.setProperty("--inbox-split-tail", `${tail}px`);
    };
    update();
    // Notices and errors above the split view move it down.
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(update);
    if (element.parentElement) observer?.observe(element.parentElement);
    window.addEventListener("resize", update);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", update);
      element.style.removeProperty("--inbox-split-top");
      element.style.removeProperty("--inbox-split-tail");
    };
  }, [ref, enabled]);
}

/** Current names for mentions in row summaries; each directory loads only when a summary mentions that kind. */
function useMentionNames(items: readonly InboxItem[] | undefined): MentionNames {
  const api = useApi();
  const workspace = useWorkspace();
  const text = items?.map(item => item.body).join("\n") ?? "";
  const members = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: text.includes("mention://member/"), retry: false });
  const agents = useQuery({ ...agentsQueryOptions(api, workspace.id), enabled: text.includes("mention://agent/"), retry: false });
  const squads = useQuery({ ...squadsQueryOptions(api, workspace.id), enabled: text.includes("mention://squad/"), retry: false });
  return useMemo(() => new Map([
    ...(members.data?.members ?? []).map(member => [`member/${member.userId.toLowerCase()}`, member.name] as const),
    ...(agents.data?.agents ?? []).map(agent => [`agent/${agent.id.toLowerCase()}`, agent.name] as const),
    ...(squads.data?.squads ?? []).map(squad => [`squad/${squad.id.toLowerCase()}`, squad.name] as const),
  ]), [members.data, agents.data, squads.data]);
}

// The server appends the failing check's name and expected/actual result on the lines after the reason; the
// output tail that follows stays on the run page.
function RunFailureBodyLines({ body }: { body: string }) {
  const { reason, details } = runFailureBody(body);
  return <>
    <p className="truncate text-caption leading-5 text-muted">{reason}</p>
    {details && <p className="truncate text-caption leading-5 text-muted">{details.split("\n")[0]}</p>}
  </>;
}

function InboxRow({
  item,
  actions,
  target,
  split,
  selected,
  statuses,
  mentionNames,
  onSelect,
  onOpen,
  onContextMenu,
  register,
}: {
  item: InboxItem;
  actions: InboxActionsProps;
  target?: string;
  split: boolean;
  selected: boolean;
  statuses?: readonly Status[];
  mentionNames: MentionNames;
  onSelect: () => void;
  onOpen: () => void;
  onContextMenu: (point?: MenuAnchor["point"]) => void;
  register: (element: HTMLButtonElement | null) => void;
}) {
  const unread = item.unread;
  const kind = inboxKindMeta(item);
  const statusRecord = statuses?.find(row => row.key === item.issueStatusKey);
  const status = item.issueStatusKey && (statusRecord ? statusLabel(statusRecord) : statusKeyLabel(item.issueStatusKey));
  const returned = actions.tab === "inbox" && unread && item.returnedAt !== null && Date.parse(item.returnedAt) <= Date.now();
  const actorName = item.actorType === "system" ? t("inboxActorSystem") : item.actorName;
  const displayTitle = item.issueTitle || item.title || item.issueIdentifier || t(kind.label);

  return (
    <li
      data-inbox-item-id={item.id}
      data-unread={unread ? "true" : "false"}
      onClick={event => {
        if (event.defaultPrevented) return;
        if (typeof window !== "undefined" && window.getSelection()?.toString()) return;
        if (event.target instanceof Element && event.target.closest('a, button, input, select, textarea, [role="menuitem"], [role="menu"], [data-inbox-actions]')) {
          return;
        }
        onSelect();
      }}
      onContextMenu={event => {
        if (event.defaultPrevented) return;
        event.preventDefault();
        const { clientX: x, clientY: y } = event;
        onContextMenu(x || y ? { x, y } : undefined);
      }}
      onKeyDown={event => {
        if (event.key !== "ContextMenu" && !(event.shiftKey && event.key === "F10")) return;
        event.preventDefault();
        onContextMenu(undefined);
      }}
      className={`group flex min-w-0 cursor-pointer flex-col gap-1.5 px-3.5 py-2.5 transition-colors duration-(--duration-micro) ${!split ? "sm:flex-row sm:items-center sm:justify-between sm:gap-3" : ""} ${
        selected ? "bg-info-surface/60 ring-1 ring-inset ring-info-ink/30" :
          unread ? "bg-info-surface/20 hover:bg-info-surface/35" : "hover:bg-surface-subtle/50"
      }`}
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5">
        <span
          aria-label={unread ? t("inboxUnreadIndicator") : undefined}
          aria-hidden={unread ? undefined : true}
          className={`mt-2 size-2 shrink-0 rounded-full transition-[background-color,transform,scale] duration-(--duration-micro) ease-(--ease-out-quart) motion-reduce:transition-none ${unread ? "scale-100 bg-action" : "scale-75 bg-transparent"}`}
        />
        <div className="grid min-w-0 flex-1 gap-1">
          {/* Each part keeps to one line so rows are the same height at every list width. */}
          <div className="flex min-w-0 items-center gap-2">
            <span className="flex shrink-0"><Badge tone={kind.tone}>{t(kind.label)}</Badge></span>
              <button
                ref={register}
                type="button"
                data-inbox-select
                aria-pressed={selected}
                onClick={onSelect}
                className="inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1.5 rounded-control text-left text-control leading-5 hover:text-info-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
              >
                {item.issueIdentifier && (
                  <span className="shrink-0 rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-caption font-normal tabular-nums text-muted ring-1 ring-inset ring-divider">
                    {item.issueIdentifier}
                  </span>
                )}
                <span className={`truncate ${unread ? "font-semibold text-ink" : "font-medium text-ink/90"}`}>
                  {displayTitle}
                </span>
              </button>
              {item.itemsCount > 1 && <span title={t("inboxRowCount", { count: item.itemsCount })}
                className="shrink-0 rounded-full bg-surface-subtle px-1.5 text-dense tabular-nums text-muted ring-1 ring-inset ring-divider">
                <span aria-hidden="true">{item.itemsCount}</span>
                <span className="sr-only">{t("inboxRowCount", { count: item.itemsCount })}</span>
              </span>}
          </div>

          {item.body && (item.kind === "run_failed" && !item.details?.reply_notice ? <RunFailureBodyLines body={item.body} /> : (
            <p className="truncate text-caption leading-5 text-muted">
              {item.details?.reply_notice === "failed"
                ? t("docReplyFailed")
                : item.details?.reply_notice === "empty"
                  ? t("docReplyEmpty")
                  : stripMarkdownPreview(item.body, mentionNames)}
            </p>
          ))}

          {(item.onBehalfOfUserId || item.subscribedByAgent) &&
            <div className="truncate text-caption text-muted [&>span+span]:ml-2">
              {item.onBehalfOfUserId && <span>{t("issueCreatedOnBehalf", {
                agent: item.creationAgentName ?? t("issueAgentUnavailable"),
                user: item.creationRequesterName ?? t("issueMemberUnavailable"),
              })}</span>}
              {item.subscribedByAgent && <span>{t("issueSubscribedByAgent")}</span>}
            </div>}

          <div className="flex min-w-0 items-center gap-x-2.5 overflow-hidden whitespace-nowrap text-caption text-muted">
            {actorName && item.kind !== "issue_created_on_behalf" && <span className="min-w-0 truncate font-medium text-ink/80">{actorName}</span>}
            {status && <span className="shrink-0">{status}</span>}
            {returned && <span className="flex shrink-0"><Badge tone="info">{t("inboxReturned")}</Badge></span>}
            {returned && item.snoozeArrivals > 0 && <span className="shrink-0">{t("inboxReturnedArrivals", { count: item.snoozeArrivals })}</span>}
            <time dateTime={item.createdAt} title={formatDateTime(item.createdAt)} className="shrink-0 tabular-nums">
              {formatRelativeTime(item.createdAt)}
            </time>
            {actions.tab === "snoozed" && item.snoozedUntil && (
              <span className="flex shrink-0"><Badge tone="neutral">
                {t("inboxSnoozedUntil", { time: formatDateTimeShort(item.snoozedUntil) })}
              </Badge></span>
            )}
          </div>
        </div>
      </div>

      {/* Inline actions sit beside the text of a wide list. A narrow list leaves them to the open row, the context menu
          and the shortcuts, so no row keeps an empty band for them. */}
      {!selected && !split && (
        <div
          data-inbox-actions=""
          className="hidden shrink-0 items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 sm:flex"
        >
          <InboxActions {...actions} />
          {target && <NavigationLink variant="inline" href={target} onClick={onOpen} className="px-2 py-1 text-caption">
            {inboxTargetLabel(item)}
          </NavigationLink>}
        </div>
      )}
    </li>
  );
}

type UndoableAction = { tab: InboxTab; item: InboxItem } & ({ kind: "archive" | "unsubscribe" } | { kind: "snooze"; until: string });

function undoNoticeText(action: UndoableAction) {
  const title = action.item.issueTitle || action.item.title || action.item.issueIdentifier || t(inboxKindMeta(action.item).label);
  return action.kind === "snooze"
    ? t("inboxSnoozedNotice", { title, time: formatDateTimeShort(action.until) })
    : t(action.kind === "archive" ? "inboxArchivedNotice" : "inboxUnsubscribedNotice", { title });
}

function UndoButton({ busy, onUndo }: { busy: boolean; onUndo: () => void }) {
  return <Button variant="ghost" size="sm" aria-keyshortcuts="Z" disabled={busy} onClick={onUndo}>{t("inboxUndo")}</Button>;
}

function UndoNotice({ action, busy, onUndo }: { action: UndoableAction; busy: boolean; onUndo: () => void }) {
  return <div role="status" aria-label={t("inboxUndoNoticeLabel")}
    className={`flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface-subtle/60 px-3 py-1.5 text-caption ${inlineRevealClassName}`}>
    <span className="min-w-0 truncate text-ink">{undoNoticeText(action)}</span>
    <UndoButton busy={busy} onUndo={onUndo} />
  </div>;
}

function InboxActions({ tab, unread, busy, onToggleRead, onArchive, onSnooze, onPickSnooze, onUnsnooze, onUnsubscribeArchive, inPreview, snoozeRequest }: InboxActionsProps & {
  inPreview?: boolean;
  snoozeRequest?: number;
}) {
  const menu = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const trigger = menu.current?.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]');
    if (snoozeRequest && trigger?.getAttribute("aria-expanded") === "false") trigger.click();
  }, [snoozeRequest]);

  return <div className={`flex items-center gap-1 ${inPreview ? "flex-wrap" : ""}`}>
    {(inPreview || tab === "inbox") && <Button variant="ghost" size="sm" disabled={busy} onClick={onToggleRead}>
      {t(unread ? "inboxMarkRead" : "inboxMarkUnread")}
    </Button>}
    {tab === "inbox" && <div ref={menu}>
      <Menu label={t("inboxSnooze")} align="end" triggerClassName="min-h-7 px-2 py-1 text-caption"
        items={snoozeMenuItems({ busy, onSnooze, onPickSnooze })} />
    </div>}
    {(inPreview || tab !== "snoozed") && <Button variant={tab === "archived" ? "secondary" : "ghost"} size="sm"
      disabled={busy} onClick={onArchive}>
      {t(tab === "archived" ? "inboxUnarchive" : "inboxArchive")}
    </Button>}
    {tab === "snoozed" && <Button variant="secondary" size="sm" disabled={busy} onClick={onUnsnooze}>
      {t("inboxUnsnooze")}
    </Button>}
    {inPreview && onUnsubscribeArchive && <Button variant="ghost" size="sm" disabled={busy} onClick={onUnsubscribeArchive}>
      {t("inboxUnsubscribeArchive")}
    </Button>}
  </div>;
}
