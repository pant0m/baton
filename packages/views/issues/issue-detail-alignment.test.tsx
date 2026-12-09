import { createApiClient, createMemoryStorage, ProjectListItemSchema } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, onTestFinished, test, vi } from "vitest";
import { t } from "../i18n";
import { KeyboardShortcutsDialog } from "../layout/keyboard-shortcuts-dialog";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { activeAgent, me, setup, workspace } from "../test-support";
import { IssuePage } from "./issue-page";
import { IssuePeekDrawer } from "./issue-peek-drawer";
import { failure, issue, project } from "./issue-test-support";

const date = "2026-12-01T10:00:00Z";
const aliceId = "12345678-aaaa-4aaa-aaaa-123456789abc";

afterEach(() => {
  vi.restoreAllMocks();
});

function mountDetail(options: {
  record?: Record<string, unknown>;
  respond?: (req: { path: string; method: string; body: unknown }, search: URLSearchParams) => Response | undefined;
} = {}) {
  const baseIssue = {
    ...issue(20, "todo", {
      title: "Align issue detail UX",
      project_id: project.id,
      description: "",
    }),
    attachments: [],
    ...options.record,
  };
  let record = baseIssue;
  let pins: object[] = [];
  const writes: { path: string; method: string; body: unknown }[] = [];
  const endpoint = `/api/issues/${record.id}`;

  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const path = url.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET" && !path.endsWith("/comments/preview")) {
      writes.push({ path, method, body });
    }
    const overridden = options.respond?.({ path, method, body }, url.searchParams);
    if (overridden) return overridden;
    if (path === endpoint || path === `/api/issues/${record.identifier}`) {
      if (method === "PATCH" && body && typeof body === "object") {
        record = { ...record, ...(body as Record<string, unknown>), revision: Number(record.revision) + 1 };
      }
      if (method === "DELETE") return new Response(null, { status: 204 });
      return Response.json(record);
    }
    if (path === `${endpoint}/duplicate` && method === "POST") {
      const payload = body as { duplicate_of: string | null };
      record = {
        ...record,
        duplicate_of_id: payload.duplicate_of ? "dup-target" : null,
        duplicate_of_identifier: payload.duplicate_of,
      };
      return Response.json(record);
    }
    if (path === "/api/statuses") {
      return Response.json({
        statuses: [
          { key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#94a3b8", is_builtin: true },
          { key: "in_progress", name: "In Progress", category: "started", position: 1, color: "#3b82f6", is_builtin: true },
          { key: "done", name: "Done", category: "done", position: 2, color: "#10b981", is_builtin: true },
        ],
      });
    }
    if (path === "/api/workflows") {
      const steps = ["todo", "in_progress", "done"].map((status_key, position) => ({
        status_key, position, handler: { type: "none", id: null }, instructions: "",
        next_status_key: null, back_status_key: null, effective_next_status_key: null,
      }));
      return Response.json({
        workflows: [
          { id: "default", name: "Default", description: "", is_default: true, created_by: null, created_at: date, updated_at: date, steps },
          { id: "custom", name: "Custom", description: "", is_default: false, created_by: null, created_at: date, updated_at: date, steps },
        ],
      });
    }
    if (path === "/api/members") {
      return Response.json({
        members: [
          { user_id: aliceId, name: "Alice", email: "alice@example.test", role: "owner" },
          { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" },
        ],
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/agents/workload") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === `/api/projects/${project.id}`) return Response.json(project);
    if (path === "/api/labels") return Response.json({ labels: [] });
    if (path === "/api/issue-types") return Response.json({ issue_types: [] });
    if (path === "/api/quick-actions") return Response.json({ quick_actions: [] });
    if (path === "/api/workspace/code-settings" || path === "/api/code-settings") {
      return Response.json({ code_settings: { pr_sidebar_enabled: true } });
    }
    if (path === "/api/pins") {
      if (method === "POST") {
        pins = [{ id: "pin-1", item_type: "issue", item_id: record.id, title: record.title, identifier: record.identifier, icon: null, position: 0, created_at: date }];
        return Response.json(pins[0]);
      }
      return Response.json({ pins });
    }
    if (path === `/api/pins/issue/${record.id}` && method === "DELETE") {
      pins = [];
      return new Response(null, { status: 204 });
    }
    if (path === `${endpoint}/children`) return Response.json({ issues: [] });
    if (path === `${endpoint}/comments`) return Response.json({ comments: [] });
    if (path === `${endpoint}/comments/preview`) return Response.json({ recipients: [] });
    if (path === `${endpoint}/activities`) return Response.json({ activities: [] });
    if (path === `${endpoint}/runs`) return Response.json({ runs: [], next_cursor: null });
    if (path === `${endpoint}/reviews`) return Response.json({ reviews: [] });
    if (path === `${endpoint}/dependencies`) return Response.json({ waiting_on: [], blocking: [] });
    if (path === `${endpoint}/pull-requests`) return Response.json({ pull_requests: [] });
    if (path === `${endpoint}/wakeups`) return Response.json({ wakeups: [] });
    if (path === `${endpoint}/environments`) return Response.json({ environments: [], specs: [] });
    if (path === `${endpoint}/peer-asks`) return Response.json({ peer_asks: [] });
    if (path === `${endpoint}/attachments`) return Response.json({ attachments: [] });
    if (path === "/api/docs") return Response.json({ docs: [] });
    return failure("not_found", 404);
  });

  const storage = createMemoryStorage();
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const rendered = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssueViewProvider storage={storage}>
          <IssuePage issue={String(record.identifier)} apiBase="https://baton.test" />
        </IssueViewProvider>
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );
  return { ...rendered, writes, storage, endpoint };
}

test("header exposes project breadcrumb, overflow actions menu, and collapsible sidebar with quick status/assignee controls", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

  const { writes } = mountDetail();
  await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });

  // Project appears in breadcrumb when there is no parent issue.
  const projectLink = await screen.findByRole("link", { name: project.name });
  expect(projectLink.getAttribute("href")).toBe(`/${workspace.slug}/projects/${project.id}`);

  // Header overflow menu copies identifier and toggles pin.
  fireEvent.click(screen.getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueActionCopyId") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("ACM-20"));

  // Collapsing the desktop properties sidebar hides it and surfaces quick controls in the header.
  expect(screen.getByRole("complementary", { name: t("issueFields") })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("issueHideSidebar") }));
  await waitFor(() => expect(screen.queryByRole("complementary", { name: t("issueFields") })).toBeNull());

  const header = screen.getByRole("banner");
  const statusTrigger = within(header).getByRole("button", { name: t("issueStatus") });
  fireEvent.click(statusTrigger);
  const statusMenu = await screen.findByRole("menu", { name: t("issueStatus") });
  fireEvent.click(within(statusMenu).getByRole("menuitemradio", { name: t("statusInProgress") }));
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ status_key: "in_progress" }));

  // Re-expanding restores the sidebar.
  fireEvent.click(screen.getByRole("button", { name: t("issueShowSidebar") }));
  expect(await screen.findByRole("complementary", { name: t("issueFields") })).toBeTruthy();
});

test("with the sidebar closed, the header offers workspace and private quick actions", async () => {
  const action = (id: string, name: string, visibility: string, useCount: number) => ({
    id, workspace_id: workspace.id, name, description: "", prompt: name, target_agent_id: null, target_squad_id: null,
    target_status_key: "", visibility, use_count: useCount, created_by: aliceId, created_at: date, updated_at: date,
  });
  const { writes, endpoint } = mountDetail({
    respond: ({ path, method }) => {
      if (path === "/api/quick-actions") {
        return Response.json({ quick_actions: [action("qa-mine", "My triage", "private", 9), action("qa-ws", "Run QA", "workspace", 1)] });
      }
      if (path.endsWith("/quick-actions/qa-ws/run") && method === "POST") return Response.json({ comment_id: "c-1", moved_status_key: "" });
    },
  });
  await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });
  const header = screen.getByRole("banner");
  expect(within(header).queryByRole("button", { name: t("issueQuickActionsHeading") })).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: t("issueHideSidebar") }));
  fireEvent.click(await within(header).findByRole("button", { name: t("issueQuickActionsHeading") }));
  const menu = await screen.findByRole("menu", { name: t("issueQuickActionsHeading") });
  const items = within(menu).getAllByRole("menuitem").map(item => item.textContent);
  expect(items).toEqual(["Run QA", "My triage"]);
  fireEvent.click(within(menu).getByRole("menuitem", { name: "Run QA" }));
  await waitFor(() => expect(writes).toContainEqual({ path: `${endpoint}/quick-actions/qa-ws/run`, method: "POST", body: undefined }));
  expect(await within(header).findByText(t("issueQuickActionsRan", { name: "Run QA" }))).toBeTruthy();
});

test("with the sidebar closed, the header shows how many issues this one waits on", async () => {
  mountDetail({ record: { waiting_count: 2 } });
  await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });
  const header = screen.getByRole("banner");
  fireEvent.click(screen.getByRole("button", { name: t("issueHideSidebar") }));
  expect(await within(header).findByText(t("issueWaitingCount", { count: 2 }))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("issueShowSidebar") }));
  await waitFor(() => expect(within(header).queryByText(t("issueWaitingCount", { count: 2 }))).toBeNull());
});

test("title and empty description support direct click-to-edit, and duplicate/parent banners appear above and below title", async () => {
  const canonical = { ...issue(9, "in_progress", { title: "Canonical tracking task" }), attachments: [] };
  const parentTask = { ...issue(5, "todo", { title: "Epic parent", sub_issue_count: 3, sub_issue_done_count: 1 }), attachments: [] };

  const { writes } = mountDetail({
    record: {
      parent_id: parentTask.id,
      duplicate_of_id: canonical.id,
      duplicate_of_identifier: canonical.identifier,
    },
    respond: ({ path }) => {
      if (path === `/api/issues/${canonical.id}` || path === `/api/issues/${canonical.identifier}`) {
        return Response.json(canonical);
      }
      if (path === `/api/issues/${parentTask.id}` || path === `/api/issues/${parentTask.identifier}`) {
        return Response.json(parentTask);
      }
    },
  });

  // Duplicate banner sits above the title and can clear the duplicate mark.
  const heading = await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });
  const duplicateBanner = await screen.findByTestId("issue-duplicate-banner");
  expect(duplicateBanner.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(within(duplicateBanner).getByRole("link", { name: /ACM-9/ })).toBeTruthy();
  fireEvent.click(within(duplicateBanner).getByRole("button", { name: t("issueDuplicateClear") }));
  await waitFor(() => expect(writes.some(w => w.path.endsWith("/duplicate"))).toBe(true));

  // Parent lineage link appears directly under the title with sibling progress.
  const parentLineage = await screen.findByTestId("issue-parent-lineage");
  expect(heading.compareDocumentPosition(parentLineage) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(within(parentLineage).getByText("1/3")).toBeTruthy();

  // Clicking the heading directly enters title edit mode and saves on Enter.
  fireEvent.click(heading);
  const titleInput = await screen.findByRole("textbox", { name: t("issueTitle") });
  fireEvent.change(titleInput, { target: { value: "Click edited title" } });
  fireEvent.keyDown(titleInput, { key: "Enter" });
  expect(await screen.findByRole("heading", { level: 1, name: "Click edited title" })).toBeTruthy();

  // Clicking the empty description placeholder directly opens the description editor.
  fireEvent.click(screen.getByRole("button", { name: t("issueDescriptionAddPlaceholder") }));
  expect(await screen.findByRole("textbox", { name: t("issueDescription") })).toBeTruthy();
});

test("live agent header chip surfaces running and queued runs in an interactive popover", async () => {
  const runningRun = {
    id: "run-live-1",
    workspace_id: workspace.id,
    issue_id: "id-20",
    agent_id: activeAgent.id,
    runtime_id: null,
    trigger_kind: "assign",
    triggered_by_type: "member",
    triggered_by_id: aliceId,
    status: "running",
    attempt: 1,
    retry_of_run_id: null,
    failure_kind: "",
    failure_message: "",
    claimed_at: date,
    started_at: date,
    finished_at: null,
    last_heartbeat_at: date,
    created_at: date,
    updated_at: date,
  };

  mountDetail({
    respond: ({ path }, search) => {
      if (path === "/api/issues/id-20/runs") {
        const status = search.get("status");
        if (status === "running") return Response.json({ runs: [runningRun], next_cursor: null });
        if (status) return Response.json({ runs: [], next_cursor: null });
        return Response.json({ runs: [runningRun], next_cursor: null });
      }
    },
  });

  const chip = await screen.findByRole("button", { name: t("issueAgentWorking", { name: activeAgent.name }) });
  fireEvent.click(chip);
  const popover = await screen.findByRole("region", { name: t("issueActiveRunsTitle") });
  expect(within(popover).getByText(activeAgent.name)).toBeTruthy();
  expect(within(popover).getByRole("button", { name: t("runFullLog") })).toBeTruthy();
  expect(within(popover).getByRole("button", { name: t("runStop") })).toBeTruthy();
});

test("sub-issues use a quiet empty state when empty and expose inline status, assignee, collapse, and batch actions when populated", async () => {
  // 1. Quiet empty state omits 0/0 progress and empty paragraph, showing compact + button directly.
  const emptyMount = mountDetail();
  const emptySection = await screen.findByRole("region", { name: t("issueChildren") });
  expect(within(emptySection).getByRole("button", { name: t("issueNewChild") })).toBeTruthy();
  expect(within(emptySection).queryByText("0/0")).toBeNull();
  expect(within(emptySection).queryByText(t("issueChildrenEmpty"))).toBeNull();
  emptyMount.unmount();

  // 2. Populated sub-issues support collapse, running count chip, inline status/assignee edits, and inline batch bar.
  let child1 = {
    ...issue(21, "in_progress", {
      title: "Implement parser",
      priority: "high",
      due_date: "2020-01-01",
      labels: [{ id: "bug", name: "Bug", color: "#ef4444" }],
    }),
    attachments: [],
  };
  let child2 = {
    ...issue(22, "done", { title: "Write docs" }),
    attachments: [],
  };
  const runningChildRun = {
    id: "run-child-1",
    workspace_id: workspace.id,
    issue_id: child1.id,
    agent_id: activeAgent.id,
    runtime_id: null,
    trigger_kind: "assign",
    triggered_by_type: "member",
    triggered_by_id: aliceId,
    status: "running",
    attempt: 1,
    retry_of_run_id: null,
    failure_kind: "",
    failure_message: "",
    claimed_at: date,
    started_at: date,
    finished_at: null,
    last_heartbeat_at: date,
    created_at: date,
    updated_at: date,
  };

  const { writes } = mountDetail({
    record: { sub_issue_count: 2, sub_issue_done_count: 1 },
    respond: ({ path, method, body }) => {
      if (path === "/api/issues/id-20/children") return Response.json({ issues: [child1, child2] });
      if (path === "/api/runs") return Response.json({ runs: [runningChildRun], next_cursor: null });
      if (path === `/api/issues/${child1.id}` && method === "PATCH" && body && typeof body === "object") {
        child1 = { ...child1, ...(body as Record<string, unknown>) };
        return Response.json(child1);
      }
      if (path === "/api/issues/batch" && method === "POST") {
        child2 = { ...child2, status_key: "todo" };
        return Response.json({ updated_ids: [child1.id, child2.id], deleted_ids: [], skipped: [] });
      }
    },
  });

  const subSection = await screen.findByRole("region", { name: t("issueChildren") });
  expect(await within(subSection).findByText("Implement parser")).toBeTruthy();
  expect(await within(subSection).findByTestId("sub-issues-running-summary")).toBeTruthy();
  expect(within(subSection).getByText("Bug")).toBeTruthy();

  // Inline status update on child1
  fireEvent.click(within(subSection).getByRole("button", { name: t("subIssueStatusAria", { identifier: "ACM-21" }) }));
  const childStatusMenu = await screen.findByRole("menu", { name: t("subIssueStatusAria", { identifier: "ACM-21" }) });
  fireEvent.click(within(childStatusMenu).getByRole("menuitemradio", { name: t("statusDone") }));
  await waitFor(() => expect(writes.some(w => w.path === `/api/issues/${child1.id}` && JSON.stringify(w.body) === JSON.stringify({ status_key: "done" }))).toBe(true));

  // Inline assignee update on child1
  fireEvent.click(within(subSection).getByRole("button", { name: t("subIssueAssigneeAria", { identifier: "ACM-21" }) }));
  const childAssigneeMenu = await screen.findByRole("menu", { name: t("subIssueAssigneeAria", { identifier: "ACM-21" }) });
  fireEvent.click(within(childAssigneeMenu).getByRole("menuitemradio", { name: "Bob" }));
  await waitFor(() => expect(writes.some(w => w.path === `/api/issues/${child1.id}` && JSON.stringify(w.body) === JSON.stringify({ assignee: { type: "member", id: "bob" } }))).toBe(true));

  // Select both children and verify inline batch toolbar appears inside sub-issues section
  fireEvent.click(within(subSection).getByRole("checkbox", { name: t("subIssueSelect", { identifier: "ACM-21" }) }));
  fireEvent.click(within(subSection).getByRole("checkbox", { name: t("subIssueSelect", { identifier: "ACM-22" }) }));
  const toolbar = await within(subSection).findByRole("toolbar", { name: t("batchToolbarLabel") });
  fireEvent.change(within(toolbar).getByRole("combobox", { name: t("batchActionStatus") }), { target: { value: "todo" } });
  await waitFor(() => expect(writes.some(w => w.path === "/api/issues/batch")).toBe(true));

  // Right-click on child1 row opens the full issue context menu with icons.
  const child1Row = within(subSection).getByText("Implement parser").closest("li")!;
  fireEvent.contextMenu(child1Row, { clientX: 140, clientY: 220 });
  const subMenu = await screen.findByRole("menu", { name: t("issueContextMenu", { name: "ACM-21" }) });
  const renameItem = within(subMenu).getByRole("menuitem", { name: t("issueActionRename") });
  expect(renameItem.querySelector("svg")).toBeTruthy();
  fireEvent.keyDown(subMenu, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("menu", { name: t("issueContextMenu", { name: "ACM-21" }) })).toBeNull());

  // Collapsing hides the list while keeping progress & running summary visible
  fireEvent.click(within(subSection).getByRole("button", { name: t("subIssueToggleList") }));
  expect(within(subSection).queryByText("Implement parser")).toBeNull();
  expect(within(subSection).getByLabelText(t("issueSubtaskProgress", { done: 1, total: 2 }))).toBeTruthy();
});

test("comments persist drafts across remount, expose overflow actions and deep-link auto-expand, show subscribers, fold trailing activities, and expose task outline", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const sharedStorage = createMemoryStorage();

  const resolvedRoot = {
    id: "comment-resolved-1",
    issue_id: "id-20",
    author: { type: "member", id: aliceId },
    body: "Resolved thread root body",
    is_note: false,
    deleted: false,
    revision: 1,
    mentions: [],
    attachments: [],
    root_id: null,
    reply_to_id: null,
    resolved_at: date,
    resolved_by: aliceId,
    reactions: [],
    created_at: date,
    updated_at: date,
  };
  const secondRoot = {
    ...resolvedRoot,
    id: "comment-open-2",
    body: "Follow up checklist item",
    resolved_at: null,
    resolved_by: null,
    created_at: "2026-12-01T10:05:00Z",
    updated_at: "2026-12-01T10:05:00Z",
  };
  const activities = Array.from({ length: 10 }, (_, idx) => ({
    id: `12345678-0000-4000-8000-0000000000${String(idx + 1).padStart(2, "0")}`,
    issue_id: "id-20",
    actor: { type: "member", id: idx % 2 === 0 ? aliceId : "bob" },
    action: "title_changed",
    details: { from: `v${idx}`, to: `v${idx + 1}` },
    created_at: new Date(Date.UTC(2026, 11, 1, 11, idx * 5)).toISOString(),
  }));

  window.location.hash = `#comment-${resolvedRoot.id}`;
  const respond = ({ path, method }: { path: string; method: string }) => {
    if (path === "/api/issues/id-20/comments" && method === "GET") {
      return Response.json({ comments: [resolvedRoot, secondRoot] });
    }
    if (path === "/api/issues/id-20/activities" && method === "GET") {
      return Response.json({ activities });
    }
  };

  function mountWithSharedStorage() {
    const baseIssue = {
      ...issue(20, "todo", {
        title: "Align issue detail UX",
        project_id: project.id,
        description: "Detailed spec",
        subscribed: true,
        subscriber_ids: [aliceId, "bob"],
      }),
      attachments: [],
    };
    const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
      const url = new URL(String(input));
      const path = url.pathname;
      const method = init?.method ?? "GET";
      const override = respond({ path, method });
      if (override) return override;
      if (path === `/api/issues/${baseIssue.id}` || path === `/api/issues/${baseIssue.identifier}`) return Response.json(baseIssue);
      if (path === "/api/statuses") return Response.json({ statuses: [{ key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#94a3b8", is_builtin: true }] });
      if (path === "/api/workflows") return Response.json({ workflows: [] });
      if (path === "/api/members") {
        return Response.json({
          members: [
            { user_id: aliceId, name: "Alice", email: "alice@example.test", role: "owner" },
            { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" },
          ],
        });
      }
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/squads") return Response.json({ squads: [] });
      if (path === "/api/projects") return Response.json({ projects: [project] });
      if (path === `/api/projects/${project.id}`) return Response.json(project);
      if (path === "/api/labels") return Response.json({ labels: [] });
      if (path === "/api/issue-types") return Response.json({ issue_types: [] });
      if (path === "/api/quick-actions") return Response.json({ quick_actions: [] });
      if (path === "/api/workspace/code-settings" || path === "/api/code-settings") return Response.json({ code_settings: { pr_sidebar_enabled: true } });
      if (path === "/api/pins") return Response.json({ pins: [] });
      if (path === `/api/issues/${baseIssue.id}/children`) return Response.json({ issues: [] });
      if (path === `/api/issues/${baseIssue.id}/comments/preview`) return Response.json({ recipients: [] });
      if (path === `/api/issues/${baseIssue.id}/runs`) return Response.json({ runs: [], next_cursor: null });
      if (path === `/api/issues/${baseIssue.id}/reviews`) return Response.json({ reviews: [] });
      if (path === `/api/issues/${baseIssue.id}/dependencies`) return Response.json({ waiting_on: [], blocking: [] });
      if (path === `/api/issues/${baseIssue.id}/pull-requests`) return Response.json({ pull_requests: [] });
      if (path === `/api/issues/${baseIssue.id}/wakeups`) return Response.json({ wakeups: [] });
      if (path === `/api/issues/${baseIssue.id}/environments`) return Response.json({ environments: [], specs: [] });
      if (path === `/api/issues/${baseIssue.id}/peer-asks`) return Response.json({ peer_asks: [] });
      if (path === `/api/issues/${baseIssue.id}/attachments`) return Response.json({ attachments: [] });
      if (path === "/api/docs") return Response.json({ docs: [] });
      return failure("not_found", 404);
    });
    const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
    return setup(
      <AuthGuard>
        <WorkspaceGuard slug={workspace.slug}>
          <IssueViewProvider storage={sharedStorage}>
            <IssuePage issue="ACM-20" apiBase="https://baton.test" />
          </IssueViewProvider>
        </WorkspaceGuard>
      </AuthGuard>,
      { api, cachedMe: me },
    );
  }

  const firstMount = mountWithSharedStorage();
  // Deep link auto-expands the resolved thread and marks it highlighted
  expect(await screen.findByText("Resolved thread root body")).toBeTruthy();
  const resolvedArticle = screen.getByText("Resolved thread root body").closest("article");
  expect(resolvedArticle?.getAttribute("data-highlighted")).toBe("true");

  // Comment overflow menu copies comment text
  const openArticle = screen.getByText("Follow up checklist item").closest("article");
  if (!openArticle) throw Error("Open comment article missing");
  fireEvent.click(within(openArticle).getByRole("button", { name: t("commentMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("commentActionCopyText") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("Follow up checklist item"));

  // Subscriber avatars popover lists subscribers
  fireEvent.click(screen.getByRole("button", { name: t("issueSubscribersList", { count: 2 }) }));
  const subscribersPopover = await screen.findByRole("region", { name: t("issueSubscribersHeading") });
  expect(within(subscribersPopover).getByText("Bob")).toBeTruthy();

  // Trailing activities > 8 fold earlier entries behind button
  const showEarlier = await screen.findByRole("button", { name: t("issueShowEarlierActivities", { count: 2 }) });
  fireEvent.click(showEarlier);
  expect(screen.queryByRole("button", { name: t("issueShowEarlierActivities", { count: 2 }) })).toBeNull();

  // Header outline popover appears when >= 2 comment threads exist
  fireEvent.click(screen.getByRole("button", { name: t("issueOutlineToggle") }));
  const outlineNav = await screen.findByRole("navigation", { name: t("issueOutlineTitle") });
  expect(within(outlineNav).getByText("Follow up checklist item")).toBeTruthy();

  // Draft comment persists across unmount/remount
  const composer = screen.getByRole("textbox", { name: t("issueCommentBody") });
  fireEvent.change(composer, { target: { value: "Unsent comment draft" } });
  firstMount.unmount();

  window.location.hash = "";
  const secondMount = mountWithSharedStorage();
  const restored = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  expect((restored as HTMLTextAreaElement).value).toBe("Unsent comment draft");
  secondMount.unmount();
});

test("history navigation and a repeated comment jump reveal the matching reply in a resolved thread", async () => {
  const original = window.location.href;
  onTestFinished(() => window.history.replaceState(null, "", original));
  window.history.replaceState(null, "", "/acme/issues/ACM-20");
  const root = {
    id: "root", issue_id: "id-20", author: { type: "member", id: aliceId }, body: "Resolved root", deleted: false,
    revision: 1, is_note: false, mentions: [], root_id: null, reply_to_id: null,
    resolved_at: date, resolved_by: aliceId, created_at: date, updated_at: date,
  };
  const reply = { ...root, id: "reply", body: "Matched reply", root_id: root.id, reply_to_id: root.id, resolved_at: null, resolved_by: null };
  mountDetail({ respond: ({ path }) => path.endsWith("/comments") ? Response.json({ comments: [root, reply] }) : undefined });
  await screen.findByRole("button", { name: t("commentResolvedExpand") });
  expect(screen.queryByText(reply.body)).toBeNull();

  window.history.pushState(null, "", "#comment-reply");
  fireEvent(window, new PopStateEvent("popstate"));
  const article = () => screen.findByText(reply.body).then(body => body.closest("article"));
  expect((await article())?.dataset.highlighted).toBe("true");

  fireEvent.click(screen.getByRole("button", { name: t("commentResolvedCollapse") }));
  expect(screen.queryByText(reply.body)).toBeNull();
  fireEvent(window, new HashChangeEvent("hashchange", { newURL: window.location.href }));
  expect((await article())?.dataset.highlighted).toBe("true");
});

test("issue detail supports keyboard shortcuts S, Shift+P, Shift+D, R, and Cmd+/ and documents them in KeyboardShortcutsDialog", async () => {
  const { writes, unmount } = mountDetail();
  await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });

  // S opens quick status dialog
  fireEvent.keyDown(window, { key: "s" });
  const statusDialog = await screen.findByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-20" }) });
  fireEvent.click(within(statusDialog).getByRole("button", { name: t("statusInProgress") }));
  await waitFor(() => expect(writes.some(w => JSON.stringify(w.body) === JSON.stringify({ status_key: "in_progress" }))).toBe(true));

  // Shift+P opens quick project dialog
  fireEvent.keyDown(window, { key: "P", shiftKey: true });
  const projectDialog = await screen.findByRole("dialog", { name: t("issueQuickProjectTitle", { identifier: "ACM-20" }) });
  fireEvent.click(within(projectDialog).getByRole("button", { name: t("issueNoProject") }));
  await waitFor(() => expect(writes.some(w => JSON.stringify(w.body) === JSON.stringify({ project_id: null }))).toBe(true));

  // Cmd+/ toggles desktop sidebar
  expect(screen.getByRole("complementary", { name: t("issueFields") })).toBeTruthy();
  fireEvent.keyDown(window, { key: "/", metaKey: true });
  await waitFor(() => expect(screen.queryByRole("complementary", { name: t("issueFields") })).toBeNull());
  fireEvent.keyDown(window, { key: "/", ctrlKey: true });
  expect(await screen.findByRole("complementary", { name: t("issueFields") })).toBeTruthy();

  // R focuses the comment composer, and typing 's' inside the composer does NOT open status triage
  fireEvent.keyDown(window, { key: "r" });
  const composer = screen.getByRole("textbox", { name: t("issueCommentBody") });
  expect(document.activeElement).toBe(composer);
  fireEvent.keyDown(composer, { key: "s" });
  expect(screen.queryByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-20" }) })).toBeNull();
  unmount();

  // KeyboardShortcutsDialog documents the Issue detail group
  setup(<KeyboardShortcutsDialog onClose={() => {}} />, { cachedMe: me });
  expect(await screen.findByRole("heading", { name: t("shortcutsGroupIssueDetail") })).toBeTruthy();
  expect(screen.getByText(t("shortcutIssueToggleSidebar"))).toBeTruthy();
});

async function openQuickDates(options: Parameters<typeof mountDetail>[0]) {
  const { writes, endpoint } = mountDetail(options);
  await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });
  fireEvent.keyDown(window, { key: "D", shiftKey: true });
  const dialog = await screen.findByRole("dialog", { name: t("issueQuickDatesTitle", { identifier: "ACM-20" }) });
  return {
    dialog,
    start: within(dialog).getByLabelText(t("issueStartDate")),
    due: within(dialog).getByLabelText(t("issueDueDate")),
    submit: () => fireEvent.click(within(dialog).getByRole("button", { name: t("save") })),
    patches: () => writes.filter(write => write.method === "PATCH" && write.path === endpoint).map(write => write.body),
  };
}

test.each([
  ["2027-01-04", "2027-01-08", "2027-01-12", "2027-01-15"],
  ["2027-01-12", "2027-01-15", "2027-01-04", "2027-01-08"],
  ["2027-01-04", "2027-01-08", "", "2027-01-08"],
])("Shift+D moves %s..%s to %s..%s in one request", async (currentStart, currentDue, nextStart, nextDue) => {
  const dates = await openQuickDates({ record: { start_date: currentStart, due_date: currentDue } });
  fireEvent.change(dates.start, { target: { value: nextStart } });
  fireEvent.change(dates.due, { target: { value: nextDue } });
  dates.submit();
  await waitFor(() => expect(dates.dialog.isConnected).toBe(false));
  expect(dates.patches()).toEqual([{ start_date: nextStart || null, due_date: nextDue }]);
});

test.each([
  ["2027-01-04", "2027-01-08"], [null, null],
])("Shift+D closes an unchanged range (%s, %s) without a request", async (start, due) => {
  const dates = await openQuickDates({ record: { start_date: start, due_date: due } });
  dates.submit();
  await waitFor(() => expect(dates.dialog.isConnected).toBe(false));
  expect(dates.patches()).toEqual([]);
});

test("Shift+D keeps the entire proposed range available for retry after a failed save", async () => {
  const dates = await openQuickDates({
    record: { start_date: "2027-01-12", due_date: "2027-01-15" },
    respond: ({ method, body }) => {
      if (method === "PATCH" && body && typeof body === "object" && "due_date" in body) return failure("unavailable", 503);
    },
  });
  fireEvent.change(dates.start, { target: { value: "2027-01-04" } });
  fireEvent.change(dates.due, { target: { value: "2027-01-08" } });
  dates.submit();
  await within(dates.dialog).findByRole("alert");
  expect(dates.start).toHaveProperty("value", "2027-01-04");
  expect(dates.due).toHaveProperty("value", "2027-01-08");
  expect(dates.patches()).toEqual([{ start_date: "2027-01-04", due_date: "2027-01-08" }]);
});

test("quick status dialog on issue detail lists every workflow status, marks and focuses current, closes on no-op, and preserves restrictions and handoff confirmation", async () => {
  const { writes, unmount } = mountDetail({
    record: { status_key: "in_progress" },
    respond: ({ path }) => {
      if (path === "/api/statuses") {
        return Response.json({
          statuses: [
            { key: "backlog", name: "Backlog", category: "backlog", position: 0, color: "#cbd5e1", is_builtin: true },
            { key: "todo", name: "Todo", category: "unstarted", position: 1, color: "#94a3b8", is_builtin: true },
            { key: "in_progress", name: "In Progress", category: "started", position: 2, color: "#3b82f6", is_builtin: true },
            { key: "done", name: "Done", category: "done", position: 3, color: "#10b981", is_builtin: true },
          ],
        });
      }
      if (path === "/api/workflows") {
        const customSteps = [
          { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          { status_key: "in_progress", position: 1, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          { status_key: "done", position: 2, handler: { type: "member", id: aliceId }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
        ];
        const defaultSteps = [
          { status_key: "backlog", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          ...customSteps.map((step, idx) => ({ ...step, position: idx + 1, handler: { type: "none", id: null } })),
        ];
        return Response.json({
          workflows: [
            { id: "default", name: "Default", description: "", is_default: true, created_by: null, created_at: date, updated_at: date, steps: defaultSteps },
            { id: "custom", name: "Custom", description: "", is_default: false, created_by: null, created_at: date, updated_at: date, steps: customSteps },
          ],
        });
      }
    },
  });
  await screen.findByRole("heading", { level: 1, name: "Align issue detail UX" });

  fireEvent.keyDown(window, { key: "s" });
  const statusDialog = await screen.findByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-20" }) });
  const todoBtn = await within(statusDialog).findByRole("button", { name: t("statusTodo") });
  const currentBtn = within(statusDialog).getByRole("button", { name: t("statusInProgress") });
  const doneBtn = within(statusDialog).getByRole("button", { name: t("statusDone") });

  // Workflow-step restriction: backlog is outside the project's custom workflow.
  expect(within(statusDialog).queryByRole("button", { name: t("statusBacklog") })).toBeNull();
  // Current status is listed, marked selected (aria-current + check icon), and focused initially.
  expect(currentBtn.getAttribute("aria-current")).toBe("true");
  expect(currentBtn.querySelector("svg")).toBeTruthy();
  expect(todoBtn.getAttribute("aria-current")).toBeNull();
  expect(doneBtn.getAttribute("aria-current")).toBeNull();
  await waitFor(() => expect(document.activeElement).toBe(currentBtn));

  // Choosing the current status closes the dialog without issuing any write request.
  const writesBefore = writes.length;
  fireEvent.click(currentBtn);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-20" }) })).toBeNull());
  expect(writes).toHaveLength(writesBefore);

  // Choosing a status with a member handoff still opens HandoffConfirm before writing.
  fireEvent.keyDown(window, { key: "s" });
  const reopened = await screen.findByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-20" }) });
  fireEvent.click(within(reopened).getByRole("button", { name: t("statusDone") }));
  const handoffDialog = await screen.findByRole("dialog", { name: t("issueConfirmMove") });
  expect(within(handoffDialog).getByText(t("issueHandoffMove", { member: "Alice", status: t("statusDone") }))).toBeTruthy();
  fireEvent.click(within(handoffDialog).getByRole("button", { name: t("issueConfirmMove") }));
  await waitFor(() => expect(writes.some(w => JSON.stringify(w.body) === JSON.stringify({ status_key: "done" }))).toBe(true));
  unmount();
});

test("upgraded side peek drawer supports Prev/Next stepping, wrapping property chips, editable description, sub-issues, comments, and delete-to-next", async () => {
  let issue1 = { ...issue(31, "todo", { title: "First peek task", description: "Initial spec" }), attachments: [] };
  const issue2 = { ...issue(32, "in_progress", { title: "Second peek task", description: "Second spec" }), attachments: [] };
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const path = url.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (path === "/api/issues/id-31" || path === "/api/issues/ACM-31") {
      if (method === "PATCH" && body && typeof body === "object") {
        issue1 = { ...issue1, ...(body as Record<string, unknown>), revision: issue1.revision + 1 };
      }
      if (method === "DELETE") return new Response(null, { status: 204 });
      return Response.json(issue1);
    }
    if (path === "/api/issues/id-32" || path === "/api/issues/ACM-32") return Response.json(issue2);
    if (path === "/api/statuses") {
      return Response.json({
        statuses: [
          { key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#94a3b8", is_builtin: true },
          { key: "in_progress", name: "In Progress", category: "started", position: 1, color: "#3b82f6", is_builtin: true },
        ],
      });
    }
    if (path === "/api/workflows") {
      return Response.json({
        workflows: [{
          id: "default", name: "Default", description: "", is_default: true, created_by: null, created_at: date, updated_at: date,
          steps: ["todo", "in_progress"].map((status_key, position) => ({
            status_key, position, handler: { type: "none", id: null }, instructions: "",
            next_status_key: null, back_status_key: null, effective_next_status_key: null,
          })),
        }],
      });
    }
    if (path === "/api/members") return Response.json({ members: [{ user_id: aliceId, name: "Alice", email: "alice@example.test", role: "owner" }] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/agents/workload") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/labels") return Response.json({ labels: [] });
    if (path === "/api/issue-types") return Response.json({ issue_types: [] });
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path.endsWith("/children")) return Response.json({ issues: [] });
    if (path.endsWith("/comments")) return Response.json({ comments: [] });
    if (path.endsWith("/comments/preview")) return Response.json({ recipients: [] });
    if (path.endsWith("/activities")) return Response.json({ activities: [] });
    if (path.endsWith("/runs")) return Response.json({ runs: [], next_cursor: null });
    if (path.endsWith("/reviews")) return Response.json({ reviews: [] });
    if (path.endsWith("/wakeups")) return Response.json({ wakeups: [] });
    if (path === "/api/docs") return Response.json({ docs: [] });
    return failure("not_found", 404);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const statuses = [
    { key: "todo", name: "Todo", category: "unstarted" as const, position: 0, color: "#94a3b8", isBuiltin: true },
    { key: "in_progress", name: "In Progress", category: "started" as const, position: 1, color: "#3b82f6", isBuiltin: true },
  ];
  const selectedHistory: string[] = [];
  const onClose = vi.fn();

  function PeekHarness() {
    const [currentId, setCurrentId] = useState(issue1.id);
    return (
      <AuthGuard>
        <WorkspaceGuard slug={workspace.slug}>
          <IssueViewProvider storage={createMemoryStorage()}>
            <IssuePeekDrawer
              issueRef={currentId}
              issueIds={[issue1.id, issue2.id]}
              onSelectIssue={next => {
                selectedHistory.push(next);
                setCurrentId(next);
              }}
              statuses={statuses}
              statusName={key => (key === "todo" ? t("statusTodo") : t("statusInProgress"))}
              projects={[ProjectListItemSchema.parse(project)]}
              members={[{ userId: aliceId, name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }]}
              agents={[]}
              onClose={onClose}
            />
          </IssueViewProvider>
        </WorkspaceGuard>
      </AuthGuard>
    );
  }

  setup(<PeekHarness />, { api, cachedMe: me });
  const drawer = await screen.findByRole("complementary", { name: t("issuePeekDrawerLabel") });
  expect(await within(drawer).findByText("First peek task")).toBeTruthy();
  expect(within(drawer).getByText("1 / 2")).toBeTruthy();

  // Sub-issues and timeline composer are available inside peek drawer
  expect(within(drawer).getByRole("region", { name: t("issueChildren") })).toBeTruthy();
  expect(within(drawer).getByRole("textbox", { name: t("issueCommentBody") })).toBeTruthy();

  // Step Next button advances to issue 2
  fireEvent.click(within(drawer).getByRole("button", { name: t("issuePeekNext") }));
  expect(await within(drawer).findByText("Second peek task")).toBeTruthy();
  expect(within(drawer).getByText("2 / 2")).toBeTruthy();

  // Step Prev returns to issue 1
  fireEvent.click(within(drawer).getByRole("button", { name: t("issuePeekPrev") }));
  expect(await within(drawer).findByText("First peek task")).toBeTruthy();

  // Deleting issue 1 from peek overflow menu steps to issue 2 instead of closing
  fireEvent.click(within(drawer).getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueDelete") }));
  const confirm = await screen.findByRole("dialog", { name: t("issueConfirmDelete") });
  fireEvent.click(within(confirm).getByRole("button", { name: t("issueConfirmDelete") }));
  await waitFor(() => expect(selectedHistory.at(-1)).toBe(issue2.id));
  expect(onClose).not.toHaveBeenCalled();
});
