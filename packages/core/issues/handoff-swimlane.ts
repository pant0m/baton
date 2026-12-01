import type { Activity } from "../activities/schema";
import type { Actor } from "../api/work-fields";
import type { Run } from "../runs/schema";
import type { Status } from "../statuses/schema";
import type { WorkflowStep } from "../workflows/schema";
import type { Issue } from "./schema";

export interface HandoffActorRef {
  key: string;
  actor: Actor | null;
}

export interface HandoffStatusColumn {
  statusKey: string;
  index: number;
  isCurrent: boolean;
  isWorkflowStep: boolean;
  requiresReview: boolean;
  configuredHandler: Actor | null;
}

export interface HandoffReviewEvent {
  id: string;
  action: "review_submitted" | "review_approved" | "review_returned" | "review_cancelled" | "review_reassigned";
  roundNo: number;
  reviewerId: string;
  reason: string;
  actor: Actor;
  createdAt: string;
}

export interface HandoffRunSummary {
  id: string;
  agentId: string;
  squadId: string | null;
  status: Run["status"];
  attempt: number;
  routeIndex: number;
  effectiveModel: string;
  createdAt: string;
}

export interface HandoffStageVisit {
  id: string;
  /** 1-based chronological sequence (`#1`, `#2`, ...). */
  stepNumber: number;
  statusKey: string;
  columnIndex: number;
  laneKey: string;
  actor: Actor | null;
  enteredAt: string;
  exitedAt: string | null;
  isCurrent: boolean;
  entryReason?: string;
  runs: readonly HandoffRunSummary[];
  reviews: readonly HandoffReviewEvent[];
}

export interface HandoffPlannedNode {
  id: string;
  statusKey: string;
  columnIndex: number;
  laneKey: string;
  actor: Actor | null;
  requiresReview: boolean;
}

export type HandoffEdgeKind = "forward" | "return" | "rework" | "planned";

export interface HandoffTransitionEdge {
  id: string;
  fromNodeId: string;
  toNodeId: string;
  kind: HandoffEdgeKind;
  reason?: string;
}

export interface HandoffRoleLane {
  key: string;
  actor: Actor | null;
  visitIds: readonly string[];
  plannedNodeIds: readonly string[];
}

export interface IssueHandoffSwimlaneGraph {
  columns: readonly HandoffStatusColumn[];
  lanes: readonly HandoffRoleLane[];
  visits: readonly HandoffStageVisit[];
  plannedNodes: readonly HandoffPlannedNode[];
  edges: readonly HandoffTransitionEdge[];
  stats: {
    visitCount: number;
    returnCount: number;
    runCount: number;
    laneCount: number;
  };
}

export interface BuildIssueHandoffSwimlaneInput {
  issue: Pick<Issue, "id" | "statusKey" | "creator" | "assignee" | "createdAt" | "updatedAt">;
  statuses: readonly Status[];
  workflowSteps?: readonly WorkflowStep[] | null;
  activities: readonly Activity[];
  runs?: readonly Run[];
}

function fraction(value: string): string {
  return /\.(\d+)(?:Z|[+-])/.exec(value)?.[1]?.replace(/0+$/, "") ?? "";
}

function compareStrings(a: string, b: string): number {
  return a < b ? -1 : Number(a > b);
}

function compareChronological(a: { id: string; createdAt: string }, b: { id: string; createdAt: string }): number {
  return (
    Date.parse(a.createdAt) - Date.parse(b.createdAt)
    || compareStrings(fraction(a.createdAt), fraction(b.createdAt))
    || compareStrings(a.id, b.id)
  );
}

export function actorLaneKey(actor: Actor | null): string {
  if (!actor || actor.type === "unknown") return "unassigned";
  return `${actor.type}:${actor.id}`;
}

function workflowHandlerToActor(handler: WorkflowStep["handler"] | undefined): Actor | null {
  if (!handler || handler.type === "none" || handler.type === "unknown" || !handler.id) {
    return null;
  }
  return { type: handler.type, id: handler.id };
}

/**
 * Reconstructs a chronological, role-segmented cross-status handoff swimlane
 * for a single issue from its workflow steps, activity log, and execution runs.
 */
export function buildIssueHandoffSwimlane({
  issue,
  statuses,
  workflowSteps,
  activities,
  runs = [],
}: BuildIssueHandoffSwimlaneInput): IssueHandoffSwimlaneGraph {
  const sortedActivities = [...activities].sort(compareChronological);
  const sortedRuns = [...runs]
    .filter(run => run.scope === "issue")
    .sort(compareChronological);

  const orderedWorkflow = workflowSteps ? [...workflowSteps].sort((a, b) => a.position - b.position) : [];
  const stepByStatus = new Map<string, WorkflowStep>(orderedWorkflow.map(step => [step.statusKey, step]));
  const statusByKey = new Map<string, Status>(statuses.map(st => [st.key, st]));

  const statusChanges = sortedActivities.filter(
    (act): act is Extract<Activity, { action: "status_changed" }> => act.action === "status_changed",
  );
  const visitedStatusKeys = new Set<string>([issue.statusKey]);
  for (const change of statusChanges) {
    visitedStatusKeys.add(change.details.from);
    visitedStatusKeys.add(change.details.to);
  }
  const isClosedUnvisited = (key: string) => {
    const category = statusByKey.get(key)?.category;
    return (category === "closed" || key === "cancelled") && !visitedStatusKeys.has(key);
  };

  // Build ordered X-axis status columns: workflow steps first, then any visited/current non-workflow status.
  const columnKeys: string[] = [];
  const pushColumnKey = (key: string | undefined) => {
    if (key && !columnKeys.includes(key)) columnKeys.push(key);
  };

  if (orderedWorkflow.length > 0) {
    for (const step of orderedWorkflow) {
      if (!isClosedUnvisited(step.statusKey)) pushColumnKey(step.statusKey);
    }
  } else {
    for (const st of statuses) {
      if (st.category !== "closed" || st.key === issue.statusKey) {
        pushColumnKey(st.key);
      }
    }
  }
  if (statusChanges.length > 0) {
    pushColumnKey(statusChanges[0]?.details.from);
    for (const change of statusChanges) {
      pushColumnKey(change.details.from);
      pushColumnKey(change.details.to);
    }
  }
  pushColumnKey(issue.statusKey);

  const columnIndexByKey = new Map<string, number>(columnKeys.map((key, idx) => [key, idx]));
  const columns: HandoffStatusColumn[] = columnKeys.map((statusKey, index) => {
    const step = stepByStatus.get(statusKey);
    return {
      statusKey,
      index,
      isCurrent: statusKey === issue.statusKey,
      isWorkflowStep: step !== undefined,
      requiresReview: Boolean(step?.requiresReview),
      configuredHandler: workflowHandlerToActor(step?.handler),
    };
  });

  // Reconstruct initial status & initial assignee at the start of history.
  // Both explicit `assignee_changed` activities and `status_changed` workflow handoffs
  // (`details.handoff.from` -> `details.handoff`) mutate the issue's assignee.
  const assigneeTimeline: { createdAt: string; id: string; from: Actor | null; to: Actor | null }[] = [];
  for (const act of sortedActivities) {
    if (act.action === "assignee_changed") {
      assigneeTimeline.push({
        createdAt: act.createdAt,
        id: act.id,
        from: act.details.from,
        to: act.details.to,
      });
    } else if (act.action === "status_changed" && act.details.handoff) {
      assigneeTimeline.push({
        createdAt: act.createdAt,
        id: act.id,
        from: act.details.handoff.from,
        to: { type: act.details.handoff.type, id: act.details.handoff.id },
      });
    }
  }

  const initialStatusKey = statusChanges[0]?.details.from ?? issue.statusKey;
  const createdActivity = sortedActivities.find(act => act.action === "created");
  const initialEnteredAt = createdActivity?.createdAt ?? issue.createdAt;
  const initialAssignee: Actor | null = assigneeTimeline.length > 0
    ? assigneeTimeline[0]!.from
    : issue.assignee;

  interface MutableVisit {
    id: string;
    stepNumber: number;
    statusKey: string;
    enteredAt: string;
    exitedAt: string | null;
    explicitActor: Actor | null;
    trackedAssignee: Actor | null;
    transitionActor: Actor | null;
    entryReason?: string;
    runs: HandoffRunSummary[];
    reviews: HandoffReviewEvent[];
  }

  const rawVisits: MutableVisit[] = [];
  let currentAssignee: Actor | null = initialAssignee;
  let assigneeIdx = 0;

  const advanceAssigneeTo = (timestamp: string, allowSimultaneousHandoff: boolean) => {
    const targetMs = Date.parse(timestamp);
    const windowMs = allowSimultaneousHandoff ? 50 : 0;
    while (assigneeIdx < assigneeTimeline.length) {
      const next = assigneeTimeline[assigneeIdx]!;
      const nextMs = Date.parse(next.createdAt);
      if (nextMs <= targetMs + windowMs) {
        currentAssignee = next.to;
        assigneeIdx += 1;
      } else {
        break;
      }
    }
  };

  advanceAssigneeTo(initialEnteredAt, false);
  rawVisits.push({
    id: "visit-1",
    stepNumber: 1,
    statusKey: initialStatusKey,
    enteredAt: initialEnteredAt,
    exitedAt: null,
    explicitActor: null,
    trackedAssignee: currentAssignee,
    transitionActor: createdActivity?.actor ?? issue.creator,
    runs: [],
    reviews: [],
  });

  // Process `status_changed` and `review_*` in a single chronological pass.
  // When `review_submitted` shares the exact commit timestamp with `status_changed` entering a review
  // status (or `review_returned`/`review_approved` shares the commit timestamp leaving a review status),
  // order `status_changed` before `review_submitted` and after `review_returned`/`review_approved` so
  // every review event attaches deterministically even when multiple rounds occur within milliseconds.
  const eventActionOrder = (act: Activity): number => {
    switch (act.action) {
      case "review_approved":
      case "review_returned":
      case "review_cancelled":
      case "review_reassigned":
        return 1;
      case "status_changed":
        return 2;
      case "review_submitted":
        return 3;
      default:
        return 0;
    }
  };

  const orderedStream = [...sortedActivities].sort((a, b) => {
    const timeDiff = Date.parse(a.createdAt) - Date.parse(b.createdAt)
      || compareStrings(fraction(a.createdAt), fraction(b.createdAt));
    if (timeDiff !== 0) return timeDiff;
    return eventActionOrder(a) - eventActionOrder(b) || compareStrings(a.id, b.id);
  });

  const pendingSubmissions: HandoffReviewEvent[] = [];

  for (const act of orderedStream) {
    if (act.action === "status_changed") {
      const previous = rawVisits.at(-1)!;
      previous.exitedAt = act.createdAt;
      advanceAssigneeTo(act.createdAt, true);
      const handoffActor: Actor | null = act.details.handoff
        ? { type: act.details.handoff.type, id: act.details.handoff.id }
        : null;
      const stepNumber = rawVisits.length + 1;
      const nextVisit: MutableVisit = {
        id: `visit-${stepNumber}`,
        stepNumber,
        statusKey: act.details.to,
        enteredAt: act.createdAt,
        exitedAt: null,
        explicitActor: handoffActor,
        trackedAssignee: currentAssignee,
        transitionActor: act.actor,
        entryReason: act.details.reason,
        runs: [],
        reviews: [],
      };
      // Attach any `review_submitted` emitted microseconds earlier in the same move transaction.
      const actMs = Date.parse(act.createdAt);
      while (pendingSubmissions.length > 0) {
        const sub = pendingSubmissions.shift()!;
        if (actMs - Date.parse(sub.createdAt) <= 500) {
          nextVisit.reviews.push(sub);
        } else {
          previous.reviews.push(sub);
        }
      }
      rawVisits.push(nextVisit);
    } else if (act.action === "review_submitted") {
      const event: HandoffReviewEvent = {
        id: act.id,
        action: act.action,
        roundNo: act.details.round_no,
        reviewerId: act.details.reviewer_id,
        reason: act.details.reason,
        actor: act.actor,
        createdAt: act.createdAt,
      };
      const current = rawVisits.at(-1)!;
      if (stepByStatus.get(current.statusKey)?.requiresReview) {
        current.reviews.push(event);
      } else {
        pendingSubmissions.push(event);
      }
    } else if (
      act.action === "review_approved"
      || act.action === "review_returned"
      || act.action === "review_cancelled"
      || act.action === "review_reassigned"
    ) {
      const event: HandoffReviewEvent = {
        id: act.id,
        action: act.action,
        roundNo: act.details.round_no,
        reviewerId: act.details.reviewer_id,
        reason: act.details.reason,
        actor: act.actor,
        createdAt: act.createdAt,
      };
      const current = rawVisits.at(-1)!;
      const previous = rawVisits.length >= 2 ? rawVisits[rawVisits.length - 2] : undefined;
      if (
        !stepByStatus.get(current.statusKey)?.requiresReview
        && previous
        && previous.exitedAt
        && Math.abs(Date.parse(act.createdAt) - Date.parse(previous.exitedAt)) <= 500
      ) {
        previous.reviews.push(event);
      } else {
        current.reviews.push(event);
      }
    }
  }

  while (pendingSubmissions.length > 0) {
    rawVisits.at(-1)!.reviews.push(pendingSubmissions.shift()!);
  }

  // If the final visit's status differs from `issue.statusKey` (e.g. truncated activity history),
  // append a synthetic current visit so the current status is always represented accurately.
  if (rawVisits.at(-1)!.statusKey !== issue.statusKey) {
    const previous = rawVisits.at(-1)!;
    previous.exitedAt = issue.updatedAt;
    const stepNumber = rawVisits.length + 1;
    rawVisits.push({
      id: `visit-${stepNumber}`,
      stepNumber,
      statusKey: issue.statusKey,
      enteredAt: issue.updatedAt,
      exitedAt: null,
      explicitActor: issue.assignee,
      trackedAssignee: issue.assignee,
      transitionActor: issue.assignee ?? issue.creator,
      runs: [],
      reviews: [],
    });
  }

  const findVisitForRun = (timestamp: string): MutableVisit => {
    const ts = Date.parse(timestamp);
    // 1. Exact interval match `[enteredAt, exitedAt]`.
    for (let i = rawVisits.length - 1; i >= 0; i -= 1) {
      const visit = rawVisits[i]!;
      const start = Date.parse(visit.enteredAt);
      const end = visit.exitedAt ? Date.parse(visit.exitedAt) : Number.POSITIVE_INFINITY;
      if (ts >= start && ts <= end) {
        return visit;
      }
    }
    // 2. Nearest boundary fallback when run row timestamp slightly precedes status_changed commit.
    let best = rawVisits.at(-1)!;
    let bestDist = Number.POSITIVE_INFINITY;
    for (const visit of rawVisits) {
      const startDist = Math.abs(ts - Date.parse(visit.enteredAt));
      if (startDist < bestDist) {
        bestDist = startDist;
        best = visit;
      }
    }
    return best;
  };

  for (const run of sortedRuns) {
    const targetVisit = findVisitForRun(run.createdAt);
    targetVisit.runs.push({
      id: run.id,
      agentId: run.agentId,
      squadId: run.squadId,
      status: run.status,
      attempt: run.attempt,
      routeIndex: run.routeIndex,
      effectiveModel: run.effectiveModel,
      createdAt: run.createdAt,
    });
  }

  // Resolve the owning actor/lane for each visit.
  const visits: HandoffStageVisit[] = rawVisits.map((visit, idx) => {
    const isCurrent = idx === rawVisits.length - 1;
    const step = stepByStatus.get(visit.statusKey);
    const configuredActor = workflowHandlerToActor(step?.handler);
    const decisionReview = [...visit.reviews].reverse().find(
      item => item.action === "review_approved" || item.action === "review_returned" || item.action === "review_reassigned",
    );
    const firstRun = visit.runs[0];
    const runActor: Actor | null = firstRun
      ? (firstRun.squadId ? { type: "squad", id: firstRun.squadId } : { type: "agent", id: firstRun.agentId })
      : null;

    let actor: Actor | null;
    if (visit.explicitActor) {
      actor = visit.explicitActor;
    } else if (decisionReview) {
      actor = decisionReview.actor;
    } else if (runActor) {
      actor = runActor;
    } else if (isCurrent && issue.assignee) {
      actor = issue.assignee;
    } else if (configuredActor) {
      actor = configuredActor;
    } else if (visit.trackedAssignee) {
      actor = visit.trackedAssignee;
    } else {
      actor = visit.transitionActor;
    }

    return {
      id: visit.id,
      stepNumber: visit.stepNumber,
      statusKey: visit.statusKey,
      columnIndex: columnIndexByKey.get(visit.statusKey) ?? 0,
      laneKey: actorLaneKey(actor),
      actor,
      enteredAt: visit.enteredAt,
      exitedAt: visit.exitedAt,
      isCurrent,
      ...(visit.entryReason ? { entryReason: visit.entryReason } : {}),
      runs: visit.runs,
      reviews: visit.reviews,
    };
  });

  // Build transition edges between consecutive historical visits.
  const edges: HandoffTransitionEdge[] = [];
  let returnCount = 0;

  for (let i = 0; i < visits.length - 1; i += 1) {
    const from = visits[i]!;
    const to = visits[i + 1]!;
    const hadReturnReview = from.reviews.some(rev => rev.action === "review_returned");
    let kind: HandoffEdgeKind = "forward";
    if (to.columnIndex < from.columnIndex || to.entryReason === "run_failed" || hadReturnReview) {
      kind = "return";
      returnCount += 1;
    } else if (to.columnIndex === from.columnIndex) {
      kind = "rework";
    }
    edges.push({
      id: `edge-${from.id}-${to.id}`,
      fromNodeId: from.id,
      toNodeId: to.id,
      kind,
      ...(to.entryReason ? { reason: to.entryReason } : {}),
    });
  }

  // Append planned upcoming workflow steps to the right of the current stage so users
  // can see who will take over next on the same issue.
  const plannedNodes: HandoffPlannedNode[] = [];
  const lastVisit = visits.at(-1)!;
  if (orderedWorkflow.length > 0) {
    let previousNodeId = lastVisit.id;
    for (const step of orderedWorkflow) {
      if (isClosedUnvisited(step.statusKey)) continue;
      const colIdx = columnIndexByKey.get(step.statusKey) ?? -1;
      if (colIdx <= lastVisit.columnIndex) continue;
      const plannedActor = workflowHandlerToActor(step.handler) ?? issue.assignee ?? issue.creator;
      const plannedId = `planned-${step.statusKey}`;
      plannedNodes.push({
        id: plannedId,
        statusKey: step.statusKey,
        columnIndex: colIdx,
        laneKey: actorLaneKey(plannedActor),
        actor: plannedActor,
        requiresReview: Boolean(step.requiresReview),
      });
      edges.push({
        id: `edge-${previousNodeId}-${plannedId}`,
        fromNodeId: previousNodeId,
        toNodeId: plannedId,
        kind: "planned",
      });
      previousNodeId = plannedId;
      if (statusByKey.get(step.statusKey)?.category === "done") break;
    }
  }

  // Group visits + planned nodes into ordered horizontal Role Swimlanes.
  const laneMap = new Map<string, { actor: Actor | null; visitIds: string[]; plannedNodeIds: string[] }>();
  const ensureLane = (laneKey: string, actor: Actor | null) => {
    let lane = laneMap.get(laneKey);
    if (!lane) {
      lane = { actor, visitIds: [], plannedNodeIds: [] };
      laneMap.set(laneKey, lane);
    }
    return lane;
  };

  for (const visit of visits) {
    ensureLane(visit.laneKey, visit.actor).visitIds.push(visit.id);
  }
  for (const planned of plannedNodes) {
    ensureLane(planned.laneKey, planned.actor).plannedNodeIds.push(planned.id);
  }

  const lanes: HandoffRoleLane[] = [...laneMap.entries()].map(([key, value]) => ({
    key,
    actor: value.actor,
    visitIds: value.visitIds,
    plannedNodeIds: value.plannedNodeIds,
  }));

  return {
    columns,
    lanes,
    visits,
    plannedNodes,
    edges,
    stats: {
      visitCount: visits.length,
      returnCount,
      runCount: sortedRuns.length,
      laneCount: lanes.length,
    },
  };
}
