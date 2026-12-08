"use client";

import {
  issueQueryOptions,
  issueReviewsQuery,
  membersQueryOptions,
  myReviewsQuery,
  paths,
  statusesQueryOptions,
  type Agent,
  type IssueDetail,
  type IssueReviews,
  type Member,
  type PendingReviews,
  type Status,
} from "@baton/core";
import { Badge, BadgeRibbonIcon, EmptyState } from "@baton/ui";
import { useQueries, useQuery } from "@tanstack/react-query";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { useWorkspaceAgents } from "../shared/actor-options";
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
  const { me } = useAuth();
  const query = useQuery(myReviewsQuery(api, workspace.id, me.user.id));
  const reviews = query.data?.reviews ?? [];
  const hasReviews = reviews.length > 0;

  const statusesQuery = useQuery({ ...statusesQueryOptions(api, workspace.id), enabled: hasReviews });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: hasReviews });
  const agentsQuery = useWorkspaceAgents(hasReviews);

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
}: {
  review: PendingReview;
  round?: ReviewRound;
  issue?: IssueDetail;
  slug: string;
  statuses: readonly Status[];
  members?: readonly Member[];
  membersTruncated: boolean;
  agents?: readonly Agent[];
}) {
  const statusKey = review.statusKey ?? round?.statusKey ?? issue?.statusKey;
  const statusText = statusKey ? resolveStatusName(statuses, statusKey) : t("reviewPending");
  const source = review.submittedBy ? {submittedBy: review.submittedBy} : round;
  const submitter = source ? submitterLabel(source, members, membersTruncated, agents) : undefined;
  const resolvedAssignee = review.assignee !== undefined ? review.assignee : issue?.assignee;
  const assignee = resolvedAssignee ? actorLabel(resolvedAssignee, members, membersTruncated, agents) : undefined;
  const rawDelivery = review.delivery ?? round?.delivery ?? "";
  const delivery = stripMarkdownPreview(rawDelivery.trim());
  const waitingAt = review.submittedAt ?? round?.submittedAt ?? review.issueUpdatedAt ?? issue?.updatedAt;

  return (
    <li className="grid gap-2.5 rounded-panel border border-divider/80 bg-surface p-4 shadow-(--shadow-card) transition-colors hover:border-border-strong">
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
        <NavigationLink
          variant="title"
          href={paths.issue(slug, review.identifier)}
          className="inline-flex min-h-8 shrink-0 items-center rounded-control border border-divider bg-surface-subtle/60 px-3 text-caption font-medium text-ink transition-colors hover:border-border-strong hover:bg-surface-subtle"
        >
          {t("myReviewsOpenIssue")}
        </NavigationLink>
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
