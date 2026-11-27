import { applyRealtimeEvents, createApiClient, getCurrentWorkspaceId, RunEventPageSchema, RunSchema } from "@baton/core";
import { onlineManager } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { format, t } from "../i18n";
import { AuthGuard } from "../layout/auth-guard";
import { WorkspaceGuard } from "../layout/workspace-guard";
import { failure, mountSettings } from "../settings/settings-test-support";
import { archivedAgent, click, me, setup, workspace } from "../test-support";
import { RunDetailPage } from "./run-detail-page";
import { RunStopButton } from "./run-display";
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

test("run detail streams assistant and tool events, renders usage, and can stop a run", async () => {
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
    if (path.endsWith("/usage")) return Response.json({ usage: [usage, { ...usage, model: "Free", cost_usd: 0 }] });
    return failure("unexpected", 500);
  });
  await screen.findByText("Draft response");
  expect(await screen.findByText(format(t("agentArchivedName"), { name: archivedAgent.name }))).toBeTruthy();
  expect(await screen.findByText("Desk")).toBeTruthy();
  expect(screen.getByRole("link", { name: t("runBackToIssue") }).getAttribute("href")).toBe("/acme-inc/issues/issue");
  expect(screen.getByRole("link", { name: t("runRetryOf") }).getAttribute("href")).toBe("/acme-inc/runs/prior");
  expect(screen.getByText(t("runToolRunning"))).toBeTruthy();
  const table = await screen.findByRole("table");
  expect(within(table).getByText(t("runUnknown"))).toBeTruthy();
  expect(within(table).getByText("$0.0000")).toBeTruthy();
  expect(within(table).getAllByText("45")).toHaveLength(2);
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).searchParams.get("include_archived") === "true")).toBe(true);

  log = [...events, ...tail];
  act(() => applyRealtimeEvents(client, workspace.id, [{
    type: "run_event:created", workspace_id: workspace.id, actor: null, payload: { run_id: run.id },
  }]));
  expect(await screen.findAllByText("Final response")).toHaveLength(1);
  expect(screen.queryByText("Draft response")).toBeNull();
  fireEvent.click(screen.getByText(t("runThinking")));
  expect(screen.getAllByText("Think ahead")).toHaveLength(1);
  const search = screen.getByText("search").closest("details");
  if (!search) throw new Error("Expected a tool call");
  fireEvent.click(within(search).getByText("search"));
  expect(within(search).getByText(t("runToolCompleted"))).toBeTruthy();
  expect(within(search).getByText(format(t("runSeconds"), { value: "1.2" }))).toBeTruthy();
  expect(within(search).getByText(t("runToolTruncated"))).toBeTruthy();
  expect(within(search).getByText(/Baton/)).toBeTruthy();
  expect(within(search).getByText(/Search result/)).toBeTruthy();
  expect(screen.getByText(t("runToolError"))).toBeTruthy();
  expect(screen.getByText("future_event")).toBeTruthy();
  expect(screen.getByText(t("runStatusSettled"))).toBeTruthy();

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
  fireEvent.click(within(rows[0]!).getByText("Late tool"));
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
    expect(screen.getAllByText("Final text")).toHaveLength(1);
    expect(screen.getAllByText("Final thought")).toHaveLength(1);
    expect(screen.getByText(/Future detail/).textContent).not.toContain("Final text");
  }
});

test("a standalone final with text and an error keeps distinct keys when another turn arrives", () => {
  const errors = vi.spyOn(console, "error").mockImplementation(() => {});
  try {
    const first = finalMessage([{ type: "text", text: "First turn" }], "Final error");
    const { rerender } = render(<RunEventStream events={renderEvents([first])} />);
    rerender(<RunEventStream events={renderEvents([first, finalMessage([{ type: "text", text: "Second turn" }])])} />);
    for (const value of ["First turn", "Final error", "Second turn"]) expect(screen.getAllByText(value)).toHaveLength(1);
    expect(errors).not.toHaveBeenCalled();
  } finally {
    errors.mockRestore();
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
