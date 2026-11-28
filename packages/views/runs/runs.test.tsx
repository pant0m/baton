import { ApiError, applyRealtimeEvents, createApiClient, getCurrentWorkspaceId, RunEventPageSchema, RunSchema } from "@baton/core";
import { onlineManager } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { AuthGuard } from "../layout/auth-guard";
import { WorkspaceGuard } from "../layout/workspace-guard";
import { failure, mountSettings } from "../settings/settings-test-support";
import { archivedAgent, click, me, setup, workspace } from "../test-support";
import { RunDetailPage } from "./run-detail-page";
import { RunStatusBadge, runStatusTones, RunStopButton, runTriggerLabel } from "./run-display";
import { RunEventStream } from "./run-event-stream";

const time = "2026-11-27T00:00:00Z";
const run = {
  id: "run", workspace_id: workspace.id, issue_id: "issue", agent_id: archivedAgent.id,
  runtime_id: "runtime", trigger_kind: "retry", triggered_by_type: "member", triggered_by_id: "alice",
  status: "running", attempt: 2, retry_of_run_id: "prior", failure_kind: "", failure_message: "",
  created_at: time, updated_at: time, started_at: time, claimed_at: time, finished_at: null, last_heartbeat_at: time,
};
const runtime = {
  id: "runtime", workspace_id: workspace.id, owner_user_id: "alice", machine_id: "machine", machine_name: "Desk",
  cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 1, boot_id: "boot", generation: 1, last_heartbeat_at: time,
  created_at: time, updated_at: time, online: true,
};
const usage = { provider: "Provider", model: "Model", input_tokens: 10, output_tokens: 20, cache_read_tokens: 7,
  cache_write_tokens: 8, total_tokens: 45, cost_usd: null, observation_seq: 7 };
const event = (kind: string, payload: unknown, created_at = time) => ({ kind, payload, created_at });
const delta = (kind: "message" | "thinking", value: string) => event(kind, {
  type: "message_update", assistantMessageEvent: {
    type: kind === "message" ? "text_delta" : "thinking_delta", delta: value, contentIndex: 0,
  },
});
const events = [
  delta("thinking", "Think "), delta("thinking", "ahead"),
  delta("message", "Draft "), delta("message", "response"),
  event("tool_start", { type: "tool_execution_start", toolCallId: "call", toolName: "search", args: { term: "Baton" } }),
  event("tool_update", { type: "tool_execution_update", toolCallId: "call", partial: true }),
];
const tail = [
  event("message", { type: "message_end", message: { role: "assistant", content: [
    { type: "thinking", thinking: "Think ahead" }, { type: "text", text: "Final response" },
  ] } }),
  event("tool_end", { type: "tool_execution_end", toolCallId: "call", isError: false,
    result: { content: [{ type: "text", text: "Search result" }], details: { truncation: { truncated: true } } },
  }, "2026-11-27T00:00:01.200Z"),
  event("tool_end", { type: "tool_execution_end", toolCallId: "standalone", toolName: "inspect",
    isError: true, result: "Read failed", durationMs: 30 }),
  event("status", { type: "agent_settled", aborted: false }),
  event("future_event", ["forward-compatible"]),
  event("error", null),
];

afterEach(() => vi.unstubAllGlobals());

function wideScreen() {
  vi.stubGlobal("matchMedia", () => Object.assign(new EventTarget(), { matches: true }));
}

const stepButton = (name: string) => screen.getByRole("button", { name: new RegExp(name, "u") });
const timeline = () => screen.getByRole("list", { name: tCollab("runSteps") });

test("run detail streams assistant and tool events, renders usage, and can stop a run", async () => {
  wideScreen();
  let current = run;
  let log = events;
  const { client, fetch, writes } = mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, (path, method, _body, search) => {
    if (path === "/api/agents") return Response.json({ agents: [archivedAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === "/api/runs/run") return Response.json(current);
    if (path.endsWith("/cancel") && method === "POST") {
      current = { ...run, status: "cancelled", failure_kind: "cancelled", failure_message: "Stopped locally" };
      return Response.json(current);
    }
    if (path.endsWith("/events")) {
      const after = Number(search.get("after_seq"));
      const end = Math.min(log.length, after + 4);
      return Response.json({ events: log.slice(after, end).map((entry, index) => ({ ...entry, seq: after + index + 1 })),
        has_more: end < log.length, next_after_seq: end });
    }
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path.endsWith("/usage")) return Response.json({ usage: [usage, { ...usage, model: "Paid", total_tokens: 145, cost_usd: 0.0123 }] });
    return failure("unexpected", 500);
  });
  await screen.findByRole("button", { name: /search/u });
  expect(await screen.findByText(format(t("agentArchivedName"), { name: archivedAgent.name }))).toBeTruthy();
  expect(await screen.findByText("Desk")).toBeTruthy();
  expect(screen.getByRole("link", { name: t("runBackToIssue") }).getAttribute("href")).toBe("/acme-inc/issues/issue");
  expect(screen.getByRole("link", { name: t("runRetryOf") }).getAttribute("href")).toBe("/acme-inc/runs/prior");
  expect(stepButton("search").getAttribute("aria-current")).toBe("step");
  expect(within(stepButton("search")).getByText(t("runToolRunning"))).toBeTruthy();
  expect(await screen.findByText("190")).toBeTruthy();
  expect(screen.getByText("$0.0123（部分）")).toBeTruthy();
  fireEvent.click(screen.getByText(t("runUsageByModel")));
  const table = screen.getByRole("table");
  expect(within(table).getByText(t("runUnknown"))).toBeTruthy();
  expect(within(table).getByText("$0.0123")).toBeTruthy();
  expect(within(table).getByText("145")).toBeTruthy();
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).searchParams.get("include_archived") === "true")).toBe(true);

  fireEvent.click(stepButton(tCollab("runStepReply")));
  expect(screen.getByText("Draft response")).toBeTruthy();
  log = [...events, ...tail];
  act(() => applyRealtimeEvents(client, workspace.id, [{
    type: "run_event:created", workspace_id: workspace.id, actor: null, payload: { run_id: run.id },
  }]));
  expect(await screen.findByText("Final response")).toBeTruthy();
  expect(stepButton(tCollab("runStepReply")).getAttribute("aria-current")).toBe("step");
  expect(screen.queryByText("Draft response")).toBeNull();

  fireEvent.keyDown(stepButton(tCollab("runStepReply")), { key: "ArrowUp" });
  expect(document.activeElement).toBe(stepButton(t("runThinking")));
  expect(screen.getByText("Think ahead")).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: tCollab("runStepType") }), { target: { value: "tool" } });
  expect(within(timeline()).getAllByRole("button")).toHaveLength(2);
  expect(stepButton("inspect").getAttribute("aria-current")).toBe("step");
  expect(within(stepButton("inspect")).getByText(t("runToolError"))).toBeTruthy();
  expect(screen.getByText("Read failed")).toBeTruthy();
  fireEvent.click(stepButton("search"));
  const search = stepButton("search");
  expect(within(search).getByText(t("runToolCompleted"))).toBeTruthy();
  expect(within(search).getByText(format(t("runSeconds"), { value: "1.2" }))).toBeTruthy();
  expect(search.querySelector("time")?.dateTime).toBe(time);
  expect(screen.getByText(t("runToolTruncated"))).toBeTruthy();
  expect(screen.getByText(/Baton/)).toBeTruthy();
  expect(screen.getByText(/Search result/)).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: tCollab("runStepType") }), { target: { value: "other" } });
  expect(screen.getByText(/forward-compatible/)).toBeTruthy();
  expect(screen.queryByText("future_event")).toBeNull();

  click(t("runStop"));
  await waitFor(() => expect(screen.queryByRole("button", { name: t("runStop") })).toBeNull());
  expect(screen.getByText(t("runCancelled"))).toBeTruthy();
  expect(screen.getByText(/Stopped locally/)).toBeTruthy();
  expect(writes).toEqual([{ path: "/api/runs/run/cancel", method: "POST", body: undefined }]);
});

function renderEvents(entries: ReturnType<typeof event>[]) {
  return RunEventPageSchema.parse({
    events: entries.map((entry, index) => ({ ...entry, seq: index + 1 })),
    has_more: false, next_after_seq: entries.length,
  }).events;
}

const finalMessage = (content: unknown[], errorMessage?: string) =>
  event("message", { type: "message_end", message: { role: "assistant", content, ...(errorMessage ? { errorMessage } : {}) } });

test.each(["tool_start", "tool_update"])("a late %s fills the existing terminal tool card", kind => {
  render(<RunEventStream events={renderEvents([
    event("tool_end", { toolCallId: "late", isError: true, result: "Failed result" }),
    event(kind, { toolCallId: "late", toolName: "Late tool", args: { target: "example" } }),
  ])} />);
  const rows = screen.getAllByRole("listitem");
  expect(rows).toHaveLength(1);
  expect(within(rows[0]!).getByRole("button", { name: /Late tool/u }).getAttribute("aria-expanded")).toBe("true");
  expect(within(rows[0]!).getByText(t("runToolError"))).toBeTruthy();
  expect(within(rows[0]!).getByText("Failed result")).toBeTruthy();
  expect(within(rows[0]!).getByText(/example/)).toBeTruthy();
  expect(screen.queryByText(t("runToolRunning"))).toBeNull();
});

test.each([false, true])("preserves unknown final blocks alongside any recognized blocks (mixed: %s)", mixed => {
  const unknown = { type: "future_block", detail: "Future detail" };
  const recognized = [{ type: "text", text: "Final text" }, { type: "thinking", thinking: "Final thought" }];
  render(<RunEventStream events={renderEvents([finalMessage(mixed ? [...recognized, unknown] : [unknown])])} />);
  expect(screen.getByText(/Future detail/)).toBeTruthy();
  if (mixed) {
    expect(screen.getByText(/Future detail/).textContent).not.toContain("Final text");
    fireEvent.click(stepButton(tCollab("runStepReply")));
    expect(screen.getAllByText("Final text")).toHaveLength(1);
    fireEvent.click(stepButton(t("runThinking")));
    expect(screen.getAllByText("Final thought")).toHaveLength(1);
  }
});

test("a standalone final with text and an error keeps distinct keys when another turn arrives", () => {
  const errors = vi.spyOn(console, "error").mockImplementation(() => {});
  try {
    const first = finalMessage([{ type: "text", text: "First turn" }], "Final error");
    const { rerender } = render(<RunEventStream events={renderEvents([first])} />);
    rerender(<RunEventStream events={renderEvents([first, finalMessage([{ type: "text", text: "Second turn" }])])} />);
    expect(screen.getByText("Second turn")).toBeTruthy();
    fireEvent.click(stepButton(t("runLogError")));
    expect(screen.getByText("Final error")).toBeTruthy();
    fireEvent.click(screen.getAllByRole("button", { name: new RegExp(tCollab("runStepReply"), "u") })[0]!);
    expect(screen.getByText("First turn")).toBeTruthy();
    expect(errors).not.toHaveBeenCalled();
  } finally {
    errors.mockRestore();
  }
});

test("wide timeline follows new steps at the tail and keeps an older selection", () => {
  wideScreen();
  const entries = [delta("message", "First reply"), event("status", { type: "agent_settled" }),
    event("error", { message: "Latest error" }), event("status", { type: "agent_settled", aborted: true })];
  const { rerender } = render(<RunEventStream events={renderEvents(entries.slice(0, 1))} />);
  expect(stepButton(tCollab("runStepReply")).getAttribute("aria-current")).toBe("step");

  rerender(<RunEventStream events={renderEvents(entries.slice(0, 2))} />);
  expect(stepButton(tCollab("runEventStatus")).getAttribute("aria-current")).toBe("step");
  fireEvent.click(stepButton(tCollab("runStepReply")));
  rerender(<RunEventStream events={renderEvents(entries.slice(0, 3))} />);
  expect(screen.getByText("First reply")).toBeTruthy();
  expect(screen.queryByText("Latest error")).toBeNull();

  fireEvent.click(stepButton(t("runLogError")));
  rerender(<RunEventStream events={renderEvents(entries)} />);
  expect(screen.getByText(t("runStatusAborted"))).toBeTruthy();
  expect(screen.queryByText("Latest error")).toBeNull();
});

test("narrow timeline renders only the expanded detail inside its step", () => {
  render(<RunEventStream events={renderEvents([
    delta("message", "Reply body"), event("error", { message: "Error body" }),
  ])} />);
  const [reply, error] = within(timeline()).getAllByRole("listitem");
  expect(within(error!).getByText("Error body")).toBeTruthy();
  expect(stepButton(t("runLogError")).getAttribute("aria-expanded")).toBe("true");
  expect(screen.queryByText("Reply body")).toBeNull();

  fireEvent.click(stepButton(tCollab("runStepReply")));
  expect(within(reply!).getByText("Reply body")).toBeTruthy();
  expect(stepButton(tCollab("runStepReply")).getAttribute("aria-expanded")).toBe("true");
  expect(screen.queryByText("Error body")).toBeNull();

  fireEvent.click(stepButton(tCollab("runStepReply")));
  expect(stepButton(tCollab("runStepReply")).getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByText("Reply body")).toBeNull();
});

test("the running summary ticks from the start time and sums reported costs including zero", async () => {
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
  vi.setSystemTime(new Date(time));
  try {
    mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, path => {
      if (path === "/api/runs/run") return Response.json(run);
      if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
      if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
      if (path.endsWith("/usage")) return Response.json({ usage: [
        { ...usage, cost_usd: 0.0123 }, { ...usage, model: "Second", cost_usd: 0.0234 },
        { ...usage, model: "Free", cost_usd: 0 },
      ] });
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [] });
      return failure("unexpected", 500);
    });
    expect(await screen.findByText("$0.0357")).toBeTruthy();
    expect(screen.getByText("135")).toBeTruthy();
    expect(screen.getByText(format(t("runMilliseconds"), { value: 0 }))).toBeTruthy();
    act(() => vi.advanceTimersByTime(2_000));
    expect(screen.getByText(format(t("runSeconds"), { value: 2 }))).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});

test("the Stop control resumes an offline cancellation under the original workspace header", async () => {
  const other = { ...workspace, id: "two", slug: "another" };
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ ...run, status: "cancelled" }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: getCurrentWorkspaceId });
  function SwitchWorkspace() {
    const [slug, setSlug] = useState<string>(workspace.slug);
    return <>
      <button type="button" onClick={() => setSlug(other.slug)}>Switch workspace</button>
      <WorkspaceGuard slug={slug}>{slug === workspace.slug && <RunStopButton run={RunSchema.parse(run)} />}</WorkspaceGuard>
    </>;
  }
  const { client } = setup(<AuthGuard><SwitchWorkspace /></AuthGuard>,
    { api, cachedMe: { ...me, workspaces: [workspace, other] } });
  await screen.findByRole("button", { name: t("runStop") });
  onlineManager.setOnline(false);
  try {
    click(t("runStop"));
    await waitFor(() => expect(client.getMutationCache().getAll()[0]?.state.isPaused).toBe(true));
    click("Switch workspace");
    await waitFor(() => expect(getCurrentWorkspaceId()).toBe(other.id));
    expect(fetch).not.toHaveBeenCalled();
    await act(async () => {
      onlineManager.setOnline(true);
      await client.resumePausedMutations();
    });
    expect(fetch).toHaveBeenCalledTimes(1);
    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(url).toBe("https://baton.test/api/runs/run/cancel");
    expect(init?.method).toBe("POST");
    expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(workspace.id);
  } finally {
    onlineManager.setOnline(true);
  }
});

test("localizes failure messages and renders error events with actual line breaks", async () => {
  const message = "First line\n  Indented line";
  mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, path => {
    if (path === "/api/runs/run") return Response.json({
      ...run, status: "failed", failure_kind: "transient", failure_message: "run failed (runtime heartbeat expired)",
    });
    if (path.endsWith("/events")) return Response.json({
      events: [{ ...event("error", { message, internal: "unused" }), seq: 1 }], has_more: false, next_after_seq: 1,
    });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });
  const banner = await screen.findByRole("alert");
  expect(within(banner).getByText("临时故障")).toBeTruthy();
  expect(within(banner).getByText("运行失败：执行端心跳超时")).toBeTruthy();
  const log = await screen.findByText(message, { normalizer: value => value });
  expect(log).toHaveProperty("textContent", message);
  expect(screen.queryByText(/unused/)).toBeNull();
});

test.each([
  ["failed", "未能送达", "作为新运行发送"],
  ["uncertain", "送达状态未确认", "作为新运行重新发送"],
] as const)("a %s steer input can be recovered as a new run", async (status, label, recover) => {
  const input = { id: "steer", run_id: run.id, kind: "steer_comment", author_type: "member", author_id: "alice",
    body: "Please check this too", status, created_at: time };
  const recovered = { ...input, status: "fallback_queued", fallback_run_id: "fallback" };
  let resent = false;
  const { writes } = mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, (path, method) => {
    if (path === "/api/runs/run") return Response.json({ ...run, status: "completed" });
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [resent ? recovered : input,
      { ...input, id: "pending", status: "pending", body: "On its way" },
      { ...input, id: "delivered", status: "delivered", body: "Acknowledged" },
      { ...input, id: "superseded", status: "superseded", body: "Replaced" },
      { ...input, id: "coalesced", kind: "coalesced_comment", status: "delivered", body: "Bundled" },
    ] });
    if (path === "/api/runs/run/inputs/steer/fallback" && method === "POST") {
      resent = true;
      return Response.json({ input: recovered, run: { ...run, id: "fallback", status: "queued" } });
    }
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });
  const button = await screen.findByRole("button", { name: recover });
  const row = button.closest("li");
  if (!row) throw new Error("Expected a run input row");
  expect(within(row).getByText(label)).toBeTruthy();
  expect(screen.getByText("正在送达...")).toBeTruthy();
  expect(screen.getAllByText("已送达当前运行")).toHaveLength(2);
  expect(screen.getByText("已被重启替代")).toBeTruthy();
  expect(screen.getByText("Bundled")).toBeTruthy();
  fireEvent.click(button);
  expect((await within(row).findByRole("link", { name: t("runViewLogs") })).getAttribute("href")).toBe("/acme-inc/runs/fallback");
  expect(within(row).getByText("已转为新运行")).toBeTruthy();
  expect(writes).toEqual([{ path: "/api/runs/run/inputs/steer/fallback", method: "POST", body: undefined }]);
});

test("localizes all Plan 4 run trigger kinds and maps validation_error in errorMessage", () => {
  const cases = [
    ["assign", "runTriggerAssign"],
    ["workflow", "runTriggerWorkflow"],
    ["mention", "runTriggerMention"],
    ["reply", "runTriggerReply"],
    ["squad_dispatch", "runTriggerSquadDispatch"],
    ["squad_handoff", "runTriggerSquadHandoff"],
    ["squad_escalation", "runTriggerSquadEscalation"],
    ["chat", "runTriggerChat"],
    ["retry", "runTriggerRetry"],
    ["restart", "runTriggerRestart"],
    ["followup", "runTriggerFollowup"],
    ["future_trigger_kind", "runTriggerUnknown"],
  ] as const;
  for (const [kind, key] of cases) {
    expect(runTriggerLabel(kind)).toBe(tCollab(key));
  }

  expect(errorMessage(new ApiError("bad", { status: 400, code: "validation" }))).toBe(t("errorValidation"));
  expect(errorMessage(new ApiError("bad", { status: 400, code: "validation_error" }))).toBe(t("errorValidation"));
  expect(errorMessage(new ApiError("old daemon", { status: 422, code: "runtime_worktree_unsupported" }))).toBe(t("errorRuntimeWorktreeUnsupported"));
});

test("run detail renders worktree delivered branch, leftover ref, copy controls, and localized worktree errors", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, path => {
    if (path === "/api/runs/run") return Response.json({
      ...run,
      status: "failed",
      failure_kind: "permanent",
      failure_message: "run failed (local directory is not a git repository)",
      branch_name: "baton/pi/BAT-42",
      leftover_ref: "refs/baton/leftovers/baton/pi/BAT-42/run",
    });
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });
  expect(await screen.findByText("baton/pi/BAT-42")).toBeTruthy();
  expect(screen.getByText("refs/baton/leftovers/baton/pi/BAT-42/run")).toBeTruthy();
  expect(screen.getByText(tCollab("runLeftoverRefHint"))).toBeTruthy();
  expect(screen.getByText(tCollab("runFailedWorktreeNotGitRepo"))).toBeTruthy();
  click(tCollab("runCopyBranch"));
  expect(writeText).toHaveBeenCalledWith("baton/pi/BAT-42");
  click(tCollab("runCopyLeftoverRef"));
  expect(writeText).toHaveBeenCalledWith("refs/baton/leftovers/baton/pi/BAT-42/run");
});

test("run status badges use semantic tones and pulse only while work is in flight", () => {
  expect(runStatusTones).toEqual({
    queued: "neutral", claimed: "info", running: "info", completed: "success",
    failed: "danger", cancelled: "warning", unknown: "neutral",
  });
  for (const [status, label, pulsing] of [
    ["running", "runRunning", true], ["claimed", "runClaimed", true], ["queued", "runQueued", false],
    ["completed", "runCompleted", false], ["failed", "runFailed", false],
  ] as const) {
    const { container, unmount } = render(<RunStatusBadge status={status} />);
    expect(screen.getByText(t(label))).toBeTruthy();
    expect(container.querySelector(".animate-ping") !== null).toBe(pulsing);
    unmount();
  }
});
