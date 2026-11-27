import { applyRealtimeEvents } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { archivedAgent, click, workspace } from "../test-support";
import { RunDetailPage } from "./run-detail-page";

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
