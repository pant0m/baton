// @vitest-environment node
import { expect, test } from "vitest";
import { ActivityListSchema } from "./schema";

test("a known action with unexpected details preserves the rest of the activity list", () => {
  const activity = {
    id: "63a17227-fce8-456a-84c3-e97cecc7e1b6", issue_id: "issue",
    actor: { type: "member", id: "member" }, created_at: "2026-11-27T01:00:00Z",
  };
  const raw = { ...activity, action: "status_changed", details: { unexpected: true } };
  const parsed = ActivityListSchema.parse({
    activities: [raw, { ...activity, action: "created", details: {} }],
  });
  expect(parsed.activities).toMatchObject([
    { action: "unknown", raw, issueId: "issue" }, { action: "created", details: {} },
  ]);
});

test("status_changed preserves run_started reason instead of mapping it to unknown", () => {
  const parsed = ActivityListSchema.parse({
    activities: [{
      id: "63a17227-fce8-456a-84c3-e97cecc7e1b6",
      issue_id: "issue",
      actor: { type: "agent", id: "agent-1" },
      created_at: "2026-11-27T01:00:00Z",
      action: "status_changed",
      details: { from: "todo", to: "in_progress", reason: "run_started" },
    }],
  });
  expect(parsed.activities).toMatchObject([
    { action: "status_changed", details: { from: "todo", to: "in_progress", reason: "run_started" } },
  ]);
});

test("issue_summoned parses both visible and private/deleted summon details without chat_id", () => {
  const base = {
    id: "63a17227-fce8-456a-84c3-e97cecc7e1b6",
    issue_id: "issue",
    actor: { type: "member", id: "alice" },
    created_at: "2026-11-27T01:00:00Z",
    action: "issue_summoned",
  };
  const parsed = ActivityListSchema.parse({
    activities: [
      {
        ...base,
        details: { summon_id: "sum-1", target_type: "agent", target_id: "agent-1" },
      },
      {
        ...base,
        id: "74ce24be-8fea-4f06-b9d1-38e4adfb60c0",
        details: { summon_id: "sum-2", chat_id: null, run_id: null, target_type: "squad", target_id: "squad-1" },
      },
      {
        ...base,
        id: "85ce24be-8fea-4f06-b9d1-38e4adfb60c1",
        details: { summon_id: "sum-3", chat_id: "chat-3", run_id: "run-3", target_type: "agent", target_id: "agent-1" },
      },
    ],
  });
  expect(parsed.activities).toMatchObject([
    { action: "issue_summoned", details: { summon_id: "sum-1", target_type: "agent", target_id: "agent-1" } },
    { action: "issue_summoned", details: { summon_id: "sum-2", chat_id: null, run_id: null, target_type: "squad", target_id: "squad-1" } },
    { action: "issue_summoned", details: { summon_id: "sum-3", chat_id: "chat-3", run_id: "run-3", target_type: "agent", target_id: "agent-1" } },
  ]);
});
