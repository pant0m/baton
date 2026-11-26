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
