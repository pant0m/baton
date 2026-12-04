import { AgentSchema, createApiClient, workKeys, type RunStatus } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, me, setup, workspace } from "../test-support";
import { RunLiveActivity } from "../shared/run-live-activity";
import { Timeline } from "./timeline";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const timestamp = "2026-11-30T10:00:00Z";

function mountLive(
  node: React.ReactNode,
  respond?: (url: URL, method: string) => Response | undefined,
) {
  const requests: string[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    requests.push(url.pathname);
    const custom = respond?.(url, method);
    if (custom) return custom;
    if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (url.pathname === "/api/members") {
      return Response.json({ members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" }] });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    requests,
    fetch,
    ...setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}>{node}</WorkspaceGuard></AuthGuard>,
      { api, cachedMe: me },
    ),
  };
}

test.each([
  { status: "queued" as RunStatus, expected: t("runLiveQueued") },
  { status: "claimed" as RunStatus, expected: t("runLiveClaimed") },
])("renders $status status copy without fetching run events", async ({ status, expected }) => {
  const { requests } = mountLive(
    <RunLiveActivity run={{ id: "run-idle", status }} onOpenFullLog={vi.fn()} />,
  );

  expect(await screen.findByText(expected)).toBeTruthy();
  expect(requests.filter(path => path.includes("/events"))).toEqual([]);
});

test("renders awaiting output copy when running has no visible steps and filters protocol noise", async () => {
  const noiseEvents = [
    { seq: 1, kind: "other", payload: { type: "protocol_debug" }, created_at: "2026-11-30T10:00:01Z" },
    {
      seq: 2,
      kind: "message",
      payload: { type: "turn_end", texts: [], thinkings: [], unsupported: [{ type: "redacted_thinking" }] },
      created_at: "2026-11-30T10:00:02Z",
    },
  ];
  const { requests } = mountLive(
    <RunLiveActivity run={{ id: "run-empty", status: "running" }} onOpenFullLog={vi.fn()} />,
    url => {
      if (url.pathname === "/api/runs/run-empty/events") {
        return Response.json({ events: noiseEvents, has_more: false, next_after_seq: noiseEvents.length });
      }
    },
  );

  expect(await screen.findByText(t("runLiveAwaitingOutput"))).toBeTruthy();
  await waitFor(() => expect(requests).toContain("/api/runs/run-empty/events"));
  expect(screen.queryByRole("button", { name: t("runLiveExpand") })).toBeNull();
});

test("shows active running tool summary, filters noise, expands latest 6 steps, and opens full log", async () => {
  const onOpenFullLog = vi.fn();
  const events = [
    { seq: 1, kind: "thinking", payload: { type: "block", text: "Step 1 initial analysis" }, created_at: "2026-11-30T10:00:01Z" },
    { seq: 2, kind: "tool_start", payload: { callId: "c1", name: "read_file", args: { path: "old/first.ts" } }, created_at: "2026-11-30T10:00:02Z" },
    { seq: 3, kind: "tool_end", payload: { callId: "c1", isError: false, durationMs: 80 }, created_at: "2026-11-30T10:00:02.080Z" },
    { seq: 4, kind: "other", payload: { type: "protocol_noise" }, created_at: "2026-11-30T10:00:03Z" },
    { seq: 5, kind: "tool_start", payload: { callId: "c2", name: "grep", args: { pattern: "run_started" } }, created_at: "2026-11-30T10:00:04Z" },
    { seq: 6, kind: "tool_end", payload: { callId: "c2", isError: true, durationMs: 220 }, created_at: "2026-11-30T10:00:04.220Z" },
    { seq: 7, kind: "thinking", payload: { type: "block", text: "Investigate server handler" }, created_at: "2026-11-30T10:00:05Z" },
    { seq: 8, kind: "tool_start", payload: { callId: "c3", name: "run_command", args: { command: "go test ./internal/..." } }, created_at: "2026-11-30T10:00:06Z" },
    { seq: 9, kind: "tool_end", payload: { callId: "c3", isError: false, durationMs: 1400 }, created_at: "2026-11-30T10:00:07.400Z" },
    {
      seq: 10,
      kind: "message",
      payload: { type: "turn_end", texts: ["Draft reply summary"], unsupported: [{ type: "image" }] },
      created_at: "2026-11-30T10:00:08Z",
    },
    { seq: 11, kind: "status", payload: { phase: "turn_end", willRetry: false }, created_at: "2026-11-30T10:00:09Z" },
    { seq: 12, kind: "tool_start", payload: { callId: "c4", name: "read_file", args: { path: "server/internal/service/chat.go" } }, created_at: "2026-11-30T10:00:10Z" },
  ];

  mountLive(
    <RunLiveActivity run={{ id: "run-live", status: "running" }} onOpenFullLog={onOpenFullLog} />,
    url => {
      if (url.pathname === "/api/runs/run-live/events") {
        return Response.json({ events, has_more: false, next_after_seq: events.length });
      }
    },
  );

  // Active unfinished tool preview in compact strip.
  expect(await screen.findByText("read_file server/internal/service/chat.go")).toBeTruthy();
  expect(screen.getByText(t("runLiveExecutingPrefix"))).toBeTruthy();

  // 8 visible steps total (7 completed + 1 active running tool); protocol_noise and unsupported_blocks excluded.
  expect(screen.getByText(t("runLiveCompletedSteps", { count: 7 }))).toBeTruthy();

  // Collapsed by default.
  expect(screen.queryByRole("list", { name: t("runLiveRecentSteps") })).toBeNull();
  const expandButton = screen.getByRole("button", { name: t("runLiveExpand") });
  expect(expandButton.getAttribute("aria-expanded")).toBe("false");

  // Expand to inspect latest 6 visible steps only.
  fireEvent.click(expandButton);
  const collapseButton = screen.getByRole("button", { name: t("runLiveCollapse") });
  expect(collapseButton.getAttribute("aria-expanded")).toBe("true");

  const list = within(await screen.findByRole("list", { name: t("runLiveRecentSteps") }));
  expect(list.getAllByRole("listitem")).toHaveLength(6);

  // Oldest 2 visible steps (Step 1 initial analysis, old/first.ts) and noise are omitted.
  expect(list.queryByText(/Step 1 initial analysis/u)).toBeNull();
  expect(list.queryByText(/old\/first\.ts/u)).toBeNull();
  expect(list.queryByText(/protocol_noise/u)).toBeNull();
  expect(list.queryByText(/unsupported_blocks/u)).toBeNull();

  // Latest 6 visible steps include error tool, thinking, completed tool, reply, status, and running tool.
  expect(list.getByText("grep")).toBeTruthy();
  expect(list.getByText(t("runToolError"))).toBeTruthy();
  expect(list.getByText("Investigate server handler")).toBeTruthy();
  expect(list.getByText("run_command")).toBeTruthy();
  expect(list.getByText("1.4s")).toBeTruthy();
  expect(list.getByText("Draft reply summary")).toBeTruthy();
  expect(list.getByText(t("runStatusAgentEnded"))).toBeTruthy();
  expect(list.getByText("read_file")).toBeTruthy();
  expect(list.getByText(t("runToolRunning"))).toBeTruthy();

  // Footer button calls onOpenFullLog with total visible step count (8).
  const fullLogButton = screen.getByRole("button", { name: t("runLiveViewAllSteps", { count: 8 }) });
  fireEvent.click(fullLogButton);
  expect(onOpenFullLog).toHaveBeenCalledTimes(1);

  // Collapse hides the step list again.
  fireEvent.click(collapseButton);
  expect(screen.queryByRole("list", { name: t("runLiveRecentSteps") })).toBeNull();
});

test("shows latest completed thinking/reply step when no tool is currently running", async () => {
  const events = [
    { seq: 1, kind: "tool_start", payload: { callId: "c1", name: "read_file", args: { path: "README.md" } }, created_at: "2026-11-30T10:00:01Z" },
    { seq: 2, kind: "tool_end", payload: { callId: "c1", isError: false, durationMs: 50 }, created_at: "2026-11-30T10:00:01.050Z" },
    { seq: 3, kind: "message", payload: { type: "block", text: "Summarizing implementation plan\nsecond line" }, created_at: "2026-11-30T10:00:02Z" },
  ];

  mountLive(
    <RunLiveActivity run={{ id: "run-reply", status: "running" }} onOpenFullLog={vi.fn()} />,
    url => {
      if (url.pathname === "/api/runs/run-reply/events") {
        return Response.json({ events, has_more: false, next_after_seq: events.length });
      }
    },
  );

  expect(await screen.findByText("Summarizing implementation plan")).toBeTruthy();
  expect(screen.queryByText(t("runLiveExecutingPrefix"))).toBeNull();
  expect(screen.getByText(t("runLiveCompletedSteps", { count: 2 }))).toBeTruthy();
});

test("previews Antigravity CommandLine and Path tool arguments cleanly instead of raw JSON", async () => {
  const events = [
    {
      seq: 1,
      kind: "tool_start",
      payload: { callId: "agy-1", name: "read_file", args: { Path: "/repo/packages/views/issues/timeline.tsx", StartLine: 1 } },
      created_at: "2026-11-30T10:00:01Z",
    },
    { seq: 2, kind: "tool_end", payload: { callId: "agy-1", isError: false, durationMs: 42 }, created_at: "2026-11-30T10:00:01.042Z" },
    {
      seq: 3,
      kind: "tool_start",
      payload: { callId: "agy-2", name: "run_command", args: { CommandLine: "pnpm --filter @baton/views test", WaitMsBeforeAsync: 5000 } },
      created_at: "2026-11-30T10:00:02Z",
    },
  ];

  mountLive(
    <RunLiveActivity run={{ id: "run-agy", status: "running" }} onOpenFullLog={vi.fn()} />,
    url => {
      if (url.pathname === "/api/runs/run-agy/events") {
        return Response.json({ events, has_more: false, next_after_seq: events.length });
      }
    },
  );

  // Active running CommandLine tool renders the command directly, not JSON.
  expect(await screen.findByText("run_command pnpm --filter @baton/views test")).toBeTruthy();
  expect(screen.queryByText(/WaitMsBeforeAsync/u)).toBeNull();

  // Expand to verify completed Path tool step also displays clean path preview.
  fireEvent.click(screen.getByRole("button", { name: t("runLiveExpand") }));
  const list = within(await screen.findByRole("list", { name: t("runLiveRecentSteps") }));
  expect(list.getByText("/repo/packages/views/issues/timeline.tsx")).toBeTruthy();
  expect(list.getByText("pnpm --filter @baton/views test")).toBeTruthy();
  expect(list.queryByText(/StartLine/u)).toBeNull();
});

test("Timeline renders RunLiveActivity for active runs, opens RunLogModal from it, and displays run_started activity", async () => {
  const issueId = "issue-live-1";
  const runningRun = {
    id: "run-active-1",
    workspace_id: workspace.id,
    scope: "issue",
    issue_id: issueId,
    chat_id: null,
    squad_id: null,
    agent_id: activeAgent.id,
    runtime_id: null,
    trigger_kind: "assign",
    triggered_by_type: "member",
    triggered_by_id: "alice",
    status: "running",
    attempt: 1,
    retry_of_run_id: null,
    failure_kind: "",
    failure_message: "",
    claimed_at: timestamp,
    started_at: timestamp,
    finished_at: null,
    last_heartbeat_at: timestamp,
    created_at: timestamp,
    updated_at: timestamp,
  };
  const completedRun = {
    ...runningRun,
    id: "run-done-1",
    status: "completed",
    created_at: "2026-11-30T09:50:00Z",
    started_at: "2026-11-30T09:50:00Z",
    finished_at: "2026-11-30T09:51:00Z",
    updated_at: "2026-11-30T09:51:00Z",
  };
  const activeEvents = [
    { seq: 1, kind: "tool_start", payload: { callId: "c1", name: "run_command", args: { command: "pnpm test" } }, created_at: "2026-11-30T10:00:05Z" },
  ];

  const { requests } = mountLive(
    <Timeline
      issueId={issueId}
      apiBase="https://baton.test"
      assignee={{ type: "agent", id: activeAgent.id }}
      agents={[AgentSchema.parse(activeAgent)]}
      members={[{ userId: "alice", name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }]}
      membersReady
      statuses={[
        { key: "todo", name: "待办", category: "unstarted", position: 0, isBuiltin: true, color: "#71717a" },
        { key: "in_progress", name: "进行中", category: "started", position: 1, isBuiltin: true, color: "#2563eb" },
      ]}
      projects={[]}
    />,
    url => {
      if (url.pathname === `/api/issues/${issueId}/comments`) {
        return Response.json({ comments: [] });
      }
      if (url.pathname === `/api/issues/${issueId}/activities`) {
        return Response.json({
          activities: [{
            id: "12345678-dddd-4ddd-addd-123456789abc",
            issue_id: issueId,
            actor: { type: "agent", id: activeAgent.id },
            created_at: "2026-11-30T10:00:01Z",
            action: "status_changed",
            details: { from: "todo", to: "in_progress", reason: "run_started" },
          }],
        });
      }
      if (url.pathname === `/api/issues/${issueId}/runs`) {
        const status = url.searchParams.get("status");
        if (status === "running") return Response.json({ runs: [runningRun], next_cursor: null });
        if (status) return Response.json({ runs: [], next_cursor: null });
        return Response.json({ runs: [runningRun, completedRun], next_cursor: null });
      }
      if (url.pathname === `/api/runs/${runningRun.id}/events`) {
        return Response.json({ events: activeEvents, has_more: false, next_after_seq: activeEvents.length });
      }
      if (url.pathname === `/api/runs/${runningRun.id}`) {
        return Response.json(runningRun);
      }
      if (url.pathname === `/api/runs/${runningRun.id}/usage`) {
        return Response.json({ usage: [] });
      }
    },
  );

  // Timeline renders run_started auto-status activity line.
  expect(await screen.findByText(t("runStartedAutoStatus", { to: t("statusInProgress") }))).toBeTruthy();

  // Active running card renders live activity strip, while completed run does not fetch events.
  expect(await screen.findByText("run_command pnpm test")).toBeTruthy();
  expect(screen.getByText(t("runLiveStepCount", { count: 1 }))).toBeTruthy();
  expect(requests).not.toContain(`/api/runs/${completedRun.id}/events`);

  // Expand live activity and click "查看全部 1 步完整日志 →" to open RunLogModal.
  fireEvent.click(screen.getByRole("button", { name: t("runLiveExpand") }));
  fireEvent.click(await screen.findByRole("button", { name: t("runLiveViewAllSteps", { count: 1 }) }));

  expect(await screen.findByRole("dialog", { name: t("runLogModalTitle") })).toBeTruthy();
});

test("a comment-triggered run lives in its thread until the agent replies", async () => {
  const issueId = "issue-thread";
  const runId = "12345678-eeee-4eee-aeee-123456789abc";
  const run = {
    id: runId, workspace_id: workspace.id, issue_id: issueId, agent_id: activeAgent.id, runtime_id: null,
    trigger_kind: "reply", triggered_by_type: "member", triggered_by_id: "alice", status: "running", attempt: 1,
    retry_of_run_id: null, failure_kind: "", failure_message: "", claimed_at: timestamp, started_at: timestamp,
    finished_at: null, last_heartbeat_at: timestamp, created_at: timestamp, updated_at: timestamp, trigger_comment_id: "root",
  };
  const root = {
    id: "root", issue_id: issueId, root_id: null, reply_to_id: null, is_note: false, deleted: false, revision: 1,
    author: { type: "member", id: "alice" }, body: "Please check the release", mentions: [], created_at: timestamp, updated_at: timestamp,
  };
  const reply = {
    ...root, id: "reply", root_id: root.id, reply_to_id: root.id, author: { type: "agent", id: activeAgent.id },
    body: "The release is ready", source_run_id: runId, created_at: "2026-11-30T10:00:01Z",
  };
  let answered = false;
  const { client } = mountLive(
    <Timeline issueId={issueId} apiBase="" assignee={{ type: "agent", id: activeAgent.id }}
      agents={[AgentSchema.parse(activeAgent)]} members={[]} membersReady statuses={[]} projects={[]} />,
    url => {
      if (url.pathname.endsWith("/comments")) return Response.json({ comments: answered ? [root, reply] : [root] });
      if (url.pathname.endsWith("/activities")) return Response.json({ activities: [{
        id: "12345678-dddd-4ddd-addd-123456789abc", issue_id: issueId, actor: reply.author,
        action: "status_changed", details: { from: "todo", to: "in_progress", run_id: runId },
        created_at: timestamp,
      }] });
      if (url.pathname.endsWith("/runs")) {
        const status = url.searchParams.get("status");
        return Response.json({ runs: !status || status === "running" ? [run] : [], next_cursor: null });
      }
      if (url.pathname.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    },
  );

  const comment = await screen.findByRole("region", { name: "评论与执行" });
  const thread = within(comment);
  expect(await thread.findByRole("button", { name: t("runStop") })).toBeTruthy();
  expect(thread.getByRole("button", { name: t("runFullLog") })).toBeTruthy();
  expect(thread.getByRole("textbox", { name: t("issueReplyBody") })).toBeTruthy();
  expect(thread.getByText(t("issueActivityCount", { count: 1 }))).toBeTruthy();
  answered = true;
  await act(async () => { await client.invalidateQueries({ queryKey: workKeys.comments(workspace.id, issueId) }); });
  expect(await thread.findByText(reply.body)).toBeTruthy();
  expect(thread.queryByRole("button", { name: t("runStop") })).toBeNull();
});
