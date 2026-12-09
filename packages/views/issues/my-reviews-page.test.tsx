import { createApiClient, paths } from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { issue } from "./issue-test-support";
import { MyReviewsPage } from "./my-reviews-page";

const time = "2026-11-30T10:30:00Z";

function mountMyReviews(respond: (path: string) => Response | undefined, embedded = false) {
  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    const url = new URL(String(input));
    const custom = respond(url.pathname);
    if (custom) return custom;
    if (url.pathname === "/api/statuses") {
      return Response.json({
        statuses: [
          { key: "qa_gate", name: "QA 验收", category: "started", position: 1, color: "#f59e0b", is_builtin: false },
        ],
      });
    }
    if (url.pathname === "/api/members") {
      return Response.json({
        members: [
          { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
          { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" },
        ],
      });
    }
    if (url.pathname === "/api/agents") return Response.json({ agents: [] });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><MyReviewsPage embedded={embedded} /></WorkspaceGuard></AuthGuard>,
    { api, cachedMe: me, navigation: { pathname: paths.myReviews(workspace.slug) } },
  );
}

test("MyReviewsPage renders triage workbench cards with pending count, localized status, round, submitter, assignee, delivery snippet, and wait time", async () => {
  mountMyReviews((path) => {
    if (path === "/api/reviews/mine") {
      return Response.json({
        reviews: [{
          id: "rev-1",
          issue_id: "iss-42",
          identifier: "ACM-42",
          title: "Verify payment webhook retry",
          round_no: 2,
        }],
      });
    }
    if (path === "/api/issues/iss-42/reviews") {
      return Response.json({
        reviews: [{
          id: "rev-1",
          issue_id: "iss-42",
          workflow_id: "wf-1",
          round_no: 2,
          status_key: "qa_gate",
          state: "pending",
          reviewer_id: "alice",
          submitted_by_type: "member",
          submitted_by_id: "bob",
          return_to_type: "member",
          return_to_id: "bob",
          step_criteria: "",
          issue_criteria: "",
          delivery: "Implemented exponential backoff and verified all integration tests.",
          source_comment_id: null,
          comment_revision: null,
          source_run_id: null,
          next_status_key: "done",
          back_status_key: "todo",
          decision_by: null,
          decision_reason: "",
          submitted_at: time,
          decided_at: null,
          invalidated_at: null,
        }],
      });
    }
    if (path === "/api/issues/iss-42") {
      return Response.json({
        ...issue(42, "qa_gate", {
          title: "Verify payment webhook retry",
          assignee: { type: "member", id: "bob" },
        }),
        id: "iss-42",
      });
    }
  });

  expect(await screen.findByRole("heading", { level: 1, name: t("myReviews") })).toBeTruthy();
  expect(await screen.findByText(t("myReviewsPendingCount", { count: 1 }))).toBeTruthy();
  expect(screen.getByText("ACM-42")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Verify payment webhook retry" }).getAttribute("href"))
    .toBe(paths.issue(workspace.slug, "ACM-42"));
  expect(screen.getByText(t("reviewVersion", { round: 2 }))).toBeTruthy();
  expect(await screen.findByText("QA 验收")).toBeTruthy();
  expect(await screen.findByText("Implemented exponential backoff and verified all integration tests.")).toBeTruthy();
  expect(await screen.findByText(t("myReviewsSubmittedBy", { name: "Bob" }))).toBeTruthy();
  expect(await screen.findByText(t("myReviewsAssignee", { name: "Bob" }))).toBeTruthy();
  expect(screen.getByText(t("myReviewsWaitingSince"))).toBeTruthy();
});

test("MyReviewsPage renders EmptyState when there are no pending reviews", async () => {
  mountMyReviews((path) => {
    if (path === "/api/reviews/mine") return Response.json({ reviews: [] });
  });

  expect(await screen.findByText(t("myReviewsEmptyTitle"))).toBeTruthy();
  expect(screen.getByText(t("reviewEmpty"))).toBeTruthy();
});

test("embedded reviews render the same empty state without standalone page chrome", async () => {
  mountMyReviews(path => path === "/api/reviews/mine" ? Response.json({ reviews: [] }) : undefined, true);
  expect(await screen.findByText(t("myReviewsEmptyTitle"))).toBeTruthy();
  expect(screen.queryByRole("heading", { level: 1 })).toBeNull();
});

test("MyReviewsPage avoids per-issue detail fetches when /api/reviews/mine includes card fields", async () => {
  const seenPaths: string[] = [];
  mountMyReviews((path) => {
    seenPaths.push(path);
    if (path === "/api/reviews/mine") {
      return Response.json({
        reviews: [{
          id: "rev-2",
          issue_id: "iss-99",
          identifier: "ACM-99",
          title: "Single-request review card",
          round_no: 1,
          status_key: "qa_gate",
          delivery: "Bundled review summary straight from /api/reviews/mine.",
          submitted_by_type: "member",
          submitted_by_id: "bob",
          submitted_at: time,
          issue_updated_at: time,
          assignee: { type: "member", id: "bob" },
          file_count: 3,
          additions: 12,
          deletions: 4,
        }],
      });
    }
  });

  expect(await screen.findByText("QA 验收")).toBeTruthy();
  expect(screen.getByText("Bundled review summary straight from /api/reviews/mine.")).toBeTruthy();
  expect(screen.getByText(t("myReviewsAssignee", { name: "Bob" }))).toBeTruthy();
  expect(seenPaths.filter(p => p.startsWith("/api/issues/"))).toEqual([]);
});

test("MyReviewsPage opens a context menu on right-click with navigation and pin actions", async () => {
  const pinned: Array<{ item_type: string; item_id: string }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    if (url.pathname === "/api/reviews/mine") {
      return Response.json({
        reviews: [{
          id: "rev-3",
          issue_id: "iss-77",
          identifier: "ACM-77",
          title: "Right-clickable review",
          round_no: 1,
          status_key: "qa_gate",
          delivery: "Ready for sign-off.",
          submitted_by_type: "member",
          submitted_by_id: "bob",
          submitted_at: time,
          issue_updated_at: time,
          assignee: { type: "member", id: "bob" },
        }],
      });
    }
    if (url.pathname === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (url.pathname === "/api/pins" && method === "POST") {
      const payload = JSON.parse(String(init?.body)) as { item_type: string; item_id: string };
      pinned.push(payload);
      return Response.json({
        id: "pin-77",
        item_type: payload.item_type,
        item_id: payload.item_id,
        title: "Right-clickable review",
        identifier: "ACM-77",
        icon: null,
        position: 0,
        created_at: time,
      }, { status: 201 });
    }
    if (url.pathname === "/api/statuses") {
      return Response.json({
        statuses: [{ key: "qa_gate", name: "QA 验收", category: "started", position: 1, color: "#f59e0b", is_builtin: false }],
      });
    }
    if (url.pathname === "/api/members") return Response.json({ members: [{ user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" }] });
    if (url.pathname === "/api/agents") return Response.json({ agents: [] });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><MyReviewsPage /></WorkspaceGuard></AuthGuard>,
    { api, cachedMe: me, navigation: { pathname: paths.myReviews(workspace.slug) } },
  );

  const card = (await screen.findByRole("link", { name: "Right-clickable review" })).closest("li")!;
  fireEvent.contextMenu(card, { clientX: 160, clientY: 140 });
  const menu = await screen.findByRole("menu", { name: t("issueContextMenu", { name: "ACM-77" }) });
  expect(within(menu).getByRole("menuitem", { name: t("myReviewsOpenIssue") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("issueActionCopyLink") })).toBeTruthy();
  const pinItem = within(menu).getByRole("menuitem", { name: t("issueActionPinToSidebar") });
  await vi.waitFor(() => expect(pinItem.hasAttribute("disabled")).toBe(false));
  fireEvent.click(pinItem);
  await vi.waitFor(() => expect(pinned).toEqual([{ item_type: "issue", item_id: "iss-77" }]));
});
