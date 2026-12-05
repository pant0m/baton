import type { Activity, ActivityList, Comment, CommentList, Run } from "@baton/core";

export type TimelineThread = { kind: "thread"; id: string; root: Comment | undefined; replies: Comment[]; runs: Run[]; activities: Activity[] };
type ActivityRow = { kind: "activity"; activity: Activity; count: number };
type UpdateRun = { kind: "updates"; id: string; rows: ActivityRow[] };
type QuietRunsRow = { kind: "quiet_runs"; id: string; runs: Run[] };
type Entry = { id: string; createdAt: string };
export type TimelineRow = TimelineThread | ActivityRow | UpdateRun | { kind: "run"; run: Run } | QuietRunsRow;

function isQuietStandaloneRun(run: Run) {
  return run.status === "completed" && !run.failureKind && !run.failureMessage && !run.branchName && !run.prUrl;
}

function foldQuietRuns(rows: readonly TimelineRow[]): TimelineRow[] {
  const folded: TimelineRow[] = [];
  let quietBatch: Run[] = [];
  const flush = () => {
    if (quietBatch.length >= 2) {
      folded.push({ kind: "quiet_runs", id: quietBatch[0]!.id, runs: quietBatch });
    } else if (quietBatch.length === 1) {
      folded.push({ kind: "run", run: quietBatch[0]! });
    }
    quietBatch = [];
  };
  for (const row of rows) {
    if (row.kind === "run" && isQuietStandaloneRun(row.run)) {
      quietBatch.push(row.run);
    } else {
      flush();
      folded.push(row);
    }
  }
  flush();
  return folded;
}

function order(a: string, b: string) {
  return a < b ? -1 : Number(a > b);
}

// Date.parse has millisecond precision, while the API can return finer timestamps.
function fraction(value: string) {
  return /\.(\d+)(?:Z|[+-])/.exec(value)?.[1]?.replace(/0+$/, "") ?? "";
}

function compare(a: Entry, b: Entry) {
  return Date.parse(a.createdAt) - Date.parse(b.createdAt) ||
    order(fraction(a.createdAt), fraction(b.createdAt)) || order(a.id, b.id);
}

function withinFoldWindow(first: string, last: string) {
  const elapsed = Date.parse(last) - Date.parse(first);
  return elapsed < 120_000 || (elapsed === 120_000 && fraction(last) <= fraction(first));
}

function foldedActivity(first: Activity, last: Activity): Activity {
  if (first.action === "status_changed" && last.action === "status_changed") {
    const handoff = last.details.handoff ?? first.details.handoff;
    return {
      ...last, id: first.id, createdAt: first.createdAt,
      details: { ...last.details, from: first.details.from, ...(handoff ? { handoff } : {}) },
    };
  }
  if ("details" in first && "from" in first.details && "details" in last && "from" in last.details) {
    // The caller matches the action, so the first and last values belong to the same field.
    return {
      ...last, id: first.id, createdAt: first.createdAt, details: { ...last.details, from: first.details.from },
    } as Activity;
  }
  return first;
}

function appendActivity(rows: ActivityRow[] | TimelineRow[], activity: Activity) {
  const previous = rows.at(-1);
  if (previous?.kind === "activity") {
    const first = previous.activity;
    if (!(first.action === "status_changed" && first.details.reason === "run_failed") &&
      first.action !== "assignee_changed" && first.action !== "issue_summoned" && first.action !== "sources_pending" &&
      first.action === activity.action && first.actor.id === activity.actor.id && first.actor.type === activity.actor.type &&
      (first.action !== "unknown" || (activity.action === "unknown" && first.raw.action === activity.raw.action)) &&
      withinFoldWindow(first.createdAt, activity.createdAt)) {
      previous.activity = foldedActivity(first, activity);
      previous.count++;
      return;
    }
  }
  rows.push({ kind: "activity", activity, count: 1 });
}

export function buildTimeline(comments: CommentList, activities: ActivityList, runs: readonly Run[] = []): { rows: TimelineRow[]; truncated: boolean } {
  const threads = new Map<string, TimelineThread>();
  const threadsByComment = new Map<string, TimelineThread>();
  const orderedComments = [...comments.comments].sort(compare);
  const lastComment = orderedComments.at(-1);
  for (const comment of orderedComments) {
    if (comment.rootId && comment.deleted) continue;
    const id = comment.rootId ?? comment.id;
    const thread = threads.get(id) ?? { kind: "thread", id, root: undefined, replies: [], runs: [], activities: [] };
    if (comment.rootId) thread.replies.push(comment);
    else thread.root = comment;
    threads.set(id, thread);
    if (!comment.deleted) threadsByComment.set(comment.id, thread);
  }

  const entries: (Entry & { activity?: Activity; thread?: TimelineThread; run?: Run })[] = [];
  const threadsByRun = new Map<string, TimelineThread>();
  for (const run of runs) {
    const thread = run.triggerCommentId ? threadsByComment.get(run.triggerCommentId) : undefined;
    if (thread) {
      thread.runs.push(run);
      threadsByRun.set(run.id, thread);
    } else {
      entries.push({ id: run.id, createdAt: run.createdAt, run });
    }
  }
  for (const activity of activities.activities) {
    const runId = activity.action === "status_changed" ? activity.details.run_id : undefined;
    const thread = runId ? threadsByRun.get(runId) : undefined;
    if (thread) thread.activities.push(activity);
    else entries.push({ id: activity.id, createdAt: activity.createdAt, activity });
  }
  for (const thread of threads.values()) {
    const anchor = thread.root ?? thread.replies[0];
    if (!anchor || (anchor.deleted && thread.replies.length === 0)) continue;
    entries.push({ id: anchor.id, createdAt: anchor.createdAt, thread });
  }

  entries.sort(compare);
  const rows: TimelineRow[] = [];
  let run: ActivityRow[] = [];
  for (const entry of entries) {
    if (entry.activity) {
      if (entry.activity.action === "status_changed" && entry.activity.details.reason === "run_failed") {
        run = [];
        rows.push({ kind: "activity", activity: entry.activity, count: 1 });
      } else if (lastComment && compare(entry, lastComment) < 0) {
        if (run.length === 0) rows.push({ kind: "updates", id: entry.id, rows: run });
        appendActivity(run, entry.activity);
      } else {
        appendActivity(rows, entry.activity);
      }
    } else if (entry.run) {
      run = [];
      rows.push({ kind: "run", run: entry.run });
    } else if (entry.thread) {
      run = [];
      rows.push(entry.thread);
    }
  }
  return { rows: foldQuietRuns(rows), truncated: comments.truncated || activities.truncated };
}
