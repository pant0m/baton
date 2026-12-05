import { createApiClient, normalizeRunEvent, paths, reconstructChatStream, RunEventSchema, type Me } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeAll, expect, test, vi } from "vitest";
import { ChatToolSteps } from "../chats/chat-tool-steps";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, me, setup, workspace } from "../test-support";
import { RunDetailPage } from "./run-detail-page";
import { RunEventStream } from "./run-event-stream";
import { RunLogModal } from "./run-log-modal";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const start = "2026-12-01T09:00:00Z";
const end = "2026-12-01T09:02:00Z";
const purgedAt = "2026-12-01T10:00:00Z";
const finished = {
  id: "run-1", workspace_id: workspace.id, scope: "issue", issue_id: "issue-1", chat_id: null, squad_id: null,
  agent_id: activeAgent.id, runtime_id: null, trigger_kind: "assign", triggered_by_type: "member", triggered_by_id: "alice",
  status: "completed", attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "",
  branch_name: "", leftover_ref: "", pr_url: "", steerable: false, run_mode: "json",
  claimed_at: start, started_at: start, finished_at: end, last_heartbeat_at: end, created_at: start, updated_at: end,
};
const purged = { ...finished, transcript_purged_at: purgedAt, transcript_purged_by: "alice", updated_at: purgedAt };
const toolEvents = [
  { seq: 1, kind: "tool_start", payload: { callId: "c1", name: "shell", args: { command: "cat deploy.env" } }, created_at: start },
  { seq: 2, kind: "tool_end", payload: { callId: "c1", result: "DEPLOY_HOOK=value", durationMs: 30 }, created_at: end },
];
const withheldEvents = [
  { seq: 1, kind: "tool_start", payload: { callId: "c1", name: "shell", redacted: true }, created_at: start },
  { seq: 2, kind: "tool_end", payload: { callId: "c1", name: "shell", durationMs: 30, redacted: true }, created_at: end },
];
const page = (events: readonly unknown[]) => Response.json({ events, has_more: false, next_after_seq: events.length });

const steps = (modal: ReturnType<typeof within>) => within(modal.getByRole("list", { name: t("runSteps") }));

function withRole(role: "owner" | "admin" | "member"): Me {
  return { ...me, workspaces: [{ ...workspace, role }] };
}

function mount(node: ReactNode, respond: (url: URL, method: string) => Response | undefined, viewer: Me = me) {
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const custom = respond(url, method);
    if (custom) return custom;
    if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [] });
    if (url.pathname === "/api/members") return Response.json({ members: [] });
    if (url.pathname === `/api/runs/${finished.id}/usage`) return Response.json({ usage: [] });
    if (url.pathname === `/api/runs/${finished.id}/inputs`) return Response.json({ inputs: [] });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    fetch,
    ...setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{node}</WorkspaceGuard></AuthGuard>, {
      api, cachedMe: viewer, navigation: { pathname: paths.run(workspace.slug, finished.id), search: "" },
    }),
  };
}

test("an admin purges a finished run's transcript after confirming, and the log shows why it is empty", async () => {
  let run: Record<string, unknown> = finished;
  let events: readonly unknown[] = toolEvents;
  const { fetch } = mount(<RunLogModal runId={finished.id} onClose={() => {}} />, (url, method) => {
    if (url.pathname === `/api/runs/${finished.id}` && method === "GET") return Response.json(run);
    if (url.pathname === `/api/runs/${finished.id}/events`) return page(events);
    if (url.pathname === `/api/runs/${finished.id}/purge-transcript` && method === "POST") {
      run = purged;
      events = [];
      return Response.json({ transcript_purged_at: purgedAt, transcript_purged_by: "alice", events_deleted: 2 });
    }
  }, withRole("admin"));

  const modal = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  await waitFor(() => expect(steps(modal).getByRole("button", { name: /shell/u })).toBeTruthy());
  expect(modal.queryByText(t("runTranscriptPurgedNotice"))).toBeNull();
  fireEvent.click(modal.getByRole("button", { name: t("runPurgeTranscript") }));

  const confirm = within(screen.getByRole("dialog", { name: t("runPurgeTranscript") }));
  expect(confirm.getByText(t("runPurgeTranscriptConfirm"))).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: t("runPurgeTranscript") }));

  expect(await modal.findByText(t("runTranscriptPurgedNotice"))).toBeTruthy();
  await waitFor(() => expect(modal.queryByRole("list", { name: t("runSteps") })).toBeNull());
  expect(modal.getByText(t("runLogsEmpty"))).toBeTruthy();
  expect(modal.queryByRole("button", { name: t("runPurgeTranscript") })).toBeNull();
  expect(screen.queryByRole("dialog", { name: t("runPurgeTranscript") })).toBeNull();
  const purges = fetch.mock.calls.filter(([input, init]) => String(input).endsWith("/purge-transcript") && init?.method === "POST");
  expect(purges).toHaveLength(1);
});

test("a failed purge keeps the dialog open with the error", async () => {
  mount(<RunLogModal runId={finished.id} onClose={() => {}} />, (url, method) => {
    if (url.pathname === `/api/runs/${finished.id}` && method === "GET") return Response.json(finished);
    if (url.pathname === `/api/runs/${finished.id}/events`) return page(toolEvents);
    if (url.pathname === `/api/runs/${finished.id}/purge-transcript`) {
      return Response.json({ error: { code: "run_active", message: "run has not finished" } }, { status: 409 });
    }
  });
  const modal = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  fireEvent.click(await modal.findByRole("button", { name: t("runPurgeTranscript") }));
  const confirm = within(screen.getByRole("dialog", { name: t("runPurgeTranscript") }));
  fireEvent.click(confirm.getByRole("button", { name: t("runPurgeTranscript") }));
  expect((await confirm.findByRole("alert")).textContent).toBeTruthy();
  expect(modal.queryByText(t("runTranscriptPurgedNotice"))).toBeNull();
});

test.each([
  ["a member", withRole("member"), finished],
  ["an owner of a running run", withRole("owner"), { ...finished, status: "running", finished_at: null }],
])("%s gets no purge control", async (_name, viewer, run) => {
  mount(<RunLogModal runId={finished.id} onClose={() => {}} />, (url, method) => {
    if (url.pathname === `/api/runs/${finished.id}` && method === "GET") return Response.json(run);
    if (url.pathname === `/api/runs/${finished.id}/events`) return page(toolEvents);
  }, viewer);
  const modal = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  await waitFor(() => expect(steps(modal).getByRole("button", { name: /shell/u })).toBeTruthy());
  expect(modal.queryByRole("button", { name: t("runPurgeTranscript") })).toBeNull();
});

test("the run page of a purged run explains the empty log and offers no second purge", async () => {
  mount(<RunDetailPage slug={workspace.slug} id={finished.id} />, (url, method) => {
    if (url.pathname === `/api/runs/${finished.id}` && method === "GET") return Response.json(purged);
    if (url.pathname === `/api/runs/${finished.id}/events`) return page([]);
  });
  expect(await screen.findByText(t("runTranscriptPurgedNotice"))).toBeTruthy();
  expect(screen.getByText(t("runLogsEmpty"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("runPurgeTranscript") })).toBeNull();
  expect(screen.getByRole("button", { name: t("runExportHtml") })).toBeTruthy();
});

test("the run page offers an owner the purge of a finished run", async () => {
  mount(<RunDetailPage slug={workspace.slug} id={finished.id} />, (url, method) => {
    if (url.pathname === `/api/runs/${finished.id}` && method === "GET") return Response.json(finished);
    if (url.pathname === `/api/runs/${finished.id}/events`) return page(toolEvents);
  });
  expect(await screen.findByRole("button", { name: t("runPurgeTranscript") })).toBeTruthy();
  expect(screen.queryByText(t("runTranscriptPurgedNotice"))).toBeNull();
});

test("withheld tool details show the privacy note in place of inputs and outputs", async () => {
  mount(<RunLogModal runId={finished.id} onClose={() => {}} />, (url, method) => {
    if (url.pathname === `/api/runs/${finished.id}` && method === "GET") return Response.json(finished);
    if (url.pathname === `/api/runs/${finished.id}/events`) return page(withheldEvents);
  }, withRole("member"));
  const modal = within(await screen.findByRole("dialog", { name: t("runLogModalTitle") }));
  const row = await waitFor(() => steps(modal).getByRole("button", { name: /shell/u }));
  expect(within(row).getByText("<0.1s")).toBeTruthy();
  fireEvent.click(row);
  expect(modal.getByText(t("runToolDetailsHidden"))).toBeTruthy();
  expect(modal.queryByText(t("runToolArguments"))).toBeNull();
  expect(modal.queryByText(t("runToolResult"))).toBeNull();
  expect(modal.queryByText(t("runLogNoDetail"))).toBeNull();
});

test("the step list shows the privacy note for a withheld call", () => {
  const events = withheldEvents.map(event => RunEventSchema.parse(event));
  expect(events.every(event => normalizeRunEvent(event).kind === "tool")).toBe(true);
  setup(<RunEventStream events={events} />);
  expect(screen.getByText(t("runToolDetailsHidden"))).toBeTruthy();
  expect(screen.queryByText(t("runToolArguments"))).toBeNull();
  expect(screen.queryByText(t("runToolResult"))).toBeNull();
});

test("a chat tool step shows the privacy note once expanded", () => {
  const events = withheldEvents.map(event => RunEventSchema.parse(event));
  setup(<ChatToolSteps tools={reconstructChatStream(events).tools} />);
  const step = screen.getByText("shell").closest("details")!;
  expect(within(step).queryByText(t("runToolDetailsHidden"))).toBeNull();
  step.open = true;
  fireEvent(step, new Event("toggle"));
  expect(within(step).getByText(t("runToolDetailsHidden"))).toBeTruthy();
  expect(within(step).queryByText(t("chatStreamToolArgs"))).toBeNull();
});
