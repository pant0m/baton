import { createApiClient, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { AgentRecentRuns } from "../agents/agent-recent-runs";
import { ChatDetailPage } from "../chats/chat-detail-page";
import { t } from "../i18n";
import { issue as makeIssue } from "../issues/issue-test-support";
import { Timeline } from "../issues/timeline";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, me, setup, workspace } from "../test-support";
import { formatCompactDuration, formatRunDuration, formatRunTimeWindow } from "./run-display";
import { RunLogModal } from "./run-log-modal";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const runStart = "2026-11-30T10:00:00Z";
const runEnd = "2026-11-30T10:01:24Z"; // 84s = 1m 24s

const runtime = {
  id: "rt-1",
  workspace_id: workspace.id,
  owner_user_id: "alice",
  machine_id: "m1",
  machine_name: "Studio",
  cli_kind: "claude",
  cli_version: "2.1.0",
  max_concurrency: 2,
  boot_id: "b1",
  generation: 1,
  last_heartbeat_at: runStart,
  created_at: runStart,
  updated_at: runStart,
  online: true,
};

const agent = { ...activeAgent, id: "agent-1", name: "Builder Fox", runtime_id: runtime.id };

const members = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
];

const completedRun = {
  id: "run-1",
  workspace_id: workspace.id,
  scope: "issue",
  issue_id: "issue-1",
  chat_id: null,
  squad_id: null,
  agent_id: agent.id,
  runtime_id: runtime.id,
  trigger_kind: "assign",
  triggered_by_type: "member",
  triggered_by_id: "alice",
  status: "completed",
  attempt: 1,
  retry_of_run_id: null,
  failure_kind: "",
  failure_message: "",
  branch_name: "baton/run-log-modal",
  leftover_ref: "",
  pr_url: "https://github.com/acme/repo/pull/42",
  steerable: false,
  run_mode: "json",
  claimed_at: runStart,
  started_at: runStart,
  finished_at: runEnd,
  last_heartbeat_at: runEnd,
  created_at: runStart,
  updated_at: runEnd,
};

const sampleEvents = [
  {
    seq: 1,
    kind: "thinking",
    payload: { type: "delta", delta: "Inspect workspace tests first" },
    created_at: "2026-11-30T10:00:02Z",
  },
  {
    seq: 2,
    kind: "thinking",
    payload: { type: "delta", delta: " and run vitest." },
    created_at: "2026-11-30T10:00:05Z",
  },
  {
    seq: 3,
    kind: "tool_start",
    payload: { callId: "call-1", name: "bash", args: { command: "pnpm test runs" } },
    created_at: "2026-11-30T10:00:11Z",
  },
  {
    seq: 4,
    kind: "tool_end",
    payload: { callId: "call-1", isError: false, result: { stdout: "12 passed" }, durationMs: 1200 },
    created_at: "2026-11-30T10:00:12.200Z",
  },
  {
    seq: 5,
    kind: "tool_start",
    payload: { callId: "call-2", name: "read_file", args: { path: "packages/views/runs/run-log-modal.tsx" } },
    created_at: "2026-11-30T10:01:02Z",
  },
  {
    seq: 6,
    kind: "tool_end",
    payload: { callId: "call-2", isError: false, result: "export function RunLogModal() {}", durationMs: 45 },
    created_at: "2026-11-30T10:01:02.045Z",
  },
  {
    seq: 7,
    kind: "message",
    payload: { type: "block", text: "All tests are green and verified." },
    created_at: "2026-11-30T10:01:20Z",
  },
  {
    seq: 8,
    kind: "status",
    payload: { phase: "settled", aborted: false },
    created_at: runEnd,
  },
];

function mountView(
  node: React.ReactNode,
  respond: (url: URL, method: string) => Response | undefined,
  pathname = paths.issues(workspace.slug),
  search = "",
) {
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const custom = respond(url, method);
    if (custom) return custom;
    if (url.pathname === "/api/agents") return Response.json({ agents: [agent] });
    if (url.pathname === "/api/agents/workload") return Response.json({ workload: [] });
    if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (url.pathname === "/api/members") return Response.json({ members });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    fetch,
    ...setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}>{node}</WorkspaceGuard></AuthGuard>,
      { api, cachedMe: me, navigation: { pathname, search } },
    ),
  };
}

test("RunLogModal renders header timing, model/tool swimlane, offset steps, durations, filters, search, and expandable details", async () => {
  const onClose = vi.fn();
  mountView(<RunLogModal runId={completedRun.id} onClose={onClose} />, url => {
    if (url.pathname === `/api/runs/${completedRun.id}`) return Response.json(completedRun);
    if (url.pathname === `/api/runs/${completedRun.id}/events`) {
      return Response.json({ events: sampleEvents, has_more: false, next_after_seq: sampleEvents.length });
    }
    if (url.pathname === `/api/runs/${completedRun.id}/usage`) {
      return Response.json({
        usage: [
          {
            provider: "anthropic",
            model: "claude-sonnet-4",
            input_tokens: 1000,
            output_tokens: 450,
            cache_read_tokens: 0,
            cache_write_tokens: 0,
            total_tokens: 1450,
            cost_usd: 0.0125,
            observation_seq: 8,
          },
        ],
      });
    }
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));

  // Header shows status, agent, trigger, total duration, start -> finish clock range, and full-page link.
  expect(await dialog.findByText(t("runCompleted"))).toBeTruthy();
  expect(dialog.getByText(agent.name)).toBeTruthy();
  expect(dialog.getByText(t("runTriggerAssign"))).toBeTruthy();
  expect(dialog.getByText(formatRunDuration(84_000))).toBeTruthy();
  const windowRange = formatRunTimeWindow(runStart, runEnd, runStart);
  expect(windowRange).not.toBeNull();
  expect(dialog.getByText(windowRange!.label)).toBeTruthy();
  expect(dialog.getByRole("link", { name: t("runLogOpenDetail") }).getAttribute("href"))
    .toBe(paths.run(workspace.slug, completedRun.id));

  // Output summary chips show tool calls, thinking count, tokens, cost, branch, and PR link.
  expect(dialog.getByText(t("runLogToolCallCount", { count: 2 }))).toBeTruthy();
  expect(dialog.getByText(t("runLogThinkingCount", { count: 1 }))).toBeTruthy();
  expect(dialog.getByText(t("runLogTokensCount", { tokens: "1,450" }))).toBeTruthy();
  expect(dialog.getByText("$0.0125")).toBeTruthy();
  expect(dialog.getByText("baton/run-log-modal")).toBeTruthy();

  // Dual-track swimlane renders Model & Tool tracks with clickable spans.
  const swimlane = within(dialog.getByRole("region", { name: t("runLogTimelineLabel") }));
  expect(swimlane.getByText(t("runLogTrackModel"))).toBeTruthy();
  expect(swimlane.getAllByText(t("runLogTrackTool")).length).toBeGreaterThanOrEqual(1);
  const bashSpan = swimlane.getByRole("button", { name: /bash pnpm test runs/u });
  expect(bashSpan).toBeTruthy();

  // Step counter + offset-timestamped step list with `<0.1s` and `1.2s` durations.
  expect(dialog.getByText(t("runLogStepCount", { count: 5 }))).toBeTruthy();
  const list = within(dialog.getByRole("list", { name: t("runSteps") }));
  expect(list.getByText("+00:11")).toBeTruthy();
  expect(list.getByText("+01:02")).toBeTruthy();
  const bashRow = list.getByRole("button", { name: /bash/u });
  const readFileRow = list.getByRole("button", { name: /read_file/u });
  expect(within(bashRow).getByText("1.2s")).toBeTruthy();
  expect(within(readFileRow).getByText("<0.1s")).toBeTruthy();

  // Click a tool step to expand its args + result with Copy buttons.
  expect(bashRow.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(bashRow);
  expect(bashRow.getAttribute("aria-expanded")).toBe("true");
  expect(list.getByText(/"command": "pnpm test runs"/u)).toBeTruthy();
  expect(list.getByText(/"stdout": "12 passed"/u)).toBeTruthy();
  expect(list.getAllByRole("button", { name: t("copy") }).length).toBeGreaterThanOrEqual(2);

  // Filter by tool calls only.
  const filterGroup = within(dialog.getByRole("group", { name: t("runStepType") }));
  fireEvent.click(filterGroup.getByRole("button", { name: t("runTool") }));
  expect(dialog.getByText(t("runLogStepCount", { count: 2 }))).toBeTruthy();
  expect(within(dialog.getByRole("list", { name: t("runSteps") })).queryByText(/All tests are green/u)).toBeNull();

  // Search matches inside tool args/results.
  const searchInput = dialog.getByRole("searchbox", { name: t("runLogSearchPlaceholder") });
  fireEvent.change(searchInput, { target: { value: "run-log-modal.tsx" } });
  expect(dialog.getByText(t("runLogStepCount", { count: 1 }))).toBeTruthy();
  expect(within(dialog.getByRole("list", { name: t("runSteps") })).getByText("read_file")).toBeTruthy();

  // Clicking a swimlane span resets filter/search when hidden and expands that step.
  fireEvent.click(bashSpan);
  expect(dialog.getByText(t("runLogStepCount", { count: 5 }))).toBeTruthy();

  // Close button triggers onClose.
  fireEvent.click(dialog.getByRole("button", { name: t("close") }));
  expect(onClose).toHaveBeenCalledTimes(1);
});

test("RunLogModal hides protocol noise while keeping replies, status, and turn errors visible", async () => {
  const events = [
    {
      seq: 1,
      kind: "message",
      payload: { type: "turn_end", texts: ["Final answer"], unsupported: [{ type: "image" }], error: "Turn interrupted" },
      created_at: runStart,
    },
    { seq: 2, kind: "other", payload: { type: "protocol_debug" }, created_at: runEnd },
    { seq: 3, kind: "status", payload: { phase: "settled" }, created_at: runEnd },
  ];
  mountView(<RunLogModal runId={completedRun.id} onClose={vi.fn()} />, url => {
    if (url.pathname === `/api/runs/${completedRun.id}`) return Response.json(completedRun);
    if (url.pathname === `/api/runs/${completedRun.id}/events`) {
      return Response.json({ events, has_more: false, next_after_seq: events.length });
    }
    if (url.pathname === `/api/runs/${completedRun.id}/usage`) return Response.json({ usage: [] });
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  const list = within(await dialog.findByRole("list", { name: t("runSteps") }));
  expect(list.getByRole("button", { name: /Final answer/u })).toBeTruthy();
  expect(list.getByRole("button", { name: /Turn interrupted/u })).toBeTruthy();
  expect(list.getByText(t("runStatusSettled"))).toBeTruthy();
  expect(list.queryByText("unsupported_blocks")).toBeNull();
  expect(list.queryByText(/protocol_debug/u)).toBeNull();
  expect(dialog.getByText(t("runLogStepCount", { count: 3 }))).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("runLogFilterStatusError") }));
  expect(dialog.getByText(t("runLogStepCount", { count: 2 }))).toBeTruthy();
});

test.each([null, 0])("RunLogModal keeps tokens visible with a cost of %s", async costUsd => {
  mountView(<RunLogModal runId={completedRun.id} onClose={vi.fn()} />, url => {
    if (url.pathname === `/api/runs/${completedRun.id}`) return Response.json(completedRun);
    if (url.pathname === `/api/runs/${completedRun.id}/events`) {
      return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    }
    if (url.pathname === `/api/runs/${completedRun.id}/usage`) {
      return Response.json({
        usage: [{
          provider: "anthropic",
          model: "claude-sonnet-4",
          input_tokens: 10,
          output_tokens: 5,
          cache_read_tokens: 0,
          cache_write_tokens: 0,
          total_tokens: 15,
          cost_usd: costUsd,
          observation_seq: 0,
        }],
      });
    }
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  expect(await dialog.findByText(t("runLogTokensCount", { tokens: "15" }))).toBeTruthy();
  expect(dialog.queryByText(/^\$/u)).toBeNull();
});

test("chat assistant messages display run_summaries duration/steps badge and open RunLogModal via chat events endpoint", async () => {
  const chatId = "chat-log-1";
  const chatRunId = "chat-run-1";
  const activeRunId = "chat-run-live";
  const chatDetail = {
    chat: {
      id: chatId,
      workspace_id: workspace.id,
      owner_user_id: "alice",
      agent_id: agent.id,
      title: "Log Inspection Chat",
      visibility: "private",
      auto_mode: false,
      next_turn_seq: 3,
      pending_draft_recovery: null,
      archived_at: null,
      created_at: runStart,
      updated_at: runEnd,
    },
    messages: [
      {
        id: "m-user",
        chat_id: chatId,
        turn_seq: 1,
        role: "user",
        author_type: "member",
        author_id: "alice",
        body: "Run the checks please",
        run_id: null,
        steered_run_id: null,
        status: "committed",
        created_at: runStart,
        updated_at: runStart,
      },
      {
        id: "m-assistant",
        chat_id: chatId,
        turn_seq: 2,
        role: "assistant",
        author_type: "agent",
        author_id: agent.id,
        body: "Checks completed cleanly.",
        run_id: chatRunId,
        steered_run_id: null,
        status: "committed",
        created_at: runEnd,
        updated_at: runEnd,
      },
    ],
    active_run: {
      ...completedRun,
      id: activeRunId,
      scope: "chat",
      issue_id: null,
      chat_id: chatId,
      trigger_kind: "chat",
      status: "running",
      finished_at: null,
      branch_name: "",
      pr_url: "",
    },
    queued_runs: [],
    run_summaries: [
      {
        id: chatRunId,
        status: "completed",
        trigger_kind: "chat",
        created_at: runStart,
        started_at: runStart,
        finished_at: runEnd,
        duration_ms: 84_000,
        total_tokens: 2400,
        cost_usd: 0.02,
        tool_count: 2,
      },
    ],
    pending_draft_recovery: null,
  };

  const { fetch } = mountView(
    <ChatDetailPage id={chatId} />,
    url => {
      if (url.pathname === `/api/chats/${chatId}`) return Response.json(chatDetail);
      if (url.pathname === `/api/chats/${chatId}/runs/${chatRunId}/events`) {
        return Response.json({ events: sampleEvents, has_more: false, next_after_seq: sampleEvents.length });
      }
      if (url.pathname === `/api/chats/${chatId}/runs/${activeRunId}/events`) {
        return Response.json({
          events: sampleEvents.slice(0, 3),
          has_more: false,
          next_after_seq: 3,
        });
      }
    },
    paths.chat(workspace.slug, chatId),
  );

  const expectedBadge = t("chatReplyElapsed", { duration: formatCompactDuration(84_000) });
  expect(await screen.findByText(expectedBadge)).toBeTruthy();

  // Both the completed assistant message and live stream turn render a "完整日志" button.
  const logButtons = screen.getAllByRole("button", { name: t("runFullLog") });
  expect(logButtons).toHaveLength(2);

  // Click the completed assistant message's "完整日志" button and verify RunLogModal opens using chat run events.
  fireEvent.click(logButtons[0]!);
  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  expect(await dialog.findByText(t("runLogToolCallCount", { count: 2 }))).toBeTruthy();
  expect(dialog.getByText(t("runLogTokensCount", { tokens: "2,400" }))).toBeTruthy();
  expect(dialog.getByText("$0.0200")).toBeTruthy();
  expect(within(dialog.getByRole("list", { name: t("runSteps") })).getByText("bash")).toBeTruthy();

  await waitFor(() => {
    const calledUrls = fetch.mock.calls.map(([input]) => new URL(String(input)).pathname);
    expect(calledUrls).toContain(`/api/chats/${chatId}/runs/${chatRunId}/events`);
  });
});

test("AgentRecentRuns shows issue title, duration, and opens RunLogModal in-place", async () => {
  const task = makeIssue(12, "done", { title: "Refactor execution log inspector" });
  const runForTask = { ...completedRun, issue_id: task.id };

  mountView(
    <AgentRecentRuns agentId={agent.id} />,
    url => {
      if (url.pathname === "/api/runs") {
        const status = url.searchParams.get("status");
        return Response.json({ runs: status ? [] : [runForTask], next_cursor: null });
      }
      if (url.pathname === `/api/issues/${task.id}`) return Response.json(task);
      if (url.pathname === `/api/runs/${runForTask.id}`) return Response.json(runForTask);
      if (url.pathname === `/api/runs/${runForTask.id}/events`) {
        return Response.json({ events: sampleEvents, has_more: false, next_after_seq: sampleEvents.length });
      }
      if (url.pathname === `/api/runs/${runForTask.id}/usage`) {
        return Response.json({ usage: [] });
      }
    },
  );

  expect(await screen.findByText("Refactor execution log inspector")).toBeTruthy();
  expect(screen.getByRole("link", { name: task.identifier })).toBeTruthy();
  expect(screen.getByText(formatRunDuration(84_000))).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: t("runFullLog") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  expect(await dialog.findByText(t("runLogStepCount", { count: 5 }))).toBeTruthy();
});

test("issue Timeline run cards display duration and open RunLogModal in-place", async () => {
  const issueId = "issue-timeline-1";
  const runForIssue = { ...completedRun, id: "run-tl-1", issue_id: issueId };
  mountView(
    <Timeline
      issueId={issueId}
      apiBase="https://baton.test"
      assignee={null}
      members={[]}
      membersReady
      statuses={[]}
      projects={[]}
    />,
    url => {
      if (url.pathname === `/api/issues/${issueId}/runs`) {
        const status = url.searchParams.get("status");
        return Response.json({ runs: status ? [] : [runForIssue], next_cursor: null });
      }
      if (url.pathname === `/api/issues/${issueId}/comments`) {
        return Response.json({ comments: [], truncated: false });
      }
      if (url.pathname === `/api/issues/${issueId}/activities`) {
        return Response.json({ activities: [], truncated: false });
      }
      if (url.pathname === `/api/runs/${runForIssue.id}`) return Response.json(runForIssue);
      if (url.pathname === `/api/runs/${runForIssue.id}/events`) {
        return Response.json({ events: sampleEvents, has_more: false, next_after_seq: sampleEvents.length });
      }
      if (url.pathname === `/api/runs/${runForIssue.id}/usage`) {
        return Response.json({ usage: [] });
      }
    },
  );

  expect(await screen.findByText(formatRunDuration(84_000))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("runFullLog") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  expect(await dialog.findByText(t("runLogStepCount", { count: 5 }))).toBeTruthy();
});

test("ChatDetailPage auto-opens RunLogModal when ?run= is present in navigation search without hitting /api/runs/:id", async () => {
  const chatId = "chat-linked-run";
  const linkedRunId = "smoke-run-42";
  const chatDetail = {
    chat: {
      id: chatId,
      workspace_id: workspace.id,
      owner_user_id: "alice",
      agent_id: agent.id,
      title: "Smoke Test",
      visibility: "private",
      auto_mode: false,
      next_turn_seq: 1,
      pending_draft_recovery: null,
      archived_at: null,
      created_at: runStart,
      updated_at: runEnd,
    },
    messages: [],
    active_run: null,
    queued_runs: [],
    run_summaries: [],
    pending_draft_recovery: null,
  };

  const { fetch } = mountView(
    <ChatDetailPage id={chatId} />,
    url => {
      if (url.pathname === `/api/chats/${chatId}`) return Response.json(chatDetail);
      if (url.pathname === `/api/chats/${chatId}/runs/${linkedRunId}/events`) {
        return Response.json({ events: sampleEvents, has_more: false, next_after_seq: sampleEvents.length });
      }
    },
    paths.chat(workspace.slug, chatId),
    `?run=${linkedRunId}`,
  );

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  expect(await dialog.findByText(t("runLogStepCount", { count: 5 }))).toBeTruthy();
  expect(dialog.queryByRole("link", { name: t("runLogOpenDetail") })).toBeNull();

  const calledPaths = fetch.mock.calls.map(([input]) => new URL(String(input)).pathname);
  expect(calledPaths).toContain(`/api/chats/${chatId}/runs/${linkedRunId}/events`);
  expect(calledPaths).not.toContain(`/api/runs/${linkedRunId}`);

  // Closing the modal does not re-open it in a loop for the same linkedRunId.
  fireEvent.click(dialog.getByRole("button", { name: t("close") }));
  expect(screen.queryByRole("dialog", { name: t("runLogModalTitle") })).toBeNull();
});

test("RunLogModal formats PascalCase tool previews, cleans mention:// reply summaries, shows cache hit tokens, and displays waiting spans on the timeline", async () => {
  const start = "2026-12-16T02:41:50.000Z";
  const end = "2026-12-16T02:42:24.600Z"; // 34.6s
  const agyRun = {
    ...completedRun,
    id: "run-agy-preview",
    started_at: start,
    finished_at: end,
    created_at: start,
    updated_at: end,
  };
  const agyEvents = [
    {
      seq: 1,
      kind: "tool_start",
      payload: {
        callId: "step-55",
        name: "run_command",
        args: { CommandLine: "echo \"=== ISSUE GET ===\"\n\"$BATON_CLI\" issue get AAA-1 --output json" },
      },
      created_at: "2026-12-16T02:42:00.600Z",
    },
    {
      seq: 2,
      kind: "tool_end",
      payload: { callId: "step-55", name: "run_command", isError: false, result: "ok" },
      created_at: "2026-12-16T02:42:01.700Z",
    },
    {
      seq: 3,
      kind: "message",
      payload: {
        type: "delta",
        delta: "[AAA-1 Security Audit](mention://issue/95dfc0d9-f088-4e66-aa01-431167d9ff3a) is **`in_progress`** for [@Auditor](mention://agent/2196b154-b3e8-442e-b14c-3d636d8e1e19).",
      },
      created_at: "2026-12-16T02:42:19.700Z",
    },
    {
      seq: 4,
      kind: "message",
      payload: { type: "delta", delta: "\nSecond line details." },
      created_at: "2026-12-16T02:42:22.900Z",
    },
    {
      seq: 5,
      kind: "status",
      payload: { phase: "turn_end" },
      created_at: "2026-12-16T02:42:23.000Z",
    },
  ];

  mountView(<RunLogModal runId={agyRun.id} onClose={vi.fn()} />, url => {
    if (url.pathname === `/api/runs/${agyRun.id}`) return Response.json(agyRun);
    if (url.pathname === `/api/runs/${agyRun.id}/events`) {
      return Response.json({ events: agyEvents, has_more: false, next_after_seq: agyEvents.length });
    }
    if (url.pathname === `/api/runs/${agyRun.id}/usage`) {
      return Response.json({
        usage: [
          {
            provider: "antigravity",
            model: "gemini-4-neon-high",
            input_tokens: 9932,
            output_tokens: 1741,
            cache_read_tokens: 167996,
            cache_write_tokens: 0,
            total_tokens: 179669,
            cost_usd: null,
            observation_seq: 1,
          },
        ],
      });
    }
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));

  // Tokens pill shows total tokens, cached read count, and detailed breakdown tooltip.
  const totalText = await dialog.findByText(t("runLogTokensCount", { tokens: "179,669" }));
  expect(dialog.getByText(t("runLogTokensCached", { tokens: "167,996" }))).toBeTruthy();
  expect(totalText.parentElement?.getAttribute("title")).toBe(
    t("runLogTokensBreakdown", { input: "9,932", output: "1,741", cacheRead: "167,996", cacheWrite: "0" }),
  );

  // Timeline shows the unaccounted inference/waiting legend and duration (~30.3s).
  const swimlane = within(dialog.getByRole("region", { name: t("runLogTimelineLabel") }));
  expect(swimlane.getByText(t("runLogLegendWaiting"))).toBeTruthy();
  expect(swimlane.getByRole("button", { name: /run_command echo "=== ISSUE GET ==="/u })).toBeTruthy();

  // Step row previews extract CommandLine (not raw JSON) and strip mention:// + markdown syntax.
  const list = within(dialog.getByRole("list", { name: t("runSteps") }));
  expect(list.getByText('echo "=== ISSUE GET ==="')).toBeTruthy();
  expect(list.queryByText(/\{"CommandLine"/u)).toBeNull();
  const replyRow = list.getByRole("button", { name: /AAA-1 Security Audit is in_progress for @Auditor\./u });
  expect(replyRow).toBeTruthy();
  expect(within(replyRow).queryByText(/mention:\/\//u)).toBeNull();

  // Expanding the reply row still shows the exact verbatim Markdown text.
  fireEvent.click(replyRow);
  expect(list.getByText(/mention:\/\/issue\/95dfc0d9-f088-4e66-aa01-431167d9ff3a/u)).toBeTruthy();

  // m2: searching by the cleaned visible summary text (without mention:// or markdown markers) finds the reply step.
  const searchInput = dialog.getByRole("searchbox", { name: t("runLogSearchPlaceholder") });
  fireEvent.change(searchInput, { target: { value: "AAA-1 Security Audit is in_progress" } });
  expect(dialog.getByText(t("runLogStepCount", { count: 1 }))).toBeTruthy();
  expect(within(dialog.getByRole("list", { name: t("runSteps") })).getByRole("button", { name: /AAA-1 Security Audit is in_progress/u })).toBeTruthy();
});

test("RunLogModal shows cache write breakdown (m1), cleans fenced/nested markdown summaries (m2), and aligns tool duration with wait intervals (m3)", async () => {
  const start = "2026-12-16T03:00:00.000Z";
  const end = "2026-12-16T03:00:05.000Z"; // 5.0s run
  const run = {
    ...completedRun,
    id: "run-m1-m2-m3",
    started_at: start,
    finished_at: end,
    created_at: start,
    updated_at: end,
  };
  const events = [
    {
      seq: 1,
      kind: "tool_start",
      payload: { callId: "t1", name: "run_command", args: { CommandLine: "echo ok" } },
      created_at: "2026-12-16T03:00:01.000Z",
    },
    {
      seq: 2,
      kind: "tool_end",
      // Identical start & end timestamp, but explicit durationMs = 2000ms on a 5.0s run -> wait must be 3.0s, not 5.0s.
      payload: { callId: "t1", name: "run_command", isError: false, result: "ok", durationMs: 2000 },
      created_at: "2026-12-16T03:00:01.000Z",
    },
    {
      seq: 3,
      kind: "message",
      payload: {
        type: "block",
        text: "```ts\nconst ref = 1;\n```\nSee [Spec](https://example.test/doc_(v2)) for ***`in_progress`***.",
      },
      created_at: "2026-12-16T03:00:04.500Z",
    },
  ];

  mountView(<RunLogModal runId={run.id} onClose={vi.fn()} />, url => {
    if (url.pathname === `/api/runs/${run.id}`) return Response.json(run);
    if (url.pathname === `/api/runs/${run.id}/events`) {
      return Response.json({ events, has_more: false, next_after_seq: events.length });
    }
    if (url.pathname === `/api/runs/${run.id}/usage`) {
      return Response.json({
        usage: [
          {
            provider: "anthropic",
            model: "claude-sonnet-4",
            input_tokens: 500,
            output_tokens: 200,
            cache_read_tokens: 3000,
            cache_write_tokens: 1500,
            total_tokens: 5200,
            cost_usd: 0.01,
            observation_seq: 1,
          },
        ],
      });
    }
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));

  // m1: pill reflects total cached (read + write = 4,500) and tooltip breaks out cache read & cache write separately.
  const totalText = await dialog.findByText(t("runLogTokensCount", { tokens: "5,200" }));
  expect(dialog.getByText(t("runLogTokensCached", { tokens: "4,500" }))).toBeTruthy();
  const title = totalText.parentElement?.getAttribute("title") ?? "";
  expect(title).toContain("500");
  expect(title).toContain("200");
  expect(title).toContain("3,000");
  expect(title).toContain("1,500");

  // m2: fenced code opening ```ts is skipped in step summary, showing actual first content line.
  const list = within(dialog.getByRole("list", { name: t("runSteps") }));
  const replyRow = list.getByRole("button", { name: /const ref = 1;/u });
  expect(replyRow).toBeTruthy();
  expect(within(replyRow).queryByText(/```ts/u)).toBeNull();

  // m3: 5s run with 2s tool duration leaves 3s wait (not 5s), and wait spans are hoverable (no pointer-events-none).
  const swimlane = within(dialog.getByRole("region", { name: t("runLogTimelineLabel") }));
  const waitLegend = swimlane.getByText(t("runLogLegendWaiting"));
  expect(waitLegend.parentElement?.textContent).toContain(formatCompactDuration(3_000));
  expect(waitLegend.parentElement?.textContent).not.toContain(formatCompactDuration(5_000));
  const waitSpans = swimlane.getAllByTitle(new RegExp(t("runLogLegendWaiting"), "u"));
  expect(waitSpans.length).toBeGreaterThanOrEqual(2);
  for (const span of waitSpans) {
    expect(span.className).not.toContain("pointer-events-none");
  }
});

test("RunLogModal intersects explicit tool durations strictly within a finished run's [start, end] window (m3)", async () => {
  const start = "2026-12-16T03:00:00.000Z";
  const end = "2026-12-16T03:00:05.000Z"; // fixed 5s finished run
  const run = {
    ...completedRun,
    id: "run-m3-clamped",
    started_at: start,
    finished_at: end,
    created_at: start,
    updated_at: end,
  };
  const events = [
    // Tool starting 1s before runStart and ending at +1s with durationMs=2000 -> intersection with [0s,5s] is 1s, not 2s.
    {
      seq: 1,
      kind: "tool_start",
      payload: { callId: "t-early", name: "early_tool", args: { command: "echo early" } },
      created_at: "2026-12-16T02:59:59.000Z",
    },
    {
      seq: 2,
      kind: "tool_end",
      payload: { callId: "t-early", name: "early_tool", isError: false, result: "ok", durationMs: 2000 },
      created_at: "2026-12-16T03:00:01.000Z",
    },
    // Tool at +4.5s with same end timestamp and durationMs=2000 -> clamped to [4.5s, 5s] (0.5s), must NOT stretch total run to 6.5s.
    {
      seq: 3,
      kind: "tool_start",
      payload: { callId: "t-late", name: "late_tool", args: { command: "echo late" } },
      created_at: "2026-12-16T03:00:04.500Z",
    },
    {
      seq: 4,
      kind: "tool_end",
      payload: { callId: "t-late", name: "late_tool", isError: false, result: "ok", durationMs: 2000 },
      created_at: "2026-12-16T03:00:04.500Z",
    },
  ];

  mountView(<RunLogModal runId={run.id} onClose={vi.fn()} />, url => {
    if (url.pathname === `/api/runs/${run.id}`) return Response.json(run);
    if (url.pathname === `/api/runs/${run.id}/events`) {
      return Response.json({ events, has_more: false, next_after_seq: events.length });
    }
    if (url.pathname === `/api/runs/${run.id}/usage`) return Response.json({ usage: [] });
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  const swimlane = within(await dialog.findByRole("region", { name: t("runLogTimelineLabel") }));
  // Total duration stays 5s (not 6.5s); tools occupy [0s,1s] (1s) + [4.5s,5s] (0.5s) = 1.5s; wait is [1s,4.5s] = 3.5s.
  expect(swimlane.queryAllByText("6.5s")).toHaveLength(0);
  expect(swimlane.getAllByText(formatCompactDuration(5_000)).length).toBeGreaterThanOrEqual(2);
  expect(swimlane.getByText(formatCompactDuration(1_500))).toBeTruthy();
  expect(swimlane.getByRole("button", { name: "early_tool echo early (1.0s)" })).toBeTruthy();
  expect(swimlane.getByRole("button", { name: "late_tool echo late (0.5s)" })).toBeTruthy();
  const waitLegend = swimlane.getByText(t("runLogLegendWaiting"));
  expect(waitLegend.parentElement?.textContent).toContain(formatCompactDuration(3_500));
});

test("RunLogModal keeps fenced code verbatim in step summaries (m2) and caps finished runs at finishedAt for late or synthetic tool ends (m3)", async () => {
  const start = "2026-12-16T03:00:00.000Z";
  const end = "2026-12-16T03:00:05.000Z"; // fixed 5s finished run
  const run = {
    ...completedRun,
    id: "run-r3-m2-m3",
    started_at: start,
    finished_at: end,
    created_at: start,
    updated_at: end,
  };
  const events = [
    // Tool starting at +4.5s with actual end timestamp at +6.5s -> must NOT stretch finished 5s run to 6.5s.
    {
      seq: 1,
      kind: "tool_start",
      payload: { callId: "t-late-end", name: "late_end_tool", args: { command: "echo a" } },
      created_at: "2026-12-16T03:00:04.500Z",
    },
    {
      seq: 2,
      kind: "tool_end",
      payload: { callId: "t-late-end", name: "late_end_tool", isError: false, result: "ok" },
      created_at: "2026-12-16T03:00:06.500Z",
    },
    // Tool starting at +4.5s with no end timestamp and explicit durationMs=2000 -> must NOT stretch finished 5s run to 6.5s.
    {
      seq: 3,
      kind: "tool_end",
      payload: { callId: "t-synth", name: "synth_tool", isError: false, result: "ok", durationMs: 2000 },
      created_at: "2026-12-16T03:00:04.500Z",
    },
    // Fenced code replies with ** and [0](value) must stay verbatim in step summary.
    {
      seq: 4,
      kind: "message",
      payload: { type: "block", text: "```ts\nconst y=a**b**c;\n```" },
      created_at: "2026-12-16T03:00:01.000Z",
    },
    {
      seq: 5,
      kind: "message",
      payload: { type: "block", text: "```ts\nconst y = arr[0](value);\n```" },
      created_at: "2026-12-16T03:00:02.000Z",
    },
  ];

  mountView(<RunLogModal runId={run.id} onClose={vi.fn()} />, url => {
    if (url.pathname === `/api/runs/${run.id}`) return Response.json(run);
    if (url.pathname === `/api/runs/${run.id}/events`) {
      return Response.json({ events, has_more: false, next_after_seq: events.length });
    }
    if (url.pathname === `/api/runs/${run.id}/usage`) return Response.json({ usage: [] });
  });

  const dialog = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  const swimlane = within(await dialog.findByRole("region", { name: t("runLogTimelineLabel") }));
  expect(swimlane.queryAllByText("6.5s")).toHaveLength(0);
  expect(swimlane.getAllByText(formatCompactDuration(5_000)).length).toBeGreaterThanOrEqual(2);
  expect(swimlane.getByRole("button", { name: "late_end_tool echo a (0.5s)" })).toBeTruthy();

  const list = within(dialog.getByRole("list", { name: t("runSteps") }));
  expect(list.getByRole("button", { name: /const y=a\*\*b\*\*c;/u })).toBeTruthy();
  expect(list.getByRole("button", { name: /const y = arr\[0\]\(value\);/u })).toBeTruthy();
});
