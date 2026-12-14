"use client";

import {
  issueQueryOptions,
  issueReviewsQuery,
  membersQueryOptions,
  myReviewsQuery,
  paths,
  pinsQueryOptions,
  statusesQueryOptions,
  useCreatePinMutation,
  useDeletePinMutation,
  type Agent,
  type IssueDetail,
  type IssueReviews,
  type Member,
  type PendingReviews,
  type Status,
} from "@baton/core";
import {
  Badge,
  BadgeRibbonIcon,
  Button,
  Callout,
  CopyIcon,
  EmptyState,
  ExternalLinkIcon,
  IconButton,
  LinkIcon,
  Menu,
  MoreHorizontalIcon,
  PinIcon,
  useCopy,
  type MenuAnchor,
  type MenuItem,
} from "@baton/ui";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useId, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { TasksShell } from "../shared/tasks-shell";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { actorLabel, IssueTime, memberName } from "./issue-display";

type PendingReview = PendingReviews["reviews"][number];
type ReviewRound = IssueReviews["reviews"][number];

function resolveStatusName(statuses: readonly Status[], key: string): string {
  const found = statuses.find((status) => status.key === key);
  return found ? statusLabel(found) : statusKeyLabel(key);
}

function submitterLabel(
  round: Pick<ReviewRound, "submittedBy">,
  members: readonly Member[] | undefined,
  membersTruncated: boolean,
  agents?: readonly Agent[],
): string {
  if (round.submittedBy.type === "member") {
    return memberName(round.submittedBy.id, members, membersTruncated);
  }
  return findById(agents, round.submittedBy.id)?.name ?? round.submittedBy.id;
}

export function MyReviewsPage({ embedded = false }: { embedded?: boolean } = {}) {
  useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const guest = useIsGuest();
  const { me } = useAuth();
  const { push } = useNavigation();
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const query = useQuery(myReviewsQuery(api, workspace.id, me.user.id));
  const reviews = query.data?.reviews ?? [];
  const hasReviews = reviews.length > 0;

  const menuSeq = useRef(0);
  const [menuRequest, setMenuRequest] = useState<{
    seq: number;
    review: PendingReview;
    anchor: MenuAnchor;
    initialFocus: "first" | "last";
  } | null>(null);
  const [toastNotice, setToastNotice] = useState<string>();
  const [errorNotice, setErrorNotice] = useState<string>();

  const statusesQuery = useQuery({ ...statusesQueryOptions(api, workspace.id), enabled: hasReviews });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: hasReviews });
  const agentsQuery = useWorkspaceAgents(hasReviews);
  const pinsQuery = useQuery({
    ...pinsQueryOptions(api, workspace.id),
    enabled: !guest && Boolean(menuRequest),
  });
  const createPin = useCreatePinMutation(api, workspace.id);
  const deletePin = useDeletePinMutation(api, workspace.id);

  const reviewDetailQueries = useQueries({
    queries: reviews.map((review) => ({
      ...issueReviewsQuery(api, workspace.id, review.issueId),
      enabled: hasReviews && review.statusKey === undefined,
    })),
  });

  const issueDetailQueries = useQueries({
    queries: reviews.map((review) => ({
      ...issueQueryOptions(api, workspace.id, review.issueId),
      enabled: hasReviews && review.statusKey === undefined,
    })),
  });

  const statuses = statusesQuery.data?.statuses ?? [];
  const members = membersQuery.data?.members;
  const membersTruncated = membersQuery.data?.truncated ?? false;
  const agents = agentsQuery.data?.agents;

  function openReviewMenu(review: PendingReview, anchor: MenuAnchor, initialFocus: "first" | "last") {
    menuSeq.current += 1;
    setMenuRequest({ seq: menuSeq.current, review, anchor, initialFocus });
  }

  function copyReviewLink(review: PendingReview, withTitle = false) {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    const url = `${base}${paths.issue(workspace.slug, review.identifier)}`;
    const text = withTitle ? `[${review.identifier} ${review.title}](${url})` : url;
    void copy(text).then(ok => {
      if (ok) setToastNotice(t(withTitle ? "issueCardTitleLinkCopied" : "issueCardLinkCopied", { identifier: review.identifier }));
    });
  }

  const menuPin = menuRequest
    ? pinsQuery.data?.pins.find(pin => pin.itemType === "issue" && pin.itemId === menuRequest.review.issueId)
    : undefined;

  const menuItems: MenuItem[] = menuRequest ? [
    {
      id: "open-review",
      label: t("myReviewsOpenIssue"),
      icon: <BadgeRibbonIcon />,
      onSelect: () => push(paths.issue(workspace.slug, menuRequest.review.identifier)),
    },
    {
      id: "open-new-tab",
      label: t("openInNewTab"),
      icon: <ExternalLinkIcon />,
      onSelect: () => {
        const href = paths.issue(workspace.slug, menuRequest.review.identifier);
        window.open(publicUrl ? `${publicUrl}${href}` : href, "_blank", "noopener,noreferrer");
      },
    },
    ...(!guest ? [{
      id: "pin",
      label: menuPin ? t("issueActionUnpinFromSidebar") : t("issueActionPinToSidebar"),
      icon: <PinIcon filled={Boolean(menuPin)} />,
      separatorBefore: true,
      disabled: !pinsQuery.data || createPin.isPending || deletePin.isPending,
      onSelect: () => {
        setErrorNotice(undefined);
        const target = menuRequest.review;
        const mutation = menuPin ? deletePin : createPin;
        void mutation.mutateAsync({ itemType: "issue", itemId: target.issueId })
          .catch(cause => setErrorNotice(errorMessage(cause)));
      },
    }] : []),
    {
      id: "copy-link",
      label: t("issueActionCopyLink"),
      icon: <LinkIcon />,
      separatorBefore: guest,
      onSelect: () => copyReviewLink(menuRequest.review),
    },
    {
      id: "copy-title-link",
      label: t("issueActionCopyTitleLink"),
      icon: <CopyIcon />,
      onSelect: () => copyReviewLink(menuRequest.review, true),
    },
  ] : [];

  const content = (
    <section className="mx-auto grid w-full max-w-5xl min-w-0 gap-5">
      {!embedded && (
        <header className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-title font-semibold tracking-tight text-ink">{t("myReviews")}</h1>
            {hasReviews && (
              <Badge tone="warning">{t("myReviewsPendingCount", { count: reviews.length })}</Badge>
            )}
          </div>
        </header>
      )}

      {toastNotice && (
        <Callout tone="info" role="status">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p>{toastNotice}</p>
            <Button variant="ghost" size="sm" onClick={() => setToastNotice(undefined)}>{t("close")}</Button>
          </div>
        </Callout>
      )}
      {errorNotice && (
        <Callout tone="warning" role="alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p>{errorNotice}</p>
            <Button variant="ghost" size="sm" onClick={() => setErrorNotice(undefined)}>{t("close")}</Button>
          </div>
        </Callout>
      )}

      <LoadFeedback queries={[query]} />

      {query.data && (
        hasReviews ? (
          <ul aria-label={t("myReviews")} className="grid gap-3">
            {reviews.map((review, index) => {
              const history = reviewDetailQueries[index]?.data?.reviews;
              const matchedRound =
                history?.find((round) => round.id === review.id) ??
                history?.find((round) => round.state === "pending" && round.round === review.round);
              const issueDetail = issueDetailQueries[index]?.data;
              return (
                <ReviewWorkbenchCard
                  key={review.id}
                  review={review}
                  round={matchedRound}
                  issue={issueDetail}
                  slug={workspace.slug}
                  statuses={statuses}
                  members={members}
                  membersTruncated={membersTruncated}
                  agents={agents}
                  activeMenuId={menuRequest?.anchor.menuId}
                  onOpenMenu={(anchor, initialFocus) => openReviewMenu(review, anchor, initialFocus)}
                  onCloseMenu={() => setMenuRequest(null)}
                />
              );
            })}
          </ul>
        ) : (
          <EmptyState
            icon={<BadgeRibbonIcon />}
            title={t("myReviewsEmptyTitle")}
            description={t("reviewEmpty")}
          />
        )
      )}

      {menuRequest && (
        <Menu
          key={menuRequest.seq}
          label={t("issueContextMenu", { name: menuRequest.review.identifier })}
          anchor={menuRequest.anchor}
          initialFocus={menuRequest.initialFocus}
          onDismiss={() => setMenuRequest(null)}
          items={menuItems}
        />
      )}
    </section>
  );
  return embedded ? content : <TasksShell activeSection="reviews">{content}</TasksShell>;
}

function ReviewWorkbenchCard({
  review,
  round,
  issue,
  slug,
  statuses,
  members,
  membersTruncated,
  agents,
  activeMenuId,
  onOpenMenu,
  onCloseMenu,
}: {
  review: PendingReview;
  round?: ReviewRound;
  issue?: IssueDetail;
  slug: string;
  statuses: readonly Status[];
  members?: readonly Member[];
  membersTruncated: boolean;
  agents?: readonly Agent[];
  activeMenuId?: string;
  onOpenMenu: (anchor: MenuAnchor, initialFocus: "first" | "last") => void;
  onCloseMenu: () => void;
}) {
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuId = useId();
  const expanded = activeMenuId === menuId;
  const menuLabel = t("issueContextMenu", { name: review.identifier });
  const statusKey = review.statusKey ?? round?.statusKey ?? issue?.statusKey;
  const statusText = statusKey ? resolveStatusName(statuses, statusKey) : t("reviewPending");
  const source = review.submittedBy ? {submittedBy: review.submittedBy} : round;
  const submitter = source ? submitterLabel(source, members, membersTruncated, agents) : undefined;
  const resolvedAssignee = review.assignee !== undefined ? review.assignee : issue?.assignee;
  const assignee = resolvedAssignee ? actorLabel(resolvedAssignee, members, membersTruncated, agents) : undefined;
  const rawDelivery = review.delivery ?? round?.delivery ?? "";
  const delivery = stripMarkdownPreview(rawDelivery.trim());
  const waitingAt = review.submittedAt ?? round?.submittedAt ?? review.issueUpdatedAt ?? issue?.updatedAt;

  function open(initialFocus: "first" | "last", point?: MenuAnchor["point"]) {
    if (triggerRef.current) {
      onOpenMenu({ trigger: triggerRef.current, menuId, point }, initialFocus);
    }
  }

  return (
    <li
      data-issue-id={review.issueId}
      onContextMenu={(event: MouseEvent<HTMLLIElement>) => {
        if (event.defaultPrevented) return;
        event.preventDefault();
        const { clientX: x, clientY: y } = event;
        open("first", x || y ? { x, y } : undefined);
      }}
      onKeyDown={(event: KeyboardEvent<HTMLLIElement>) => {
        if (event.key !== "ContextMenu" && !(event.shiftKey && event.key === "F10")) return;
        event.preventDefault();
        open("first");
      }}
      className="group grid gap-2.5 rounded-panel border border-divider/80 bg-surface p-4 shadow-(--shadow-card) transition-colors hover:border-border-strong"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid min-w-0 flex-1 gap-1.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="shrink-0 rounded-control bg-surface-subtle px-2 py-0.5 font-mono text-caption font-medium tabular-nums text-muted ring-1 ring-inset ring-divider">
              {review.identifier}
            </span>
            <NavigationLink
              variant="title"
              href={paths.issue(slug, review.identifier)}
              className="min-w-0 truncate text-body font-semibold text-ink"
            >
              {review.title}
            </NavigationLink>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone="warning">{statusText}</Badge>
            {review.fileCount !== undefined && <span>{t("reviewDiffFileCount",{count: review.fileCount})} · +{review.additions} / −{review.deletions}</span>}
            <Badge tone="neutral">{t("reviewVersion", { round: review.round })}</Badge>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <NavigationLink
            variant="title"
            href={paths.issue(slug, review.identifier)}
            className="inline-flex min-h-8 shrink-0 items-center rounded-control border border-divider bg-surface-subtle/60 px-3 text-caption font-medium text-ink transition-colors hover:border-border-strong hover:bg-surface-subtle"
          >
            {t("myReviewsOpenIssue")}
          </NavigationLink>
          <IconButton
            ref={triggerRef}
            size="sm"
            aria-label={menuLabel}
            title={menuLabel}
            data-issue-menu-trigger=""
            aria-haspopup="menu"
            aria-expanded={expanded}
            aria-controls={expanded ? menuId : undefined}
            className="text-muted opacity-70 group-hover:opacity-100 group-focus-within:opacity-100 aria-expanded:opacity-100"
            onClick={() => (expanded ? onCloseMenu() : open("first"))}
            onKeyDown={event => {
              if (expanded && event.key === "Escape") {
                event.preventDefault();
                onCloseMenu();
                return;
              }
              if (!expanded && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
                event.preventDefault();
                open(event.key === "ArrowDown" ? "first" : "last");
              }
            }}
          >
            <MoreHorizontalIcon />
          </IconButton>
        </div>
      </div>

      {delivery && (
        <p className="line-clamp-2 rounded-control bg-surface-subtle/50 px-3 py-2 text-caption leading-5 text-muted wrap-anywhere">
          {delivery}
        </p>
      )}

      {(submitter || assignee || waitingAt) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-caption text-muted">
          {submitter && <span>{t("myReviewsSubmittedBy", { name: submitter })}</span>}
          {assignee && <span>{t("myReviewsAssignee", { name: assignee })}</span>}
          {waitingAt && (
            <span className="inline-flex items-center gap-1">
              <span>{t("myReviewsWaitingSince")}</span>
              <IssueTime value={waitingAt} />
            </span>
          )}
        </div>
      )}
    </li>
  );
}
