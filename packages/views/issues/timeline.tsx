import {
  activeIssueRunsQueryOptions, activitiesQueryOptions, commentsQueryOptions, issueQueryOptions, issueRunsInfiniteQueryOptions, paths, pinnedComments, workflowsQueryOptions,
  type Activity, type Agent, type Actor, type Comment, type IssueDetail, type Member, type ProjectListItem, type Run, type Squad, type Status,
} from "@baton/core";
import { Avatar, Button } from "@baton/ui";
import { useInfiniteQuery, useQueries, useQuery } from "@tanstack/react-query";
import { Fragment, lazy, Suspense, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { agentName, useWorkspaceSquads } from "../shared/actor-options";
import { findById, findMember } from "../shared/actor-directory";
import { formatCalendarDate, t } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { projectPriorityLabel } from "../projects/project-display";
import { isActiveRun, isHttpUrl, isRetryableRun, RunDuration, runFailureKind, runFailureMessage, RunLogsLink, RunPrLink, RunRetryButton, RunStatusBadge, RunStopButton, runTriggerLabel, RunWaitReasonText } from "../runs/run-display";
import { RunLogModal } from "../runs/run-log-modal";
import { RunEvidenceBadge } from "../shared/run-evidence";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import { SquadHandoffBadge, squadHandoffTimelineDescription } from "../shared/squad-handoff";
import { wakeupDescription } from "../shared/wakeup-description";
import { statusLabel } from "../shared/status-label";
import { buildTimeline, type TimelineRow } from "./build-timeline";
import { CommentAnnotationTray, CommentAnnotationTrayProvider, useAnnotationTrayState, useOptionalAnnotationTray } from "./comment-annotations";
import { NewComment } from "./comment-thread";
import { IssueCommentRunThread } from "./issue-comment-run-thread";
import { actorLabel, assigneeActivityText, IssueTime } from "./issue-display";
import type { ReviewActivity } from "./issue-review-activity";
import { PinnedComments } from "./pinned-comments";

const RunLiveActivity = lazy(() => import("../shared/run-live-activity").then(module => ({ default: module.RunLiveActivity })));
const CreateIssueDialog = lazy(() => import("./create-issue-dialog").then(module => ({ default: module.CreateIssueDialog })));

const TRAILING_ACTIVITY_LIMIT = 8;

function readCommentHash(hash: string) {
  const match = /^#comment-(.+)$/u.exec(hash);
  return match?.[1] ? { id: decodeURIComponent(match[1]) } : null;
}

type Names = { agents?: readonly Agent[]; squads?: readonly Squad[]; members: readonly Member[]; membersReady: boolean; membersTruncated?: boolean; statuses: readonly Status[]; projects: readonly ProjectListItem[]; openReviewRound?: ReviewActivity["openRound"] };

function activityMessage(activity: Activity, { members, membersReady, membersTruncated, agents, squads, statuses, projects, openReviewRound }: Names, parent: (id: string) => string, slug: string) {
  const label = (actor: Actor | null) => actorLabel(actor, membersReady ? members : undefined, membersTruncated, agents, squads);
  const actor = label(activity.actor);
  const unset = t("projectUnset");
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const project = (id: string | null) => id ? projects.find(item => item.id === id)?.name ?? t("issueUnknownProject") : unset;
  switch (activity.action) {
    case "dependency_added": return t("issueDependencyActivityAdded", { actor });
    case "dependency_removed": return t("issueDependencyActivityRemoved", { actor });
    case "dependency_released": return t("issueDependencyActivityReleased");
    case "sources_pending": return t("issueActivitySourcesPending", {
      count: activity.details.identifiers.length, sources: activity.details.identifiers.map(id => activity.details.undetermined?.includes(id) ? t("issueActivityUndeterminedSource", { id }) : id).join(", "),
    });
    case "created": return t("issueActivityCreated", { actor });
    case "wakeup_added": case "wakeup_removed":
      return t(activity.action === "wakeup_added" ? "issueWakeupActivityAdded" : "issueWakeupActivityRemoved", {
        actor, agent: agentName(activity.details.agent_id, agents),
        condition: wakeupDescription(activity.details, {
          localIssueId: activity.issueId, statusName: status,
          actorName: (type, id) => actorLabel({ type, id }, membersReady ? members : undefined, membersTruncated, agents, squads),
        }),
      });
    case "labels_added": return t("issueActivityLabelsAdded", { actor });
    case "issue_summoned": {
      const { target_type, target_id, chat_id: chatId } = activity.details;
      const target = actorLabel({ type: target_type, id: target_id }, membersReady ? members : undefined, membersTruncated, agents, squads);
      const text = t("summonActivity", { actor, target });
      return chatId ? <NavigationLink href={paths.chat(slug, chatId)}>{text}</NavigationLink> : text;
    }
    case "review_submitted": case "review_approved": case "review_returned": case "review_cancelled": case "review_reassigned": {
      const labels = {
        review_submitted: "reviewSubmitted", review_approved: "reviewApproved", review_returned: "reviewReturned",
        review_cancelled: "reviewCancelled", review_reassigned: "reviewReassign",
      } as const;
      const text = t("reviewActivity", { actor, round: activity.details.round_no, decision: t(labels[activity.action]) });
      const round = activity.details.review_id;
      return <><a href={`#review-${round}`} className="text-info-ink underline" onClick={event => {
        if (!event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey) openReviewRound?.(round);
      }}>{text}</a>
        {activity.details.merged_prs && ` · ${t("deliveryMergedApproval")}`}
        {activity.details.ready_prs?.length ? ` · ${t("deliveryMarkedReady",{numbers:activity.details.ready_prs.map(n=>`#${n}`).join(", ")})}` : null}
        {activity.details.reason && ` · ${activity.details.reason}`}</>;
    }
    case "description_changed": return t("issueActivityDescription", { actor });
    case "status_changed": {
      const { from, to, handoff, reason } = activity.details;
      if (reason === "run_failed") return t("runFailedRollback", { to: status(to) });
      if (reason === "run_started") return t("runStartedAutoStatus", { to: status(to) });
      const reasons = {
        workflow_switch: "issueStatusFromWorkflowSwitch",
        workflow_step_removed: "issueStatusFromStepRemoval",
        project_move: "issueStatusFromProjectMove",
        unknown: undefined,
      } as const;
      const automatic = reason ? reasons[reason] : undefined;
      return t(automatic ? "issueAutomaticStatusChange" : "issueActivityStatus", {
        actor, from: status(from), to: status(to),
        handoff: handoff ? t("issueActivityHandoff", { member: label(handoff) }) : "",
        reason: automatic ? t(automatic, { actor }) : "",
      });
    }
    case "assignee_changed": {
      const { from, to, from_name, to_name, reason } = activity.details;
      function assigneeName(person: Actor | null, snapshot?: string) {
        if (!person) return label(null);
        const current = person.type === "squad" ? findById(squads, person.id) :
          person.type === "agent" ? findById(agents, person.id) :
          person.type === "member" ? findMember(members, person.id) : undefined;
        if (current && "archivedAt" in current && current.archivedAt && snapshot) return snapshot;
        return current?.name || snapshot || label(person);
      }
      return assigneeActivityText({ actor, from: assigneeName(from, from_name), to: to && assigneeName(to, to_name), reason });
    }
    case "squad_handoff": {
      const fromName = activity.details.from_agent_id ? agentName(activity.details.from_agent_id, agents) : actor;
      const toName = activity.details.to_id
        ? label({ type: activity.details.to_type ?? "agent", id: activity.details.to_id })
        : t("squadBadge");
      return (
        <span className="inline-flex flex-wrap items-center gap-1.5">
          <SquadHandoffBadge outcome={activity.details.outcome} />
          <span>{squadHandoffTimelineDescription(activity.details.outcome, { from: fromName, to: toName })}</span>
        </span>
      );
    }
    case "priority_changed": return t("issueActivityPriority", { actor,
      from: projectPriorityLabel(activity.details.from), to: projectPriorityLabel(activity.details.to) });
    case "title_changed": return t("issueActivityTitle", { actor, ...activity.details });
    case "start_date_changed":
    case "due_date_changed":
      return t(activity.action === "start_date_changed" ? "issueActivityStart" : "issueActivityDue", {
        actor,
        from: activity.details.from ? formatCalendarDate(activity.details.from) : unset,
        to: activity.details.to ? formatCalendarDate(activity.details.to) : unset,
      });
    case "parent_changed": return t("issueActivityParent", { actor,
      from: activity.details.from ? parent(activity.details.from) : unset, to: activity.details.to ? parent(activity.details.to) : unset });
    case "project_changed": return t("issueActivityProject", { actor,
      from: project(activity.details.from), to: project(activity.details.to) });
    case "unknown": return t("issueActivityUnknown", { actor });
  }
}

function ActivityLine({ activity, count, names }: { activity: Activity; count: number; names: Names }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const ids = activity.action === "parent_changed"
    ? [...new Set([activity.details.from, activity.details.to])].filter(value => value !== null)
    : [];
  const parents = useQueries({ queries: ids.map(parent => issueQueryOptions(api, id, parent)) });
  return <div className="flex flex-wrap justify-between gap-x-3 gap-y-1 text-caption text-muted">
    <p className="wrap-anywhere">{activityMessage(activity, names,
      value => {
        const parent = parents[ids.indexOf(value)];
        return parent?.data?.identifier ?? t(parent?.isPending ? "loading" : "issueUnknownParent");
      }, slug)}
      {activity.action === "status_changed" && count > 1 && t("issueFoldedStatusChanges", { count })}
    </p>
    <IssueTime value={activity.createdAt} />
  </div>;
}

function useIssueRunHistory(issueId: string) {
  const api = useApi();
  const { id } = useWorkspace();
  const history = useInfiniteQuery(issueRunsInfiniteQueryOptions(api, id, issueId));
  const active = useQueries({
    queries: (["queued", "claimed", "running"] as const).map(status => activeIssueRunsQueryOptions(api, id, issueId, status)),
  });
  const rows = new Map<string, Run>();
  for (const page of history.data?.pages ?? []) {
    for (const run of page.runs) rows.set(run.id, run);
  }
  for (const query of active) {
    for (const run of query.data ?? []) {
      const current = rows.get(run.id);
      if (!current || Date.parse(run.updatedAt) >= Date.parse(current.updatedAt)) rows.set(run.id, run);
    }
  }
  return { runs: [...rows.values()], history, active };
}

export function Timeline({ issueId, issueIdentifier, projectId, apiBase, assignee, waitReason, review, subscription, focusCommentId, ...names }: Names & {
  issueId: string;
  /** Highlights this comment when the address names none. */
  focusCommentId?: string;
  issueIdentifier?: string;
  projectId?: string | null;
  apiBase: string;
  assignee: IssueDetail["assignee"];
  waitReason?: IssueDetail["waitReason"];
  review?: ReviewActivity;
  subscription?: ReactNode;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const section = useRef<HTMLElement>(null);
  const bottomSentinelRef = useRef<HTMLDivElement>(null);
  const parentTray = useOptionalAnnotationTray();
  const localTray = useAnnotationTrayState();
  const annotationTray = parentTray ?? localTray;
  const [inspectedRun, setInspectedRun] = useState<{ runId: string; initialRun?: Run } | null>(null);
  // Run logs show the machine an agent works on, so guests see the run's status only.
  const guest = useIsGuest();
  const [subtaskComment, setSubtaskComment] = useState<Comment | null>(null);
  const [showAllTrailingActivities, setShowAllTrailingActivities] = useState(false);
  const [highlightedComment, setHighlightedComment] = useState<{ id: string } | null>(null);
  const [atBottom, setAtBottom] = useState(true);
  const [newCommentsWhileAway, setNewCommentsWhileAway] = useState(0);
  const previousCommentCount = useRef<number | null>(null);

  const { runs, history, active } = useIssueRunHistory(issueId);
  const comments = useQuery(commentsQueryOptions(api, id, issueId));
  const activities = useQuery(activitiesQueryOptions(api, id, issueId));
  const workflows = useQuery({ ...workflowsQueryOptions(api, id), enabled: subtaskComment !== null });
  const hasSquadActivity = activities.data?.activities.some(activity =>
    activity.actor.type === "squad" ||
    activity.action === "issue_summoned" && activity.details.target_type === "squad" ||
    activity.action === "assignee_changed" && (activity.details.from?.type === "squad" || activity.details.to?.type === "squad") ||
    activity.action === "status_changed" && activity.details.handoff?.type === "squad");
  const squads = useWorkspaceSquads(!!hasSquadActivity);
  const activityNames = { ...names, squads: squads.data?.squads, openReviewRound: review?.openRound };
  const timeline = buildTimeline(comments.data ?? { comments: [], truncated: false },
    activities.data ?? { activities: [], truncated: false }, runs);
  const pinned = pinnedComments(comments.data?.comments ?? []);

  useEffect(() => {
    const syncHash = () => setHighlightedComment(readCommentHash(window.location.hash) ?? (focusCommentId ? { id: focusCommentId } : null));
    const onHashChange = (event: HashChangeEvent) => {
      const target = new URL(event.newURL || window.location.href);
      if (target.pathname === window.location.pathname) setHighlightedComment(readCommentHash(target.hash));
    };
    syncHash();
    window.addEventListener("hashchange", onHashChange);
    window.addEventListener("popstate", syncHash);
    return () => {
      window.removeEventListener("hashchange", onHashChange);
      window.removeEventListener("popstate", syncHash);
    };
  }, [issueId, focusCommentId]);

  useEffect(() => {
    const sentinel = bottomSentinelRef.current;
    if (!sentinel || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(entries => {
      const visible = entries.some(entry => entry.isIntersecting);
      setAtBottom(visible);
      if (visible) setNewCommentsWhileAway(0);
    }, { threshold: 0 });
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, []);

  const liveCommentCount = comments.data?.comments.length ?? 0;
  useEffect(() => {
    if (previousCommentCount.current === null) {
      previousCommentCount.current = liveCommentCount;
      return;
    }
    if (liveCommentCount > previousCommentCount.current && !atBottom) {
      setNewCommentsWhileAway(count => count + (liveCommentCount - previousCommentCount.current!));
    }
    previousCommentCount.current = liveCommentCount;
  }, [liveCommentCount, atBottom]);

  // Compute trailing consecutive activity slice for truncation (> 8 trailing activities).
  let trailingActivityStart = timeline.rows.length;
  while (trailingActivityStart > 0 && timeline.rows[trailingActivityStart - 1]?.kind === "activity") {
    trailingActivityStart--;
  }
  const trailingActivityCount = timeline.rows.length - trailingActivityStart;
  const hiddenTrailingCount = !showAllTrailingActivities && trailingActivityCount > TRAILING_ACTIVITY_LIMIT
    ? trailingActivityCount - TRAILING_ACTIVITY_LIMIT
    : 0;
  const visibleRows: { row: TimelineRow; hiddenMarkerBefore?: number }[] = [];
  for (let idx = 0; idx < timeline.rows.length; idx++) {
    if (hiddenTrailingCount > 0 && idx >= trailingActivityStart && idx < trailingActivityStart + hiddenTrailingCount) {
      continue;
    }
    const row = timeline.rows[idx]!;
    visibleRows.push({
      row,
      hiddenMarkerBefore: hiddenTrailingCount > 0 && idx === trailingActivityStart + hiddenTrailingCount
        ? hiddenTrailingCount
        : undefined,
    });
  }

  const context = {
    issueId,
    issueIdentifier,
    apiBase,
    assignee,
    members: names.members,
    membersReady: names.membersReady,
    membersTruncated: names.membersTruncated,
    agents: names.agents,
    highlightedComment,
    // Pinning comments is for members.
    pinnedCount: comments.data && !guest ? pinned.length : undefined,
    onCreateSubtaskFromComment: issueIdentifier ? (item: Comment) => setSubtaskComment(item) : undefined,
    onOpenRunId: !guest
      ? (runId: string) => {
          const found = runs.find(item => item.id === runId);
          setInspectedRun({ runId, initialRun: found });
        }
      : undefined,
  };
  const queries = [comments, activities, history, ...active];
  const hasExecutor = assignee?.type === "agent" || assignee?.type === "squad";
  const current = [...active].reverse().find(query => query.data?.some(matchesAssignee))
    ?.data?.find(matchesAssignee);
  const showCurrentRun = hasExecutor && (Boolean(current) || Boolean(waitReason) || active.every(query => query.isSuccess));
  const hasUnfinishedRun = runs.some(run => isActiveRun(run.status));
  const latestIssueRunId = runs.reduce<Run | undefined>((latest, item) => {
    if (item.scope !== "issue") return latest;
    if (!latest) return item;
    const itemTime = Date.parse(item.createdAt);
    const latestTime = Date.parse(latest.createdAt);
    if (itemTime !== latestTime) return itemTime > latestTime ? item : latest;
    return item.attempt > latest.attempt ? item : latest;
  }, undefined)?.id;
  const retryableRunId = !hasUnfinishedRun ? runs.find(run => run.id === latestIssueRunId && isRetryableRun(run))?.id : undefined;

  function matchesAssignee(run: Run) {
    return assignee?.type === "agent" ? assignee.id === run.agentId : assignee?.type === "squad" && assignee.id === run.squadId;
  }
  function renderRunCard(run: Run) {
    const failure = runFailureMessage(run.failureMessage) || runFailureKind(run.failureKind);
    const runAgent = agentName(run.agentId, names.agents);
    const runAgentRecord = findById(names.agents, run.agentId);
    return (
      <div className="grid min-w-0 gap-2 rounded-panel border border-divider bg-surface p-3 shadow-(--shadow-card)">
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-caption">
          <RunStatusBadge status={run.status} />
          <RunEvidenceBadge evidence={run.evidence} />
          <RunWaitReasonText {...run} />
          <span className="inline-flex min-w-0 items-center gap-1.5 self-center">
            <Avatar name={runAgent} kind="agent" size="xs" avatar={runAgentRecord?.avatar} seed={run.agentId} isChiefOfStaff={runAgentRecord?.isChiefOfStaff} />
            <span className="font-medium wrap-anywhere">{runAgent}</span>
          </span>
          <span className="text-muted">{t("runAttempt", { number: run.attempt })}</span>
          <span className="text-muted">{runTriggerLabel(run.triggerKind)}</span>
          <span className="text-muted"><IssueTime value={run.createdAt} /></span>
        </div>
        {(run.branchName || isHttpUrl(run.prUrl)) && <p className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-caption text-muted">
          {run.branchName && <>
            <span>{t("runBranch")}</span>
            <code className="rounded-control bg-info-surface px-1.5 py-0.5 font-mono text-caption wrap-anywhere">{run.branchName}</code>
          </>}
          <RunPrLink url={run.prUrl} />
        </p>}
        {isActiveRun(run.status) && (
          <Suspense fallback={null}>
            <RunLiveActivity run={run} onOpenFullLog={() => setInspectedRun({ runId: run.id, initialRun: run })} />
          </Suspense>
        )}
        {failure && <p className="text-caption text-warning-ink whitespace-pre-wrap wrap-anywhere">{failure}</p>}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {(run.startedAt || run.finishedAt) && (
            <span className="inline-flex items-center gap-1 rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-ink tabular-nums">
              <span className="text-muted">{t("runDuration")}</span>
              <RunDuration key={run.id} {...run} />
            </span>
          )}
          {!guest && <>
            <Button
              variant="ghost"
              size="sm"
              className="min-h-7 gap-1 px-2 py-0.5 text-caption"
              onClick={() => setInspectedRun({ runId: run.id, initialRun: run })}
            >
              <span aria-hidden="true" className="font-mono text-dense">&gt;_</span>
              <span>{t("runFullLog")}</span>
            </Button>
            <RunLogsLink slug={slug} id={run.id} />
          </>}
          {isActiveRun(run.status) && <RunStopButton run={run} />}
          {run.id === retryableRunId && <RunRetryButton run={run} />}
        </div>
      </div>
    );
  }

  const statusName = (key: string) => statusLabel(names.statuses.find(item => item.key === key) ?? key);
  const subtaskInitialTitle = subtaskComment
    ? stripMarkdownPreview(subtaskComment.body).slice(0, 120)
    : "";

  const content = <section ref={section} aria-labelledby={heading}
    className="grid min-w-0 self-start gap-4 border-t border-divider pt-5">
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
      <h2 id={heading} className="text-heading font-semibold tracking-tight">{t("issueActivityHeading")}</h2>
      {subscription}
    </div>
    <PinnedComments comments={pinned} members={names.members} membersReady={names.membersReady}
      membersTruncated={names.membersTruncated} agents={names.agents} />
    {review?.pending}
    <LoadFeedback queries={queries} />
    {history.hasNextPage && <Button variant="ghost" size="sm" className="justify-self-start" disabled={history.isFetching}
      loading={history.isFetchingNextPage} onClick={() => { void history.fetchNextPage(); }}>{t("runLoadMore")}</Button>}
    {timeline.truncated && <p className="text-caption text-muted">{t("issueTimelineTruncated")}</p>}
    {timeline.rows.length > 0 ? <ol className="grid min-w-0 divide-y divide-divider">
      {visibleRows.map(({ row, hiddenMarkerBefore }) => {
        const marker = hiddenMarkerBefore ? (
          <li key="earlier-trailing-activities" className="py-2.5">
            <Button
              variant="ghost"
              size="sm"
              className="text-caption text-action"
              onClick={() => setShowAllTrailingActivities(true)}
            >
              {t("issueShowEarlierActivities", { count: hiddenMarkerBefore })}
            </Button>
          </li>
        ) : null;
        if (row.kind === "thread") return <Fragment key={`thread-${row.id}`}>{marker}<li className="py-3">
          <IssueCommentRunThread {...context} row={row} openLog={run => setInspectedRun({ runId: run.id, initialRun: run })}
            retryableId={retryableRunId}
            renderActivity={activity => <ActivityLine activity={activity} count={1} names={activityNames} />} />
        </li></Fragment>;
        if (row.kind === "run") return <Fragment key={`run-${row.run.id}`}>{marker}<li className="py-3">
          {renderRunCard(row.run)}
        </li></Fragment>;
        if (row.kind === "quiet_runs") return <Fragment key={`quiet-runs-${row.id}`}>{marker}<li className="py-3">
          <details className="text-caption">
            <summary className="w-fit cursor-pointer rounded-control font-medium text-muted hover:text-ink">
              {t("issueQuietRunsSummary", { count: row.runs.length })}
            </summary>
            <ol className="mt-2 grid gap-2 border-s border-divider ps-4">
              {row.runs.map(item => <li key={item.id}>{renderRunCard(item)}</li>)}
            </ol>
          </details>
        </li></Fragment>;
        if (row.kind === "activity") return <Fragment key={`activity-${row.activity.id}`}>{marker}<li className="py-3">
          <ActivityLine activity={row.activity} count={row.count} names={activityNames} /></li></Fragment>;
        return <Fragment key={`updates-${row.id}`}>{marker}<li className="py-3">
          <details className="text-caption">
            <summary className="w-fit cursor-pointer rounded-control text-action">
              {t("issueActivityCount", { count: row.rows.reduce((count, item) => count + item.count, 0) })}
            </summary>
            <ol className="mt-2 grid gap-2 border-s border-divider ps-4">
              {row.rows.map(entry => <li key={entry.activity.id}><ActivityLine activity={entry.activity} count={entry.count} names={activityNames} /></li>)}
            </ol>
          </details>
        </li></Fragment>;
      })}
    </ol> : queries.every(query => query.isSuccess) && <p className="text-muted">{t("issueTimelineEmpty")}</p>}
    {review?.history}
    <div ref={bottomSentinelRef} aria-hidden="true" className="h-px w-full" />
    {/* Compact sticky composer: only sticks on taller viewports where it leaves most of the viewport to the timeline. */}
    <div className="bottom-[var(--shell-bottom-inset,0px)] z-10 grid min-w-0 gap-2 border-t border-divider bg-canvas pt-2.5 pb-2 shadow-[0_-6px_16px_-10px_rgb(24_24_27/0.12)]
      [@media(min-height:56rem)]:sticky [&_[role=listbox]]:top-auto [&_[role=listbox]]:bottom-full">
      <div className={`flex flex-wrap items-center justify-between gap-2 ${showCurrentRun || !atBottom || newCommentsWhileAway > 0 ? "" : "[@media(max-height:55.99rem)]:hidden"}`}>
        {showCurrentRun && (
          <div aria-live="polite" className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-caption">
            <span className="font-medium">{t("issueCurrentRun")}</span>
            {current ? <>
              <RunStatusBadge status={current.status} />
              <span className="text-muted wrap-anywhere">{agentName(current.agentId, names.agents)}</span>
              <RunWaitReasonText {...current} />
            </> : waitReason ? <RunWaitReasonText waitReason={waitReason} /> : <span className="text-muted">{t("issueNoCurrentRun")}</span>}
          </div>
        )}
        <Button
          variant={newCommentsWhileAway > 0 ? "secondary" : "ghost"}
          size="sm"
          className={`ms-auto ${!atBottom || newCommentsWhileAway > 0 ? "" : "[@media(max-height:55.99rem)]:hidden"}`}
          onClick={() => {
            setNewCommentsWhileAway(0);
            section.current?.scrollIntoView?.({ block: "end" });
          }}
        >
          {newCommentsWhileAway > 0
            ? t("issueNewCommentsCount", { count: newCommentsWhileAway })
            : t("issueJumpToBottom")}
        </Button>
      </div>
      <CommentAnnotationTray issueId={issueId} agents={names.agents} tray={annotationTray} />
      <div data-main-composer="true">
        <NewComment {...context} compact />
      </div>
    </div>
    {inspectedRun && (
      <RunLogModal
        runId={inspectedRun.runId}
        initialRun={inspectedRun.initialRun}
        onClose={() => setInspectedRun(null)}
      />
    )}
    {subtaskComment && issueIdentifier && (
      <Suspense fallback={null}>
        <CreateIssueDialog
          initialParent={issueIdentifier}
          initialProjectId={projectId ?? undefined}
          initialTitle={subtaskInitialTitle}
          initialDescription={subtaskComment.body}
          projects={names.projects}
          workflows={workflows.data?.workflows}
          members={names.members}
          membersTruncated={names.membersTruncated}
          statusName={statusName}
          onClose={() => setSubtaskComment(null)}
        />
      </Suspense>
    )}
  </section>;
  return parentTray ? content : <CommentAnnotationTrayProvider value={localTray}>{content}</CommentAnnotationTrayProvider>;
}
