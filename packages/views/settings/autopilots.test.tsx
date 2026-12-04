import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, click, workspace } from "../test-support";
import { AutopilotsPage } from "./autopilots-page";
import { failure, mountSettings } from "./settings-test-support";

const now = "2026-12-01T00:00:00Z";
const next1 = "2026-12-02T01:00:00Z";
const next2 = "2026-12-03T01:00:00Z";
const next3 = "2026-12-04T01:00:00Z";

function makeAutopilot(overrides: Record<string, unknown> = {}) {
  return {
    id: "ap-1",
    workspace_id: workspace.id,
    name: "Nightly Dependency Audit",
    description: "Audit outdated packages daily",
    trigger_kind: "schedule",
    enabled: true,
    cron_expression: "0 9 * * *",
    timezone: "Asia/Shanghai",
    webhook_token: "",
    payload_filter_path: "",
    payload_filter_value: "",
    project_id: "proj-1",
    assignee_type: "agent",
    assignee_id: activeAgent.id,
    issue_title_template: "Dependency audit {{date}}",
    issue_description_template: "Check outdated dependencies.",
    last_run_at: now,
    next_run_at: next1,
    run_count: 5,
    created_by: "alice",
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

const project = {
  id: "proj-1",
  name: "Core Platform",
  icon: "🚀",
  description: "",
  status: "in_progress",
  priority: "none",
  lead: null,
  start_date: null,
  target_date: null,
  workflow_id: "default",
  creator: { type: "member", id: "alice" },
  created_at: now,
  updated_at: now,
  progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
};

test("AutopilotsPage lists schedule/webhook autopilots, triggers runs, expands run history, and creates with live cron preview", async () => {
  let autopilots = [
    makeAutopilot(),
    makeAutopilot({
      id: "ap-wh",
      name: "Alert Intake",
      description: "Create issue on pager alert",
      trigger_kind: "webhook",
      cron_expression: "",
      webhook_token: "wh_secret_token_abcdef",
      payload_filter_path: "severity",
      payload_filter_value: "critical",
      next_run_at: null,
      run_count: 1,
    }),
  ];
  const runs = [
    {
      id: "apr-1",
      workspace_id: workspace.id,
      autopilot_id: "ap-1",
      source: "manual",
      status: "completed",
      issue_id: "issue-42",
      issue_identifier: "ACM-42",
      error_message: "",
      created_at: now,
    },
  ];

  const { writes } = mountSettings(<AutopilotsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/autopilots" && method === "GET") return Response.json({ autopilots });
    if (path === "/api/projects" && method === "GET") return Response.json({ projects: [project] });
    if (path === "/api/agents" && method === "GET") return Response.json({ agents: [activeAgent] });
    if (path === "/api/squads" && method === "GET") return Response.json({ squads: [] });
    if (path === "/api/autopilots/cron-preview" && method === "GET") {
      return Response.json({ valid: true, next_runs: [next1, next2, next3], error: "" });
    }
    if (path === "/api/autopilots/ap-1/runs" && method === "GET") {
      return Response.json({ runs });
    }
    if (path === "/api/autopilots/ap-1/trigger" && method === "POST") {
      return Response.json({ run: runs[0] });
    }
    if (path.startsWith("/api/autopilots/") && method === "PATCH") {
      const id = path.slice("/api/autopilots/".length);
      autopilots = autopilots.map(item => (item.id === id ? { ...item, ...input } : item));
      return Response.json({ autopilot: autopilots.find(item => item.id === id) });
    }
    if (path === "/api/autopilots" && method === "POST") {
      const created = makeAutopilot({
        id: "ap-created",
        name: input.name,
        trigger_kind: input.trigger_kind,
        cron_expression: input.cron_expression ?? "",
        webhook_token: input.trigger_kind === "webhook" ? "wh_generated_12345" : "",
        payload_filter_path: input.payload_filter_path ?? "",
        payload_filter_value: input.payload_filter_value ?? "",
        issue_title_template: input.issue_title_template,
      });
      autopilots = [created, ...autopilots];
      return Response.json({ autopilot: created }, { status: 201 });
    }
    if (path.startsWith("/api/autopilots/") && method === "DELETE") {
      const id = path.slice("/api/autopilots/".length);
      autopilots = autopilots.filter(item => item.id !== id);
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });

  expect(await screen.findByText("Nightly Dependency Audit")).toBeTruthy();
  expect(screen.getByText(t("autopilotTriggerSchedule"))).toBeTruthy();
  expect(screen.getByText(t("autopilotsScopeHint"))).toBeTruthy();
  expect(screen.getByText(t("autopilotTriggerWebhook"))).toBeTruthy();
  expect(screen.getByText(/\/api\/webhooks\/autopilots\/wh_sec••••cdef/u)).toBeTruthy();
  expect(screen.getByText(t("autopilotRunCount", { count: 5 }))).toBeTruthy();

  // Trigger manual run.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotRunNowNamed", { name: "Nightly Dependency Audit" }) }));
  expect(await screen.findByText(t("autopilotTriggeredIssue", { identifier: "ACM-42" }))).toBeTruthy();

  // Expand run history drawer.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotRunsNamed", { name: "Nightly Dependency Audit" }) }));
  const issueLink = await screen.findByRole("link", { name: "ACM-42" });
  expect(issueLink.getAttribute("href")).toBe("/acme-inc/issues/ACM-42");

  // Toggle enabled switch.
  const toggle = screen.getByRole<HTMLInputElement>("switch", {
    name: t("autopilotToggleEnabledNamed", { name: "Nightly Dependency Audit" }),
  });
  fireEvent.click(toggle);
  await waitFor(() => expect(toggle.checked).toBe(false));

  // Open create modal and verify live cron preview renders 3 timestamps.
  click(t("autopilotCreateButton"));
  const dialog = within(await screen.findByRole("dialog", { name: t("autopilotDialogTitle") }));
  expect(await dialog.findByText(t("autopilotCronPreviewTitle"))).toBeTruthy();
  expect(dialog.getAllByRole("listitem")).toHaveLength(3);

  fireEvent.click(dialog.getByRole("button", { name: t("autopilotPresetMonday9") }));
  fireEvent.change(dialog.getByLabelText(t("autopilotNameLabel")), { target: { value: "Weekly Hygiene" } });
  fireEvent.change(dialog.getByLabelText(t("autopilotProjectLabel")), { target: { value: "proj-1" } });
  fireEvent.change(dialog.getByLabelText(t("autopilotAssigneeLabel")), { target: { value: `agent:${activeAgent.id}` } });
  fireEvent.change(dialog.getByLabelText(t("autopilotTitleTemplateLabel")), { target: { value: "Weekly sweep {{date}}" } });
  fireEvent.click(dialog.getByRole("button", { name: t("autopilotCreateSubmit") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("Weekly Hygiene")).toBeTruthy();

  // Delete an autopilot with confirm dialog.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotDeleteNamed", { name: "Alert Intake" }) }));
  const confirm = within(await screen.findByRole("dialog", { name: t("autopilotConfirmDelete") }));
  fireEvent.click(confirm.getByRole("button", { name: t("autopilotConfirmDelete") }));
  await waitFor(() => expect(screen.queryByText("Alert Intake")).toBeNull());

  expect(writes.map(w => [w.method, w.path])).toEqual([
    ["POST", "/api/autopilots/ap-1/trigger"],
    ["PATCH", "/api/autopilots/ap-1"],
    ["POST", "/api/autopilots"],
    ["DELETE", "/api/autopilots/ap-wh"],
  ]);
});

test("AutopilotsPage is read-only for regular members", async () => {
  mountSettings(<AutopilotsPage />, path => {
    if (path === "/api/autopilots") return Response.json({ autopilots: [makeAutopilot()] });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    return failure("not_found", 404);
  }, "member");

  expect(await screen.findByText(t("autopilotsReadOnly"))).toBeTruthy();
  expect(await screen.findByText("Nightly Dependency Audit")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("autopilotCreateButton") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("autopilotRunNowNamed", { name: "Nightly Dependency Audit" }) })).toBeNull();
  expect(screen.getByRole<HTMLInputElement>("switch").disabled).toBe(true);
});

test("AutopilotsPage supports run_only mode creation, editing, mode badges, and chat links in run history", async () => {
  const privateAgent = { ...activeAgent, id: "agent-private", name: "Private Bot", visibility: "private" };
  let autopilots = [
    makeAutopilot({
      id: "ap-run-only",
      name: "Daily Ops Briefing",
      execution_mode: "run_only",
      run_chat_id: "chat-ops-1",
      issue_title_template: "",
      issue_description_template: "Summarize daily incidents.",
      run_count: 2,
    }),
  ];
  const runs = [
    {
      id: "apr-chat-1",
      workspace_id: workspace.id,
      autopilot_id: "ap-run-only",
      source: "manual",
      trigger_source: "manual",
      status: "completed",
      issue_id: null,
      issue_identifier: "",
      chat_id: "chat-ops-1",
      run_id: "run-ops-1",
      error_message: "",
      created_at: now,
    },
  ];

  const { writes } = mountSettings(<AutopilotsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/autopilots" && method === "GET") return Response.json({ autopilots });
    if (path === "/api/projects" && method === "GET") return Response.json({ projects: [project] });
    if (path === "/api/agents" && method === "GET") return Response.json({ agents: [activeAgent, privateAgent] });
    if (path === "/api/squads" && method === "GET") return Response.json({ squads: [] });
    if (path === "/api/autopilots/cron-preview" && method === "GET") {
      return Response.json({ valid: true, next_runs: [next1, next2, next3], error: "" });
    }
    if (path === "/api/autopilots/ap-run-only/runs" && method === "GET") {
      return Response.json({ runs });
    }
    if (path === "/api/autopilots/ap-run-only/trigger" && method === "POST") {
      return Response.json({ run: runs[0] });
    }
    if (path === "/api/autopilots" && method === "POST") {
      const created = makeAutopilot({
        id: "ap-new-ro",
        name: input.name,
        execution_mode: input.execution_mode ?? "create_issue",
        trigger_kind: input.trigger_kind,
        cron_expression: input.cron_expression ?? "",
        assignee_type: input.assignee_type ?? "",
        assignee_id: input.assignee_id ?? null,
        issue_title_template: input.issue_title_template ?? "",
        issue_description_template: input.issue_description_template ?? "",
      });
      autopilots = [created, ...autopilots];
      return Response.json({ autopilot: created }, { status: 201 });
    }
    if (path.startsWith("/api/autopilots/") && method === "PATCH") {
      const id = path.slice("/api/autopilots/".length);
      autopilots = autopilots.map(item => (item.id === id ? { ...item, ...input } : item));
      return Response.json({ autopilot: autopilots.find(item => item.id === id) });
    }
    return failure("not_found", 404);
  });

  // List shows execution mode badge.
  expect(await screen.findByText("Daily Ops Briefing")).toBeTruthy();
  expect(screen.getByText(t("autopilotExecutionModeRunOnly"))).toBeTruthy();

  // Trigger manual run shows chat feedback.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotRunNowNamed", { name: "Daily Ops Briefing" }) }));
  expect(await screen.findByText(t("autopilotTriggeredChat"))).toBeTruthy();

  // Expand run history and verify chat link.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotRunsNamed", { name: "Daily Ops Briefing" }) }));
  const chatLink = await screen.findByRole("link", { name: t("autopilotRunOpenChat") });
  expect(chatLink.getAttribute("href")).toBe("/acme-inc/chats/chat-ops-1");

  // Create a run-only autopilot: hides issue title template, filters out private agent, requires agent + prompt.
  click(t("autopilotCreateButton"));
  const dialog = within(await screen.findByRole("dialog", { name: t("autopilotDialogTitle") }));
  fireEvent.click(within(dialog.getByRole("group", { name: t("autopilotExecutionModeLabel") }))
    .getByRole("button", { name: t("autopilotExecutionModeRunOnly") }));

  expect(dialog.queryByLabelText(t("autopilotTitleTemplateLabel"))).toBeNull();
  const agentSelect = dialog.getByLabelText(t("autopilotRunOnlyAgentLabel"));
  expect(within(agentSelect).queryByText("Private Bot")).toBeNull();

  fireEvent.change(dialog.getByLabelText(t("autopilotNameLabel")), { target: { value: "Morning Check" } });
  fireEvent.click(dialog.getByRole("button", { name: t("autopilotCreateSubmit") }));
  expect(await dialog.findByText(t("autopilotRunOnlyAgentRequired"))).toBeTruthy();
  expect(dialog.getByText(t("autopilotPromptRequired"))).toBeTruthy();

  fireEvent.change(agentSelect, { target: { value: `agent:${activeAgent.id}` } });
  fireEvent.change(dialog.getByLabelText(t("autopilotPromptTemplateLabel")), { target: { value: "Check build health {{date}}" } });
  fireEvent.click(dialog.getByRole("button", { name: t("autopilotCreateSubmit") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("Morning Check")).toBeTruthy();
  expect(writes.find(w => w.method === "POST" && w.path === "/api/autopilots")?.body).toMatchObject({
    name: "Morning Check",
    execution_mode: "run_only",
    assignee_type: "agent",
    assignee_id: activeAgent.id,
    issue_description_template: "Check build health {{date}}",
  });
});
