import {
  ApiError, applyRealtimeEvents, assembleRunLog, createApiClient, getCurrentWorkspaceId, RunEventPageSchema, RunSchema,
} from "@baton/core";
import { onlineManager } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { errorMessage } from "../shared/error-message";
import { t, type MessageKey } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, archivedAgent, click, me, setup, workspace } from "../test-support";
import { RunDetailPage } from "./run-detail-page";
import { runFailureMessage, RunPrLink, RunStatusBadge, runStatusTones, RunStopButton, runTriggerLabel } from "./run-display";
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
const delta = (kind: "message" | "thinking", value: string) => event(kind, { type: "delta", delta: value });
const events = [
  delta("thinking", "Think "), delta("thinking", "ahead"),
  delta("message", "Draft "), delta("message", "response"),
  event("tool_start", { callId: "call", name: "search", args: { term: "Baton" } }),
  event("tool_update", { callId: "call", partial: true }),
];
const tail = [
  event("message", { type: "turn_end", texts: ["Final response"], thinkings: ["Think ahead"] }),
  event("tool_end", { callId: "call", isError: false, truncated: true,
    result: { content: [{ type: "text", text: "Search result" }] },
  }, "2026-11-27T00:00:01.200Z"),
  event("tool_end", { callId: "standalone", name: "inspect", isError: true, result: "Read failed", durationMs: 30 }),
  event("status", { phase: "settled", aborted: false }),
  event("future_event", ["forward-compatible"]),
  event("error", null),
];

afterEach(() => vi.unstubAllGlobals());

function wideScreen() {
  vi.stubGlobal("matchMedia", () => Object.assign(new EventTarget(), { matches: true }));
}

const stepButton = (name: string) => screen.getByRole("button", { name: new RegExp(name, "u") });
const timeline = () => screen.getByRole("list", { name: t("runSteps") });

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
  expect(await screen.findByText(t("agentArchivedName", { name: archivedAgent.name }))).toBeTruthy();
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

  fireEvent.click(stepButton(t("runStepReply")));
  expect(screen.getByText("Draft response")).toBeTruthy();
  log = [...events, ...tail];
  act(() => applyRealtimeEvents(client, workspace.id, [{
    type: "run_event:created", workspace_id: workspace.id, actor: null, payload: { run_id: run.id },
  }]));
  expect(await screen.findByText("Final response")).toBeTruthy();
  expect(stepButton(t("runStepReply")).getAttribute("aria-current")).toBe("step");
  expect(screen.queryByText("Draft response")).toBeNull();

  fireEvent.keyDown(stepButton(t("runStepReply")), { key: "ArrowUp" });
  expect(document.activeElement).toBe(stepButton(t("runThinking")));
  expect(screen.getByText("Think ahead")).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: t("runStepType") }), { target: { value: "tool" } });
  expect(within(timeline()).getAllByRole("button")).toHaveLength(2);
  expect(stepButton("inspect").getAttribute("aria-current")).toBe("step");
  expect(within(stepButton("inspect")).getByText(t("runToolError"))).toBeTruthy();
  expect(screen.getByText("Read failed")).toBeTruthy();
  fireEvent.click(stepButton("search"));
  const search = stepButton("search");
  expect(within(search).getByText(t("runToolCompleted"))).toBeTruthy();
  expect(within(search).getByText(t("runSeconds", { value: "1.2" }))).toBeTruthy();
  expect(search.querySelector("time")?.dateTime).toBe(time);
  expect(screen.getByText(t("runToolTruncated"))).toBeTruthy();
  expect(screen.getByText(/Baton/)).toBeTruthy();
  expect(screen.getByText(/Search result/)).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: t("runStepType") }), { target: { value: "other" } });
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

const turnEnd = (texts: string[], { thinkings = [], unsupported, error }: {
  thinkings?: string[]; unsupported?: unknown[]; error?: string;
} = {}) => event("message", {
  type: "turn_end", texts, thinkings, ...(unsupported ? { unsupported } : {}), ...(error ? { error } : {}),
});

test.each(["tool_start", "tool_update"])("a late %s fills the existing terminal tool card", kind => {
  render(<RunEventStream events={renderEvents([
    event("tool_end", { callId: "late", isError: true, result: "Failed result" }),
    event(kind, { callId: "late", name: "Late tool", args: { target: "example" } }),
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
  const final = mixed
    ? turnEnd(["Final text"], { thinkings: ["Final thought"], unsupported: [unknown] })
    : turnEnd([], { unsupported: [unknown] });
  render(<RunEventStream events={renderEvents([final])} />);
  expect(screen.getByText(/Future detail/)).toBeTruthy();
  if (mixed) {
    expect(screen.getByText(/Future detail/).textContent).not.toContain("Final text");
    fireEvent.click(stepButton(t("runStepReply")));
    expect(screen.getAllByText("Final text")).toHaveLength(1);
    fireEvent.click(stepButton(t("runThinking")));
    expect(screen.getAllByText("Final thought")).toHaveLength(1);
  }
});

test("a standalone final with text and an error keeps distinct keys when another turn arrives", () => {
  const errors = vi.spyOn(console, "error").mockImplementation(() => {});
  try {
    const first = turnEnd(["First turn"], { error: "Final error" });
    const { rerender } = render(<RunEventStream events={renderEvents([first])} />);
    rerender(<RunEventStream events={renderEvents([first, turnEnd(["Second turn"])])} />);
    expect(screen.getByText("Second turn")).toBeTruthy();
    fireEvent.click(stepButton(t("runLogError")));
    expect(screen.getByText("Final error")).toBeTruthy();
    fireEvent.click(screen.getAllByRole("button", { name: new RegExp(t("runStepReply"), "u") })[0]!);
    expect(screen.getByText("First turn")).toBeTruthy();
    expect(errors).not.toHaveBeenCalled();
  } finally {
    errors.mockRestore();
  }
});

test("wide timeline follows new non-status steps, skips trailing lifecycle statuses, and keeps a pinned selection", () => {
  wideScreen();
  const entries = [delta("message", "First reply"), event("status", { phase: "settled" }),
    event("error", { message: "Latest error" }), event("status", { phase: "settled", aborted: true })];
  const { rerender } = render(<RunEventStream events={renderEvents(entries.slice(0, 1))} />);
  expect(stepButton(t("runStepReply")).getAttribute("aria-current")).toBe("step");

  rerender(<RunEventStream events={renderEvents(entries.slice(0, 2))} />);
  expect(stepButton(t("runStepReply")).getAttribute("aria-current")).toBe("step");
  expect(screen.getByText("First reply")).toBeTruthy();

  rerender(<RunEventStream events={renderEvents(entries.slice(0, 3))} />);
  expect(stepButton(t("runLogError")).getAttribute("aria-current")).toBe("step");
  expect(screen.getByText("Latest error")).toBeTruthy();

  fireEvent.click(stepButton(t("runStepReply")));
  rerender(<RunEventStream events={renderEvents(entries)} />);
  expect(screen.getByText("First reply")).toBeTruthy();
  expect(screen.queryByText("Latest error")).toBeNull();

  fireEvent.click(stepButton(t("runLogError")));
  expect(screen.getByText("Latest error")).toBeTruthy();
  expect(screen.queryByText(t("runStatusAborted"))).toBeNull();

  fireEvent.click(screen.getAllByRole("button", { name: new RegExp(t("runEventStatus"), "u") })[1]!);
  expect(screen.getByText(t("runStatusAborted"))).toBeTruthy();
});

test("narrow timeline renders only the expanded detail inside its step", () => {
  render(<RunEventStream events={renderEvents([
    delta("message", "Reply body"), event("error", { message: "Error body" }),
  ])} />);
  const [reply, error] = within(timeline()).getAllByRole("listitem");
  expect(within(error!).getByText("Error body")).toBeTruthy();
  expect(stepButton(t("runLogError")).getAttribute("aria-expanded")).toBe("true");
  expect(screen.queryByText("Reply body")).toBeNull();

  fireEvent.click(stepButton(t("runStepReply")));
  expect(within(reply!).getByText("Reply body")).toBeTruthy();
  expect(stepButton(t("runStepReply")).getAttribute("aria-expanded")).toBe("true");
  expect(screen.queryByText("Error body")).toBeNull();

  fireEvent.click(stepButton(t("runStepReply")));
  expect(stepButton(t("runStepReply")).getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByText("Reply body")).toBeNull();
});

test("canonical deltas, tool calls, turn ends, and statuses render as run steps and skip trailing lifecycle status by default", () => {
  render(<RunEventStream events={renderEvents([
    event("message", { type: "delta", delta: "Draft reply" }),
    event("tool_start", { callId: "call", name: "search", args: { term: "Baton" } }),
    event("tool_end", { callId: "call", result: "Found", isError: false, truncated: true, durationMs: 40 }),
    event("message", { type: "turn_end", texts: ["Final reply"], thinkings: [] }),
    event("status", { phase: "settled", aborted: true }),
  ])} />);
  expect(within(stepButton("search")).getByText(t("runToolCompleted"))).toBeTruthy();
  expect(screen.getByText(t("runToolTruncated"))).toBeTruthy();
  expect(screen.getByText("Found")).toBeTruthy();
  expect(screen.queryByText(t("runStatusAborted"))).toBeNull();
  fireEvent.click(stepButton(t("runStepReply")));
  expect(screen.getByText("Final reply")).toBeTruthy();
  expect(screen.queryByText("Draft reply")).toBeNull();
  fireEvent.click(stepButton(t("runEventStatus")));
  expect(screen.getByText(t("runStatusAborted"))).toBeTruthy();
});

test("the step list contains its screen-reader labels so they cannot stretch the page", () => {
  render(<RunEventStream events={renderEvents([
    event("message", { type: "delta", delta: "Draft reply" }),
    event("tool_start", { callId: "call", name: "search", args: { term: "Baton" } }),
  ])} />);
  // The list scrolls on wide screens. A visually hidden label is absolutely positioned, so without a positioned
  // ancestor inside the list it is laid out against the page and adds the list's whole length to the page height.
  const labels = [...timeline().querySelectorAll(".sr-only")];
  expect(labels.length).toBeGreaterThan(0);
  for (const label of labels) {
    const positioned = label.closest(".relative");
    expect(positioned !== null && timeline().contains(positioned)).toBe(true);
  }
});

test("a completed multi-turn run defaults to the final assistant reply instead of trailing turn_end and settled statuses", () => {
  render(<RunEventStream events={renderEvents([
    event("tool_start", { callId: "call-1", name: "read_file", args: { path: "README.md" } }),
    event("tool_end", { callId: "call-1", result: "ok", isError: false, durationMs: 12 }),
    event("status", { phase: "turn_end", willRetry: false }),
    event("message", { type: "delta", delta: "Summary of findings" }),
    event("message", { type: "turn_end", texts: ["Summary of findings"], thinkings: [] }),
    event("status", { phase: "turn_end", willRetry: false }),
    event("status", { phase: "settled", aborted: false }),
  ])} />);
  expect(screen.getByText("Summary of findings")).toBeTruthy();
  expect(screen.queryByText(t("runStatusAgentEnded"))).toBeNull();
  expect(screen.queryByText(t("runStatusSettled"))).toBeNull();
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
    expect(screen.getByText(t("runMilliseconds", { value: 0 }))).toBeTruthy();
    act(() => vi.advanceTimersByTime(2_000));
    expect(screen.getByText(t("runSeconds", { value: 2 }))).toBeTruthy();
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

test("the run header shows what the completion rests on", async () => {
  mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, path => {
    if (path === "/api/runs/run") return Response.json({ ...run, status: "completed", finished_at: time, evidence: "self_reported" });
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });
  const badge = await screen.findByText(t("runEvidenceSelfReported"));
  expect(badge.parentElement?.querySelector("h1")?.textContent).toBe(t("runDetail"));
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

test("localizes all Plan 4 run trigger kinds and maps the validation code in errorMessage", () => {
  const cases = [
    ["assign", "runTriggerAssign"],
    ["workflow", "runTriggerWorkflow"],
    ["dependency", "runTriggerDependency"],
    ["mention", "runTriggerMention"],
    ["reply", "runTriggerReply"],
    ["squad_dispatch", "runTriggerSquadDispatch"],
    ["squad_handoff", "runTriggerSquadHandoff"],
    ["squad_escalation", "runTriggerSquadEscalation"],
    ["squad_parallel", "runTriggerSquadParallel"],
    ["squad_synthesis", "runTriggerSquadSynthesis"],
    ["squad_review", "runTriggerSquadReview"],
    ["ci_fix", "runTriggerCiFix"],
    ["chat", "runTriggerChat"],
    ["retry", "runTriggerRetry"],
    ["failover", "runTriggerFailover"],
    ["restart", "runTriggerRestart"],
    ["followup", "runTriggerFollowup"],
    ["autopilot", "runTriggerAutopilot"],
    ["future_trigger_kind", "runTriggerUnknown"],
  ] as const;
  for (const [kind, key] of cases) {
    expect(runTriggerLabel(kind)).toBe(t(key));
  }

  expect(errorMessage(new ApiError("bad", { status: 400, code: "validation" }))).toBe(t("errorValidation"));
  expect(errorMessage(new ApiError("old daemon", { status: 422, code: "runtime_worktree_unsupported" }))).toBe(t("errorRuntimeWorktreeUnsupported"));
});

function mountWorktreeRun() {
  return mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, path => {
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
}

function stubClipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
}

test("run detail renders worktree delivered branch, leftover ref, copy controls, and localized worktree errors", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  stubClipboard(writeText);
  mountWorktreeRun();
  expect(await screen.findByText("baton/pi/BAT-42")).toBeTruthy();
  expect(screen.getByText("refs/baton/leftovers/baton/pi/BAT-42/run")).toBeTruthy();
  expect(screen.getByText(t("runLeftoverRefHint"))).toBeTruthy();
  expect(screen.getByText(t("runFailedWorktreeNotGitRepo"))).toBeTruthy();
  click(t("runCopyBranch"));
  expect(writeText).toHaveBeenCalledWith("baton/pi/BAT-42");
  click(t("runCopyLeftoverRef"));
  expect(writeText).toHaveBeenCalledWith("refs/baton/leftovers/baton/pi/BAT-42/run");
});

test("run detail copy reports success only after the clipboard write resolves", async () => {
  let resolve!: () => void;
  const writeText = vi.fn(() => new Promise<void>(done => { resolve = done; }));
  stubClipboard(writeText);
  mountWorktreeRun();
  await screen.findByText("baton/pi/BAT-42");

  click(t("runCopyBranch"));
  expect(writeText).toHaveBeenCalledWith("baton/pi/BAT-42");
  // The write is still pending, so the button must not claim success yet.
  expect(screen.queryByRole("button", { name: t("runCopied") })).toBeNull();
  expect(screen.getByRole("button", { name: t("runCopyBranch") })).toBeTruthy();

  await act(async () => resolve());
  expect(screen.getByRole("button", { name: t("runCopied") })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("runCopyLeftoverRef") })).toBeTruthy();
});

test("run detail copy reports a rejected clipboard write instead of success", async () => {
  const writeText = vi.fn().mockRejectedValue(new DOMException("denied", "NotAllowedError"));
  stubClipboard(writeText);
  mountWorktreeRun();
  await screen.findByText("baton/pi/BAT-42");

  click(t("runCopyLeftoverRef"));
  expect(await screen.findByRole("button", { name: t("runCopyFailed") })).toBeTruthy();
  expect(writeText).toHaveBeenCalledWith("refs/baton/leftovers/baton/pi/BAT-42/run");
  expect(screen.queryByRole("button", { name: t("runCopied") })).toBeNull();
  expect(screen.getByRole("button", { name: t("runCopyBranch") })).toBeTruthy();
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

const contextReceipt = {
  recorded_at: "2026-11-28T10:00:00Z",
  execution: {
    run_mode: "rpc", model: "claude-sonnet-4-5", thinking_level: "medium", has_instructions: true,
    session_requested: false, custom_args_count: 2, env_var_keys: ["FOO_ENV", "LOG_LEVEL"],
  },
  issue: { identifier: "BAT-12", title: "Fix bug", status_key: "in_progress", priority: "high" },
  project: { id: "project", name: "Baton", resources: [
    { id: "dir", kind: "local_directory", label: "Baton 本地仓库", mode: "worktree" },
    { id: "repo", kind: "repository", label: "baton-remote", mode: "" },
  ] },
  workflow_step: { status_key: "in_review", has_instructions: true, next_status_key: "done", back_status_key: "in_progress" },
  squad: { id: "squad", name: "Core Team", mode: "leader_dispatch", role: "member", is_guest: true,
    has_instructions: false, member_count: 3 },
  skills: [{ id: "skill", name: "go-testing", file_count: 2 }, { id: "plain", name: "plain-skill", file_count: 0 }],
  mcp_servers: [
    { name: "github", scope: "workspace", transport: "http", env_keys: [], header_keys: ["Authorization"] },
    { name: "local-db", scope: "agent_private", transport: "stdio", env_keys: ["DB_URL"], header_keys: [] },
  ],
  bundled_inputs_count: 4,
  inputs_truncated: true,
  daemon_ack: { received_at: "2026-11-28T10:00:01Z", workspace_strategy: "local_worktree",
    worktree_branch: "baton/bat-12-abc123", staged_skill_count: 1, session_resumed: true },
};

function mountReceiptRun(detail: Record<string, unknown>) {
  return mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, path => {
    if (path === "/api/runs/run") return Response.json({ ...run, ...detail });
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });
}

const receiptRegion = () => screen.findByRole("region", { name: t("runContext") });

test.each([
  [{}, "runDeliveryUnknown"],
  [{ delivery_tracking_enabled: false, first_delivery_at: null }, "runDeliveryUnknown"],
  [{ delivery_tracking_enabled: true, first_delivery_at: null }, "runDeliveryPending"],
  [{ delivery_tracking_enabled: false, first_delivery_at: time }, "runDeliveryRecorded"],
] as const)("run detail distinguishes missing historical tracking from an actual delivery record (%j)", async (detail, label) => {
  mountReceiptRun(detail);
  expect(await screen.findByText(t(label))).toBeTruthy();
});
const group = (card: HTMLElement, name: MessageKey) => within(card).getByRole("region", { name: t(name) });
const term = (scope: HTMLElement, name: MessageKey) => {
  const dt = within(scope).getByText(t(name), { selector: "dt" });
  const dd = dt.nextElementSibling;
  if (!(dd instanceof HTMLElement)) throw new Error(`Expected a value for ${name}`);
  return dd;
};

test("run detail renders the full context receipt with the executor acknowledgement", async () => {
  mountReceiptRun({ status: "completed", context_receipt: contextReceipt });
  const card = await receiptRegion();
  expect(within(card).getByText(t("runContextAcked"))).toBeTruthy();
  expect(within(card).getByText(t("runContextHint"))).toBeTruthy();
  expect(within(card).getAllByRole("time")[0]?.getAttribute("datetime")).toBe("2026-11-28T10:00:01Z");

  const ack = within(card).getByLabelText(t("runContextAck"));
  expect(term(ack, "runContextWorkspace").textContent).toBe(t("runContextStrategyLocalWorktree"));
  expect(term(ack, "runContextBranch").textContent).toBe("baton/bat-12-abc123");
  expect(term(ack, "runContextStagedSkills").textContent).toBe(t("runContextSkillCount", { count: 1 }));

  const execution = group(card, "runContextExecution");
  expect(term(execution, "runContextModel").textContent).toBe("claude-sonnet-4-5");
  expect(term(execution, "runContextThinking").textContent).toBe(t("agentThinkingMedium"));
  expect(term(execution, "runContextRunMode").textContent).toBe(t("runContextRunModeRpc"));
  expect(term(execution, "runContextSession").textContent).toBe(t("runContextSessionResumed"));
  expect(term(execution, "runContextInstructions").textContent).toBe(t("runContextInjected"));
  expect(term(execution, "runContextCustomArgs").textContent).toBe(t("runContextItemCount", { count: 2 }));
  const inputs = term(execution, "runContextInputs");
  expect(within(inputs).getByText(t("runContextInputsCount", { count: 4 }))).toBeTruthy();
  expect(within(inputs).getByText(t("runContextInputsTruncated"))).toBeTruthy();
  const envKeys = within(execution).getByRole("list", { name: t("runContextEnvKeys") });
  expect(within(envKeys).getAllByRole("listitem").map(item => item.textContent)).toEqual(["FOO_ENV", "LOG_LEVEL"]);
  expect(within(execution).getByText(t("runContextKeysOnly"))).toBeTruthy();

  const collaboration = group(card, "runContextCollaboration");
  expect(within(collaboration).getByText("BAT-12")).toBeTruthy();
  expect(within(collaboration).getByText("Fix bug")).toBeTruthy();
  expect(term(collaboration, "runContextProject").textContent).toBe("Baton");
  const resources = within(term(collaboration, "runContextResources")).getAllByRole("listitem");
  expect(within(resources[0]!).getByText("Baton 本地仓库")).toBeTruthy();
  expect(within(resources[0]!).getByText(t("runContextResourceDirectory"))).toBeTruthy();
  expect(within(resources[0]!).getByText(t("runContextResourceWorktree"))).toBeTruthy();
  expect(within(resources[1]!).getByText(t("runContextResourceRepository"))).toBeTruthy();
  expect(within(resources[1]!).queryByText(t("runContextResourceInPlace"))).toBeNull();
  expect(term(collaboration, "runContextStage").textContent).toBe(t("statusInReview"));
  expect(term(collaboration, "runContextStepInstructions").textContent).toBe(t("runContextInjected"));
  expect(term(collaboration, "runContextNextStatus").textContent).toBe(t("statusDone"));
  expect(term(collaboration, "runContextBackStatus").textContent).toBe(t("statusInProgress"));
  expect(term(collaboration, "runContextSquadName").textContent).toBe("Core Team");
  expect(term(collaboration, "runContextSquadMode").textContent).toBe(t("runContextSquadLeaderDispatch"));
  const role = term(collaboration, "runContextSquadRole");
  expect(within(role).getByText(t("runContextSquadMember"))).toBeTruthy();
  expect(within(role).getByText(t("runContextSquadGuest"))).toBeTruthy();
  expect(term(collaboration, "runContextSquadMembers").textContent).toBe(t("runContextSquadMemberCount", { count: 3 }));
  expect(term(collaboration, "runContextSquadInstructions").textContent).toBe(t("runContextNone"));

  const skills = within(group(card, "runContextSkills")).getAllByRole("listitem");
  expect(within(skills[0]!).getByText("go-testing")).toBeTruthy();
  expect(within(skills[0]!).getByText(t("runContextSkillFiles", { count: 2 }))).toBeTruthy();
  expect(skills[1]?.textContent).toBe("plain-skill");

  const mcp = group(card, "runContextMcp");
  const github = within(mcp).getByText("github").closest("li");
  const localDb = within(mcp).getByText("local-db").closest("li");
  if (!github || !localDb) throw new Error("Expected MCP server rows");
  expect(within(github).getByText(t("runContextMcpWorkspace"))).toBeTruthy();
  expect(within(github).getByText("http")).toBeTruthy();
  expect(within(within(github).getByRole("list", { name: `github ${t("runContextMcpHeaderKeys")}` })).getByText("Authorization")).toBeTruthy();
  expect(within(github).queryByText(t("runContextMcpEnvKeys"))).toBeNull();
  expect(within(localDb).getByText(t("runContextMcpAgentPrivate"))).toBeTruthy();
  expect(within(localDb).getByText("stdio")).toBeTruthy();
  expect(within(within(localDb).getByRole("list", { name: `local-db ${t("runContextMcpEnvKeys")}` })).getByText("DB_URL")).toBeTruthy();
});

test("a receipt without an executor acknowledgement shows the waiting state and defaults", async () => {
  mountReceiptRun({ status: "claimed", context_receipt: {
    ...contextReceipt,
    execution: { ...contextReceipt.execution, model: "", thinking_level: "", session_requested: true, env_var_keys: [] },
    project: null, workflow_step: null, squad: null, issue: null, skills: [], mcp_servers: [], inputs_truncated: false,
    daemon_ack: null,
  } });
  const card = await receiptRegion();
  expect(within(card).getByText(t("runContextAwaitingAck"))).toBeTruthy();
  expect(within(card).getByRole("status").textContent).toBe(t("runContextAwaitingAckHint"));
  expect(within(card).queryByLabelText(t("runContextAck"))).toBeNull();
  expect(within(card).getByRole("time").getAttribute("datetime")).toBe("2026-11-28T10:00:00Z");
  const execution = group(card, "runContextExecution");
  expect(term(execution, "runContextModel").textContent).toBe(t("runContextModelDefault"));
  expect(term(execution, "runContextThinking").textContent).toBe(t("runContextThinkingDefault"));
  expect(term(execution, "runContextSession").textContent).toBe(t("runContextSessionRequested"));
  expect(term(execution, "runContextEnvKeys").textContent).toBe(t("runContextNone"));
  expect(within(execution).queryByText(t("runContextInputsTruncated"))).toBeNull();
  for (const name of ["runContextCollaboration", "runContextSkills", "runContextMcp"] as const) {
    expect(within(group(card, name)).getByText(t("runContextNone"))).toBeTruthy();
  }
});

test.each([
  ["queued", "runContextQueued"],
  ["completed", "runContextMissing"],
] as const)("a %s run without a context receipt explains the empty state", async (status, message) => {
  mountReceiptRun({ status, claimed_at: null, context_receipt: null });
  const card = await receiptRegion();
  expect(within(card).getByText(t(message))).toBeTruthy();
  expect(within(card).queryByText(t("runContextAcked"))).toBeNull();
  expect(within(card).queryByText(t("runContextAwaitingAck"))).toBeNull();
  expect(within(card).queryByRole("time")).toBeNull();
});

test("assembleRunLog pairs canonical block, thinking, and tool events", () => {
  const steps = assembleRunLog([
    { seq: 1, kind: "thinking", payload: { type: "block", text: "Check git diff" }, createdAt: time },
    { seq: 2, kind: "tool_start", payload: { callId: "tu-1", name: "Bash", args: { command: "git status" } }, createdAt: time },
    { seq: 3, kind: "tool_end", payload: { callId: "tu-1", isError: false, result: "clean" }, createdAt: "2026-11-27T00:00:01Z" },
    { seq: 4, kind: "tool_start", payload: { callId: "cmd-1", name: "command_execution", args: { command: "go test" } }, createdAt: "2026-11-27T00:00:02Z" },
    { seq: 5, kind: "tool_end", payload: { callId: "cmd-1", isError: true, result: "FAIL" }, createdAt: "2026-11-27T00:00:03Z" },
    { seq: 6, kind: "message", payload: { type: "block", text: "All reviewed." }, createdAt: "2026-11-27T00:00:04Z" },
  ]);
  expect(steps).toHaveLength(4);
  expect(steps[0]).toMatchObject({ kind: "thinking", text: "Check git diff" });
  expect(steps[1]).toMatchObject({ kind: "tool", name: "Bash", args: { command: "git status" }, result: "clean", isError: false });
  expect(steps[2]).toMatchObject({ kind: "tool", name: "command_execution", args: { command: "go test" }, result: "FAIL", isError: true });
  expect(steps[3]).toMatchObject({ kind: "text", text: "All reviewed." });
});

test("run details identify the issue holding the directory lock", async () => {
  mountReceiptRun({ status: "claimed", wait_reason: "working_directory", wait_issue_identifier: "BAT-42" });
  expect(await screen.findByText(t("runWaitDirectoryIssue", { issue: "BAT-42" }))).toBeTruthy();
});

test.each([
  ["runtime_owner_removed", "运行时所有者已离开工作区"],
  ["agent_archived", "接收任务的智能体已归档"],
  ["Issue was closed before the run started", "运行开始前，任务已关闭"],
  ["Issue was reassigned before the run started", "运行开始前，任务已重新指派"],
])("localizes queued run cancellation reason %s", (message, localized) => {
  expect(runFailureMessage(message)).toBe(localized);
});

test("localizes guardrail and secret failure messages, validates PR link schemes, and renders Draft PR links and advanced squad modes", async () => {
  expect(runFailureMessage("run failed (single-run budget exceeded)")).toBe(t("runFailedSingleRunBudget"));
  expect(runFailureMessage("run failed (doom-loop detected: repeated tool calls)")).toBe(t("runFailedDoomLoop"));
  expect(runFailureMessage("run failed (potential secret detected in diff; push blocked)")).toBe(t("runFailedSecretDetected"));
  expect(runFailureMessage("run failed (upstream request rate or concurrency limit reached)")).toBe(t("runFailedRateLimited"));
  expect(runFailureMessage("run failed (repository access requires a token)")).toBe(t("runFailedRepositoryAuth"));
  expect(runFailureMessage("run failed (CLI authentication failed or expired)")).toBe(t("runFailedAuth"));
  expect(runFailureMessage("run failed (upstream model quota or billing limit reached)")).toBe(t("runFailedQuota"));

  const { unmount: unmountInvalid } = render(<RunPrLink url="javascript:alert(1)" />);
  expect(screen.queryByRole("link")).toBeNull();
  unmountInvalid();

  const prUrl = "https://github.com/acme/baton/pull/108";
  const { unmount } = mountReceiptRun({
    status: "completed",
    branch_name: "",
    pr_url: prUrl,
    context_receipt: {
      ...contextReceipt,
      squad: { ...contextReceipt.squad, mode: "parallel_review" },
    },
  });
  expect(await screen.findByText(t("runPullRequest"))).toBeTruthy();
  const prLink = screen.getByRole("link", { name: new RegExp(t("runViewDraftPr"), "u") });
  expect(prLink.getAttribute("href")).toBe(prUrl);
  expect(prLink.getAttribute("target")).toBe("_blank");
  expect(prLink.getAttribute("rel")).toBe("noopener noreferrer");

  const card = await receiptRegion();
  expect(within(group(card, "runContextCollaboration")).getByText(t("runContextSquadParallelReview"))).toBeTruthy();
  unmount();

  mountReceiptRun({
    status: "completed",
    context_receipt: {
      ...contextReceipt,
      squad: { ...contextReceipt.squad, mode: "maker_checker" },
    },
  });
  const secondCard = await receiptRegion();
  expect(within(group(secondCard, "runContextCollaboration")).getByText(t("runContextSquadMakerChecker"))).toBeTruthy();
});

test("run detail exports HTML replay via Blob download, copies Mermaid diagram via useCopy, and localizes docker_worktree", async () => {
  expect(runFailureMessage("run failed (runtime does not support docker worktree sandbox)"))
    .toBe(t("runFailedDockerWorktreeUnsupported"));

  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const createdUrls: string[] = [];
  const createObjectURL = vi.spyOn(URL, "createObjectURL").mockImplementation(() => {
    const next = `blob:baton-test-${createdUrls.length + 1}`;
    createdUrls.push(next);
    return next;
  });
  const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});

  const mermaidDiagram = "sequenceDiagram\n  participant User\n  participant Agent\n  User->>Agent: Assign";
  const htmlReplay = "<!DOCTYPE html><html><title>Replay</title></html>";

  try {
    const { fetch } = mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, (path, _method, _body, search) => {
      if (path === "/api/agents") return Response.json({ agents: [archivedAgent] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
      if (path === "/api/runs/run") {
        return Response.json({
          ...run,
          status: "completed",
          finished_at: time,
          context_receipt: {
            ...contextReceipt,
            project: {
              ...contextReceipt.project,
              resources: [{ id: "dir-docker", kind: "local_directory", label: "Sandbox", mode: "docker_worktree" }],
            },
            daemon_ack: { ...contextReceipt.daemon_ack, workspace_strategy: "docker_worktree" },
          },
        });
      }
      if (path === "/api/runs/run/export") {
        const format = search.get("format");
        if (format === "html") return new Response(htmlReplay, { status: 200 });
        if (format === "mermaid") return new Response(mermaidDiagram, { status: 200 });
      }
      if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
      if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
      if (path.endsWith("/usage")) return Response.json({ usage: [] });
      return failure("unexpected", 500);
    });

    await screen.findByRole("button", { name: t("runExportHtml") });
    expect(screen.getAllByText(t("runContextStrategyDockerWorktree")).length).toBeGreaterThan(0);
    expect(screen.getByText(t("runContextResourceDockerWorktree"))).toBeTruthy();

    click(t("runExportHtml"));
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledOnce());
    expect(anchorClick).toHaveBeenCalledOnce();

    click(t("runCopyMermaid"));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(mermaidDiagram));
    expect(await screen.findByRole("button", { name: t("runMermaidCopied") })).toBeTruthy();

    const exportCalls = fetch.mock.calls.filter(([url]) => String(url).includes("/api/runs/run/export"));
    expect(exportCalls).toHaveLength(2);
    expect(new URL(String(exportCalls[0]?.[0])).searchParams.get("language")).toBe("zh-CN");
    for (const [, init] of exportCalls) {
      expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(workspace.id);
    }
  } finally {
    createObjectURL.mockRestore();
    revokeObjectURL.mockRestore();
    anchorClick.mockRestore();
  }
});

test("RunDetailPage localizes pre-execution failure diagnostics and retries failed issue runs", async () => {
  const retried = { ...run, id: "retry-run-1", status: "queued", trigger_kind: "retry", attempt: 2, retry_of_run_id: run.id };
  const { writes, navigation } = mountSettings(<RunDetailPage slug={workspace.slug} id={run.id} />, (path, method) => {
    if (path === "/api/runs/run") {
      return Response.json({
        ...run,
        status: "failed",
        failure_kind: "permanent",
        failure_message: "run failed (local directory is outside the daemon browse root, unavailable, or changed)",
      });
    }
    if (path === "/api/runs/run/retry" && method === "POST") {
      return Response.json(retried, { status: 201 });
    }
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });

  expect(await screen.findByText(t("runFailedInvalidPath"))).toBeTruthy();
  click(t("runRetry"));
  await waitFor(() => expect(writes).toContainEqual({ path: "/api/runs/run/retry", method: "POST", body: undefined }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/${workspace.slug}/runs/${retried.id}`));
});

test("RunDetailPage links back to chat for chat-scoped runs, links agent name, and renders Harness verification results", async () => {
  const chatRun = {
    ...run,
    id: "run-chat-1",
    scope: "chat",
    issue_id: null,
    chat_id: "chat-42",
    trigger_kind: "chat",
    verification_results: [
      {
        name: "unit-tests",
        passed: true,
        exit_code: 0,
        duration_ms: 1450,
        attempt: 1,
        output_snippet: "All 42 tests passed",
      },
      {
        name: "lint",
        passed: false,
        exit_code: 1,
        duration_ms: 800,
        attempt: 2,
        output_snippet: "error: unused variable [REDACTED]",
      },
    ],
  };

  mountSettings(<RunDetailPage slug={workspace.slug} id={chatRun.id} />, (path) => {
    if (path === `/api/runs/${chatRun.id}`) return Response.json(chatRun);
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path === "/api/agents") return Response.json({ agents: [{ ...activeAgent, id: run.agent_id, name: "Builder Bot" }] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  });

  const backToChat = await screen.findByRole("link", { name: t("runBackToChat") });
  expect(backToChat.getAttribute("href")).toBe(`/${workspace.slug}/chats/chat-42`);
  expect(screen.queryByRole("link", { name: t("runBackToIssue") })).toBeNull();

  const agentLink = await screen.findByRole("link", { name: "Builder Bot" });
  expect(agentLink.getAttribute("href")).toBe(`/${workspace.slug}/agents/${run.agent_id}`);

  const verificationRegion = within(await screen.findByRole("region", { name: t("runVerificationHeading") }));
  expect(verificationRegion.getByText(t("runVerificationSummary", { passed: 1, total: 2 }))).toBeTruthy();
  expect(verificationRegion.getByText("unit-tests")).toBeTruthy();
  expect(verificationRegion.getByText("lint")).toBeTruthy();
  expect(verificationRegion.getByText(t("runVerificationPassed"))).toBeTruthy();
  expect(verificationRegion.getByText(t("runVerificationFailed"))).toBeTruthy();
  expect(verificationRegion.getByText(t("runVerificationAttemptValue", { count: 2 }))).toBeTruthy();
  expect(verificationRegion.getByText("error: unused variable [REDACTED]")).toBeTruthy();
});

test("localizes the task branch checkout failure", () => {
  expect(runFailureMessage("run failed (the task branch is checked out elsewhere; switch that checkout to another branch and retry)"))
    .toBe(t("runFailedTaskBranchCheckedOut"));
});
