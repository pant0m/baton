"use client";

import {
  inboxCountQueryOptions, myReviewsQuery, paths, savedIssueViewsQueryOptions,
} from "@baton/core";
import { StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useOptionalIssueView } from "./issue-view-provider";

export type TasksSection =
  | "all"
  | "my-issues"
  | "inbox"
  | "reviews"
  | "running"
  | "subscribed"
  | "unassigned_project"
  | "views";

function TaskNavTab({
  href,
  active,
  title,
  ariaLabel,
  onBeforeNavigate,
  className = "",
  children,
}: {
  href: string;
  active: boolean;
  title?: string;
  ariaLabel?: string;
  onBeforeNavigate?: () => void;
  className?: string;
  children: ReactNode;
}) {
  const { push } = useNavigation();
  return (
    <a
      href={href}
      aria-current={active ? "page" : undefined}
      aria-label={ariaLabel}
      title={title}
      className={`inline-flex shrink-0 items-center gap-1.5 rounded-control px-2.5 py-1.5 text-control font-medium whitespace-nowrap text-muted transition-colors hover:bg-surface-subtle/90 hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action aria-[current=page]:bg-surface aria-[current=page]:text-ink aria-[current=page]:shadow-(--shadow-card) aria-[current=page]:ring-1 aria-[current=page]:ring-divider/70 ${className}`}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onBeforeNavigate?.();
        push(href);
      }}
    >
      {children}
    </a>
  );
}

/**
 * Shared horizontal workspace navigation bar for task-centered routes
 * (`issues`, `my-issues`, `inbox`, `reviews`, `views`, and pinned saved views).
 * Kept horizontal so board, swimlane, table, and gantt layouts retain full width.
 */
export function TasksShell({
  activeSection,
  activeViewId,
  children,
}: {
  activeSection: TasksSection;
  activeViewId?: string;
  children: ReactNode;
}) {
  const api = useApi();
  const { me } = useAuth();
  const workspace = useWorkspace();
  // Reviews and saved views are members' workflows.
  const guest = useIsGuest();
  const issueView = useOptionalIssueView(workspace.id);

  const inboxQuery = useQuery({ ...inboxCountQueryOptions(api, workspace.id), retry: false });
  const reviewsQuery = useQuery({ ...myReviewsQuery(api, workspace.id, me.user.id), enabled: !guest, retry: false });
  const viewsQuery = useQuery({ ...savedIssueViewsQueryOptions(api, workspace.id), enabled: !guest, retry: false });

  const inboxUnreadCount = inboxQuery.data?.unreadCount ?? 0;
  const reviewsPendingCount = reviewsQuery.data?.reviews.length ?? 0;
  const inboxBadgeCount = inboxUnreadCount + reviewsPendingCount;
  const hasPendingReviews = reviewsPendingCount > 0;
  const inboxBadgeDescription = hasPendingReviews
    ? t("inboxUnreadAndReviews", { unread: inboxUnreadCount, reviews: reviewsPendingCount })
    : t("inboxUnreadBadge", { count: inboxUnreadCount });
  const pinnedViews = (viewsQuery.data?.views ?? []).filter(view => view.pinned);

  function clearSavedViewIfActive() {
    if (!issueView?.activeViews.workspace) return;
    issueView.setActiveView(undefined, undefined);
    issueView.setFilters(undefined, {});
  }

  return (
    <div className="grid min-w-0 gap-4">
      <nav
        aria-label={t("tasksNav")}
        className="-mt-1 flex min-w-0 items-center gap-1 overflow-x-auto border-b border-divider pb-2"
      >
        <TaskNavTab
          href={paths.issues(workspace.slug)}
          active={activeSection === "all" && !activeViewId}
          onBeforeNavigate={clearSavedViewIfActive}
        >
          {t("issuePresetAll")}
        </TaskNavTab>
        <TaskNavTab
          href={paths.myIssues(workspace.slug)}
          active={activeSection === "my-issues"}
        >
          {t("myIssues")}
        </TaskNavTab>
        <TaskNavTab
          href={paths.inbox(workspace.slug)}
          active={activeSection === "inbox" || activeSection === "reviews"}
          ariaLabel={inboxBadgeCount > 0 ? `${t("inboxTitle")} · ${inboxBadgeDescription}` : undefined}
          title={inboxBadgeCount > 0 ? `${t("inboxTitle")} · ${inboxBadgeDescription}` : undefined}
        >
          <span>{t("inboxTitle")}</span>
          {inboxBadgeCount > 0 && (
            <span
              aria-hidden="true"
              className={`rounded-full px-1.5 py-0.5 text-dense leading-none font-medium tabular-nums ${
                hasPendingReviews ? "bg-warning-surface text-warning-ink" : "bg-info-surface text-info-ink"
              }`}
            >
              {inboxBadgeCount}
            </span>
          )}
        </TaskNavTab>
        <TaskNavTab
          href={paths.issuesPreset(workspace.slug, "running")}
          active={activeSection === "running"}
          onBeforeNavigate={clearSavedViewIfActive}
        >
          <StatusDot tone="busy" />
          <span>{t("navRunningIssues")}</span>
        </TaskNavTab>
        <TaskNavTab
          href={paths.issuesPreset(workspace.slug, "subscribed")}
          active={activeSection === "subscribed"}
          onBeforeNavigate={clearSavedViewIfActive}
        >
          <span aria-hidden="true" className="text-muted">★</span>
          <span>{t("navSubscribedIssues")}</span>
        </TaskNavTab>

        {pinnedViews.length > 0 && (
          <>
            <span aria-hidden="true" className="mx-1 h-4 w-px shrink-0 bg-divider" />
            {pinnedViews.map(view => (
              <TaskNavTab
                key={view.id}
                href={`${paths.issues(workspace.slug)}?view=${encodeURIComponent(view.id)}`}
                active={activeSection === "all" && activeViewId === view.id}
              >
                <span aria-hidden="true" className="text-warning-ink">★</span>
                <span className="max-w-40 truncate">{view.name}</span>
              </TaskNavTab>
            ))}
          </>
        )}

        {!guest && <TaskNavTab
          href={paths.views(workspace.slug)}
          active={activeSection === "views"}
          className="ml-auto"
        >
          {t("navAllViews")}
        </TaskNavTab>}
      </nav>
      <div className="min-w-0">{children}</div>
    </div>
  );
}
