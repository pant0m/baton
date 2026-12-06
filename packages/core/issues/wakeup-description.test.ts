import { expect, test } from "vitest";
import { describeWakeup, wakeupRemainingTime } from "./wakeup-description";
import { createIssueWakeupBody, updateWakeupBody, WakeupSchema } from "./wakeups-schema";

const wire = {
  id: "wakeup-1",
  workspace_id: "workspace-1",
  agent_id: "agent-1",
  prompt: "Check progress",
  fire_at: "2026-12-03T10:00:00Z",
  status: "pending",
  created_at: "2026-12-03T09:00:00Z",
  updated_at: "2026-12-03T09:00:00Z",
};

test("defaults fields omitted by older wakeup responses", () => {
  const wakeup = WakeupSchema.parse(wire);
  expect(wakeup).toMatchObject({ kind: "time", condition: null, summary: "", firedReason: "", observed: "", createdRunId: null, lastCheckinAt: null, lastCheckinNote: "" });
  expect(describeWakeup(wakeup)).toEqual({ key: "wakeupDescriptionTime" });
});

test("parses silent check-in audit fields when present", () => {
  const wakeup = WakeupSchema.parse({
    ...wire,
    last_checkin_at: "2026-12-03T09:30:00Z",
    last_checkin_note: "CI still running; nothing to report",
  });
  expect(wakeup.lastCheckinAt).toBe("2026-12-03T09:30:00Z");
  expect(wakeup.lastCheckinNote).toBe("CI still running; nothing to report");
});

test.each([
  ["issue_status", "wakeupDescriptionIssueStatus", { issue: "BAT-12", statuses: ["in_review", "done"] }],
  ["children_done", "wakeupDescriptionChildren", { issue: "BAT-12" }],
  ["pull_request", "wakeupDescriptionPullRequest", { issue: "BAT-12", states: ["merged", "closed"] }],
  ["run_finished", "wakeupDescriptionRun", undefined],
  ["member_comment", "wakeupDescriptionComment", { issue: "BAT-12" }],
  ["review_decided", "wakeupDescriptionReviewDecision", { issue: "BAT-12" }],
  ["future", "wakeupDescriptionCondition", undefined],
])("describes %s with localization data", (type, key, values) => {
  const wakeup = WakeupSchema.parse({
    ...wire,
    kind: "condition",
    condition: { type, issue_identifier: "BAT-12", statuses: ["in_review", "done"], pr_states: ["merged", "closed"] },
    fired_reason: "condition_met",
    observed: "done",
    created_run_id: "run-1",
  });
  expect(wakeup).toMatchObject({ firedReason: "condition_met", observed: "done", createdRunId: "run-1" });
  expect(describeWakeup(wakeup)).toEqual(values ? { key, values } : { key });
});

test("serializes retry with an optional change of time", () => {
  expect(updateWakeupBody({ status: "pending", delayMinutes: 15 })).toEqual({ status: "pending", delay_minutes: 15 });
});

test("serializes a new check interval", () => {
  expect(updateWakeupBody({ intervalMinutes: 30 })).toEqual({ interval_minutes: 30 });
});

test("describes a filtered issue run and daily check", () => {
  const run = WakeupSchema.parse({
    ...wire, kind: "condition", mode: "repeat", max_fires: 20, fire_count: 2, deadline_action: "end",
    condition: { type: "run_finished", issue_id: "issue-12", issue_identifier: "BAT-12", agent_id: "agent-1", outcomes: ["failed"] },
  });
  expect(run).toMatchObject({ mode: "repeat", maxFires: 20, fireCount: 2, deadlineAction: "end" });
  expect(describeWakeup(run)).toEqual({
    key: "wakeupDescriptionIssueRun", values: { issue: "BAT-12", agentId: "agent-1", outcomes: ["failed"] },
  });
  const daily = WakeupSchema.parse({
    ...wire, kind: "condition", next_fire_at: wire.fire_at, condition: { type: "periodic", daily_time: "09:00", time_zone: "Asia/Shanghai" },
  });
  expect(describeWakeup(daily)).toEqual({ key: "wakeupDescriptionDaily", values: { time: "09:00", zone: "Asia/Shanghai" } });
});

test("serializes condition rules and an immediate trigger", () => {
  expect(createIssueWakeupBody({
    prompt: "Review the change",
    summary: "Review the merged change",
    condition: { type: "issue_assignee", assigneeType: "squad", assigneeId: "squad-1" },
    mode: "repeat", maxFires: 3, deadlineAction: "end", delayMinutes: 4320,
  })).toEqual({
    prompt: "Review the change",
    summary: "Review the merged change",
    condition: { type: "issue_assignee", assignee_type: "squad", assignee_id: "squad-1" },
    mode: "repeat", max_fires: 3, deadline_action: "end", delay_minutes: 4320,
  });
  expect(updateWakeupBody({ wakeNow: true })).toEqual({ wake_now: true });
  expect(wakeupRemainingTime("2026-12-09T09:01:00Z", Date.parse(wire.created_at))).toEqual({
    unit: "days", count: 7,
  });
});
