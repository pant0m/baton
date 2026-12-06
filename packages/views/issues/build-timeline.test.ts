import type { Activity, Comment, Run } from "@baton/core";
import { expect, test } from "vitest";
import { buildTimeline } from "./build-timeline";

const date = (minute: number) => new Date(Date.UTC(2026, 10, 27, 0, minute)).toISOString();
const actor = { type: "member", id: "alice" } as const;
const update = (id: string, minute: number, from = "a", to = "b", by: string = actor.id): Activity => ({
  id, issueId: "issue", createdAt: date(minute), actor: { ...actor, id: by }, action: "title_changed", details: { from, to },
});
const comment = (id: string, minute: number, fields: Partial<Comment> = {}): Comment => ({
  id, issueId: "issue", createdAt: date(minute), updatedAt: date(minute), author: actor, body: id,
  revision: 1, isNote: false, deleted: false, mentions: [], attachments: [], rootId: null, replyToId: null,
  resolvedAt: null, resolvedBy: null, pinnedAt: null, pinnedBy: null, reactions: [], steering: [], ...fields,
});

test.each([
  { label: "keeps the first from and last to and bounds the window from its first event",
    activities: [update("c", 4, "c", "d"), update("b", 2, "b", "c"), update("a", 0)],
    expected: [["a", "a", "c"], ["c", "c", "d"]] },
  { label: "does not fold across actors and sorts ties by id",
    activities: [update("c", 0), update("b", 0, "b", "c", "bob"), update("a", 0)],
    expected: [["a", "a", "b"], ["b", "b", "c"], ["c", "a", "b"]] },
])("$label", ({ activities, expected }) => {
  const { rows } = buildTimeline({ comments: [], truncated: false }, { activities, truncated: false });
  expect(rows.map(row => {
    if (row.kind !== "activity" || row.activity.action !== "title_changed") throw Error("Expected title activity");
    return [row.activity.id, row.activity.details.from, row.activity.details.to];
  })).toEqual(expected);
});

test("collapses every update run before the last comment and keeps later updates visible", () => {
  const { rows, truncated } = buildTimeline(
    { comments: [comment("second", 9), comment("first", 3)], truncated: true },
    { activities: [update("d", 12), update("a", 0), update("c", 8), update("b", 4)], truncated: false },
  );
  expect(rows.map(row => row.kind)).toEqual(["updates", "thread", "updates", "thread", "activity"]);
  expect(truncated).toBe(true);
});

test("keeps a deleted root and flat replies including a dangling reply target", () => {
  const root = comment("root", 2, { deleted: true });
  const reply = comment("reply", 3, { rootId: root.id, replyToId: root.id, isNote: true });
  const dangling = comment("dangling", 4, { rootId: root.id, replyToId: "missing" });
  const { rows, truncated } = buildTimeline(
    { comments: [dangling, comment("empty deleted root", 1, { deleted: true }), reply, root], truncated: false },
    { activities: [], truncated: true },
  );
  expect(rows).toEqual([{ kind: "thread", id: root.id, root, replies: [reply, dangling], runs: [], activities: [] }]);
  expect(truncated).toBe(true);
});

test("keeps replies when a truncated list omits their root", () => {
  const reply = comment("reply", 3, { rootId: "omitted", replyToId: "missing" });
  expect(buildTimeline({ comments: [reply], truncated: true }, { activities: [], truncated: false }).rows)
    .toEqual([{ kind: "thread", id: "omitted", root: undefined, replies: [reply], runs: [], activities: [] }]);
});

test("the latest reply marks the collapse boundary with sub-millisecond precision", () => {
  const withinMillisecond = (id: string, time: string) => ({ ...update(id, 1), createdAt: time });
  const root = comment("root", 0);
  const reply = comment("reply", 1, { rootId: root.id, replyToId: root.id, createdAt: "2026-11-27T00:01:00.000500Z" });
  const { rows } = buildTimeline({ comments: [root, reply], truncated: false }, {
    activities: [
      withinMillisecond("a", "2026-11-27T00:01:00.000800Z"),
      withinMillisecond("z", "2026-11-27T00:01:00.000200Z"),
    ], truncated: false,
  });
  expect(rows.map(row => row.kind === "activity" ? row.activity.id : row.kind === "run" ? row.run.id : row.id))
    .toEqual(["root", "z", "a"]);
  expect(rows.map(row => row.kind)).toEqual(["thread", "updates", "activity"]);
});

test.each([
  { label: "merges updates across a reply before the next root", threads: [comment("next root", 4)], expected: ["thread", "updates", "thread", "activity"] },
  { label: "expands activity after the latest reply", threads: [], expected: ["thread", "updates", "activity"] },
])("$label", ({ threads, expected }) => {
  const root = comment("root", 0);
  const reply = comment("reply", 2, { rootId: root.id, replyToId: root.id });
  const { rows } = buildTimeline({ comments: [root, reply, ...threads], truncated: false }, {
    activities: [update("before reply", 1), update("after reply", 3), update("last activity", 5)], truncated: false,
  });
  expect(rows.map(row => row.kind)).toEqual(expected);
  const collapsed = rows[1];
  expect(collapsed?.kind === "updates" && collapsed.rows[0]?.count).toBe(threads.length ? 2 : 1);
});

test("folds status changes and retains the last handoff across subsequent changes", () => {
  const status = (name: string, minute: number, from: string, to: string, handoff?: string): Activity => ({
    ...update(name, minute), action: "status_changed",
    details: { from, to, ...(handoff ? { handoff: { type: "member", id: handoff, from: null } } : {}) },
  });
  const { rows } = buildTimeline({ comments: [], truncated: false }, {
    activities: [status("a", 0, "todo", "review", "first"), status("b", 1, "review", "done", "last"), status("c", 2, "done", "review")],
    truncated: false,
  });
  expect(rows).toHaveLength(1);
  expect(rows[0]).toMatchObject({ count: 3, activity: { details: {
    from: "todo", to: "review", handoff: { id: "last" },
  } } });
});

test("a run keeps its details and separates older updates in the timeline", () => {
  const run: Run = {
    id: "run", workspaceId: "workspace", issueId: "issue", scope: "issue", chatId: null, squadId: null,
    agentId: "agent", runtimeId: null, triggerKind: "retry", triggeredBy: actor, status: "failed",
    attempt: 2, retryOfRunId: "previous", failureKind: "transient", failureMessage: "Lost connection",
    routeIndex: 0, routedFromRunId: null, routeReason: "", effectiveModel: "",
    branchName: "", leftoverRef: "", prUrl: "",
    steerable: false, runMode: "json", contextReceipt: null, verificationResults: [], claimedAt: null, startedAt: null, lastHeartbeatAt: null,
    transcriptPurgedAt: null, transcriptPurgedBy: null, evidence: null,
    finishedAt: date(2), createdAt: date(1), updatedAt: date(2),
  };
  const { rows } = buildTimeline(
    { comments: [comment("discussion", 3)], truncated: false },
    { activities: [update("after", 2), update("before", 0)], truncated: false },
    [run],
  );
  expect(rows.map(row => row.kind)).toEqual(["updates", "run", "updates", "thread"]);
  expect(rows[1]).toEqual({ kind: "run", run });
});

test("folds two or more consecutive quiet completed standalone runs while keeping runs with PRs or failures standalone", () => {
  const makeRun = (id: string, minute: number, overrides: Partial<Run> = {}): Run => ({
    id, workspaceId: "workspace", issueId: "issue", scope: "issue", chatId: null, squadId: null,
    agentId: "agent", runtimeId: null, triggerKind: "assign", triggeredBy: actor, status: "completed",
    attempt: 1, retryOfRunId: null, failureKind: "", failureMessage: "",
    routeIndex: 0, routedFromRunId: null, routeReason: "", effectiveModel: "",
    branchName: "", leftoverRef: "", prUrl: "",
    steerable: false, runMode: "json", contextReceipt: null, verificationResults: [], claimedAt: null, startedAt: null, lastHeartbeatAt: null,
    transcriptPurgedAt: null, transcriptPurgedBy: null, evidence: null,
    finishedAt: date(minute + 1), createdAt: date(minute), updatedAt: date(minute + 1),
    ...overrides,
  });

  const { rows } = buildTimeline(
    { comments: [], truncated: false },
    { activities: [], truncated: false },
    [
      makeRun("q1", 1),
      makeRun("q2", 3),
      makeRun("with-pr", 5, { prUrl: "https://example.test/pr/1" }),
      makeRun("single-quiet", 7),
    ],
  );
  expect(rows.map(row => row.kind)).toEqual(["quiet_runs", "run", "run"]);
  expect(rows[0]).toMatchObject({ kind: "quiet_runs", id: "q1", runs: [expect.objectContaining({ id: "q1" }), expect.objectContaining({ id: "q2" })] });
});
