export interface DagNodeInput {
  id: string;
  statusCategory?: string;
  statusKey?: string;
  runStatus?: string | null;
  latestRun?: { status?: string | null } | null;
  waitingCount?: number;
  dependencyStartHeld?: boolean;
}

export type DagEdgeInput =
  | { fromId: string; toId: string }
  | { blockerId: string; issueId: string };

export type DagPositionedNode<T extends DagNodeInput = DagNodeInput> = T & {
  stage: number;
};

export interface DagStage<T extends DagNodeInput = DagNodeInput> {
  stage: number;
  nodes: DagPositionedNode<T>[];
}

export interface DagSummaryStats {
  total: number;
  done: number;
  running: number;
  waiting: number;
}

export interface DagLayoutResult<T extends DagNodeInput = DagNodeInput> {
  nodes: DagPositionedNode<T>[];
  stages: DagStage<T>[];
  stats: DagSummaryStats;
  hasCycle: boolean;
}

function hasStatusInfo(node: DagNodeInput): boolean {
  return (node.statusCategory !== undefined && node.statusCategory !== "unknown")
    || (node.statusKey !== undefined && node.statusKey !== "");
}

function isNodeDone(node: DagNodeInput): boolean {
  if (node.statusCategory === "done" || node.statusCategory === "closed") return true;
  if (node.statusCategory !== undefined && node.statusCategory !== "unknown") return false;
  return node.statusKey === "done" || node.statusKey === "cancelled";
}

function effectiveRunStatus(node: DagNodeInput): string | null {
  return node.latestRun?.status ?? node.runStatus ?? null;
}

/**
 * Pure Kahn topological sort that assigns each DAG node a layer (`stage: 0..K`),
 * groups nodes into ordered stages, and computes summary counts (`total`, `done`,
 * `running`, `waiting`). Cycles are broken defensively without infinite loops.
 */
export function computeDagLayers<T extends DagNodeInput>(
  nodes: readonly T[],
  edges: readonly DagEdgeInput[],
): DagLayoutResult<T> {
  if (nodes.length === 0) {
    return {
      nodes: [],
      stages: [],
      stats: { total: 0, done: 0, running: 0, waiting: 0 },
      hasCycle: false,
    };
  }

  const nodeById = new Map<string, T>();
  const dependents = new Map<string, string[]>();
  const blockers = new Map<string, string[]>();
  const inDegree = new Map<string, number>();
  const stageById = new Map<string, number>();

  for (const node of nodes) {
    if (nodeById.has(node.id)) continue;
    nodeById.set(node.id, node);
    dependents.set(node.id, []);
    blockers.set(node.id, []);
    inDegree.set(node.id, 0);
    stageById.set(node.id, 0);
  }

  const seenEdges = new Set<string>();
  for (const edge of edges) {
    const blockerId = "fromId" in edge ? edge.fromId : edge.blockerId;
    const issueId = "fromId" in edge ? edge.toId : edge.issueId;
    if (!nodeById.has(blockerId) || !nodeById.has(issueId)) continue;
    const edgeKey = `${blockerId}\0${issueId}`;
    if (seenEdges.has(edgeKey)) continue;
    seenEdges.add(edgeKey);
    dependents.get(blockerId)!.push(issueId);
    blockers.get(issueId)!.push(blockerId);
    inDegree.set(issueId, (inDegree.get(issueId) ?? 0) + 1);
  }

  const queue: string[] = [];
  for (const id of nodeById.keys()) {
    if (inDegree.get(id) === 0) {
      queue.push(id);
    }
  }

  const visited = new Set<string>();
  let maxVisitedStage = -1;

  for (let head = 0; head < queue.length; head++) {
    const id = queue[head]!;
    visited.add(id);
    const currentStage = stageById.get(id) ?? 0;
    if (currentStage > maxVisitedStage) maxVisitedStage = currentStage;

    for (const dependentId of dependents.get(id) ?? []) {
      const nextStage = currentStage + 1;
      if (nextStage > (stageById.get(dependentId) ?? 0)) {
        stageById.set(dependentId, nextStage);
      }
      const remaining = (inDegree.get(dependentId) ?? 0) - 1;
      inDegree.set(dependentId, remaining);
      if (remaining === 0) {
        queue.push(dependentId);
      }
    }
  }

  let hasCycle = false;
  if (visited.size < nodeById.size) {
    hasCycle = true;
    const baseCycleStage = visited.size > 0 ? maxVisitedStage + 1 : 0;
    for (const id of nodeById.keys()) {
      if (!visited.has(id)) {
        const current = stageById.get(id) ?? 0;
        stageById.set(id, Math.max(current, baseCycleStage));
      }
    }
  }

  const positionedNodes: DagPositionedNode<T>[] = [];
  const stageBuckets = new Map<number, DagPositionedNode<T>[]>();
  let done = 0;
  let running = 0;
  let waiting = 0;

  for (const [id, node] of nodeById) {
    const stage = stageById.get(id) ?? 0;
    const positioned: DagPositionedNode<T> = { ...node, stage };
    positionedNodes.push(positioned);
    const bucket = stageBuckets.get(stage);
    if (bucket) {
      bucket.push(positioned);
    } else {
      stageBuckets.set(stage, [positioned]);
    }

    if (isNodeDone(node)) {
      done += 1;
      continue;
    }

    const runStatus = effectiveRunStatus(node);
    const hasUnmetBlocker = (blockers.get(id) ?? []).some((blockerId) => {
      const blocker = nodeById.get(blockerId);
      return blocker !== undefined && hasStatusInfo(blocker) && !isNodeDone(blocker);
    });

    if (runStatus === "running" || runStatus === "claimed") {
      running += 1;
    } else if (
      runStatus === "queued"
      || (node.waitingCount ?? 0) > 0
      || node.dependencyStartHeld === true
      || hasUnmetBlocker
    ) {
      waiting += 1;
    } else if (runStatus === null && node.statusCategory === "started") {
      running += 1;
    } else if (node.statusCategory === "unstarted") {
      waiting += 1;
    }
  }

  const stages: DagStage<T>[] = [...stageBuckets.entries()]
    .sort(([a], [b]) => a - b)
    .map(([stage, stageNodes]) => ({ stage, nodes: stageNodes }));

  return {
    nodes: positionedNodes,
    stages,
    stats: {
      total: positionedNodes.length,
      done,
      running,
      waiting,
    },
    hasCycle,
  };
}
