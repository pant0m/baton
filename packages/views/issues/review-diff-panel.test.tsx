import { IssueDetailSchema, type Status } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { mountIssues } from "./issue-test-support";
import { IssueReviewPanel } from "./issue-reviews";
import { ReviewDiffPanel } from "./review-diff-panel";

const timestamp = "2026-12-01T08:00:00Z";
const issueId = "iss-diff-1";
const reviewId = "rev-diff-1";
const diffEndpoint = `/api/issues/${issueId}/reviews/${reviewId}/diff`;
const commentsEndpoint = `/api/issues/${issueId}/reviews/${reviewId}/line-comments`;

const samplePatch = [
  "diff --git a/src/auth.ts b/src/auth.ts",
  "--- a/src/auth.ts",
  "+++ b/src/auth.ts",
  "@@ -10,4 +10,5 @@ export function verifyToken(token: string) {",
  "   if (!token) return false;",
  "-  return token === 'legacy';",
  "+  const cleaned = token.trim();",
  "+  return cleaned.length > 16;",
  " }",
  "diff --git a/README.md b/README.md",
  "--- a/README.md",
  "+++ b/README.md",
  "@@ -1,2 +1,3 @@",
  " # Auth",
  "+Added token length check.",
].join("\n");

const sampleDiff = {
  run_id: "run-diff-1",
  issue_id: issueId,
  base_sha: "1111111abcdef",
  head_sha: "2222222fedcba",
  branch_name: "feat/auth-hardening",
  files: [
    { path: "src/auth.ts", status: "M", additions: 2, deletions: 1, binary: false },
    { path: "README.md", status: "M", additions: 1, deletions: 0, binary: false },
  ],
  patch_text: samplePatch,
  truncated: false,
  secret_redacted: false,
  total_additions: 3,
  total_deletions: 1,
  created_at: timestamp,
};

test("ReviewDiffPanel renders nothing when a review round has no code diff", async () => {
  const { container } = mountIssues(
    <ReviewDiffPanel
      issueId={issueId}
      reviewId={reviewId}
      canComment
      isPendingReview
      currentUserId="alice"
      canAdmin
    />,
    {
      respond: (url) => {
        if (url.pathname === diffEndpoint) {
          return Response.json({ review_id: reviewId, run_id: null, diff: null, line_comments: [] });
        }
      },
    },
  );

  await waitFor(() => expect(container.querySelector("section")).toBeNull());
  expect(screen.queryByRole("region", { name: t("reviewDiffTitle") })).toBeNull();
});

test("ReviewDiffPanel starts with round changes and can restore the full list", async () => {
  mountIssues(
    <ReviewDiffPanel issueId={issueId} reviewId={reviewId} canComment isPendingReview currentUserId="alice" canAdmin />,
    {
      respond: url => {
        if (url.pathname === diffEndpoint) return Response.json({
          review_id: reviewId,
          diff: { ...sampleDiff, cumulative: true },
          changed_files: ["README.md", "reverted.md"],
        });
      },
    },
  );

  const toggle = await screen.findByRole("checkbox", { name: "只看本轮改动的文件" });
  expect(toggle).toHaveProperty("checked", true);
  expect(screen.getByText("隐藏 1 个文件")).toBeTruthy();
  expect(screen.queryByRole("tab", { name: /src\/auth\.ts/u })).toBeNull();
  const changedTab = screen.getByRole("tab", { name: /README\.md/u, selected: true });
  expect(within(changedTab).getByText("本轮有改动")).toBeTruthy();
  expect(screen.getByText("reverted.md")).toBeTruthy();

  fireEvent.click(toggle);
  const unchangedTab = screen.getByRole("tab", { name: /src\/auth\.ts/u });
  expect(within(unchangedTab).queryByText("本轮有改动")).toBeNull();
  expect(screen.getByRole("tab", { name: /README\.md/u })).toBeTruthy();
  expect(screen.queryByText("reverted.md")).toBeNull();
  // Nothing is hidden with the filter off, so no count is shown.
  expect(screen.queryByText(/^隐藏 \d+ 个文件$/u)).toBeNull();

  fireEvent.click(unchangedTab);
  fireEvent.click(toggle);
  expect(screen.getByRole("tab", { name: /README\.md/u, selected: true })).toBeTruthy();
});

test.each([[undefined, false], [[], true]] as const)(
  "ReviewDiffPanel distinguishes unavailable comparison from an empty result (%j)",
  async (changedFiles, canFilter) => {
    mountIssues(
      <ReviewDiffPanel issueId={issueId} reviewId={reviewId} canComment isPendingReview currentUserId="alice" canAdmin />,
      { respond: url => url.pathname === diffEndpoint ? Response.json({
        review_id: reviewId,
        diff: { ...sampleDiff, cumulative: true },
        changed_files: changedFiles,
      }) : undefined },
    );

    await screen.findByRole("region", { name: t("reviewDiffTitle") });
    const toggle = screen.queryByRole("checkbox", { name: "只看本轮改动的文件" });
    if (canFilter) {
      expect(toggle).toHaveProperty("checked", true);
      expect(screen.queryByRole("tablist")).toBeNull();
      expect(screen.getByText("本轮没有改动的文件")).toBeTruthy();
    } else {
      expect(toggle).toBeNull();
      expect(screen.getAllByRole("tab")).toHaveLength(2);
    }
  },
);

test("ReviewDiffPanel renders diff stats, secret redaction & truncation callouts, file switching, and inline line comment creation & deletion", async () => {
  let lineComments = [
    {
      id: "lc-existing",
      issue_id: issueId,
      review_id: reviewId,
      run_id: "run-diff-1",
      file_path: "src/auth.ts",
      line_side: "new",
      line_number: 11,
      end_line_number: null,
      code_snippet: "  const cleaned = token.trim();",
      body: "Please also guard against whitespace-only tokens.",
      author_type: "member",
      author_id: "alice",
      author_name: "Alice",
      resolved_at: null,
      created_at: timestamp,
    },
  ];

  const { writes } = mountIssues(
    <ReviewDiffPanel
      issueId={issueId}
      reviewId={reviewId}
      canComment
      isPendingReview
      currentUserId="alice"
      canAdmin={false}
    />,
    {
      respond: (url, method, body) => {
        if (url.pathname === diffEndpoint && method === "GET") {
          return Response.json({
            review_id: reviewId,
            run_id: "run-diff-1",
            diff: { ...sampleDiff, secret_redacted: true, truncated: true },
            line_comments: lineComments,
          });
        }
        if (url.pathname === commentsEndpoint && method === "POST" && body && typeof body === "object") {
          const payload = body as {
            file_path: string;
            line_side: "new" | "old";
            line_number: number;
            code_snippet?: string;
            body: string;
          };
          const created = {
            id: "lc-created",
            issue_id: issueId,
            review_id: reviewId,
            run_id: "run-diff-1",
            file_path: payload.file_path,
            line_side: payload.line_side,
            line_number: payload.line_number,
            end_line_number: null,
            code_snippet: payload.code_snippet ?? "",
            body: payload.body,
            author_type: "member",
            author_id: "alice",
            author_name: "Alice",
            resolved_at: null,
            created_at: timestamp,
          };
          lineComments = [...lineComments, created];
          return Response.json({ line_comment: created }, { status: 201 });
        }
        if (url.pathname === `${commentsEndpoint}/lc-existing` && method === "DELETE") {
          lineComments = lineComments.filter(item => item.id !== "lc-existing");
          return new Response(null, { status: 204 });
        }
      },
    },
  );

  const region = within(await screen.findByRole("region", { name: t("reviewDiffTitle") }));
  const toggleButton = within(region.getByRole("button", { name: t("reviewDiffCollapse") }));
  expect(toggleButton.getByText(t("reviewDiffFileCount", { count: 2 }))).toBeTruthy();
  expect(toggleButton.getByText("+3")).toBeTruthy();
  expect(toggleButton.getByText("-1")).toBeTruthy();
  expect(region.getByText("feat/auth-hardening")).toBeTruthy();
  expect(region.getByText("1111111..2222222")).toBeTruthy();
  expect(region.getByText(t("reviewDiffSecretRedacted"))).toBeTruthy();
  expect(region.getByText(t("reviewDiffTruncated"))).toBeTruthy();
  expect(region.getByText("Please also guard against whitespace-only tokens.")).toBeTruthy();

  // Click line 12 on src/auth.ts to add an inline line review comment.
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 12 }) }));
  const textbox = region.getByLabelText(t("reviewDiffCommentLabel"));
  fireEvent.change(textbox, { target: { value: "Use constant-time comparison." } });
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffCommentSubmit") }));

  await waitFor(() => expect(writes).toContainEqual({
    path: commentsEndpoint,
    method: "POST",
    body: {
      file_path: "src/auth.ts",
      line_side: "new",
      line_number: 12,
      code_snippet: "  return cleaned.length > 16;",
      body: "Use constant-time comparison.",
    },
  }));
  expect(await region.findByText("Use constant-time comparison.")).toBeTruthy();

  // Delete the existing comment authored by Alice.
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffCommentDeleteNamed", { line: 11 }) }));
  await waitFor(() => expect(writes).toContainEqual({
    path: `${commentsEndpoint}/lc-existing`,
    method: "DELETE",
    body: undefined,
  }));
  await waitFor(() => expect(region.queryByText("Please also guard against whitespace-only tokens.")).toBeNull());

  // Switch file tabs to README.md and verify its diff line renders.
  const tablist = region.getByRole("tablist", { name: t("reviewDiffFileList") });
  fireEvent.click(within(tablist).getByRole("tab", { name: /README\.md/u }));
  expect(region.getByText("Added token length check.")).toBeTruthy();

  // Collapse and expand the diff panel.
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffCollapse") }));
  expect(region.queryByRole("tablist", { name: t("reviewDiffFileList") })).toBeNull();
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffExpand") }));
  expect(region.getByRole("tablist", { name: t("reviewDiffFileList") })).toBeTruthy();
});

test("IssueReviewPanel mounts ReviewDiffPanel and shows line comment count on the return button", async () => {
  const statuses: Status[] = [
    { key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#94a3b8" },
    { key: "in_progress", name: "In Progress", category: "started", position: 1, isBuiltin: true, color: "#3b82f6" },
    { key: "in_review", name: "In Review", category: "started", position: 2, isBuiltin: true, color: "#f59e0b" },
    { key: "done", name: "Done", category: "done", position: 3, isBuiltin: true, color: "#10b981" },
  ];
  const issueDetail = IssueDetailSchema.parse({
    id: issueId,
    number: 42,
    identifier: "ACM-42",
    title: "Harden auth verification",
    description: "",
    status_key: "in_review",
    priority: "high",
    assignee: { type: "member", id: "alice" },
    creator: { type: "member", id: "bob" },
    project_id: "atlas",
    parent_id: null,
    start_date: null,
    due_date: null,
    position: 0,
    revision: 1,
    created_at: timestamp,
    updated_at: timestamp,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    attachments: [],
  });
  const pendingRound = {
    id: reviewId,
    issue_id: issueId,
    workflow_id: "custom",
    round_no: 1,
    status_key: "in_review",
    state: "pending",
    reviewer_id: "alice",
    submitted_by_type: "agent",
    submitted_by_id: "agent-1",
    return_to_type: "agent",
    return_to_id: "agent-1",
    step_criteria: "Verify auth changes",
    issue_criteria: "",
    delivery: "Implemented token length guard",
    source_comment_id: null,
    comment_revision: null,
    source_run_id: "run-diff-1",
    next_status_key: "done",
    back_status_key: "in_progress",
    decision_by: null,
    decision_reason: "",
    submitted_at: timestamp,
    decided_at: null,
    invalidated_at: null,
  };

  mountIssues(
    <IssueReviewPanel
      issue={issueDetail}
      statuses={statuses}
      members={[
        { userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner" },
        { userId: "bob", name: "Bob", email: "bob@example.test", avatar: "", role: "member" },
      ]}
    />,
    {
      respond: (url) => {
        if (url.pathname === "/api/workflows") {
          return Response.json({
            workflows: [{
              id: "custom",
              name: "Custom",
              description: "",
              is_default: false,
              created_by: null,
              created_at: timestamp,
              updated_at: timestamp,
              steps: [
                { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: "in_progress", back_status_key: null, effective_next_status_key: "in_progress", requires_review: false },
                { status_key: "in_progress", position: 1, handler: { type: "none", id: null }, instructions: "", next_status_key: "in_review", back_status_key: null, effective_next_status_key: "in_review", requires_review: false },
                { status_key: "in_review", position: 2, handler: { type: "member", id: "alice" }, instructions: "", next_status_key: "done", back_status_key: "in_progress", effective_next_status_key: "done", requires_review: true },
                { status_key: "done", position: 3, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null, requires_review: false },
              ],
            }],
          });
        }
        if (url.pathname === `/api/issues/${issueId}/reviews`) {
          return Response.json({ reviews: [pendingRound] });
        }
        if (url.pathname === `/api/issues/${issueId}/runs`) {
          return Response.json({ runs: [], next_cursor: null });
        }
        if (url.pathname === diffEndpoint) {
          return Response.json({
            review_id: reviewId,
            run_id: "run-diff-1",
            diff: sampleDiff,
            line_comments: [
              {
                id: "lc-1",
                issue_id: issueId,
                review_id: reviewId,
                run_id: "run-diff-1",
                file_path: "src/auth.ts",
                line_side: "new",
                line_number: 11,
                body: "Check null bytes.",
                author_type: "member",
                author_id: "alice",
                author_name: "Alice",
                created_at: timestamp,
              },
              {
                id: "lc-2",
                issue_id: issueId,
                review_id: reviewId,
                run_id: "run-diff-1",
                file_path: "README.md",
                line_side: "new",
                line_number: 2,
                body: "Mention minimum length in docs.",
                author_type: "member",
                author_id: "alice",
                author_name: "Alice",
                created_at: timestamp,
              },
            ],
          });
        }
      },
    },
  );

  expect(await screen.findByRole("region", { name: t("reviewDiffTitle") })).toBeTruthy();
  const returnButton = await screen.findByRole("button", {
    name: t("reviewReturnWithComments", { count: 2 }),
  }) as HTMLButtonElement;
  expect(returnButton).toBeTruthy();
  // Returning with inline line comments must be enabled even when the general reason field is empty.
  expect(returnButton.disabled).toBe(false);
});

test("ReviewDiffPanel hides inline comment controls when the review is no longer pending", async () => {
  mountIssues(
    <ReviewDiffPanel
      issueId={issueId}
      reviewId={reviewId}
      canComment
      isPendingReview={false}
      currentUserId="alice"
      canAdmin
    />,
    {
      respond: (url) => {
        if (url.pathname === diffEndpoint) {
          return Response.json({
            review_id: reviewId,
            run_id: "run-diff-1",
            diff: sampleDiff,
            line_comments: [
              {
                id: "lc-closed",
                issue_id: issueId,
                review_id: reviewId,
                run_id: "run-diff-1",
                file_path: "src/auth.ts",
                line_side: "new",
                line_number: 11,
                body: "Historical review note",
                author_type: "member",
                author_id: "alice",
                author_name: "Alice",
                created_at: timestamp,
              },
            ],
          });
        }
      },
    },
  );

  const region = within(await screen.findByRole("region", { name: t("reviewDiffTitle") }));
  expect(region.getByText("Historical review note")).toBeTruthy();
  expect(region.queryByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 12 }) })).toBeNull();
  expect(region.queryByRole("button", { name: t("reviewDiffCommentDeleteNamed", { line: 11 }) })).toBeNull();
});

test("local delivery shows the machine name in the merge hint and says when the machine no longer exists", async () => {
  const rawMachineId = "6f8c2b10-9a4e-4d12-8b3a-1f2e3d4c5b6a";
  const { unmount } = mountIssues(<ReviewDiffPanel issueId={issueId} reviewId={reviewId} showLocalMerge canComment={false}
    isPendingReview={false} currentUserId="alice" canAdmin />, {
    respond: url => {
      if (url.pathname === "/api/runtimes") {
        return Response.json({
          runtimes: [{
            id: "rt-1",
            workspace_id: "ws-1",
            owner_user_id: "alice",
            machine_id: rawMachineId,
            machine_name: "Mac Studio",
            cli_kind: "claude",
            cli_version: "1.0.0",
            max_concurrency: 2,
            capabilities: { local_worktree: true, docker_sandbox: false },
            boot_id: "00000000-0000-0000-0000-000000000001",
            generation: 1,
            last_heartbeat_at: timestamp,
            created_at: timestamp,
            updated_at: timestamp,
            online: true,
          }],
        });
      }
      if (url.pathname === diffEndpoint) {
        return Response.json({
          review_id: reviewId, run_id: sampleDiff.run_id, line_comments: [],
          diff: { ...sampleDiff, cumulative: true, machine_id: rawMachineId, directory: "/work/repo", target_branch: "main" },
        });
      }
    },
  });
  expect(await screen.findByText("git merge --no-ff feat/auth-hardening")).toBeTruthy();
  expect(await screen.findByText(/Mac Studio.*\/work\/repo.*main/u)).toBeTruthy();
  expect(screen.queryByText(new RegExp(rawMachineId, "u"))).toBeNull();
  unmount();

  const deletedMachineId = "deadbeef-1234-5678-9abc-def012345678";
  mountIssues(<ReviewDiffPanel issueId={issueId} reviewId={reviewId} showLocalMerge canComment={false}
    isPendingReview={false} currentUserId="alice" canAdmin />, {
    respond: url => url.pathname === diffEndpoint ? Response.json({
      review_id: reviewId, run_id: sampleDiff.run_id, line_comments: [],
      diff: { ...sampleDiff, cumulative: true, machine_id: deletedMachineId, directory: "/work/repo", target_branch: "main" },
    }) : undefined,
  });
  expect(await screen.findByText("git merge --no-ff feat/auth-hardening")).toBeTruthy();
  expect(await screen.findByText(/所在机器已不存在.*\/work\/repo.*main/u)).toBeTruthy();
  expect(screen.queryByText(new RegExp(deletedMachineId, "u"))).toBeNull();
});

test("runtime lookup failure keeps the merge destination without claiming deletion", async () => {
  mountIssues(<ReviewDiffPanel issueId={issueId} reviewId={reviewId} showLocalMerge canComment={false}
    isPendingReview={false} currentUserId="alice" canAdmin />, {
    respond: url => {
      if (url.pathname === "/api/runtimes") return new Response(null, { status: 503 });
      if (url.pathname === diffEndpoint) return Response.json({ review_id: reviewId, run_id: sampleDiff.run_id, line_comments: [],
        diff: { ...sampleDiff, cumulative: true, machine_id: "unknown", directory: "/work/repo", target_branch: "main" } });
    },
  });
  expect(await screen.findByText(/\/work\/repo.*main/u)).toBeTruthy();
  expect(screen.queryByText(/所在机器已不存在/u)).toBeNull();
});

test.each(["done", "in_progress"])("IssueReviewPanel checks the approved destination before showing merge in %s", async (statusKey) => {
  const statuses: Status[] = [
    { key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#94a3b8" },
    { key: "in_progress", name: "In Progress", category: "started", position: 1, isBuiltin: true, color: "#3b82f6" },
    { key: "in_review", name: "In Review", category: "started", position: 2, isBuiltin: true, color: "#f59e0b" },
    { key: "done", name: "Done", category: "done", position: 3, isBuiltin: true, color: "#10b981" },
  ];
  const approvedIssue = IssueDetailSchema.parse({
    id: issueId,
    number: 42,
    identifier: "ACM-42",
    title: "Deliver squad work",
    description: "",
    status_key: statusKey,
    priority: "high",
    assignee: { type: "member", id: "alice" },
    creator: { type: "member", id: "alice" },
    project_id: "atlas",
    parent_id: null,
    start_date: null,
    due_date: null,
    position: 0,
    revision: 2,
    created_at: timestamp,
    updated_at: timestamp,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    attachments: [],
  });
  const approvedRound = {
    id: reviewId,
    issue_id: issueId,
    automatic: true,
    workflow_id: "default",
    round_no: 1,
    status_key: "in_review",
    state: "approved",
    reviewer_id: "alice",
    submitted_by_type: "agent",
    submitted_by_id: "agent-1",
    return_to_type: "squad",
    return_to_id: "squad-1",
    step_criteria: "",
    issue_criteria: "",
    delivery: "Squad finished implementation.",
    source_comment_id: null,
    comment_revision: null,
    source_run_id: "run-diff-1",
    next_status_key: "done",
    back_status_key: "in_progress",
    decision_by: "alice",
    decision_reason: "",
    submitted_at: timestamp,
    decided_at: timestamp,
    invalidated_at: null,
  };

  let historyFailed = false;
  const { client } = mountIssues(
    <IssueReviewPanel
      issue={approvedIssue}
      statuses={statuses}
      members={[{ userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner" }]}
    />,
    {
      defaultKeys: ["todo", "in_progress", "in_review", "done"],
      respond: (url) => {
        if (url.pathname === `/api/issues/${issueId}/reviews`) {
          return historyFailed ? new Response(null, { status: 503 }) : Response.json({ reviews: [approvedRound] });
        }
        if (url.pathname === `/api/issues/${issueId}/pull-requests`) {
          return Response.json({ pull_requests: [] });
        }
        if (url.pathname === "/api/projects/atlas/resources") {
          return Response.json({ resources: [] });
        }
        if (url.pathname === `/api/issues/${issueId}/runs`) {
          return Response.json({ runs: [], next_cursor: null });
        }
        if (url.pathname === diffEndpoint) {
          return Response.json({
            review_id: reviewId,
            run_id: "run-diff-1",
            line_comments: [],
            diff: {
              ...sampleDiff,
              branch_name: "baton/acm-42",
              cumulative: true,
              machine_id: "test-machine",
              directory: "/work/repo",
              target_branch: "main",
            },
          });
        }
      },
    },
  );

  const panel = await screen.findByRole("region", { name: t("reviewTitle") });
  await waitFor(() => expect(panel.querySelector("details")).toBeTruthy());
  if (statusKey === "in_progress") {
    await client.refetchQueries();
    expect(within(panel).queryByText("git merge --no-ff baton/acm-42")).toBeNull();
    return;
  }
  const copyButton = await within(panel).findByRole("button", { name: t("deliveryCopyMerge") });
  expect(copyButton).toBeTruthy();
  const mergeCode = within(panel).getByText("git merge --no-ff baton/acm-42");
  expect(mergeCode.closest("details")).toBeNull();
  const details = panel.querySelector("details");
  expect(details?.open).toBe(false);
  historyFailed = true;
  await client.refetchQueries();
  await waitFor(() => expect(within(panel).queryByText("git merge --no-ff baton/acm-42")).toBeNull());
});

test("IssueReviewPanel never shows the merge command on a returned round", async () => {
  const statuses: Status[] = [
    { key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#94a3b8" },
    { key: "in_progress", name: "In Progress", category: "started", position: 1, isBuiltin: true, color: "#3b82f6" },
    { key: "in_review", name: "In Review", category: "started", position: 2, isBuiltin: true, color: "#f59e0b" },
    { key: "done", name: "Done", category: "done", position: 3, isBuiltin: true, color: "#10b981" },
  ];
  const returnedIssue = IssueDetailSchema.parse({
    id: issueId,
    number: 42,
    identifier: "ACM-42",
    title: "Rework squad delivery",
    description: "",
    status_key: "in_progress",
    priority: "high",
    assignee: { type: "squad", id: "squad-1" },
    creator: { type: "member", id: "alice" },
    project_id: "atlas",
    parent_id: null,
    start_date: null,
    due_date: null,
    position: 0,
    revision: 2,
    created_at: timestamp,
    updated_at: timestamp,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    attachments: [],
  });
  const returnedRound = {
    id: "rev-returned-1",
    issue_id: issueId,
    automatic: true,
    workflow_id: "default",
    round_no: 1,
    status_key: "in_review",
    state: "returned",
    reviewer_id: "alice",
    submitted_by_type: "agent",
    submitted_by_id: "agent-1",
    return_to_type: "squad",
    return_to_id: "squad-1",
    step_criteria: "",
    issue_criteria: "",
    delivery: "Initial squad delivery.",
    source_comment_id: null,
    comment_revision: null,
    source_run_id: "run-diff-1",
    next_status_key: "done",
    back_status_key: "in_progress",
    decision_by: "alice",
    decision_reason: "Needs edge-case fix",
    submitted_at: timestamp,
    decided_at: timestamp,
    invalidated_at: null,
  };

  mountIssues(
    <IssueReviewPanel
      issue={returnedIssue}
      statuses={statuses}
      members={[{ userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner" }]}
    />,
    {
      defaultKeys: ["todo", "in_progress", "in_review", "done"],
      respond: (url) => {
        if (url.pathname === `/api/issues/${issueId}/reviews`) {
          return Response.json({ reviews: [returnedRound] });
        }
        if (url.pathname === `/api/issues/${issueId}/pull-requests`) {
          return Response.json({ pull_requests: [] });
        }
        if (url.pathname === "/api/projects/atlas/resources") {
          return Response.json({ resources: [] });
        }
        if (url.pathname === `/api/issues/${issueId}/runs`) {
          return Response.json({ runs: [], next_cursor: null });
        }
        if (url.pathname === `/api/issues/${issueId}/reviews/rev-returned-1/diff`) {
          return Response.json({
            review_id: "rev-returned-1",
            run_id: "run-diff-1",
            line_comments: [],
            diff: {
              ...sampleDiff,
              branch_name: "baton/acm-42",
              cumulative: true,
              machine_id: "test-machine",
              directory: "/work/repo",
              target_branch: "main",
            },
          });
        }
      },
    },
  );

  const panel = await screen.findByRole("region", { name: t("reviewTitle") });
  const details = panel.querySelector("details")!;
  details.open = true;
  expect(await within(panel).findByRole("region", { name: t("reviewDiffTitle") })).toBeTruthy();
  expect(within(panel).queryByText("git merge --no-ff baton/acm-42")).toBeNull();
  expect(within(panel).queryByRole("button", { name: t("deliveryCopyMerge") })).toBeNull();
});

test("IssueReviewPanel shows the return reason as written and renders line comments in Chinese UI", async () => {
  const statuses: Status[] = [
    { key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#94a3b8" },
    { key: "in_progress", name: "In Progress", category: "started", position: 1, isBuiltin: true, color: "#3b82f6" },
    { key: "in_review", name: "In Review", category: "started", position: 2, isBuiltin: true, color: "#f59e0b" },
    { key: "done", name: "Done", category: "done", position: 3, isBuiltin: true, color: "#10b981" },
  ];
  const round2Issue = IssueDetailSchema.parse({
    id: issueId,
    number: 42,
    identifier: "ACM-42",
    title: "Harden auth verification",
    description: "",
    status_key: "in_review",
    priority: "high",
    assignee: { type: "member", id: "alice" },
    creator: { type: "member", id: "alice" },
    project_id: "atlas",
    parent_id: null,
    start_date: null,
    due_date: null,
    position: 0,
    revision: 3,
    created_at: timestamp,
    updated_at: timestamp,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    attachments: [],
  });
  const round2Pending = {
    id: "rev-round-2",
    issue_id: issueId,
    automatic: true,
    workflow_id: "default",
    round_no: 2,
    status_key: "in_review",
    state: "pending",
    reviewer_id: "alice",
    submitted_by_type: "agent",
    submitted_by_id: "agent-1",
    return_to_type: "squad",
    return_to_id: "squad-1",
    step_criteria: "",
    issue_criteria: "",
    delivery: "Updated token validation.",
    source_comment_id: null,
    comment_revision: null,
    source_run_id: "run-diff-2",
    next_status_key: "done",
    back_status_key: "in_progress",
    decision_by: null,
    decision_reason: "",
    line_comments: [],
    submitted_at: timestamp,
    decided_at: null,
    invalidated_at: null,
  };
  const round1Returned = {
    id: "rev-round-1",
    issue_id: issueId,
    automatic: true,
    workflow_id: "default",
    round_no: 1,
    status_key: "in_review",
    state: "returned",
    reviewer_id: "alice",
    submitted_by_type: "agent",
    submitted_by_id: "agent-1",
    return_to_type: "squad",
    return_to_id: "squad-1",
    step_criteria: "",
    issue_criteria: "",
    delivery: "Initial token validation.",
    source_comment_id: null,
    comment_revision: null,
    source_run_id: "run-diff-1",
    next_status_key: "done",
    back_status_key: "in_progress",
    decision_by: "alice",
    decision_reason: "请补齐空字符串校验。",
    line_comments: [
      {
        id: "lc-ret-1",
        issue_id: issueId,
        review_id: "rev-round-1",
        run_id: "run-diff-1",
        file_path: "src/auth.ts",
        line_side: "new",
        line_number: 11,
        end_line_number: null,
        code_snippet: "  const cleaned = token.trim();",
        body: "这里需要先过滤空白字符再判断长度。",
        author_type: "member",
        author_id: "alice",
        author_name: "Alice",
        resolved_at: null,
        created_at: timestamp,
      },
    ],
    submitted_at: timestamp,
    decided_at: timestamp,
    invalidated_at: null,
  };

  const diffRequests: string[] = [];
  mountIssues(
    <IssueReviewPanel
      issue={round2Issue}
      statuses={statuses}
      members={[{ userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner" }]}
    />,
    {
      defaultKeys: ["todo", "in_progress", "in_review", "done"],
      respond: (url) => {
        if (url.pathname === `/api/issues/${issueId}/reviews`) {
          return Response.json({ reviews: [round2Pending, { ...round1Returned, line_comments: undefined },
            { ...round1Returned, line_comments: undefined, id: "rev-older", round_no: 0 }] });
        }
        if (url.pathname === `/api/issues/${issueId}/pull-requests`) {
          return Response.json({ pull_requests: [] });
        }
        if (url.pathname === "/api/projects/atlas/resources") {
          return Response.json({ resources: [] });
        }
        if (url.pathname === `/api/issues/${issueId}/runs`) {
          return Response.json({ runs: [], next_cursor: null });
        }
        if (url.pathname.endsWith("/diff")) diffRequests.push(url.pathname);
        if (url.pathname.endsWith("/rev-round-1/diff")) {
          return Response.json({ review_id: "rev-round-1", run_id: "run-diff-1", diff: null, line_comments: round1Returned.line_comments });
        }
        if (url.pathname.endsWith("/diff")) {
          return Response.json({ review_id: "rev-round-2", run_id: "run-diff-2", diff: null, line_comments: [] });
        }
      },
    },
  );

  const panel = await screen.findByRole("region", { name: t("reviewTitle") });
  expect(await within(panel).findAllByText("请补齐空字符串校验。")).not.toHaveLength(0);
  const expectedAnchor = t("reviewDiffCommentAnchor", { file: "src/auth.ts", line: 11 });
  expect(await within(panel).findAllByText(expectedAnchor)).toHaveLength(1);
  expect(diffRequests.some(path => path.endsWith("/rev-older/diff"))).toBe(false);
  panel.querySelector("details")!.open = true;
  await waitFor(() => expect(within(panel).getAllByText(expectedAnchor)).toHaveLength(2));
  expect(within(panel).getAllByText("这里需要先过滤空白字符再判断长度。").length).toBeGreaterThanOrEqual(2);
  expect(within(panel).queryByText(/Inline Code Review Comments/u)).toBeNull();
});

test("ReviewDiffPanel keeps a draft opened on another line while an earlier comment is still saving", async () => {
  let releaseCreate: (() => void) | undefined;
  mountIssues(
    <ReviewDiffPanel issueId={issueId} reviewId={reviewId} canComment isPendingReview currentUserId="alice" canAdmin={false} />,
    {
      respond: (url, method) => {
        if (url.pathname === diffEndpoint && method === "GET") {
          return Response.json({ review_id: reviewId, run_id: "run-diff-1", diff: sampleDiff, line_comments: [] });
        }
        if (url.pathname === commentsEndpoint && method === "POST") {
          return new Promise<Response>(resolve => {
            releaseCreate = () => resolve(Response.json({ line_comment: {
              id: "lc-first", issue_id: issueId, review_id: reviewId, run_id: "run-diff-1",
              file_path: "src/auth.ts", line_side: "new", line_number: 12, end_line_number: null,
              code_snippet: "", body: "First note.", author_type: "member", author_id: "alice",
              author_name: "Alice", resolved_at: null, created_at: timestamp,
            } }, { status: 201 }));
          });
        }
      },
    },
  );

  const region = within(await screen.findByRole("region", { name: t("reviewDiffTitle") }));
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 12 }) }));
  fireEvent.change(region.getByLabelText(t("reviewDiffCommentLabel")), { target: { value: "First note." } });
  fireEvent.click(region.getByRole("button", { name: t("reviewDiffCommentSubmit") }));
  await waitFor(() => expect(releaseCreate).toBeDefined());

  fireEvent.click(region.getByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 13 }) }));
  fireEvent.change(region.getByLabelText(t("reviewDiffCommentLabel")), { target: { value: "Second note." } });
  releaseCreate!();

  await waitFor(() => expect(region.getByRole("button", { name: t("reviewDiffCommentSubmit") })).toHaveProperty("disabled", false));
  expect(region.getByLabelText(t("reviewDiffCommentLabel"))).toHaveProperty("value", "Second note.");
});
