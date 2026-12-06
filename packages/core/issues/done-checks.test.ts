// @vitest-environment node
import { expect, test } from "vitest";
import { VerificationCheckResultSchema } from "../runs/schema";
import { IssueDetailSchema, issueBody } from "./schema";

const time = "2026-12-01T00:00:00Z";
const row = {
  id: "issue", number: 1, identifier: "ACM-1", title: "T", description: "", status_key: "todo", priority: "none",
  assignee: null, creator: { type: "member", id: "user" }, project_id: null, parent_id: null,
  start_date: null, due_date: null, position: 0, revision: 1, created_at: time, updated_at: time,
  sub_issue_count: 0, sub_issue_done_count: 0,
};

test("issue detail reads done checks with their latest result and baseline", () => {
  const issue = IssueDetailSchema.parse({ ...row, done_checks: [
    { name: "unit", command: "make test", timeout_seconds: 120, set_at: time, passed_at_baseline: true,
      latest: { run_id: "run", passed: false, exit_code: 2 } },
    { name: "lint", command: "make lint", timeout_seconds: 60, set_at: time, passed_at_baseline: false },
  ] });
  expect(issue.doneChecks).toEqual([
    { name: "unit", command: "make test", timeoutSeconds: 120, passedAtBaseline: true, latest: { runId: "run", passed: false, exitCode: 2 } },
    { name: "lint", command: "make lint", timeoutSeconds: 60, passedAtBaseline: false },
  ]);
});

test("done checks default to none for older servers and malformed data", () => {
  expect(IssueDetailSchema.parse(row).doneChecks).toEqual([]);
  expect(IssueDetailSchema.parse({ ...row, done_checks: [{ name: "unit" }] }).doneChecks).toEqual([]);
  expect(IssueDetailSchema.parse({ ...row, done_checks: null }).doneChecks).toEqual([]);
});

test("issue writes send done checks with their timeouts", () => {
  expect(issueBody({ doneChecks: [{ name: "unit", command: "make test", timeoutSeconds: 90 }] }).done_checks)
    .toEqual([{ name: "unit", command: "make test", timeout_seconds: 90 }]);
  expect(issueBody({ doneChecks: [] }).done_checks).toEqual([]);
  expect(issueBody({ title: "A" })).not.toHaveProperty("done_checks");
});

test("verification results mark done checks and baselines", () => {
  expect(VerificationCheckResultSchema.parse({ name: "unit", passed: true, source: "issue", baseline: true }))
    .toMatchObject({ fromIssue: true, baseline: true });
  expect(VerificationCheckResultSchema.parse({ name: "unit", passed: true, source: "future" }))
    .toMatchObject({ fromIssue: false, baseline: false });
  expect(VerificationCheckResultSchema.parse({ name: "unit", passed: true })).toMatchObject({ fromIssue: false, baseline: false });
});
