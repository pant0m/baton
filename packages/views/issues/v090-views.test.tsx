import { AgentSchema, applyRealtimeEvents, paths } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test } from "vitest";
import { AgentDetailPage } from "../agents/agent-detail-page";
import { t } from "../i18n";
import { activeAgent, archivedAgent, click, fill, workspace } from "../test-support";
import { NewComment } from "./comment-thread";
import { IssuePage } from "./issue-page";
import { builtinIssueTypes, issue, mountIssues } from "./issue-test-support";

const timestamp = activeAgent.created_at;
const assignee = { type: "agent", id: activeAgent.id };
const bug = builtinIssueTypes.find(type => type.key === "bug");
const environmentField = bug?.fields.find(field => field.key === "repro_env");
const stepsField = bug?.fields.find(field => field.key === "repro_steps");
if (!bug || !environmentField || !stepsField) throw new Error("Missing built-in issue types or fields");

const record = { ...issue(90), assignee, owner_id: "alice" };
const issuePath = `/api/issues/${record.id}`;
const agentPath = `/api/agents/${activeAgent.id}`;
const failedWorkload = {
  agent_id: activeAgent.id, online: false, queued: 0, running: 0, run_count: 1,
  machine_name: "Build station", cli_kind: "pi", configured_model: "test/model",
  last_run_id: "previous-run", last_run_status: "failed", last_run_failure_message: "Runtime disconnected",
};
const issuePage = <IssuePage issue={record.identifier} />;

function mountFeature(children: ReactNode, override?: NonNullable<Parameters<typeof mountIssues>[1]>["respond"]) {
  let current = { ...record };
  return mountIssues(children, {
    respond: (url, method, body) => {
      const path = url.pathname;
      const response = override?.(url, method, body);
      if (response) return response;
      if (path === issuePath || path === `/api/issues/${record.identifier}`) {
        if (method === "PATCH" && body && typeof body === "object") {
          current = { ...current, ...body, revision: current.revision + 1 };
        }
        return Response.json(current);
      }
      if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
      if (path === "/api/agents/workload") return Response.json({ agents: [failedWorkload] });
      if (path === "/api/members") return Response.json({ members: [
        { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
        { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" },
      ] });
      if (path === `${issuePath}/activities`) return Response.json({ activities: [] });
      if (path === `${issuePath}/comments`) return Response.json({ comments: [] });
      if (path === `${issuePath}/summons`) return Response.json({ summons: [] });
      if (path === `${issuePath}/runs` || path === "/api/runs") return Response.json({ runs: [], next_cursor: null });
      if (path === `${issuePath}/children`) return Response.json({ issues: [] });
      if (path === `${issuePath}/dependencies`) return Response.json({ waiting_on: [], blocking: [] });
      return undefined;
    },
  });
}

async function openProperty(name: string) {
  const button = await screen.findByRole("button", { name });
  await waitFor(() => expect(button).toHaveProperty("disabled", false));
  fireEvent.click(button);
  return within(await screen.findByRole("menu", { name }));
}

async function chooseIssueType(name: string) {
  fireEvent.click(await screen.findByRole("button", { name: t("issueAddProperty") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueTypeFieldLabel") }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name }));
}

test("summoning an agent creates its own chat and run while preserving the issue assignment", async () => {
  const assignedMember = { type: "member", id: "bob" };
  const summon = {
    id: "summon-1", issue_id: record.id, chat_id: "summon-chat", target: assignee, summoned_by: "alice",
    prompt_preview: "Review deployment steps", initial_run_id: "initial-run", latest_run_id: null as string | null,
    latest_run_status: "queued", created_at: timestamp,
  };
  let submitted = false;
  const { writes, client } = mountFeature(issuePage, (url, method) => {
    if (url.pathname === issuePath || url.pathname === `/api/issues/${record.identifier}`) {
      return Response.json({ ...record, assignee: assignedMember });
    }
    if (url.pathname === `${issuePath}/summon` && method === "POST") {
      submitted = true;
      return Response.json(summon, { status: 201 });
    }
    if (url.pathname === `${issuePath}/summons`) return Response.json({ summons: submitted ? [summon] : [] });
    if (url.pathname === `${issuePath}/activities`) return Response.json({ activities: submitted ? [{
      id: "74ce24be-8fea-4f06-b9d1-38e4adfb60c0", issue_id: record.id, actor: { type: "member", id: "alice" },
      created_at: timestamp, action: "issue_summoned",
      details: { summon_id: summon.id, chat_id: summon.chat_id, run_id: summon.initial_run_id, target_type: "agent", target_id: activeAgent.id },
    }] : [] });
  });
  fireEvent.click(await screen.findByRole("button", { name: t("summonSectionHeading") }));
  const section = within(await screen.findByRole("region", { name: t("summonSectionHeading") }));
  fireEvent.click(section.getByRole("button", { name: t("summonOpenButton") }));
  const dialog = within(screen.getByRole("dialog", { name: t("summonOpenButton") }));
  const target = dialog.getByLabelText(t("summonTargetLabel"));
  expect(await dialog.findByRole("option", { name: /Dispatch Bot.*Build station.*Pi/u })).toBeTruthy();
  expect(dialog.queryByRole("option", { name: archivedAgent.name })).toBeNull();
  fireEvent.change(target, { target: { value: `agent:${activeAgent.id}` } });
  expect(dialog.getByText("Build station · Pi · test/model")).toBeTruthy();
  expect(dialog.getByText(t("runtimeOffline"))).toBeTruthy();
  expect(dialog.getByText(t("agentHealthLastFailure", { reason: "Runtime disconnected" }))).toBeTruthy();
  expect(dialog.getByRole("button", { name: t("summonSubmit") })).toHaveProperty("disabled", true);
  fireEvent.change(dialog.getByLabelText(t("summonPromptLabel")), { target: { value: summon.prompt_preview } });
  fireEvent.click(dialog.getByRole("button", { name: t("summonSubmit") }));
  const openChat = await section.findByRole("link", { name: t("summonOpenChat") });
  expect(openChat.getAttribute("href")).toBe(paths.chat(workspace.slug, summon.chat_id));
  expect(section.getByRole("link", { name: t("summonOpenRun") }).getAttribute("href"))
    .toBe(paths.chat(workspace.slug, summon.chat_id, { runId: summon.initial_run_id }));
  expect(section.getByText(summon.prompt_preview)).toBeTruthy();
  expect(section.getByText(t("runQueued"))).toBeTruthy();
  const activity = await screen.findByRole("link", { name: t("summonActivity", { actor: "Alice", target: activeAgent.name }) });
  expect(activity.getAttribute("href")).toBe(paths.chat(workspace.slug, summon.chat_id));
  expect(screen.queryByRole("dialog", { name: t("summonOpenButton") })).toBeNull();
  expect(screen.getByRole("button", { name: t("issueAssignee") }).textContent).toBe("Bob");
  expect(screen.getByRole("button", { name: t("issueOwnerLabel") }).textContent).toBe("Alice");
  expect(writes).toEqual([{
    path: `${issuePath}/summon`, method: "POST", body: { target: assignee, prompt: summon.prompt_preview },
  }]);

  summon.latest_run_status = "completed";
  summon.latest_run_id = "latest-run";
  act(() => applyRealtimeEvents(client, workspace.id, [{
    type: "run:changed", workspace_id: workspace.id, actor: null,
    payload: { id: summon.latest_run_id, scope: "chat", chat_id: summon.chat_id },
  }]));
  expect(await section.findByText(t("runCompleted"))).toBeTruthy();
  expect(section.getByRole("link", { name: t("summonOpenRun") }).getAttribute("href"))
    .toBe(paths.chat(workspace.slug, summon.chat_id, { runId: summon.latest_run_id }));
});

test("squad summons offer active leaders and keep each conversation link in the timeline", async () => {
  const squad = {
    id: "delivery-squad", workspace_id: workspace.id, name: "Delivery squad", mode: "leader_dispatch",
    leader_agent_id: activeAgent.id, created_by: "alice", created_at: timestamp, updated_at: timestamp,
  };
  const summon = {
    id: "squad-summon", issue_id: record.id, chat_id: "squad-chat", target: { type: "squad", id: squad.id },
    summoned_by: "alice", prompt_preview: "Review this delivery", initial_run_id: "squad-run", latest_run_status: "queued",
    created_at: timestamp,
  };
  const previous = { ...summon, id: "agent-summon", chat_id: "agent-chat", target: assignee,
    created_at: "2026-11-26T23:59:58Z" };
  let submitted = false;
  const { writes } = mountFeature(issuePage, (url, method) => {
    if (url.pathname === "/api/squads") return Response.json({ squads: [squad, {
      ...squad, id: "inactive-squad", name: "Inactive squad", leader_agent_id: archivedAgent.id,
    }] });
    if (url.pathname === `${issuePath}/summon` && method === "POST") {
      submitted = true;
      return Response.json(summon, { status: 201 });
    }
    const summons = submitted ? [previous, summon] : [previous];
    if (url.pathname === `${issuePath}/summons`) return Response.json({ summons });
    if (url.pathname === `${issuePath}/activities`) return Response.json({
      activities: summons.map((entry, index) => ({
        id: `74ce24be-8fea-4f06-b9d1-38e4adfb60c${index}`, action: "issue_summoned",
        issue_id: record.id, actor: { type: "member", id: "alice" }, created_at: entry.created_at,
        details: { summon_id: entry.id, chat_id: entry.chat_id, target_type: entry.target.type, target_id: entry.target.id },
      })),
    });
  });
  fireEvent.click(await screen.findByRole("button", { name: t("summonSectionHeading") }));
  const heading = t("summonOpenButton");
  await screen.findByRole("button", { name: heading });
  click(heading);
  const dialog = within(screen.getByRole("dialog", { name: heading }));
  const squadLabel = t("squadOptionLabel", { name: squad.name });
  await dialog.findByRole("option", { name: squadLabel });
  expect(dialog.queryByRole("option", { name: /Inactive squad/u })).toBeNull();
  fireEvent.change(dialog.getByLabelText(t("summonTargetLabel")), { target: { value: `squad:${squad.id}` } });
  fireEvent.change(dialog.getByLabelText(t("summonPromptLabel")), { target: { value: summon.prompt_preview } });
  fireEvent.click(dialog.getByRole("button", { name: t("summonSubmit") }));
  const squadActivity = await screen.findByRole("link", { name: t("summonActivity", { actor: "Alice", target: squadLabel }) });
  expect(squadActivity.getAttribute("href")).toBe(paths.chat(workspace.slug, summon.chat_id));
  const agentActivity = screen.getByRole("link", { name: t("summonActivity", { actor: "Alice", target: activeAgent.name }) });
  expect(agentActivity.getAttribute("href")).toBe(paths.chat(workspace.slug, previous.chat_id));
  expect(writes).toEqual([{
    path: `${issuePath}/summon`, method: "POST", body: { target: summon.target, prompt: summon.prompt_preview },
  }]);
});

test("the sidebar edits responsibility, issue type and custom fields and shows the assignee failure", async () => {
  const { writes } = mountFeature(issuePage, url => {
    if (url.pathname === "/api/issue-types") return Response.json({
      issue_types: [builtinIssueTypes[0], { ...bug, workflow_id: "custom", fields: [
        ...bug.fields, { key: "severity", name: "Severity", kind: "select", options: ["High", "Low"] },
      ] }],
    });
  });
  const owner = await screen.findByRole("button", { name: t("issueOwnerLabel") });
  const owners = await openProperty(t("issueOwnerLabel"));
  fireEvent.click(await owners.findByRole("menuitemradio", { name: "Bob bob@example.test" }));
  await waitFor(() => expect(owner).toHaveProperty("disabled", false));
  expect(owner.textContent).toBe("Bob");
  const before = await openProperty(t("issueStatus"));
  expect(before.getByRole("menuitemradio", { name: "Review" })).toBeTruthy();
  fireEvent.keyDown(screen.getByRole("searchbox"), { key: "Escape" });
  await chooseIssueType(bug.name);
  const environment = await screen.findByRole("textbox", { name: environmentField.name });
  fireEvent.click(await screen.findByRole("button", { name: t("handoffSwimlaneHeading") }));
  expect(await screen.findByText(t("workflowSourceIssueType", { name: bug.name }))).toBeTruthy();
  const after = await openProperty(t("issueStatus"));
  expect(after.queryByRole("menuitemradio", { name: "Review" })).toBeNull();
  fireEvent.keyDown(screen.getByRole("searchbox"), { key: "Escape" });

  fireEvent.change(environment, { target: { value: "macOS / Chrome" } });
  fireEvent.blur(environment);
  const steps = screen.getByRole("textbox", { name: stepsField.name });
  fireEvent.change(steps, { target: { value: "Open the issue\nSelect the panel" } });
  fireEvent.blur(steps);
  fill("Severity", "High");
  await waitFor(() => expect(screen.getByLabelText("Severity")).toHaveProperty("disabled", false));
  fireEvent.click((await openProperty(t("issueOwnerLabel"))).getByRole("menuitemradio", { name: t("issueOwnerUnset") }));
  await waitFor(() => expect(owner).toHaveProperty("disabled", false));
  expect(writes.map(entry => entry.body)).toEqual([
    { owner_id: "bob" }, { issue_type_key: "bug" },
    { custom_fields: { repro_env: "macOS / Chrome" } },
    { custom_fields: { repro_env: "macOS / Chrome", repro_steps: "Open the issue\nSelect the panel" } },
    { custom_fields: { repro_env: "macOS / Chrome", repro_steps: "Open the issue\nSelect the panel", severity: "High" } },
    { owner_id: null },
  ]);
  const failure = await screen.findByText(t("agentHealthLastFailure", { reason: "Runtime disconnected" }));
  expect(failure.parentElement?.className).toContain("text-danger-ink");
  const health = failure.closest<HTMLElement>("[data-agent-health]");
  if (!health) throw new Error("Missing dispatch health");
  expect(health.getAttribute("data-agent-health")).toBe(activeAgent.id);
  expect(within(health).getByText(t("runtimeOffline"))).toBeTruthy();
  expect(within(health).getByRole("link", { name: t("agentHealthOpenLastRun") }).getAttribute("href"))
    .toBe(paths.run(workspace.slug, failedWorkload.last_run_id));
});

test("a type requiring new field data saves the type and its required fields together", async () => {
  const { writes } = mountFeature(issuePage, url => {
    if (url.pathname === "/api/issue-types") return Response.json({ issue_types: [
      builtinIssueTypes[0], { ...bug, fields: [{ ...environmentField, required: true }] },
    ] });
  });
  await chooseIssueType(bug.name);
  const dialog = within(screen.getByRole("dialog", { name: t("issueTypeFieldChangeHeading", { name: bug.name }) }));
  const save = dialog.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);
  expect(writes).toEqual([]);
  fireEvent.change(dialog.getByLabelText(environmentField.name), { target: { value: "Linux" } });
  fireEvent.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByLabelText(environmentField.name)).toHaveProperty("value", "Linux");
  expect(writes.map(entry => entry.body)).toEqual([{ issue_type_key: "bug", custom_fields: { repro_env: "Linux" } }]);
});

test("posting an agent mention shows a dismissible receipt for a queued run and steered input", async () => {
  const queued = { id: "queued-run", agent_id: activeAgent.id, status: "queued" };
  const input = (kind: string, run_id: string) => ({
    id: `input-${run_id}`, run_id, kind, author_type: "member", author_id: "alice", body: "Review this",
    status: "pending", created_at: timestamp,
  });
  const { writes } = mountFeature(
    <NewComment issueId={record.id} members={[]} membersReady apiBase="" agents={[AgentSchema.parse(activeAgent)]} />,
    (url, method, body) => {
      if (url.pathname === `${issuePath}/runs` && url.searchParams.get("status") === "queued") {
        return Response.json({ runs: [{
          ...queued, workspace_id: workspace.id, issue_id: record.id, trigger_kind: "mention",
          triggered_by_type: "member", triggered_by_id: "alice", runtime_id: null, retry_of_run_id: null,
          failure_kind: "", failure_message: "", claimed_at: null, started_at: null, finished_at: null, last_heartbeat_at: null,
          attempt: 1, created_at: timestamp, updated_at: timestamp, wait_reason: "runtime_offline",
        }], next_cursor: null });
      }
      if (url.pathname !== `${issuePath}/comments` || method !== "POST") return;
      return Response.json({
        comment: {
          id: "new-comment", issue_id: record.id, author: { type: "member", id: "alice" }, root_id: null, reply_to_id: null,
          body: (body as { body: string }).body, is_note: false, deleted: false, revision: 1, mentions: [],
          created_at: timestamp, updated_at: timestamp,
        },
        triggered_runs: [queued, { id: "active-run", agent_id: activeAgent.id, status: "running" }],
        run_inputs: [input("initial_comment", "queued-run"), input("steer_comment", "active-run")],
      }, { status: 201 });
    },
  );
  const editor = screen.getByLabelText(t("issueCommentBody"));
  fireEvent.change(editor, { target: { value: "@dispatch", selectionStart: 9, selectionEnd: 9 } });
  const suggestions = within(await screen.findByRole("listbox", { name: t("mentionActors") }));
  fireEvent.click(await suggestions.findByRole("option", { name: /Dispatch Bot/u }));
  click(t("issueSend"));
  const run = await screen.findByRole("link", { name: t("commentReceiptOpenRun") });
  expect(run.getAttribute("href")).toBe(paths.run(workspace.slug, "queued-run"));
  const receipt = run.closest<HTMLElement>('[role="status"]');
  if (!receipt) throw new Error("Missing comment receipt");
  expect(within(receipt).getByText(`${t("commentReceiptTriggered")} · ${activeAgent.name}`)).toBeTruthy();
  expect(await within(receipt).findByText(t("runWaitRuntimeOffline"))).toBeTruthy();
  expect(within(receipt).getByText(t("commentReceiptSteered"))).toBeTruthy();
  expect(within(receipt).getByRole("link", { name: t("commentReceiptOpenSteeredRun") }).getAttribute("href"))
    .toBe(paths.run(workspace.slug, "active-run"));
  expect(writes).toEqual([{
    method: "POST", path: `${issuePath}/comments`,
    body: expect.objectContaining({ body: expect.stringContaining(`mention://agent/${activeAgent.id}`) }),
  }]);
  click(t("commentReceiptDismiss"));
  expect(screen.queryByRole("link", { name: t("commentReceiptOpenRun") })).toBeNull();
});

test.each([activeAgent, archivedAgent])("agent smoke-test action for $id", async agent => {
  const smokePath = `${agentPath}/smoke-test`;
  const { writes } = mountFeature(<AgentDetailPage id={agent.id} />, (url, method) => {
    if (url.pathname === `/api/agents/${agent.id}`) return Response.json(agent);
    if (url.pathname === smokePath && method === "POST") return Response.json({ chat_id: "smoke-chat", run_id: "smoke-run" }, { status: 201 });
    if (url.pathname === "/api/skills" || url.pathname.endsWith("/skills")) return Response.json({ skills: [] });
    if (url.pathname.endsWith("/mcp-servers")) return Response.json({ mcp_servers: [] });
    if (url.pathname.endsWith("/private-mcp-servers")) return Response.json({ private_mcp_servers: [] });
    if (url.pathname === "/api/messaging-channels") return Response.json({ channels: [] });
  });
  const menuTrigger = await screen.findByRole("button", { name: t("agentMoreActions") });
  fireEvent.click(menuTrigger);
  const button = screen.getByRole("menuitem", { name: t("agentSmokeTestButton") });
  expect(button).toHaveProperty("disabled", Boolean(agent.archived_at));
  fireEvent.click(button);
  if (agent.archived_at) {
    expect(writes).toEqual([]);
    return;
  }
  expect(await screen.findByText(t("agentSmokeStarted"))).toBeTruthy();
  expect(screen.getByRole("link", { name: t("agentSmokeOpenChat") }).getAttribute("href")).toBe(paths.chat(workspace.slug, "smoke-chat"));
  expect(screen.getByRole("link", { name: t("agentSmokeOpenRun") }).getAttribute("href"))
    .toBe(paths.chat(workspace.slug, "smoke-chat", { runId: "smoke-run" }));
  expect(screen.getByText(t("agentHealthLastFailure", { reason: "Runtime disconnected" }))).toBeTruthy();
  expect(screen.getByRole("link", { name: t("agentHealthOpenLastRun") }).getAttribute("href"))
    .toBe(paths.run(workspace.slug, failedWorkload.last_run_id));
  expect(writes).toEqual([{ path: smokePath, method: "POST", body: undefined }]);
});

test("chat-scoped lastRunChatId links agentHealthOpenLastRun to the chat run inspector on both IssuePage and AgentDetailPage", async () => {
  const chatWorkload = { ...failedWorkload, last_run_chat_id: "summon-chat-42" };
  const first = mountFeature(issuePage, url => {
    if (url.pathname === "/api/agents/workload") return Response.json({ agents: [chatWorkload] });
  });
  const sidebarLink = await screen.findByRole("link", { name: t("agentHealthOpenLastRun") });
  expect(sidebarLink.getAttribute("href")).toBe(paths.chat(workspace.slug, "summon-chat-42", { runId: chatWorkload.last_run_id }));
  first.unmount();

  mountFeature(<AgentDetailPage id={activeAgent.id} />, url => {
    if (url.pathname === agentPath) return Response.json(activeAgent);
    if (url.pathname === "/api/agents/workload") return Response.json({ agents: [chatWorkload] });
    if (url.pathname === "/api/skills" || url.pathname.endsWith("/skills")) return Response.json({ skills: [] });
    if (url.pathname.endsWith("/mcp-servers")) return Response.json({ mcp_servers: [] });
    if (url.pathname.endsWith("/private-mcp-servers")) return Response.json({ private_mcp_servers: [] });
    if (url.pathname === "/api/messaging-channels") return Response.json({ channels: [] });
  });
  const detailLink = await screen.findByRole("link", { name: t("agentHealthOpenLastRun") });
  expect(detailLink.getAttribute("href")).toBe(paths.chat(workspace.slug, "summon-chat-42", { runId: chatWorkload.last_run_id }));
});

test("timeline renders private or deleted issue_summoned activities as plain text without a broken chat link", async () => {
  mountFeature(issuePage, url => {
    if (url.pathname === `${issuePath}/activities`) {
      return Response.json({
        activities: [{
          id: "74ce24be-8fea-4f06-b9d1-38e4adfb60c0",
          issue_id: record.id,
          actor: { type: "member", id: "alice" },
          created_at: timestamp,
          action: "issue_summoned",
          details: { summon_id: "sum-private", target_type: "agent", target_id: activeAgent.id },
        }],
      });
    }
  });
  const expectedText = t("summonActivity", { actor: "Alice", target: activeAgent.name });
  expect(await screen.findByText(expectedText)).toBeTruthy();
  expect(screen.queryByRole("link", { name: expectedText })).toBeNull();
});

test("sidebar blocks clearing required custom fields and strips retired custom field keys on save", async () => {
  const { writes } = mountFeature(issuePage, (url, method) => {
    if ((url.pathname === issuePath || url.pathname === `/api/issues/${record.identifier}`) && method === "GET") {
      return Response.json({
        ...record,
        issue_type_key: "bug",
        custom_fields: { repro_env: "macOS", retired_field: "obsolete" },
      });
    }
    if (url.pathname === "/api/issue-types") {
      return Response.json({
        issue_types: [
          builtinIssueTypes[0],
          {
            ...bug,
            fields: [
              { ...environmentField, required: true },
              stepsField,
            ],
          },
        ],
      });
    }
  });

  const envInput = await screen.findByRole("textbox", { name: environmentField.name });
  expect(envInput.hasAttribute("required")).toBe(true);
  fireEvent.change(envInput, { target: { value: "   " } });
  fireEvent.blur(envInput);
  expect(await screen.findByText(t("issueTypeCfgRequiredField", { name: environmentField.name }))).toBeTruthy();
  expect(writes).toEqual([]);

  fireEvent.change(envInput, { target: { value: "Ubuntu 24.04" } });
  fireEvent.blur(envInput);
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toEqual({
    custom_fields: { repro_env: "Ubuntu 24.04" },
  });
});

test("SubIssues quick-create renders and validates required task custom fields before creating a child issue", async () => {
  const { writes } = mountFeature(issuePage, (url, method, body) => {
    if (url.pathname === "/api/issue-types") {
      return Response.json({
        issue_types: [
          {
            ...builtinIssueTypes[0],
            fields: [
              { key: "module", name: "Module", kind: "text", required: true, placeholder: "core", options: [] },
              { key: "notes", name: "Notes", kind: "text", required: false, placeholder: "", options: [] },
            ],
          },
        ],
      });
    }
    if (url.pathname === "/api/issues" && method === "POST") {
      const payload = body as { title: string; parent_id: string; custom_fields?: Record<string, string> };
      return Response.json({
        ...issue(91),
        title: payload.title,
        parent_id: payload.parent_id,
        custom_fields: payload.custom_fields ?? {},
        attachments: [],
      }, { status: 201 });
    }
  });

  const subSection = within(await screen.findByRole("region", { name: t("issueChildren") }));
  fireEvent.click(subSection.getByRole("button", { name: t("issueNewChild") }));
  const titleInput = await subSection.findByLabelText(t("issueNewChildTitle"));
  const moduleInput = await subSection.findByLabelText("Module");
  expect(subSection.queryByLabelText("Notes")).toBeNull();

  fireEvent.change(titleInput, { target: { value: "Child with required field" } });
  fireEvent.click(subSection.getByRole("button", { name: t("issueCreate") }));
  expect(await subSection.findByText(t("issueTypeCfgRequiredField", { name: "Module" }))).toBeTruthy();
  expect(writes).toEqual([]);

  fireEvent.change(moduleInput, { target: { value: "auth" } });
  fireEvent.click(subSection.getByRole("button", { name: t("issueCreate") }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    path: "/api/issues",
    method: "POST",
    body: {
      title: "Child with required field",
      parent_id: record.id,
      custom_fields: { module: "auth" },
    },
  });
});

test("projectless issue with a type-bound workflow triggers handoff confirm and hides already-approved review gates", async () => {
  const typedWorkflow = {
    id: "wf-typed",
    name: "Typed Flow",
    description: "",
    is_default: false,
    created_by: null,
    created_at: timestamp,
    updated_at: timestamp,
    steps: [
      { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
      { status_key: "review", position: 1, requires_review: true, handler: { type: "member", id: "bob" }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
      { status_key: "done", position: 2, handler: { type: "member", id: "bob" }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
    ],
  };

  const { writes } = mountFeature(issuePage, (url, method) => {
    if ((url.pathname === issuePath || url.pathname === `/api/issues/${record.identifier}`) && method === "GET") {
      return Response.json({ ...record, project_id: null, issue_type_key: "bug", status_key: "todo" });
    }
    if (url.pathname === "/api/workflows") {
      return Response.json({
        workflows: [
          { ...typedWorkflow, id: "default", is_default: true, steps: typedWorkflow.steps.map(s => ({ ...s, requires_review: false, handler: { type: "none", id: null } })) },
          typedWorkflow,
        ],
      });
    }
    if (url.pathname === "/api/issue-types") {
      return Response.json({ issue_types: [builtinIssueTypes[0], { ...bug, workflow_id: typedWorkflow.id }] });
    }
    if (url.pathname === `${issuePath}/reviews`) {
      return Response.json({
        reviews: [{
          id: "rev-approved",
          issue_id: record.id,
          workflow_id: typedWorkflow.id,
          round_no: 1,
          status_key: "review",
          state: "approved",
          reviewer_id: "bob",
          submitted_by_type: "member",
          submitted_by_id: "alice",
          return_to_type: "member",
          return_to_id: "alice",
          step_criteria: "",
          issue_criteria: "",
          delivery: "Verified fix",
          source_comment_id: null,
          comment_revision: null,
          source_run_id: null,
          next_status_key: "done",
          back_status_key: "todo",
          decision_by: "bob",
          decision_reason: "Looks good",
          submitted_at: timestamp,
          decided_at: timestamp,
          invalidated_at: null,
        }],
      });
    }
  });

  // Review panel matches approved round against resolved.workflowId ("wf-typed") even with project_id: null, hiding the submit button.
  const reviewSection = within(await screen.findByRole("region", { name: t("reviewTitle") }));
  fireEvent.click(reviewSection.getByRole("button", { name: t("issueReviewHistory") }));
  expect(await reviewSection.findByText(new RegExp(t("reviewApproved"), "u"))).toBeTruthy();
  expect(reviewSection.queryByRole("button", { name: t("reviewSubmit") })).toBeNull();

  // Moving status to "done" on this projectless typed issue prompts handoff confirmation to Bob.
  const status = await openProperty(t("issueStatus"));
  fireEvent.click(await status.findByRole("menuitemradio", { name: t("statusDone") }));
  const handoffDialog = within(await screen.findByRole("dialog"));
  expect(handoffDialog.getByText(t("issueHandoffMove", { member: "Bob", status: t("statusDone") }))).toBeTruthy();
  fireEvent.click(handoffDialog.getByRole("button", { name: t("issueConfirmMove") }));
  await waitFor(() => expect(writes.some(entry => entry.method === "PATCH")).toBe(true));
});

test("posting a subsequent plain comment clears a previous mention run receipt", async () => {
  let callCount = 0;
  mountFeature(
    <NewComment issueId={record.id} members={[]} membersReady apiBase="" agents={[AgentSchema.parse(activeAgent)]} />,
    (url, method, body) => {
      if (url.pathname !== `${issuePath}/comments` || method !== "POST") return;
      callCount += 1;
      return Response.json({
        comment: {
          id: `comment-${callCount}`,
          issue_id: record.id,
          author: { type: "member", id: "alice" },
          root_id: null,
          reply_to_id: null,
          body: (body as { body: string }).body,
          is_note: false,
          deleted: false,
          revision: 1,
          mentions: [],
          created_at: timestamp,
          updated_at: timestamp,
        },
        triggered_runs: callCount === 1 ? [{ id: "run-mention-1", agent_id: activeAgent.id, status: "running" }] : [],
        run_inputs: [],
      }, { status: 201 });
    },
  );

  fireEvent.change(screen.getByLabelText(t("issueCommentBody")), { target: { value: `mention://agent/${activeAgent.id} check` } });
  click(t("issueSend"));
  expect(await screen.findByRole("link", { name: t("commentReceiptOpenRun") })).toBeTruthy();

  fireEvent.change(screen.getByLabelText(t("issueCommentBody")), { target: { value: "Plain follow-up note" } });
  click(t("issueSend"));
  await waitFor(() => expect(screen.queryByRole("link", { name: t("commentReceiptOpenRun") })).toBeNull());
});
