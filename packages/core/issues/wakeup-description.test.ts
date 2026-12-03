import { expect, test } from "vitest";
import { describeWakeup } from "./wakeup-description";
import { updateWakeupBody, WakeupSchema } from "./wakeups-schema";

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
  expect(wakeup).toMatchObject({ kind: "time", condition: null, firedReason: "", observed: "", createdRunId: null });
  expect(describeWakeup(wakeup)).toEqual({ key: "wakeupDescriptionTime" });
});

test.each([
  ["issue_status", "wakeupDescriptionIssueStatus", { issue: "BAT-12", statuses: ["in_review", "done"] }],
  ["children_done", "wakeupDescriptionChildren", { issue: "BAT-12" }],
  ["pull_request", "wakeupDescriptionPullRequest", { issue: "BAT-12", states: ["merged", "closed"] }],
  ["run_finished", "wakeupDescriptionRun", undefined],
  ["member_comment", "wakeupDescriptionComment", { issue: "BAT-12" }],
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
