"use client";

import {
  inboxQueryOptions,
  myReviewsQuery,
  paths,
  useArchiveAllInboxMutation,
  useArchiveInboxItemMutation,
  useMarkAllInboxReadMutation,
  useMarkInboxReadMutation,
  useMarkInboxUnreadMutation,
  useSetIssueSubscribedMutation,
  useSnoozeInboxItemMutation,
  useUnarchiveInboxItemMutation,
  useUnsnoozeInboxItemMutation,
  type InboxItem,
  type InboxTab,
} from "@baton/core";
import { Badge, Button, Callout, CheckIcon, EmptyState, InboxIcon, Menu, SegmentedControl, type BadgeTone, type MenuAnchor, type MenuItem } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useEffectEvent, useRef, useState } from "react";
import { formatDateTime, formatDateTimeShort, formatRelativeTime, t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { TasksShell } from "../shared/tasks-shell";
import { runFailureMessage } from "../shared/run-failure-message";
import { isGlobalChordPending, shouldIgnorePageShortcut } from "../shared/shortcut-guard";
import { stripMarkdownPreview } from "../shared/markdown-preview";

const InboxTriagePanel = lazy(() => import("./inbox-triage-panel"));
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
    emptyDesc: "inboxEmptySnoozedDesc",
  },
  archived: {
    label: "inboxTabArchived",
    emptyTitle: "inboxEmptyArchivedTitle",
    emptyDesc: "inboxEmptyArchivedDesc",
  },
};

const kindMeta: Record<string, { label: MessageKey; tone: BadgeTone }> = {
  message_issue_draft: { label: "messageDraftInbox", tone: "info" },
  doc_mentioned: { label: "docInboxMention", tone: "info" },
  doc_comment: { label: "docTabComments", tone: "neutral" },
  app_connection_required: { label: "appConnectionNotice", tone: "warning" },
  issue_assigned: { label: "inboxKindIssueAssigned", tone: "info" },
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

const settledDraftMeta: Record<string, { label: MessageKey; tone: BadgeTone }> = {
  created: { label: "messageDraftInboxCreated", tone: "success" },
  discarded: { label: "messageDraftInboxDiscarded", tone: "neutral" },
  expired: { label: "messageDraftInboxExpired", tone: "neutral" },
};

function inboxKindMeta(item: InboxItem) {
  const settled = item.kind === "message_issue_draft" && item.details?.draft_status ? settledDraftMeta[item.details.draft_status] : undefined;
  return settled ?? kindMeta[item.kind] ?? { label: "inboxKindDefault" as const, tone: "neutral" as const };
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
  const [selection, setSelection] = useState<{ id: string; index: number; tab: InboxTab }>();
  const [snoozeRequest, setSnoozeRequest] = useState(0);
  const [snoozePicker, setSnoozePicker] = useState<string>();
  const [lastAction, setLastAction] = useState<UndoableAction>();
  const [archiveAllRequest, setArchiveAllRequest] = useState<{ tab: Exclude<InboxTab, "archived">; ids: string[] }>();
  const contextMenuSeq = useRef(0);
  const [contextMenu, setContextMenu] = useState<{ seq: number; itemId: string; anchor: MenuAnchor; tab: InboxTab } | null>(null);
  const root = useRef<HTMLElement>(null);
  const selectionButtons = useRef(new Map<string, HTMLButtonElement>());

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

  const items = query.data?.items;
  const selectedIndex = selection && items ? items.findIndex(item => item.id === selection.id) : -1;
  const index = selectedIndex < 0 && selection && items ? Math.min(selection.index, items.length - 1) : selectedIndex;
  const selected = items?.[index];
  // When the open item leaves the list, the item that takes its place stays open even if the list changes again.
  if (selection && selected && selectedIndex < 0) {
    setSelection({ id: selected.id, index, tab: selection.tab });
  }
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
    if (item.readAt || markRead.isPending) return;
    resetErrors();
    markRead.mutate(item.id);
  }

  function actions(item: InboxItem): InboxActionsProps {
    return {
      tab,
      unread: !item.readAt,
      busy: (markRead.isPending && markRead.variables === item.id) ||
        (markUnread.isPending && markUnread.variables === item.id) ||
        (archive.isPending && archive.variables === item.id) ||
        (unarchive.isPending && unarchive.variables === item.id) ||
        (snooze.isPending && snooze.variables?.id === item.id) ||
        (unsnooze.isPending && unsnooze.variables === item.id) ||
        (setSubscribed.isPending && setSubscribed.variables?.id === item.issueId),
      onToggleRead: () => {
        resetErrors();
        (item.readAt ? markUnread : markRead).mutate(item.id);
      },
      onArchive: () => {
        resetErrors();
        if (tab === "archived") unarchive.mutate(item.id);
        else recordUndo(archive.mutateAsync(item.id), { tab, kind: "archive", item });
      },
      onSnooze: snoozedUntil => {
        setSnoozeRequest(0);
        resetErrors();
        recordUndo(snooze.mutateAsync({ id: item.id, snoozedUntil }), { tab, kind: "snooze", item, until: snoozedUntil });
      },
      onPickSnooze: () => {
        setSnoozeRequest(0);
        resetErrors();
        setSnoozePicker(item.id);
      },
      onUnsnooze: () => {
        resetErrors();
        unsnooze.mutate(item.id);
      },
      onUnsubscribeArchive: item.subscribed && item.issueId && tab !== "archived" ? () => {
        resetErrors();
        const issueId = item.issueId ?? "";
        recordUndo(setSubscribed.mutateAsync({ id: issueId, subscribed: false }).then(() => archive.mutateAsync(item.id)),
          { tab, kind: "unsubscribe", item });
      } : undefined,
    };
  }

  const undoing = unarchive.isPending || unsnooze.isPending || setSubscribed.isPending;

  function recordUndo(request: Promise<void>, done: UndoableAction) {
    void request.then(() => setLastAction(done), () => {});
  }

  function undo() {
    if (!lastAction || undoing) return;
    const { kind, item, tab: origin } = lastAction;
    resetErrors();
    const request = kind === "archive" ? unarchive.mutateAsync(item.id)
      : kind === "snooze" ? unsnooze.mutateAsync(item.id)
        : setSubscribed.mutateAsync({ id: item.issueId ?? "", subscribed: true }).then(() => unarchive.mutateAsync(item.id));
    void request.then(() => {
      setLastAction(current => current === lastAction ? undefined : current);
      // The restored item is open again only where it came back to.
      if (origin === tab) setSelection({ id: item.id, index: 0, tab });
    }, () => {});
  }

  function select(item: InboxItem, nextIndex: number) {
    setSnoozeRequest(0);
    setSelection({ id: item.id, index: nextIndex, tab });
  }

  function closePreview() {
    if (selected) selectionButtons.current.get(selected.id)?.focus();
    setSnoozeRequest(0);
    setSelection(undefined);
  }

  function openContextMenu(item: InboxItem, point?: MenuAnchor["point"]) {
    const trigger = selectionButtons.current.get(item.id);
    if (!trigger) return;
    contextMenuSeq.current += 1;
    setContextMenu({ seq: contextMenuSeq.current, itemId: item.id, anchor: { trigger, point }, tab });
  }

  const onShortcut = useEffectEvent((event: KeyboardEvent) => {
    if (shouldIgnorePageShortcut(event) || isGlobalChordPending()) return;
    const target = event.target;
    if (target instanceof Element && target.closest('[role="menu"]')) return;
    if (target instanceof HTMLElement && target !== document.body && !root.current?.contains(target)) return;
    const key = event.key.toLowerCase();
    if (key === "z" && lastAction) {
      event.preventDefault();
      undo();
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
      selectionButtons.current.get(item.id)?.focus();
      return;
    }
    if (!selected) return;
    const controls = actions(selected);
    if (controls.busy) return;
    if (key === "enter") {
      const control = target instanceof Element ? target.closest("a, button, summary") : null;
      if (control && control !== selectionButtons.current.get(selected.id)) return;
      const path = inboxItemTarget(workspace.slug, selected);
      if (!path) return;
      event.preventDefault();
      openItem(selected);
      push(path);
    } else if (key === "e" || key === "u" || (key === "h" && tab === "inbox")) {
      event.preventDefault();
      if (key === "e") controls.onArchive();
      if (key === "u") controls.onToggleRead();
      if (key === "h") setSnoozeRequest(request => request + 1);
    }
  });

  const selectedId = selected?.id;
  useEffect(() => {
    // Archiving or snoozing removes the focused control; keep keyboard triage on the item that is now open.
    const focused = document.activeElement;
    if (selectedId && (!focused || focused === document.body)) selectionButtons.current.get(selectedId)?.focus();
  }, [selectedId]);

  useEffect(() => {
    if (showingReviews) return;
    function handle(event: KeyboardEvent) {
      onShortcut(event);
    }
    window.addEventListener("keydown", handle);
    return () => window.removeEventListener("keydown", handle);
  }, [showingReviews]);

  return (
    <TasksShell activeSection="inbox">
    <section ref={root} className={`mx-auto grid w-full min-w-0 gap-5 ${selected ? "max-w-6xl" : "max-w-5xl"}`}>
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

        {items && items.length === 0 && (tab === "inbox" ? (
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

        {items && items.length > 0 && (
          <div className={`grid min-w-0 items-start gap-3 ${selected ? "lg:grid-cols-[minmax(0,1fr)_minmax(0,0.9fr)]" : ""}`}>
            {selected && <div className="min-w-0 lg:order-last lg:sticky lg:top-4">
              <Suspense fallback={<p role="status" className="p-4 text-control text-muted">{t("loading")}</p>}>
                <InboxTriagePanel item={selected} target={inboxItemTarget(workspace.slug, selected)} targetLabel={inboxTargetLabel(selected)} onClose={closePreview}
                  onOpen={() => openItem(selected)}>
                  <InboxActions key={selected.id} {...actions(selected)} inPreview snoozeRequest={snoozeRequest} />
                </InboxTriagePanel>
              </Suspense>
            </div>}
            <ul aria-label={t(copy.label)}
              className="divide-y divide-divider/80 rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)">
            {items.map((item, itemIndex) => (
              <InboxRow
                key={item.id}
                item={item}
                actions={actions(item)}
                target={inboxItemTarget(workspace.slug, item)}
                split={Boolean(selected)}
                selected={selected?.id === item.id}
                onSelect={() => selected?.id === item.id ? closePreview() : select(item, itemIndex)}
                onOpen={() => openItem(item)}
                onContextMenu={point => openContextMenu(item, point)}
                register={element => {
                  if (element) selectionButtons.current.set(item.id, element);
                  else selectionButtons.current.delete(item.id);
                }}
              />
            ))}
            </ul>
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
              submenu: [
                { id: "snooze:1h", label: t("inboxSnooze1h"), disabled: controls.busy, onSelect: () => controls.onSnooze(computeSnoozeUntil("1h")) },
                { id: "snooze:3h", label: t("inboxSnooze3h"), disabled: controls.busy, onSelect: () => controls.onSnooze(computeSnoozeUntil("3h")) },
                { id: "snooze:tomorrow", label: t("inboxSnoozeTomorrow"), disabled: controls.busy, onSelect: () => controls.onSnooze(computeSnoozeUntil("tomorrow")) },
                { id: "snooze:nextWeek", label: t("inboxSnoozeNextWeek"), disabled: controls.busy, onSelect: () => controls.onSnooze(computeSnoozeUntil("nextWeek")) },
                { id: "snooze:custom", label: t("inboxSnoozeCustom"), disabled: controls.busy, separatorBefore: true, onSelect: controls.onPickSnooze },
              ],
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
              void request.then(() => setSnoozePicker(undefined), () => {});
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
              }, () => {});
            }}
          />
        </Suspense>}
        <p className="text-caption text-muted">{t("inboxShortcuts")}</p>
      </>}
    </section>
    </TasksShell>
  );
}

function InboxRow({
  item,
  actions,
  target,
  split,
  selected,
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
  onSelect: () => void;
  onOpen: () => void;
  onContextMenu: (point?: MenuAnchor["point"]) => void;
  register: (element: HTMLButtonElement | null) => void;
}) {
  const unread = !item.readAt;
  const kind = inboxKindMeta(item);
  const actorName = item.actorType === "system" ? t("inboxActorSystem") : item.actorName;
  const displayTitle = item.issueTitle || item.title || item.issueIdentifier || t(kind.label);

  return (
    <li
      data-inbox-item-id={item.id}
      data-unread={unread ? "true" : "false"}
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
      className={`group flex min-w-0 flex-col gap-1.5 px-3.5 py-2.5 transition-colors ${!split ? "sm:flex-row sm:items-center sm:justify-between sm:gap-3" : ""} ${
        selected ? "bg-info-surface/60 ring-1 ring-inset ring-info-ink/30" :
          unread ? "bg-info-surface/20 hover:bg-info-surface/35" : "hover:bg-surface-subtle/50"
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
          </div>

          {item.body && (
            <p className="line-clamp-2 text-caption leading-5 text-muted wrap-anywhere">
              {item.details?.reply_notice === "failed"
                ? t("docReplyFailed")
                : item.details?.reply_notice === "empty"
                  ? t("docReplyEmpty")
                  : item.kind === "run_failed"
                    ? runFailureMessage(item.body)
                    : stripMarkdownPreview(item.body)}
            </p>
          )}

          {(item.onBehalfOfUserId || item.subscribedByAgent) &&
            <div className="flex flex-wrap gap-x-2 gap-y-0.5 text-caption text-muted">
              {item.onBehalfOfUserId && <span>{t("issueCreatedOnBehalf", {
                agent: item.creationAgentName ?? t("issueAgentUnavailable"),
                user: item.creationRequesterName ?? t("issueMemberUnavailable"),
              })}</span>}
              {item.subscribedByAgent && <span>{t("issueSubscribedByAgent")}</span>}
            </div>}

          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-caption text-muted">
            {actorName && item.kind !== "issue_created_on_behalf" && <span className="font-medium text-ink/80">{actorName}</span>}
            <time dateTime={item.createdAt} title={formatDateTime(item.createdAt)} className="tabular-nums">
              {formatRelativeTime(item.createdAt)}
            </time>
            {actions.tab === "snoozed" && item.snoozedUntil && (
              <Badge tone="neutral">
                {t("inboxSnoozedUntil", { time: formatDateTimeShort(item.snoozedUntil) })}
              </Badge>
            )}
          </div>
        </div>
      </div>

      {!selected && (
        <div
          data-inbox-actions=""
          className={`flex min-w-0 flex-wrap items-center gap-1 self-end opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 ${!split ? "sm:self-center" : ""}`}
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
    className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface-subtle/60 px-3 py-1.5 text-caption">
    <span className="min-w-0 truncate text-ink">{undoNoticeText(action)}</span>
    <UndoButton busy={busy} onUndo={onUndo} />
  </div>;
}

type InboxActionsProps = {
  tab: InboxTab;
  unread: boolean;
  busy: boolean;
  onToggleRead: () => void;
  onSnooze: (until: string) => void;
  onPickSnooze: () => void;
  onArchive: () => void;
  onUnsnooze: () => void;
  /** Present when the member follows the item's issue. */
  onUnsubscribeArchive?: () => void;
};

function InboxActions({ tab, unread, busy, onToggleRead, onArchive, onSnooze, onPickSnooze, onUnsnooze, onUnsubscribeArchive, inPreview, snoozeRequest }: InboxActionsProps & {
  inPreview?: boolean;
  snoozeRequest?: number;
}) {
  const menu = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const trigger = menu.current?.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]');
    if (snoozeRequest && trigger?.getAttribute("aria-expanded") === "false") trigger.click();
  }, [snoozeRequest]);

  return <div className="flex flex-wrap items-center gap-1">
    {(inPreview || tab === "inbox") && <Button variant="ghost" size="sm" disabled={busy} onClick={onToggleRead}>
      {t(unread ? "inboxMarkRead" : "inboxMarkUnread")}
    </Button>}
    {tab === "inbox" && <div ref={menu}>
      <Menu label={t("inboxSnooze")} align="end" triggerClassName="min-h-7 px-2 py-1 text-caption"
        items={[
          { id: "1h", label: t("inboxSnooze1h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("1h")) },
          { id: "3h", label: t("inboxSnooze3h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("3h")) },
          { id: "tomorrow", label: t("inboxSnoozeTomorrow"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("tomorrow")) },
          { id: "nextWeek", label: t("inboxSnoozeNextWeek"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("nextWeek")) },
          { id: "custom", label: t("inboxSnoozeCustom"), disabled: busy, separatorBefore: true, onSelect: onPickSnooze },
        ]} />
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
