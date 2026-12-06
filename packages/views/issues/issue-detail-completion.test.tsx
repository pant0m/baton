import { createApiClient, createMemoryStorage, type Me } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { activeAgent, me, setup, workspace } from "../test-support";
import { IssuePage } from "./issue-page";
import { issue, project } from "./issue-test-support";

const date = "2026-12-01T10:00:00Z";
const aliceId = me.user.id;
const bobId = "22222222-bbbb-4bbb-bbbb-222222222222";
const carolId = "33333333-cccc-4ccc-cccc-333333333333";

afterEach(() => {
  vi.restoreAllMocks();
});

function mountCompletionDetail(options: {
  cachedMe?: Me;
  record?: Record<string, unknown>;
  runs?: Record<string, unknown>[];
  rootRunFields?: Record<string, unknown>;
  descendantRuns?: Record<string, unknown>[];
  usage?: Record<string, unknown>;
  descendantUsage?: Record<string, unknown>;
} = {}) {
  const currentMe = options.cachedMe ?? me;
  let record: Record<string, unknown> = {
    ...issue(20, "in_progress", {
      title: "Parent epic task",
      project_id: project.id,
      description: "Main description body",
      sub_issue_count: 2,
      sub_issue_done_count: 1,
    }),
    attachments: [],
    subscriber_ids: [aliceId],
    subscribed: currentMe.user.id === aliceId,
    reactions: [
      { emoji: "👍", count: 1, actors: [{ type: "member", id: bobId }], reacted_by_me: false },
    ],
    duplicates: [
      { id: "dup-1", identifier: "ACM-91", title: "Older duplicate bug", status_key: "cancelled" },
    ],
    ...options.record,
  };
  const endpoint = `/api/issues/${record.id}`;
  const writes: Array<{ method: string; path: string; body: unknown }> = [];
  const runQueries: string[] = [];

  const rootRun = {
    id: "run-root",
    workspace_id: workspace.id,
    scope: "issue",
    issue_id: record.id,
    chat_id: null,
    squad_id: null,
    agent_id: activeAgent.id,
    runtime_id: "rt-1",
    trigger_kind: "assign",
    triggered_by_type: "member",
    triggered_by_id: aliceId,
    status: "completed",
    attempt: 1,
    retry_of_run_id: null,
    failure_kind: "",
    failure_message: "",
    claimed_at: date,
    started_at: date,
    finished_at: "2026-12-01T10:01:00Z",
    last_heartbeat_at: "2026-12-01T10:01:00Z",
    cost_usd: 0.12,
    created_at: date,
    updated_at: "2026-12-01T10:01:00Z",
    ...options.rootRunFields,
  };
  const childRun = {
    ...rootRun,
    id: "run-child",
    issue_id: "child-issue-1",
    issue_identifier: "ACM-21",
    issue_title: "Subtask work",
    total_tokens: 4200,
    cost_usd: 0.38,
    created_at: "2026-12-01T10:05:00Z",
    updated_at: "2026-12-01T10:06:00Z",
    finished_at: "2026-12-01T10:06:00Z",
  };

  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const path = url.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET" && !path.endsWith("/comments/preview")) {
      writes.push({ method, path, body });
    }
    if (path === endpoint || path === `/api/issues/${record.identifier}`) {
      return Response.json(record);
    }
    if (path === `${endpoint}/reactions` && method === "POST") {
      const emoji = (body as { emoji: string }).emoji;
      const existing = (record.reactions as Array<{ emoji: string; count: number; actors: unknown[]; reacted_by_me: boolean }>)
        .find(r => r.emoji === emoji);
      let next;
      if (existing) {
        next = (record.reactions as Array<{ emoji: string; count: number; actors: unknown[]; reacted_by_me: boolean }>)
          .map(r => r.emoji === emoji
            ? { ...r, count: r.reacted_by_me ? r.count - 1 : r.count + 1, reacted_by_me: !r.reacted_by_me }
            : r)
          .filter(r => r.count > 0);
      } else {
        next = [
          ...(record.reactions as Array<{ emoji: string; count: number; actors: unknown[]; reacted_by_me: boolean }>),
          { emoji, count: 1, actors: [{ type: "member", id: currentMe.user.id }], reacted_by_me: true },
        ];
      }
      record = { ...record, reactions: next };
      return Response.json({ reactions: next });
    }
    if (path.startsWith(`${endpoint}/subscribers/`) && (method === "PUT" || method === "DELETE")) {
      const targetId = decodeURIComponent(path.slice(`${endpoint}/subscribers/`.length));
      const prev = new Set(record.subscriber_ids as string[]);
      if (method === "PUT") prev.add(targetId);
      else prev.delete(targetId);
      const nextIds = [...prev];
      record = {
        ...record,
        subscriber_ids: nextIds,
        subscribed: nextIds.includes(currentMe.user.id),
      };
      return Response.json({ user_id: targetId, subscribed: method === "PUT", subscriber_ids: nextIds });
    }
    if (path === `${endpoint}/runs`) {
      runQueries.push(url.search);
      if (url.searchParams.get("include_descendants") === "true") {
        return Response.json({
          runs: options.descendantRuns ?? [
            childRun,
            { ...rootRun, issue_identifier: "ACM-20", issue_title: "Parent epic task", total_tokens: 1800 },
          ],
          next_cursor: null,
        });
      }
      return Response.json({ runs: options.runs ?? [rootRun], next_cursor: null });
    }
    if (path === `${endpoint}/usage`) {
      if (url.searchParams.get("include_descendants") === "true") {
        return Response.json(options.descendantUsage ?? {
          totals: { run_count: 2, retry_count: 0, input_tokens: 4000, output_tokens: 2000, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 6000, cost_usd: 0.50, cost_missing_runs: 0 },
          by_agent: [{ agent_id: activeAgent.id, run_count: 2, retry_count: 0, input_tokens: 4000, output_tokens: 2000, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 6000, cost_usd: 0.50, cost_missing_runs: 0 }],
        });
      }
      return Response.json(options.usage ?? {
        totals: { run_count: 1, retry_count: 0, input_tokens: 1200, output_tokens: 600, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 1800, cost_usd: 0.12, cost_missing_runs: 0 },
        by_agent: [{ agent_id: activeAgent.id, run_count: 1, retry_count: 0, input_tokens: 1200, output_tokens: 600, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 1800, cost_usd: 0.12, cost_missing_runs: 0 }],
      });
    }
    if (path === "/api/statuses") {
      return Response.json({
        statuses: [
          { key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#94a3b8", is_builtin: true },
          { key: "in_progress", name: "In Progress", category: "started", position: 1, color: "#3b82f6", is_builtin: true },
          { key: "cancelled", name: "Cancelled", category: "closed", position: 2, color: "#64748b", is_builtin: true },
        ],
      });
    }
    if (path === "/api/workflows") {
      return Response.json({ workflows: [] });
    }
    if (path === "/api/members") {
      return Response.json({
        members: [
          { user_id: aliceId, name: "Alice Owner", email: "alice@example.test", role: "owner" },
          { user_id: bobId, name: "Bob Member", email: "bob@example.test", role: "member" },
          { user_id: carolId, name: "Carol Viewer", email: "carol@example.test", role: "member" },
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
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/workspace/code-settings") return Response.json({ pr_sidebar_enabled: false });
    if (path === `${endpoint}/children`) return Response.json({ issues: [] });
    if (path === `${endpoint}/dependencies`) return Response.json({ waiting_on: [], blocking: [] });
    if (path === `${endpoint}/comments`) return Response.json({ comments: [] });
    if (path === `${endpoint}/activities`) return Response.json({ activities: [] });
    if (path === `${endpoint}/reviews`) return Response.json({ reviews: [] });
    if (path === `${endpoint}/attachments`) return Response.json({ attachments: [] });
    if (path === `${endpoint}/deliverables`) return Response.json({ deliverables: [] });
    if (path === `${endpoint}/environments`) return Response.json({ environments: [] });
    if (path === `${endpoint}/peer-asks`) return Response.json({ peer_asks: [] });
    if (path === `${endpoint}/summons`) return Response.json({ summons: [] });
    if (path === `${endpoint}/wakeups`) return Response.json({ wakeups: [] });
    return Response.json({});
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const storage = createMemoryStorage();
  const view = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssueViewProvider storage={storage}>
          <IssuePage issue="ACM-20" apiBase="https://baton.test" />
        </IssueViewProvider>
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: currentMe },
  );
  return { ...view, writes, runQueries };
}

test("issue page supports emoji reactions under description and renders reverse duplicates in banner and relations", async () => {
  const { writes, unmount } = mountCompletionDetail();

  // Reverse duplicates appear in banner AND in relations section with identifier, status, title, link.
  const revBanner = await screen.findByTestId("issue-reverse-duplicates-banner");
  expect(within(revBanner).getByRole("link", { name: /ACM-91/ }).getAttribute("href")).toBe(`/${workspace.slug}/issues/ACM-91`);
  expect(within(revBanner).getByText("Older duplicate bug")).toBeTruthy();

  const relations = screen.getByRole("region", { name: t("issueRelations") });
  expect(within(relations).getByText("Older duplicate bug")).toBeTruthy();

  // Issue reactions bar renders under description, toggles existing chip, and adds via picker.
  const reactionBar = screen.getByTestId("issue-reactions");
  const thumbsChip = within(reactionBar).getByRole("button", { name: t("issueReactionToggle", { emoji: "👍" }) });
  expect(thumbsChip.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(thumbsChip);
  await waitFor(() => {
    expect(within(reactionBar).getByRole("button", { name: t("issueReactionToggle", { emoji: "👍" }) }).getAttribute("aria-pressed")).toBe("true");
    expect(within(reactionBar).getByText("2")).toBeTruthy();
  });

  fireEvent.click(within(reactionBar).getByRole("button", { name: t("issueAddReaction") }));
  fireEvent.click(within(reactionBar).getByRole("button", { name: t("issueReactionToggle", { emoji: "🚀" }) }));
  await waitFor(() => {
    expect(writes.some(w => w.method === "POST" && w.path.endsWith("/reactions") && (w.body as { emoji: string }).emoji === "🚀")).toBe(true);
  });
  unmount();
});

test("owner manages other subscribers via searchable popover while regular non-assignee member sees read-only list", async () => {
  // 1. Workspace owner sees searchable member list and can add Bob.
  const ownerView = mountCompletionDetail();
  const subBtn = await screen.findByRole("button", { name: t("issueSubscribersList", { count: 1 }) });
  fireEvent.click(subBtn);
  const popover = await screen.findByRole("region", { name: t("issueSubscribersHeading") });
  const search = within(popover).getByRole("textbox", { name: t("issueSubscribersSearch") });
  fireEvent.change(search, { target: { value: "Bob" } });
  const bobCheckbox = within(popover).getByRole("checkbox", { name: /Bob Member/ }) as HTMLInputElement;
  expect(bobCheckbox.checked).toBe(false);
  fireEvent.click(bobCheckbox);
  await waitFor(() => {
    expect(ownerView.writes.some(w => w.method === "PUT" && w.path.endsWith(`/subscribers/${bobId}`))).toBe(true);
  });
  ownerView.unmount();

  // 2. Non-admin, non-assignee, non-owner member (Carol) sees read-only list (no search input, no checkboxes).
  const carolMe: Me = {
    user: { ...me.user, id: carolId, name: "Carol Viewer", email: "carol@example.test" },
    workspaces: [{ ...workspace, role: "member" }],
  };
  const memberView = mountCompletionDetail({ cachedMe: carolMe });
  const memberSubBtn = await screen.findByRole("button", { name: t("issueSubscribersList", { count: 1 }) });
  fireEvent.click(memberSubBtn);
  const readOnlyPopover = await screen.findByRole("region", { name: t("issueSubscribersHeading") });
  expect(within(readOnlyPopover).getByText("Alice Owner")).toBeTruthy();
  expect(within(readOnlyPopover).queryByRole("textbox", { name: t("issueSubscribersSearch") })).toBeNull();
  expect(within(readOnlyPopover).queryAllByRole("checkbox")).toHaveLength(0);
  memberView.unmount();
});

test("run logs include sub-issues toggle fetches descendant runs and lazily opens runs & cost dialog", async () => {
  const { runQueries, unmount } = mountCompletionDetail();

  const logs = within(await screen.findByRole("region", { name: t("runLogs") }));
  // Default request does not include descendants.
  await waitFor(() => {
    expect(runQueries.some(q => !q.includes("include_descendants"))).toBe(true);
  });

  // Toggle Include sub-issues -> fetches include_descendants=true and displays child identifier ACM-21.
  const toggle = logs.getByRole("checkbox", { name: t("issueRunsIncludeDescendants") });
  fireEvent.click(toggle);
  await waitFor(() => {
    expect(runQueries.some(q => q.includes("include_descendants=true"))).toBe(true);
    expect(logs.getByText("ACM-21")).toBeTruthy();
  });

  // Open lazily loaded Runs & cost dialog.
  fireEvent.click(logs.getByRole("button", { name: t("issueRunsDialogOpen") }));
  const dialog = await screen.findByRole("dialog", { name: t("issueRunsDialogTitle", { identifier: "ACM-20" }) });
  expect((await within(dialog).findAllByText(/\$0\.50/)).length).toBeGreaterThan(0);
  expect(within(dialog).getByRole("group", { name: t("issueRunsChartTitle") })).toBeTruthy();
  expect(await within(dialog).findByRole("link", { name: "ACM-21" })).toBeTruthy();
  unmount();
});

test("a run cancelled before start explains the cancellation in both issue histories", async () => {
  mountCompletionDetail({ rootRunFields: { status: "cancelled", failure_kind: "cancelled", failure_message: "runtime_owner_removed",
    claimed_at: null, started_at: null, cost_usd: null } });
  const logs = within(await screen.findByRole("region", { name: t("runLogs") }));
  expect(await logs.findByText(t("runRuntimeOwnerRemoved"))).toBeTruthy();
  expect(logs.queryByText(t("runUnknown"))).toBeNull();
  fireEvent.click(logs.getByRole("button", { name: t("issueRunsDialogOpen") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("issueRunsDialogTitle", { identifier: "ACM-20" }) }));
  const row = (await dialog.findByText(t("runRuntimeOwnerRemoved"))).closest("li");
  expect(row?.textContent).not.toContain(t("runUnknown"));
  expect(row?.textContent).not.toContain("cancelled");
});
