import { onlineManager } from "@tanstack/react-query";
import { cliKindLabel, paths, setCurrentWorkspace, workKeys, type Workspace } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { IssuePeerAsksSection } from "../issues/issue-peer-asks-section";
import { issue, project } from "../issues/issue-test-support";
import { failure, library, mountSettings, step, workflow } from "../settings/settings-test-support";
import { click, fill, workspace } from "../test-support";
import { AppShell } from "../layout/app-shell";
import { AgentDetailPage } from "./agent-detail-page";
import { AgentsPage } from "./agents-page";
import { WeixinConnectDialog } from "../shared/weixin-connect-dialog";

const timestamp = "2026-11-27T00:00:00Z";
const agentsPath = "/api/agents";
const agentPath = `${agentsPath}/agent-1`;
const generatePath = `${agentsPath}/generate`;
const runtime = {
  id: "online-runtime", workspace_id: workspace.id, owner_user_id: "alice",
  machine_id: "machine-1", machine_name: "Build station", cli_kind: "pi", cli_version: "1.6.1",
  max_concurrency: 20, boot_id: "boot", generation: 1, last_heartbeat_at: timestamp,
  created_at: timestamp, updated_at: timestamp, online: true,
};
const offlineRuntime = { ...runtime, id: "offline-runtime", machine_id: "machine-2", machine_name: "Laptop", online: false };
const agent = {
  id: "agent-1", workspace_id: workspace.id, runtime_id: runtime.id, name: "Atlas", description: "Reviews changes",
  instructions: "Review the change.\nWrite a summary.", model: "test/model", thinking_level: "xhigh",
  env_var_keys: ["KEEP", "REPLACE", "REMOVE"], custom_args: ["--log-level", "very quiet"], max_concurrency: 3,
  archived_at: null as string | null, created_by: "alice", created_at: timestamp, updated_at: timestamp,
};
const archived = { ...agent, id: "agent-2", name: "Beacon", archived_at: timestamp, runtime_id: offlineRuntime.id };
const generated = {
  name: "Draft reviewer", description: "Checks changes", instructions: "Read the diff.\nSummarize findings.",
  suggested_skill_ids: ["one-skill", "other-skill", "third-skill"],
};
const skill = {
  id: "one-skill", workspace_id: workspace.id, name: "Review checklist", description: "", source_kind: "manual",
  source_url: "", source_ref: "", created_by: "alice", created_at: timestamp, updated_at: timestamp,
};
const otherSkill = { ...skill, id: "other-skill", name: "Release notes" };
const thirdSkill = { ...skill, id: "third-skill", name: "Style guide" };
const builderKey = `baton:agent-builder:alice:${workspace.id}`;

// The builder saves unfinished drafts in local storage; each test starts without one.
afterEach(() => localStorage.clear());

function mountAgents(children: ReactNode,
  respond?: (path: string, method: string, search: URLSearchParams) => Response | Promise<Response> | undefined,
  { role = "owner", runtimes = [runtime, offlineRuntime] }: { role?: Workspace["role"]; runtimes?: typeof runtime[] } = {}) {
  return mountSettings(children, (path, method, _body, search) => {
    const response = respond?.(path, method, search);
    if (response) return response;
    if (method !== "GET") return failure("unexpected", 500);
    switch (path) {
      case agentsPath: return Response.json({ agents: [agent, archived] });
      case agentPath: return Response.json({ ...agent, env_vars: { KEEP: "stored-secret" } });
      case "/api/runtimes": return Response.json({ runtimes });
      case "/api/runs": return Response.json({ runs: [], next_cursor: null });
      case "/api/members": return Response.json({ members: [{ user_id: agent.created_by, name: "Alice Chen", email: "alice@example.test", role: "owner" }] });
      case `${agentPath}/skills`: return Response.json({ skills: [] });
      case "/api/mcp-servers":
      case `${agentPath}/mcp-servers`: return Response.json({ mcp_servers: [] });
      case `${agentPath}/private-mcp-servers`: return Response.json({ private_mcp_servers: [] });
      case `/api/runtimes/${runtime.id}/local-skills`: return Response.json({ skills: [] });
      case "/api/skills": return Response.json({ skills: [skill, otherSkill, thirdSkill] });
      case "/api/plugins/catalog": return Response.json({ templates: [] });
      case "/api/squads": return Response.json({ squads: [] });
      default: return failure("unexpected", 500);
    }
  }, role);
}

function openAgentMenu() {
  click(t("moreActions"));
  return within(screen.getByRole("menu", { name: t("moreActions") }));
}

test.each([
  { online: true, running: 1, label: "agentStatusOnlineRunning" },
  { online: true, running: 0, label: "agentStatusOnlineIdle" },
  { online: false, running: 0, label: "agentStatusOffline" },
] as const)("a bound unshared runtime reports $label on agent details", async ({ online, running, label }) => {
  mountAgents(<AgentDetailPage id={agent.id} />, path => {
    if (path === "/api/agents/workload") return Response.json({ agents: [{ agent_id: agent.id, online, running, queued: 0 }] });
  }, { role: "member", runtimes: [] });
  await screen.findByRole("heading", { name: agent.name });
  await waitFor(() => expect(screen.getByText(t("agentStatus")).nextElementSibling?.textContent).toBe(t(label)));
  expect(screen.getByText(t("agentRuntimeProperty"), { selector: "dt" }).nextElementSibling?.textContent).toBe(t("agentRuntimeNotShared"));
  expect(screen.queryByText(runtime.machine_name)).toBeNull();
});

test("the agent list shows work in progress on an unshared machine", async () => {
  mountAgents(<AgentsPage />, path => {
    if (path === "/api/agents/workload") return Response.json({ agents: [{ agent_id: agent.id, online: true, running: 1, queued: 0 }] });
  }, { role: "member", runtimes: [] });
  const row = (await screen.findByRole("link", { name: agent.name })).closest("tr")!;
  expect(await within(row).findByText(t("agentStatusOnlineRunning"))).toBeTruthy();
  expect(within(row).getByText(t("agentRuntimeNotShared"))).toBeTruthy();
});

function selectAgentAction(label: string) {
  fireEvent.click(openAgentMenu().getByRole("menuitem", { name: label }));
}

const runtimeRadio = (name: RegExp | string) => screen.getByRole("radio", { name });

/** Opens the creation wizard and moves past the runtime step with its default choice. */
function openCreateDetails() {
  click(t("agentCreate"));
  click(t("agentNext"));
}

function stepState() {
  const steps = within(screen.getByRole("list", { name: t("agentWizardSteps") }));
  return steps.getAllByRole("listitem").map(item => `${item.textContent}${item.getAttribute("aria-current") ? "*" : ""}`);
}

async function generateDraft(prompt: string) {
  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  fill(t("agentGeneratePrompt"), prompt);
  click(t("agentGenerateDraft"));
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  click(t("agentBuilderMoreSettings"));
  await screen.findByRole("dialog", { name: t("agentReviewDraft") });
}

test("enables the archived chief and refreshes the agents list", async () => {
  const chief = { ...archived, is_chief_of_staff: true };
  let enabled = false;
  let attempts = 0;
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    const current = { ...chief, archived_at: enabled ? null : timestamp };
    if (path === agentsPath) return Response.json({ agents: [agent, current] });
    if (path === `${agentsPath}/chief-of-staff` && method === "POST") {
      if (++attempts === 1) return failure("unexpected", 500);
      enabled = true;
      return Response.json({ ...chief, archived_at: null });
    }
  }, { role: "admin" });
  expect(screen.queryByRole("button", { name: "启用接力官" })).toBeNull();
  fireEvent.click(await screen.findByRole("button", { name: "启用接力官" }));
  await screen.findByRole("alert");
  click("启用接力官");
  await screen.findByRole("row", { name: /Beacon/u });
  expect(screen.queryByRole("button", { name: "启用接力官" })).toBeNull();
  expect(writes.map(({ method, path }) => [method, path])).toEqual([
    ["POST", `${agentsPath}/chief-of-staff`], ["POST", `${agentsPath}/chief-of-staff`],
  ]);
});

test.each(["member", "owner"] as const)("chief availability for a %s with no chief", async role => {
  mountAgents(<AgentsPage />, undefined, { role });
  await screen.findByText(agent.name);
  expect(Boolean(screen.queryByRole("button", { name: "启用接力官" }))).toBe(role === "owner");
});

test("filters active and archived agents and shows their runtime status", async () => {
  const { fetch } = mountAgents(<AgentsPage />);
  const row = await screen.findByRole("row", { name: /Atlas/u });
  expect(within(row).getByRole("link").getAttribute("href")).toBe("/acme-inc/agents/agent-1");
  expect(within(row).getByText(agent.description)).toBeTruthy();
  expect(within(row).getByText(agent.model)).toBeTruthy();
  expect(within(row).getByText("3")).toBeTruthy();
  expect(await within(row).findByText(t("runtimeOnline"))).toBeTruthy();
  expect(within(row).getByText("Pi").className).toContain("text-info-ink");
  expect(within(row).queryByText(runtime.cli_version)).toBeNull();
  expect(screen.queryByText(archived.name)).toBeNull();
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).searchParams.get("include_archived") === "true")).toBe(true);

  click(t("archived"));
  const archivedRow = screen.getByRole("row", { name: /Beacon/u });
  expect(within(archivedRow).getByText(offlineRuntime.machine_name)).toBeTruthy();
  expect(within(archivedRow).getByText(t("runtimeOffline"))).toBeTruthy();
  expect(within(archivedRow).getByText(t("archived"))).toBeTruthy();
  expect(screen.queryByText(agent.name)).toBeNull();
  click(t("agentActive"));
  expect(screen.getByText(agent.name)).toBeTruthy();
});

test("manual creation works without an online runtime and sends password fields and literal arguments", async () => {
  const { writes, navigation, client } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, runtime_id: null });
  }, { runtimes: [offlineRuntime] });

  await screen.findByText(t("agentGenerateOfflineHint"));
  expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", true);
  click(t("agentCreate"));
  expect(stepState()).toEqual([`${t("agentStepRuntime")}*`, t("agentStepDetails"), t("agentStepDone")]);
  expect(runtimeRadio(t("agentRuntimeLater"))).toHaveProperty("checked", true);
  expect(within(runtimeRadio(/Laptop/u).closest("label")!).getByText(t("runtimeOffline"))).toBeTruthy();
  click(t("agentNext"));
  expect(stepState()).toEqual([t("agentStepRuntime"), `${t("agentStepDetails")}*`, t("agentStepDone")]);
  fill(t("agentName"), "  Altair  ");
  fill(t("agentDescription"), "Checks output");
  fill(t("agentInstructions"), "Verify format.\nFlag errors.");
  fill(t("agentModel"), "test/model");
  fill(t("agentThinking"), "max");
  fill(t("agentConcurrency"), "50");
  click(t("agentArgAdd"));
  fill(t("agentArgNumber", { number: 1 }), "--label");
  click(t("agentArgAdd"));
  fill(t("agentArgNumber", { number: 2 }), "${EXAMPLE} has spaces");
  click(t("agentEnvAdd"));
  expect(screen.queryByText(t("agentEnvHint"))).toBeNull();
  fill(t("agentEnvKey"), "TOKEN");
  expect(screen.getByLabelText(t("agentEnvValue"))).toHaveProperty("type", "password");
  fill(t("agentEnvValue"), "new-secret=value");
  click(t("agentCreateSubmit"));

  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(stepState()).toEqual([t("agentStepRuntime"), t("agentStepDetails"), `${t("agentStepDone")}*`]);
  expect(navigation.push).not.toHaveBeenCalled();
  click(t("agentOpenCreated"));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/agents/agent-1"));
  expect(writes).toEqual([{ path: agentsPath, method: "POST", body: {
    name: "Altair", description: "Checks output", instructions: "Verify format.\nFlag errors.",
    runtime_id: null, model: "test/model", thinking_level: "max", max_concurrency: 50,
    custom_args: ["--label", "${EXAMPLE} has spaces"], env_vars: { TOKEN: "new-secret=value" },
    auto_bind_defaults: false,
  } }]);
  expect(client.getMutationCache().getAll()).toHaveLength(0);
});

test("the wizard validates the current step and keeps entered values when going back", async () => {
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, runtime_id: null });
  });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  click(t("agentCreate"));
  expect(runtimeRadio(/Build station/u)).toHaveProperty("checked", true);
  expect(within(runtimeRadio(/Build station/u).closest("label")!).getByText(t("runtimeOnline"))).toBeTruthy();
  fireEvent.click(runtimeRadio(/Laptop/u));
  click(t("agentNext"));
  expect(screen.getByRole("dialog", { name: t("agentCreate") })).toBeTruthy();

  fill(t("agentName"), "   ");
  click(t("agentCreateSubmit"));
  expect(screen.getByRole("alert").textContent).toBe(t("agentNameRequired"));
  fill(t("agentName"), "Altair");
  fill(t("agentInstructions"), "Check twice.");
  click(t("agentArgAdd"));
  fill(t("agentArgNumber", { number: 1 }), "x".repeat(257));
  click(t("agentCreateSubmit"));
  expect(screen.getByRole("alert").textContent).toBe(t("agentArgsInvalid"));
  expect(writes).toEqual([]);

  click(t("agentBack"));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(runtimeRadio(/Laptop/u)).toHaveProperty("checked", true);
  fireEvent.click(runtimeRadio(t("agentRuntimeLater")));
  click(t("agentNext"));
  expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", "Altair");
  expect(screen.getByLabelText(t("agentInstructions"))).toHaveProperty("value", "Check twice.");
  expect(screen.getByLabelText(t("agentArgNumber", { number: 1 }))).toHaveProperty("value", "x".repeat(257));
  fill(t("agentArgNumber", { number: 1 }), "--strict");
  fill(t("agentConcurrency"), "2");
  click(t("agentCreateSubmit"));
  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(writes).toEqual([{ path: agentsPath, method: "POST", body: {
    name: "Altair", description: "", instructions: "Check twice.", runtime_id: null, model: "",
    thinking_level: "", max_concurrency: 2, custom_args: ["--strict"], auto_bind_defaults: false,
  } }]);
});

test.each(["chat", "assign"] as const)("the done step continues into the %s dialog for the new agent", async action => {
  const created = { ...agent, id: "agent-new", name: "Altair" };
  let saved = false;
  mountAgents(<AgentsPage />, (path, method) => {
    if (path === agentsPath && method === "POST") {
      saved = true;
      return Response.json(created);
    }
    if (path === agentsPath) return Response.json({ agents: saved ? [agent, created] : [agent] });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/workflows") return Response.json({
      workflows: [{ ...workflow([step("todo", 0), step("done", 1)], true), id: project.workflow_id }],
    });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/squads") return Response.json({ squads: [] });
  });
  await screen.findByText(agent.name);
  openCreateDetails();
  fill(t("agentName"), "Altair");
  click(t("agentCreateSubmit"));
  const done = within(await screen.findByRole("dialog", { name: t("agentCreated") }));
  expect(done.getByText(t("agentCreatedNamed", { name: created.name }))).toBeTruthy();
  expect(done.getByRole("button", { name: t("agentOpenCreated") })).toBeTruthy();
  expect(done.getByRole("button", { name: t("close") })).toBeTruthy();
  if (action === "chat") {
    fireEvent.click(done.getByRole("button", { name: t("agentStartChat") }));
    const chat = within(await screen.findByRole("dialog", { name: t("chatCreateTitle") }));
    expect(await chat.findByRole("radio", { name: /Altair/u, checked: true })).toBeTruthy();
  } else {
    fireEvent.click(done.getByRole("button", { name: t("agentAssignIssue") }));
    const dialog = within(await screen.findByRole("dialog", { name: t("issueNew") }));
    await waitFor(() => expect(dialog.getByRole("button", { name: t("issueAssignee") }).textContent).toContain(created.name));
    fireEvent.click(dialog.getByRole("button", { name: t("issueAssignee") }));
    expect(await dialog.findByRole("menuitemradio", { name: created.name, checked: true })).toBeTruthy();
  }
  expect(screen.queryByRole("dialog", { name: t("agentCreated") })).toBeNull();
});

test("generation revises the current draft with manual edits and continues into the wizard", async () => {
  const revised = { ...generated, name: "Hand edited", instructions: "Read the diff strictly.", suggested_skill_ids: ["one-skill"] };
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") {
      return Response.json(writes.filter(write => write.path === generatePath).length === 1 ? generated : revised);
    }
    if (path === agentsPath && method === "POST") return Response.json(agent);
  });
  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  expect(screen.getByText(t("agentDraftEmpty"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("agentBuilderMoreSettings") })).toHaveProperty("disabled", true);
  expect(screen.getByRole("button", { name: t("agentCreateSubmit") })).toHaveProperty("disabled", true);
  fill(t("agentGeneratePrompt"), "Review changes before release");
  click(t("agentGenerateDraft"));
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  // A daemon without replies gets a summary line instead.
  const fallback = t("agentBuilderReplyFallback", { name: generated.name });
  const conversation = within(screen.getByRole("list", { name: t("agentBuilderConversation") }));
  expect(conversation.getAllByRole("listitem").map(item => item.textContent)).toEqual([
    t("agentBuilderSpeakerYou") + "Review changes before release", t("agentBuilderSpeakerAssistant") + fallback,
  ]);
  expect(screen.getByLabelText(t("agentGeneratePrompt"))).toHaveProperty("value", "");
  expect(screen.getByLabelText(t("agentDescription"))).toHaveProperty("value", generated.description);
  const third = await screen.findByRole("checkbox", { name: new RegExp(thirdSkill.name, "u") });
  expect(third).toHaveProperty("checked", true);

  fill(t("agentName"), "Hand edited");
  fireEvent.click(third);
  fill(t("agentGeneratePrompt"), "Be stricter");
  click(t("agentGenerateRevise"));
  await waitFor(() => expect(screen.getByLabelText(t("agentInstructions"))).toHaveProperty("value", revised.instructions));
  expect(writes[1]).toEqual({ path: generatePath, method: "POST", body: {
    runtime_id: runtime.id, prompt: "Be stricter", current_draft: {
      name: "Hand edited", description: generated.description, instructions: generated.instructions,
      suggested_skill_ids: ["one-skill", "other-skill"], model: "", visibility: "workspace", conversation_starters: [],
    },
    history: [{ role: "user", text: "Review changes before release" }],
  } });
  expect(conversation.getAllByRole("listitem")).toHaveLength(4);
  expect(screen.getByRole("checkbox", { name: new RegExp(otherSkill.name, "u") })).toHaveProperty("checked", false);

  click(t("agentBuilderMoreSettings"));
  await screen.findByRole("dialog", { name: t("agentReviewDraft") });
  expect(stepState()).toEqual([t("agentStepRuntime"), `${t("agentStepDetails")}*`, t("agentStepDone")]);
  expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", "Hand edited");
  expect(screen.getByLabelText(t("agentInstructions"))).toHaveProperty("value", revised.instructions);
  expect(await screen.findByRole("checkbox", { name: new RegExp(skill.name, "u") })).toHaveProperty("checked", true);
  expect(screen.getByText(t("agentSkillSuggestedBadge"))).toBeTruthy();
  expect(screen.getByRole("checkbox", { name: new RegExp(otherSkill.name, "u") })).toHaveProperty("checked", false);
  click(t("agentBack"));
  expect(runtimeRadio(/Build station/u)).toHaveProperty("checked", true);
});

test("edits only changed fields and sends replacement values and null for cleared keys", async () => {
  let saved = false;
  const { writes, client } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath && method === "PATCH") saved = true;
    if (path === agentPath && saved) return Response.json({ ...agent, name: "Altair", env_var_keys: ["KEEP", "REPLACE"] });
  });
  await screen.findByRole("heading", { name: agent.name });
  expect((await screen.findByText("Alice Chen")).closest("dd")).toBeTruthy();
  expect(screen.getByText(agent.instructions, { normalizer: value => value })).toBeTruthy();
  expect(screen.getByText(t("agentEnvCount", { count: 3 }))).toBeTruthy();
  expect(screen.getByText(t("agentThinkingXhigh"))).toBeTruthy();
  expect(screen.getByText("very quiet")).toBeTruthy();
  const switcher = within(screen.getByTestId("agent-harness-switcher"));
  const runtimeStatus = await switcher.findByRole("status", { name: t("runtimeOnline") });
  expect(runtimeStatus.querySelector(".bg-online")?.getAttribute("aria-hidden")).toBe("true");
  expect(switcher.getByText("Pi")).toBeTruthy();

  click(t("agentEdit"));
  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.getByText(t("agentEnvHint"))).toBeTruthy();
  expect(dialog.getByRole("option", {
    name: t("agentRuntimeOptionCli", { name: "Build station", cli: "Pi", version: "1.6.1", status: t("runtimeOnline") }),
  })).toBeTruthy();
  expect(dialog.getAllByText(t("agentEnvConfigured"))).toHaveLength(3);
  expect(dialog.queryByDisplayValue("stored-secret")).toBeNull();
  expect(dialog.queryByLabelText(t("agentEnvValue"))).toBeNull();
  click(t("agentEnvReplaceNamed", { key: "REPLACE" }));
  const replacement = t("agentEnvValueNamed", { key: "REPLACE" });
  expect(dialog.getByLabelText(replacement)).toHaveProperty("value", "");
  fill(replacement, "replacement-secret");
  click(t("agentEnvClearNamed", { key: "REMOVE" }));
  expect(dialog.getByText(t("agentEnvWillClear"))).toBeTruthy();

  fill(t("agentName"), "Altair");
  click(t("save"));
  await screen.findByRole("heading", { name: "Altair" });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: agentPath, method: "PATCH", body: {
    name: "Altair", env_vars: { REPLACE: "replacement-secret", REMOVE: null },
  } }]);
  expect(client.getMutationCache().getAll()).toHaveLength(0);
});

test("archives and restores after confirmation", async () => {
  let archivedAt: string | null = null;
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === `${agentPath}/archive` && method === "POST") archivedAt = timestamp;
    else if (path === `${agentPath}/restore` && method === "POST") archivedAt = null;
    else if (path !== agentPath || method !== "GET") return;
    return Response.json({ ...agent, archived_at: archivedAt });
  }, { role: "admin" });

  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentArchive"));
  expect(screen.getByText(t("agentArchiveWarning"))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toEqual([]);
  selectAgentAction(t("agentArchive"));
  click(t("agentConfirmArchive"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByRole("navigation", { name: t("agentBreadcrumb") }).textContent).toContain(t("archived"));
  expect(screen.queryByTestId("agent-harness-switcher")).toBeNull();
  expect(screen.queryByRole("button", { name: t("agentStartChat") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("agentAssignIssue") })).toBeNull();
  selectAgentAction(t("agentRestore"));
  expect(screen.getByText(t("agentRestoreHelp"))).toBeTruthy();
  click(t("agentConfirmRestore"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.map(({ path, method }) => [path, method])).toEqual([
    [`${agentPath}/archive`, "POST"], [`${agentPath}/restore`, "POST"],
  ]);
});

test("workspace members can chat and assign tasks on active agents without admin write controls or local-skill scan calls", async () => {
  let localSkillsRequested = false;
  mountAgents(<><AgentsPage /><AgentDetailPage id={agent.id} /></>, (path) => {
    if (path === `/api/runtimes/${runtime.id}/local-skills`) {
      localSkillsRequested = true;
      return Response.json({ error: { code: "forbidden", message: "forbidden" } }, { status: 403 });
    }
  }, { role: "member" });
  await screen.findByRole("link", { name: agent.name });
  await screen.findByRole("heading", { name: agent.name });
  expect(screen.getByRole("button", { name: t("agentStartChat") })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("agentAssignIssue") })).toBeTruthy();
  expect(screen.queryByTestId("agent-harness-switcher")).toBeNull();
  const menu = openAgentMenu();
  for (const key of ["agentArchive", "agentRestore", "agentRuntimeSettings"] as const) {
    expect(menu.queryByRole("menuitem", { name: t(key) })).toBeNull();
  }
  for (const key of ["agentCreate", "agentGenerate", "agentEdit"] as const) {
    expect(screen.queryByRole("button", { name: t(key) })).toBeNull();
  }
  expect(localSkillsRequested).toBe(false);
});

test("starts a private chat with the detail agent and waits for the server before navigating", async () => {
  let resolveCreate: ((response: Response) => void) | undefined;
  const { writes, navigation } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentsPath) return Response.json({ agents: [{ ...agent, id: "agent-other", name: "First agent" }, agent] });
    if (path === "/api/chats" && method === "POST") {
      return new Promise<Response>(resolve => { resolveCreate = resolve; });
    }
  });
  await screen.findByRole("heading", { name: agent.name });
  click(t("agentStartChat"));
  const dialog = within(screen.getByRole("dialog"));
  expect(await dialog.findByRole("radio", { name: /Atlas/u, checked: true })).toBeTruthy();
  expect(await dialog.findByText(t("chatPrivacyNotice", {
    machine: runtime.machine_name, owner: "Alice Chen",
  }))).toBeTruthy();
  click(t("chatCreateSubmit"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/chats", method: "POST", body: { agent_id: agent.id } }]));
  expect(navigation.push).not.toHaveBeenCalled();
  await act(async () => {
    resolveCreate?.(Response.json({ chat: {
      id: "new-chat", workspace_id: workspace.id, owner_user_id: "alice", agent_id: agent.id,
      title: agent.name, next_turn_seq: 1, archived_at: null, created_at: timestamp, updated_at: timestamp,
    } }, { status: 201 }));
  });
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/chats/new-chat"));
});

test("the quick-chat menu action opens the drawer with the detail agent suggested", async () => {
  const standalone = mountAgents(<AgentDetailPage id={agent.id} />);
  await screen.findByRole("heading", { name: agent.name });
  expect(openAgentMenu().queryByRole("menuitem", { name: t("quickChatWithAgent") })).toBeNull();
  standalone.unmount();

  mountAgents(<AppShell><AgentDetailPage id={agent.id} /></AppShell>, path => {
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/chats") return Response.json({ chats: [], next_cursor: null });
    if (path === agentsPath) return Response.json({ agents: [{ ...agent, id: "agent-other", name: "First agent" }, agent, archived] });
  });
  await screen.findByRole("heading", { name: agent.name });
  expect(screen.getByRole("button", { name: t("agentStartChat") })).toBeTruthy();
  selectAgentAction(t("quickChatWithAgent"));
  const drawer = await screen.findByRole("region", { name: t("quickChatTitle") });
  const starts = await within(drawer).findAllByRole("button", { name: /^与 .+ 开始对话$/u });
  expect(starts.map(button => button.getAttribute("aria-label"))).toEqual([
    t("chatLaunchpadStartWith", { name: agent.name }),
    t("chatLaunchpadStartWith", { name: "First agent" }),
  ]);
});

test("agent details show a single action bar and keep advanced properties collapsed", async () => {
  mountAgents(<AgentDetailPage id={agent.id} />);

  const title = await screen.findByRole("heading", { name: agent.name });
  expect(await screen.findByText(t("agentCurrentIdle"))).toBeTruthy();
  const page = title.closest("section");
  expect(page?.className).toContain("pb-[calc(4rem+var(--shell-launcher-inset,0px))]");
  const breadcrumb = within(screen.getByRole("navigation", { name: t("agentBreadcrumb") }));
  expect(breadcrumb.getByRole("link", { name: t("agents") }).getAttribute("href")).toBe("/acme-inc/agents");
  const bar = breadcrumb.getByText(agent.name).closest("header");
  expect(bar?.classList.contains("h-12")).toBe(true);
  expect(bar?.contains(screen.getByRole("button", { name: t("agentStartChat") }))).toBe(true);
  expect(bar?.contains(screen.getByRole("button", { name: t("agentAssignIssue") }))).toBe(true);
  expect(screen.queryByRole("menu")).toBeNull();

  const properties = within(screen.getByRole("complementary", { name: t("agentExecutionConfig") }));
  expect(properties.getByText(t("agentOwner"))).toBeTruthy();
  expect(properties.queryByText(t("agentCreator"))).toBeNull();
  const summary = properties.getByText(t("agentAdvancedProperties"));
  const disclosure = summary.closest("details");
  expect(disclosure?.open).toBe(false);
  expect(disclosure?.contains(properties.getByText(t("createdAt")))).toBe(true);
  fireEvent.click(summary);
  expect(disclosure?.open).toBe(true);
  click(t("agentCollapseProperties"));
  expect(screen.queryByRole("complementary", { name: t("agentExecutionConfig") })).toBeNull();
  click(t("agentExpandProperties"));
  expect(screen.getByRole("complementary", { name: t("agentExecutionConfig") })).toBeTruthy();
});

test.each([false, true])("the smoke-test action respects archived state (%s)", async isArchived => {
  const smokePath = agentPath + "/smoke-test";
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath) return Response.json({ ...agent, archived_at: isArchived ? timestamp : null });
    if (path === smokePath && method === "POST") return Response.json({ chat_id: "smoke-chat", run_id: "smoke-run" });
  });

  await screen.findByRole("heading", { name: agent.name });
  const smoke = openAgentMenu().getByRole("menuitem", { name: t("agentSmokeTestButton") });
  expect(smoke).toHaveProperty("disabled", isArchived);
  fireEvent.click(smoke);
  if (isArchived) {
    expect(writes).toEqual([]);
    return;
  }
  expect(await screen.findByText(t("agentSmokeStarted"))).toBeTruthy();
  expect(screen.getByRole("link", { name: t("agentSmokeOpenRun") }).getAttribute("href"))
    .toBe(paths.chat(workspace.slug, "smoke-chat", { runId: "smoke-run" }));
  expect(writes).toEqual([{ path: smokePath, method: "POST", body: undefined }]);
});

const claudeHarness = { ...runtime, id: "claude-harness", cli_kind: "claude", cli_version: "2.1.0" };
const codexHarness = { ...runtime, id: "codex-harness", cli_kind: "codex", cli_version: "1.2.0" };

test("switches from Claude to Codex inline with a model reset and closes after success", async () => {
  let stored = { ...agent, runtime_id: claudeHarness.id };
  let resolvePatch: (() => void) | undefined;
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath && method === "GET") return Response.json(stored);
    if (path === agentPath && method === "PATCH") {
      return new Promise<Response>(resolve => {
        resolvePatch = () => {
          stored = { ...stored, runtime_id: codexHarness.id, model: "" };
          resolve(Response.json(stored));
        };
      });
    }
  }, { runtimes: [codexHarness, claudeHarness] });

  await screen.findByText(claudeHarness.machine_name, { exact: false });
  const trigger = screen.getByTestId("agent-harness-switcher");
  fireEvent.click(trigger);
  const panel = within(screen.getByRole("dialog", { name: t("agentChooseRuntime") }));
  expect(panel.queryByRole("button", { name: claudeHarness.machine_name })).toBeNull();
  expect(panel.getByText(t("agentHarnessOnlineCount", { online: 2, total: 2 }))).toBeTruthy();
  expect(panel.getByRole("button", { name: new RegExp(cliKindLabel("claude"), "u"), pressed: true })).toBeTruthy();
  const codex = panel.getByRole("button", { name: new RegExp(cliKindLabel("codex"), "u"), pressed: false });
  fireEvent.click(codex);
  await waitFor(() => expect(writes).toEqual([
    { path: agentPath, method: "PATCH", body: { runtime_id: codexHarness.id, model: "" } },
  ]));
  expect(screen.getByRole("dialog", { name: t("agentChooseRuntime") })).toBeTruthy();
  await act(async () => { resolvePatch?.(); });
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("agentChooseRuntime") })).toBeNull());
  expect(trigger.textContent).toContain(cliKindLabel("codex"));
  expect(screen.getByRole("button", { name: t("agentModelDefault") })).toBeTruthy();
  expect(document.activeElement).toBe(trigger);
});

test("drills up to machines and switches to the same Harness on another machine without resetting the model", async () => {
  const remoteClaude = { ...offlineRuntime, id: "remote-claude", machine_name: "A remote laptop", cli_kind: "claude" };
  let stored = { ...agent, runtime_id: claudeHarness.id };
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath && method === "PATCH") stored = { ...stored, runtime_id: remoteClaude.id };
    if (path === agentPath) return Response.json(stored);
  }, { runtimes: [remoteClaude, codexHarness, claudeHarness] });

  await screen.findByText(claudeHarness.machine_name, { exact: false });
  const trigger = screen.getByTestId("agent-harness-switcher");
  fireEvent.click(trigger);
  let panel = within(screen.getByRole("dialog", { name: t("agentChooseRuntime") }));
  expect(panel.getAllByRole("button").slice(1).map(button => button.textContent)).toEqual([
    cliKindLabel("claude"), cliKindLabel("codex"),
  ]);
  fireEvent.click(panel.getByRole("button", { name: claudeHarness.machine_name }));
  const machines = panel.getAllByRole("button");
  expect(machines.map(button => button.textContent)).toEqual([
    claudeHarness.machine_name + t("agentHarnessOnlineCount", { online: 2, total: 2 }) + "›",
    remoteClaude.machine_name + t("agentHarnessOnlineCount", { online: 0, total: 1 }) + "›",
  ]);
  fireEvent.click(machines[1]!);
  expect(panel.getByRole("button", { name: remoteClaude.machine_name })).toBeTruthy();
  fireEvent.keyDown(screen.getByRole("dialog", { name: t("agentChooseRuntime") }), { key: "Escape" });
  expect(screen.queryByRole("dialog", { name: t("agentChooseRuntime") })).toBeNull();
  expect(document.activeElement).toBe(trigger);

  fireEvent.click(trigger);
  panel = within(screen.getByRole("dialog", { name: t("agentChooseRuntime") }));
  fireEvent.click(panel.getByRole("button", { name: claudeHarness.machine_name }));
  fireEvent.click(panel.getByRole("button", { name: new RegExp(remoteClaude.machine_name, "u") }));
  fireEvent.click(panel.getByRole("button", { name: new RegExp(cliKindLabel("claude"), "u"), pressed: false }));
  await waitFor(() => expect(trigger.textContent).toContain(remoteClaude.machine_name));
  expect(writes).toEqual([{ path: agentPath, method: "PATCH", body: { runtime_id: remoteClaude.id } }]);
  expect(screen.getByRole("button", { name: agent.model })).toBeTruthy();
});

test("an unbound agent starts at the machine list and shows versions for matching Harnesses", async () => {
  const otherClaude = { ...claudeHarness, id: "claude-older", cli_version: "1.0.0" };
  mountAgents(<AgentDetailPage id={agent.id} />, path =>
    path === agentPath ? Response.json({ ...agent, runtime_id: null }) : undefined,
  { runtimes: [claudeHarness, offlineRuntime, otherClaude] });

  const trigger = await screen.findByRole("button", { name: t("agentChooseRuntime") });
  fireEvent.click(trigger);
  const panel = within(screen.getByRole("dialog", { name: t("agentChooseRuntime") }));
  expect(panel.queryByRole("button", { name: /Claude/u })).toBeNull();
  fireEvent.click(panel.getByRole("button", { name: new RegExp(claudeHarness.machine_name, "u") }));
  const harnesses = panel.getAllByRole("button", { name: /Claude/u });
  expect(harnesses.map(button => button.textContent)).toEqual([
    cliKindLabel("claude") + "· " + otherClaude.cli_version,
    cliKindLabel("claude") + "· " + claudeHarness.cli_version,
  ]);
});

test("an empty issue peer-asks response leaves the sidebar section unmounted", async () => {
  const path = "/api/issues/issue-101/peer-asks";
  const { client, fetch } = mountSettings(<IssuePeerAsksSection issueId="issue-101" />, requestPath =>
    requestPath === path ? Response.json({ peer_asks: [] }) : failure("unexpected", 500));
  await waitFor(() => expect(fetch.mock.calls.some(([url]) => new URL(String(url)).pathname === path)).toBe(true));
  await waitFor(() => expect(client.isFetching()).toBe(0));
  expect(screen.queryByTestId("issue-peer-asks-section")).toBeNull();
  expect(screen.queryByText(t("peerAsksTitle"))).toBeNull();
  expect(screen.queryByText(t("peerAsksEmpty"))).toBeNull();
});

test("opens issue creation with the detail agent and loads project, workflow and status choices", async () => {
  mountAgents(<AgentDetailPage id={agent.id} />, path => {
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/workflows") return Response.json({
      workflows: [{ ...workflow([step("todo", 0), step("done", 1)], true), id: project.workflow_id }],
    });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/squads") return Response.json({ squads: [] });
  });
  await screen.findByRole("heading", { name: agent.name });
  click(t("agentAssignIssue"));
  const dialog = within(await screen.findByRole("dialog", { name: t("issueNew") }));
  await waitFor(() => expect(dialog.getByRole("button", { name: t("issueAssignee") }).textContent).toContain(agent.name));
  fireEvent.click(dialog.getByRole("button", { name: t("issueAssignee") }));
  const assigneeMenu = within(await dialog.findByRole("menu", { name: t("issueAssignee") }));
  expect(assigneeMenu.getByRole("menuitemradio", { name: agent.name, checked: true })).toBeTruthy();
  expect(assigneeMenu.getByRole("menuitemradio", { name: "Alice Chen" })).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("projects") }));
  const projectMenu = within(await dialog.findByRole("menu", { name: t("projects") }));
  fireEvent.click(await projectMenu.findByRole("menuitemradio", { name: project.name }));
  fireEvent.click(dialog.getByRole("button", { name: t("issueStatus") }));
  const statusMenu = within(await dialog.findByRole("menu", { name: t("issueStatus") }));
  expect(await statusMenu.findByRole("menuitemradio", { name: t("statusDone") })).toBeTruthy();
});

test.each(["running", "claimed"])("shows recent issue runs and detects a %s run outside the recent list", async status => {
  const task = issue(7);
  const recent = {
    id: "run-new", workspace_id: workspace.id, issue_id: task.id, agent_id: agent.id, runtime_id: runtime.id,
    status: "completed", trigger_kind: "assign", triggered_by_type: "member", triggered_by_id: "alice",
    attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", claimed_at: timestamp,
    started_at: timestamp, finished_at: timestamp, last_heartbeat_at: timestamp, created_at: timestamp, updated_at: timestamp,
  };
  const { fetch } = mountAgents(<AgentDetailPage id={agent.id} />, (path, _method, search) => {
    if (path === "/api/runs") {
      const filter = search.get("status");
      const runs = filter === null ? [recent] : filter === status ? [{ ...recent, id: "run-old", status }] : [];
      return Response.json({ runs, next_cursor: null });
    }
    if (path === `/api/issues/${task.id}`) return Response.json(task);
  });
  const section = within(await screen.findByRole("region", { name: t("agentRecentRuns") }));
  expect(await section.findByRole("link", { name: task.identifier })).toHaveProperty("pathname", "/acme-inc/issues/ACM-7");
  expect(section.getByRole("link", { name: t("runViewLogs") })).toHaveProperty("pathname", "/acme-inc/runs/run-new");
  expect(section.getByText(t("runCompleted"))).toBeTruthy();
  expect(section.getByText(t("runTriggerAssign"))).toBeTruthy();
  expect(section.getByText((_, element) => element?.getAttribute("datetime") === timestamp)).toBeTruthy();
  expect(await section.findByText(t("agentRunningNow"))).toBeTruthy();
  expect(section.getAllByRole("link", { name: t("runViewLogs") })).toHaveLength(1);
  const searches = fetch.mock.calls.map(([url]) => new URL(String(url))).filter(url => url.pathname === "/api/runs");
  expect(searches.map(url => Object.fromEntries(url.searchParams))).toEqual(expect.arrayContaining([
    { agent_id: agent.id, limit: "10" },
    { agent_id: agent.id, status: "claimed", limit: "1" },
    { agent_id: agent.id, status: "running", limit: "1" },
  ]));
});

test("reviews a generated draft before saving and retries only failed skill bindings", async () => {
  let attempts = 0;
  const bindPath = (skillId: string) => `${agentPath}/skills/${skillId}`;
  const { writes, navigation } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json(generated);
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, name: "Reviewed draft" });
    if (method === "PUT") {
      const bound = [skill, otherSkill].find(item => bindPath(item.id) === path);
      if (!bound) return;
      if (bound.id === otherSkill.id && attempts++ === 0) return failure("not_found", 404);
      return Response.json({ workspace_id: workspace.id, agent_id: agent.id, skill_id: bound.id,
        enabled: true, created_at: timestamp, updated_at: timestamp });
    }
  });

  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  expect(screen.getByLabelText(t("agentRuntime"))).toHaveProperty("value", runtime.id);
  expect(screen.queryByRole("option", { name: offlineRuntime.machine_name })).toBeNull();
  fill(t("agentGeneratePrompt"), "Review changes before release");
  click(t("agentGenerateDraft"));
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  click(t("agentBuilderMoreSettings"));
  await screen.findByRole("dialog", { name: t("agentReviewDraft") });
  expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name);
  expect(screen.getByLabelText(t("agentDescription"))).toHaveProperty("value", generated.description);
  expect(screen.getByLabelText(t("agentInstructions"))).toHaveProperty("value", generated.instructions);
  expect(writes).toEqual([{ path: generatePath, method: "POST", body: {
    runtime_id: runtime.id, prompt: "Review changes before release",
  } }]);

  fill(t("agentName"), "Reviewed draft");
  const review = await screen.findByRole("checkbox", { name: new RegExp(skill.name, "u") });
  const release = screen.getByRole("checkbox", { name: new RegExp(otherSkill.name, "u") });
  const style = screen.getByRole("checkbox", { name: new RegExp(thirdSkill.name, "u") });
  expect(review).toHaveProperty("checked", true);
  expect(release).toHaveProperty("checked", true);
  expect(style).toHaveProperty("checked", true);
  fireEvent.click(style);
  click(t("agentCreateSubmit"));
  await screen.findByText(t("agentBindingsFailed"));
  expect(screen.getByText(t("agentBindingFailure", { name: otherSkill.name, message: t("errorNotFound") }))).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
  click(t("agentRetryBindings"));
  await waitFor(() => expect(screen.queryByText(t("agentBindingsFailed"))).toBeNull());
  expect(screen.getByRole("dialog", { name: t("agentCreated") })).toBeTruthy();
  click(t("agentOpenCreated"));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/agents/agent-1"));
  expect(writes.slice(1)).toEqual([
    { path: agentsPath, method: "POST", body: {
      name: "Reviewed draft", description: generated.description, instructions: generated.instructions,
      runtime_id: runtime.id, model: "", thinking_level: "", max_concurrency: 6, custom_args: [],
      visibility: "workspace", auto_bind_defaults: false,
    } },
    ...[skill.id, otherSkill.id, otherSkill.id].map(id => ({ path: bindPath(id), method: "PUT", body: { enabled: true } })),
  ]);
});

test("generation shows progress and keeps the runtime and prompt after a timeout", async () => {
  let resolve!: (response: Response) => void;
  const request = new Promise<Response>(finish => { resolve = finish; });
  const { writes } = mountSettings(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return request;
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime, { ...offlineRuntime, online: true }] });
    return Response.json({ agents: [] });
  });

  await screen.findByText(t("agentActiveEmpty"));
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  click(t("agentGenerate"));
  fill(t("agentRuntime"), offlineRuntime.id);
  fill(t("agentGeneratePrompt"), "Keep this prompt");
  click(t("agentGenerateDraft"));
  await screen.findByText(t("agentGenerating"));
  resolve(failure("rpc_timeout", 504));
  expect((await screen.findByRole("alert")).textContent).toBe(t("agentGenerateTimeout"));
  expect(screen.getByLabelText(t("agentRuntime"))).toHaveProperty("value", offlineRuntime.id);
  expect(screen.getByLabelText(t("agentGeneratePrompt"))).toHaveProperty("value", "Keep this prompt");
  expect(screen.getByRole("button", { name: t("agentGenerateDraft") })).toHaveProperty("disabled", false);
  expect(writes).toHaveLength(1);
});

test("a stopped daemon becomes offline while the agent page stays open", async () => {
  vi.useFakeTimers();
  try {
    const startedAt = Date.now();
    mountAgents(<AgentsPage />, path => path === "/api/runtimes" ? Response.json({
      runtimes: [{ ...runtime, online: Date.now() - startedAt < 60_000 }],
    }) : undefined);
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    expect(screen.getByText(t("runtimeOnline"))).toBeTruthy();
    expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false);

    await act(async () => { await vi.advanceTimersByTimeAsync(60_100); });
    expect(screen.getByText(t("runtimeOffline"))).toBeTruthy();
    expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", true);
  } finally {
    vi.useRealTimers();
  }
});

test.each(["unmount during creation", "switch during binding"])("an interrupted draft save stops after %s", async phase => {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(finish => { resolve = finish; });
  const firstBinding = agentPath + "/skills/" + skill.id;
  const binding = Response.json({ workspace_id: workspace.id, agent_id: agent.id,
    skill_id: skill.id, enabled: true, created_at: timestamp, updated_at: timestamp });
  const { unmount, writes, navigation } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json(generated);
    if (path === agentsPath && method === "POST") {
      return phase === "unmount during creation" ? pending : Response.json(agent);
    }
    if (path === firstBinding && method === "PUT") return pending;
  });

  await generateDraft("Review changes");
  expect(await screen.findByRole("checkbox", { name: new RegExp(skill.name, "u") })).toHaveProperty("checked", true);
  expect(screen.getByRole("checkbox", { name: new RegExp(otherSkill.name, "u") })).toHaveProperty("checked", true);
  fireEvent.click(screen.getByRole("checkbox", { name: new RegExp(thirdSkill.name, "u") }));
  click(t("agentCreateSubmit"));
  if (phase === "unmount during creation") {
    await waitFor(() => expect(writes.at(-1)?.path).toBe(agentsPath));
    unmount();
    await act(async () => { resolve(Response.json(agent)); });
  } else {
    await waitFor(() => expect(writes.at(-1)?.path).toBe(firstBinding));
    setCurrentWorkspace("other", "other");
    try {
      await act(async () => { resolve(binding); });
    } finally {
      setCurrentWorkspace(workspace.slug, workspace.id);
    }
  }
  expect(writes.map(write => write.path)).toEqual(
    phase === "unmount during creation" ? [generatePath, agentsPath] : [generatePath, agentsPath, firstBinding],
  );
  expect(navigation.push).not.toHaveBeenCalled();
});

test("editing an agent preserves untouched whitespace arguments", async () => {
  const stored = { ...agent, custom_args: [" "] };
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, path =>
    path === agentPath ? Response.json(stored) : undefined);
  await screen.findByRole("heading", { name: agent.name });
  click(t("agentEdit"));
  fill(t("agentDescription"), "Updated description");
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([
    { path: agentPath, method: "PATCH", body: { description: "Updated description" } },
  ]));
});

test.each([
  { key: "BATON_API_URL", message: t("agentEnvKeyReserved", { key: "BATON_API_URL" }) },
  { key: "PI_TOKEN", message: t("agentEnvKeyReserved", { key: "PI_TOKEN" }) },
  { key: "LD_PRELOAD", message: t("agentEnvKeyReserved", { key: "LD_PRELOAD" }) },
  { key: "DYLD_LIBRARY_PATH", message: t("agentEnvKeyReserved", { key: "DYLD_LIBRARY_PATH" }) },
  { key: "A".repeat(129), message: t("agentEnvKeyTooLong") },
])("rejects a reserved or overlong environment variable key before saving ($key)", async ({ key, message }) => {
  const { writes } = mountAgents(<AgentsPage />);
  await screen.findByText(agent.name);
  openCreateDetails();
  fill(t("agentName"), "New agent");
  click(t("agentEnvAdd"));
  fill(t("agentEnvKey"), key);
  fill(t("agentEnvValue"), "value");
  click(t("agentCreateSubmit"));
  expect(screen.getByRole("alert").textContent).toBe(message);
  expect(writes).toEqual([]);
});

test("a skill binding waiting for dispatch cannot cross an offline workspace switch", async () => {
  const { client, writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json(generated);
    if (path === agentsPath && method === "POST") return Response.json(agent);
  });
  await generateDraft("Review changes");
  expect(await screen.findByRole("checkbox", { name: new RegExp(skill.name, "u") })).toHaveProperty("checked", true);
  const unsubscribe = client.getMutationCache().subscribe(event => {
    if (event.type === "added") {
      onlineManager.setOnline(false);
      setCurrentWorkspace("other", "other");
    }
  });
  try {
    click(t("agentCreateSubmit"));
    await waitFor(() => expect(onlineManager.isOnline()).toBe(false));
    await act(async () => { onlineManager.setOnline(true); await client.resumePausedMutations(); });
    expect(writes.map(write => write.path)).toEqual([generatePath, agentsPath]);
  } finally {
    unsubscribe();
    setCurrentWorkspace(workspace.slug, workspace.id);
    onlineManager.setOnline(true);
  }
});

const modelsPath = `/api/runtimes/${runtime.id}/models`;
const models = {
  default_model: "anthropic/opus",
  models: [
    { id: "anthropic/opus", provider: "anthropic", model_id: "opus", name: "Claude Opus" },
    { id: "anthropic/haiku", provider: "anthropic", model_id: "haiku", name: "Claude Haiku" },
    { id: "openai/gpt", provider: "openai", model_id: "gpt", name: "GPT" },
  ],
};

function modelInput() {
  return screen.getByRole("combobox", { name: t("agentModel") });
}

function openModels() {
  const input = modelInput();
  fireEvent.click(input);
  return within(screen.getByRole("listbox", { name: t("agentModelList") }));
}

test("the model combobox suggests runtime models by provider and keeps Enter and Escape inside the list", async () => {
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === modelsPath) return Response.json(models);
    if (path === agentsPath && method === "POST") return Response.json(agent);
  });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  click(t("agentCreate"));
  expect(runtimeRadio(/Build station/u)).toHaveProperty("checked", true);
  click(t("agentNext"));
  const input = modelInput();
  expect(input.getAttribute("aria-expanded")).toBe("false");
  expect(input.getAttribute("aria-controls")).toBeNull();

  const list = openModels();
  expect(input.getAttribute("aria-expanded")).toBe("true");
  expect(input.getAttribute("aria-controls")).toBe(screen.getByRole("listbox").id);
  const opus = await list.findByRole("option", { name: /Claude Opus/u });
  const fallback = list.getByRole("option", { name: t("agentModelDefaultNamed", { model: "anthropic/opus" }) });
  const haiku = within(list.getByRole("group", { name: "anthropic" })).getByRole("option", { name: /Claude Haiku/u });
  expect(within(list.getByRole("group", { name: "openai" })).getByRole("option", { name: /GPT/u })).toBeTruthy();
  expect(input.getAttribute("aria-activedescendant")).toBe(fallback.id);
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(input.getAttribute("aria-activedescendant")).toBe(opus.id);
  expect(opus.getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "ArrowUp" });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(input.getAttribute("aria-activedescendant")).toBe(haiku.id);
  expect(fireEvent.keyDown(input, { key: "Enter", isComposing: true })).toBe(true);
  expect(fireEvent.keyDown(input, { key: "Enter" })).toBe(false);
  expect(input).toHaveProperty("value", "anthropic/haiku");
  expect(input.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("listbox")).toBeNull();

  fireEvent.change(input, { target: { value: "gp" } });
  let filtered = within(screen.getByRole("listbox"));
  expect(filtered.queryByRole("option", { name: /Claude/u })).toBeNull();
  expect(filtered.queryByRole("group", { name: "anthropic" })).toBeNull();
  expect(filtered.getByRole("option", { name: /GPT/u })).toBeTruthy();
  expect(filtered.getByRole("option", { name: t("agentModelCustom", { model: "gp" }) })).toBeTruthy();
  fireEvent.change(input, { target: { value: "GPT" } });
  filtered = within(screen.getByRole("listbox"));
  expect(filtered.queryByRole("option", { name: t("agentModelCustom", { model: "GPT" }) })).toBeNull();

  expect(fireEvent.keyDown(input, { key: "Escape" })).toBe(false);
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.getByRole("dialog", { name: t("agentCreate") })).toBeTruthy();
  expect(fireEvent.keyDown(input, { key: "Escape" })).toBe(true);

  fireEvent.change(input, { target: { value: " my/custom " } });
  fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: t("agentModelCustom", { model: "my/custom" }) }));
  expect(input).toHaveProperty("value", "my/custom");
  expect(screen.getByText(t("agentModelUnlisted"))).toBeTruthy();
  fireEvent.click(openModels().getByRole("option", { name: t("agentModelDefaultNamed", { model: "anthropic/opus" }) }));
  expect(input).toHaveProperty("value", "");
  fireEvent.click(openModels().getByRole("option", { name: /Claude Opus/u }));
  expect(input).toHaveProperty("value", "anthropic/opus");

  fill(t("agentName"), "Modeled");
  click(t("agentCreateSubmit"));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toMatchObject({ runtime_id: runtime.id, model: "anthropic/opus" });
});

test("an open model list scrolls back into view once the runtime's models arrive", async () => {
  let release!: () => void;
  const loaded = new Promise<void>(resolve => { release = resolve; });
  mountAgents(<AgentsPage />, path => {
    if (path === modelsPath) return loaded.then(() => Response.json(models));
  });
  const scrolled: Element[] = [];
  const original = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollIntoView");
  HTMLElement.prototype.scrollIntoView = function (this: HTMLElement) { scrolled.push(this); };
  try {
    await screen.findByText(agent.name);
    await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
    openCreateDetails();
    openModels();
    expect(screen.getByText(t("agentModelLoading"))).toBeTruthy();
    const panel = screen.getByRole("listbox").parentElement!;
    scrolled.length = 0;
    await act(async () => { release(); });
    await screen.findByRole("option", { name: /Claude Opus/u });
    expect(scrolled).toContain(panel);
  } finally {
    if (original) Object.defineProperty(HTMLElement.prototype, "scrollIntoView", original);
    else delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  }
});

test("the model refresh button forces a probe and doubles as retry after a failed load", async () => {
  const { fetch } = mountAgents(<AgentsPage />, (path, _method, search) => {
    if (path !== modelsPath) return;
    if (search.get("refresh") !== "true") return failure("daemon_rpc_failed", 502);
    return Response.json({ ...models, models: [...models.models, { id: "openai/new", provider: "openai", model_id: "new", name: "Newest" }] });
  });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  openCreateDetails();
  expect(await screen.findByText(t("agentModelLoadFailed"))).toBeTruthy();
  const refresh = screen.getByRole("button", { name: t("agentModelRefresh") });
  await waitFor(() => expect(refresh).toHaveProperty("disabled", false));
  fireEvent.click(refresh);
  expect(await screen.findByText(t("agentModelHint"))).toBeTruthy();
  expect(fetch.mock.calls.map(([url]) => String(url)).filter(url => url.includes("/models")))
    .toEqual([`https://baton.test${modelsPath}`, `https://baton.test${modelsPath}?refresh=true`]);
  expect(openModels().getByRole("option", { name: /Newest/u })).toBeTruthy();
});

test("the thinking field offers the levels of the chosen model, and an alias shows the model it resolves to", async () => {
  mountAgents(<AgentsPage />, path => {
    if (path === modelsPath) {
      return Response.json({
        default_model: "claude-opus-5-5",
        models: [
          { id: "opus", provider: "anthropic", model_id: "claude-opus-5-5", name: "Opus 5.5", thinking_levels: ["low", "high", "max"] },
          { id: "claude-mythos-5-2", provider: "anthropic", model_id: "claude-mythos-5-2", name: "Mythos 5.2", thinking_levels: ["medium"] },
        ],
      });
    }
  });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  click(t("agentCreate"));
  click(t("agentNext"));
  const thinkingOptions = () => within(screen.getByRole("combobox", { name: t("agentThinking") }))
    .getAllByRole("option").map(option => option.textContent);
  const list = openModels();
  expect(await list.findByRole("option", { name: /Opus 5\.5.*opus.*claude-opus-5-5/u })).toBeTruthy();
  expect(thinkingOptions()).toEqual([t("agentDefault"), t("agentThinkingLow"), t("agentThinkingHigh"), t("agentThinkingMax")]);
  fireEvent.change(modelInput(), { target: { value: "claude-mythos-5-2" } });
  expect(thinkingOptions()).toEqual([t("agentDefault"), t("agentThinkingMedium")]);
  fireEvent.change(modelInput(), { target: { value: "typed/model" } });
  expect(thinkingOptions()).toHaveLength(8);
});

test("an online runtime without models says so, and switching runtime keeps the typed model", async () => {
  mountAgents(<AgentsPage />, path => {
    if (path === modelsPath) return Response.json({ models: [] });
  }, { runtimes: [offlineRuntime, runtime] });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  click(t("agentCreate"));
  expect(runtimeRadio(/Build station/u)).toHaveProperty("checked", true);
  click(t("agentNext"));
  const list = openModels();
  expect(await screen.findByText(t("agentModelEmpty"))).toBeTruthy();
  expect(list.getByRole("option", { name: t("agentModelDefaultOption") })).toBeTruthy();
  fireEvent.change(modelInput(), { target: { value: "local/model" } });
  click(t("agentBack"));
  fireEvent.click(runtimeRadio(/Laptop/u));
  click(t("agentNext"));
  expect(modelInput()).toHaveProperty("value", "local/model");
  expect(screen.getByText(t("agentModelOfflineHint"))).toBeTruthy();
  click(t("agentBack"));
  fireEvent.click(runtimeRadio(t("agentRuntimeLater")));
  click(t("agentNext"));
  expect(modelInput()).toHaveProperty("value", "local/model");
});

test("models the runtime's CLI cannot run are listed last, cannot be chosen, and a typed one shows the CLI's reason", async () => {
  mountAgents(<AgentsPage />, path => {
    if (path === modelsPath) {
      return Response.json({
        models: [{ id: "opus", provider: "anthropic", model_id: "claude-opus-5-5", name: "Opus 5.5" }],
        unavailable: [{ id: "claude-fable-5-2", name: "Fable 5.2", reason: "Requires a newer version of Claude Code" }],
      });
    }
  });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  openCreateDetails();
  const list = openModels();
  const fable = within(await list.findByRole("group", { name: t("agentModelUnavailableGroup") }))
    .getByRole("option", { name: /Fable 5\.2.*Requires a newer version of Claude Code/u });
  expect(fable.getAttribute("aria-disabled")).toBe("true");
  const options = list.getAllByRole("option");
  expect(options.at(-1)).toBe(fable);
  fireEvent.click(fable);
  expect(modelInput()).toHaveProperty("value", "");
  // The keyboard wraps from the first row to the last usable model, never to the unavailable one.
  fireEvent.keyDown(modelInput(), { key: "ArrowUp" });
  expect(modelInput().getAttribute("aria-activedescendant")).toBe(list.getByRole("option", { name: /Opus 5\.5/u }).id);

  fireEvent.change(modelInput(), { target: { value: "claude-fable-5-2" } });
  expect(screen.getByText(t("agentModelUnavailable", { reason: "Requires a newer version of Claude Code" }))).toBeTruthy();
  // The model ID an alias resolves to is listed too; nothing blocks a typed model.
  fireEvent.change(modelInput(), { target: { value: "claude-opus-5-5" } });
  expect(screen.getByText(t("agentModelHint"))).toBeTruthy();
  fireEvent.change(modelInput(), { target: { value: "my/custom" } });
  expect(screen.getByText(t("agentModelUnlisted"))).toBeTruthy();
});

test("editing an unbound agent keeps it unbound even when a runtime is online", async () => {
  const { client } = mountAgents(<AgentDetailPage id={agent.id} />, path => {
    if (path === agentPath) return Response.json({ ...agent, runtime_id: null });
  });
  await screen.findByRole("heading", { name: agent.name });
  await waitFor(() => expect(client.getQueryData(workKeys.runtimes(workspace.id))).toBeTruthy());
  click(t("agentEdit"));
  const runtimeSelect = screen.getByLabelText(t("agentRuntime"));
  expect(runtimeSelect).toHaveProperty("value", "");
  expect(within(runtimeSelect).getByRole("option", { selected: true }).textContent).toBe(t("agentNoRuntime"));
});

test("draft generation disambiguates multi-CLI runtimes on the same machine", async () => {
  const sameHostRuntimes = [
    { ...runtime, id: "rt-pi", cli_kind: "pi", cli_version: "1.6.1" },
    { ...runtime, id: "rt-claude", cli_kind: "claude", cli_version: "2.1.0" },
    { ...runtime, id: "rt-codex", cli_kind: "codex", cli_version: "0.42.0" },
    { ...runtime, id: "rt-grok", cli_kind: "grok", cli_version: "1.0.92" },
  ];
  mountAgents(<AgentsPage />, undefined, { runtimes: sameHostRuntimes });
  await screen.findByText(agent.name);
  await waitFor(() => expect(screen.getByRole("button", { name: t("agentGenerate") })).toHaveProperty("disabled", false));
  click(t("agentGenerate"));
  const select = screen.getByLabelText(t("agentRuntime"));
  const options = [...select.querySelectorAll("option")].map(option => ({ value: option.value, label: option.textContent }));
  expect(options).toEqual([
    { value: "rt-pi", label: "Build station · Pi" },
    { value: "rt-claude", label: "Build station · Claude Code" },
    { value: "rt-codex", label: "Build station · Codex" },
    { value: "rt-grok", label: "Build station · Grok" },
  ]);
});

test("execution guardrails validate numeric limits, serialize snake_case fields, render badges, and clear back to null on edit", async () => {
  let stored = {
    ...agent,
    max_run_tokens: 120_000 as number | null,
    max_run_cost_usd: 2.5 as number | null,
    doom_loop_protection: false,
  };
  const { writes, unmount } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === agentsPath && method === "GET") return Response.json({ agents: [stored] });
    if (path === agentsPath && method === "POST") return Response.json(stored, { status: 201 });
  });

  const row = await screen.findByRole("row", { name: /Atlas/u });
  expect(within(row).getByText(t("agentGuardrailTokensBadge", { tokens: "120,000" }))).toBeTruthy();
  expect(within(row).getByText(t("agentGuardrailCostBadge", { cost: "$2.50" }))).toBeTruthy();
  expect(within(row).getByText(t("agentDoomLoopDisabledBadge"))).toBeTruthy();

  openCreateDetails();
  fill(t("agentName"), "Safe Runner");
  fill(t("agentMaxRunTokens"), "0");
  click(t("agentCreateSubmit"));
  expect(screen.getByRole("alert").textContent).toBe(t("agentMaxRunTokensInvalid"));

  fill(t("agentMaxRunTokens"), "50,000");
  fill(t("agentMaxRunCostUsd"), "-1");
  click(t("agentCreateSubmit"));
  expect(screen.getByRole("alert").textContent).toBe(t("agentMaxRunCostUsdInvalid"));
  expect(writes).toEqual([]);

  fill(t("agentMaxRunCostUsd"), "1.75");
  const doomLoopToggle = screen.getByRole("checkbox", { name: new RegExp(t("agentDoomLoopProtection"), "u") });
  expect(doomLoopToggle).toHaveProperty("checked", true);
  fireEvent.click(doomLoopToggle);
  click(t("agentCreateSubmit"));

  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(writes).toEqual([{
    path: agentsPath,
    method: "POST",
    body: {
      name: "Safe Runner",
      description: "",
      instructions: "",
      runtime_id: runtime.id,
      model: "",
      thinking_level: "",
      max_concurrency: 6,
      max_run_tokens: 50_000,
      max_run_cost_usd: 1.75,
      doom_loop_protection: false,
      custom_args: [],
      auto_bind_defaults: false,
    },
  }]);
  unmount();

  const detail = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath && method === "PATCH") {
      stored = { ...stored, max_run_tokens: null, max_run_cost_usd: null, doom_loop_protection: true };
      return Response.json(stored);
    }
    if (path === agentPath) return Response.json(stored);
  });

  await screen.findByRole("heading", { name: agent.name });
  fireEvent.click(screen.getByText(t("agentAdvancedProperties")));
  expect(screen.getByText(t("agentGuardrailTokensBadge", { tokens: "120,000" }))).toBeTruthy();
  expect(screen.getByText(t("agentGuardrailCostBadge", { cost: "$2.50" }))).toBeTruthy();
  expect(screen.getByText(t("agentDoomLoopDisabledBadge"))).toBeTruthy();

  click(t("agentEdit"));
  expect(screen.getByLabelText(t("agentMaxRunTokens"))).toHaveProperty("value", "120000");
  expect(screen.getByLabelText(t("agentMaxRunCostUsd"))).toHaveProperty("value", "2.5");
  const editToggle = screen.getByRole("checkbox", { name: new RegExp(t("agentDoomLoopProtection"), "u") });
  expect(editToggle).toHaveProperty("checked", false);

  fill(t("agentMaxRunTokens"), "");
  fill(t("agentMaxRunCostUsd"), "");
  fireEvent.click(editToggle);
  click(t("save"));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(detail.writes).toEqual([{
    path: agentPath,
    method: "PATCH",
    body: {
      max_run_tokens: null,
      max_run_cost_usd: null,
      doom_loop_protection: true,
    },
  }]);
  expect(screen.getByText(t("agentDoomLoopEnabledBadge"))).toBeTruthy();
});

test("manual CreateAgentWizard preselects autoBind skills and honors explicit user edits with auto_bind_defaults: false", async () => {
  const defaultSkill = { ...skill, id: "default-skill", name: "Default Guardrails", description: "Always load", auto_bind: true };
  const optionalSkill = { ...otherSkill, id: "opt-skill", name: "Optional Helper", description: "Pick when needed", auto_bind: false };
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === "/api/skills" && method === "GET") return Response.json({ skills: [defaultSkill, optionalSkill] });
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, id: "agent-new", name: "Manual Bot" });
    if (path === "/api/agents/agent-new/skills/opt-skill" && method === "PUT") {
      return Response.json({
        workspace_id: workspace.id, agent_id: "agent-new", skill_id: optionalSkill.id,
        enabled: true, created_at: timestamp, updated_at: timestamp,
      });
    }
  });

  await screen.findByText(agent.name);
  openCreateDetails();
  const dialog = within(screen.getByRole("dialog", { name: t("agentCreate") }));
  const defaultBox = await dialog.findByRole("checkbox", { name: /Default Guardrails/u });
  const optionalBox = dialog.getByRole("checkbox", { name: /Optional Helper/u });
  expect(defaultBox).toHaveProperty("checked", true);
  expect(optionalBox).toHaveProperty("checked", false);
  expect(dialog.getByText(t("skillAutoBindBadge"))).toBeTruthy();
  expect(dialog.getByText("Always load")).toBeTruthy();

  // Uncheck the default skill and check the optional skill instead.
  fireEvent.click(defaultBox);
  fireEvent.click(optionalBox);
  fill(t("agentName"), "Manual Bot");
  click(t("agentCreateSubmit"));

  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(writes).toEqual([
    {
      path: agentsPath,
      method: "POST",
      body: {
        name: "Manual Bot",
        description: "",
        instructions: "",
        runtime_id: runtime.id,
        model: "",
        thinking_level: "",
        max_concurrency: 6,
        custom_args: [],
        auto_bind_defaults: false,
      },
    },
    {
      path: "/api/agents/agent-new/skills/opt-skill",
      method: "PUT",
      body: { enabled: true },
    },
  ]);
});

test("AgentSkillsPanel shows autoBind badges, CLI-matched local skills, show-all toggle, and 1-click bind / import+bind", async () => {
  const claudeRuntime = { ...runtime, id: "rt-claude", cli_kind: "claude", cli_version: "2.1.0", online: true };
  const claudeAgent = { ...agent, id: "agent-claude", runtime_id: claudeRuntime.id };
  const boundSkillRow = {
    workspace_id: workspace.id, agent_id: claudeAgent.id, skill_id: "bound-id",
    name: "team-rules", description: "Team standards", source_kind: "manual",
    auto_bind: true, enabled: true, created_at: timestamp, updated_at: timestamp,
  };
  const catalogueSkill = {
    ...skill, id: "cat-id", name: "Shared-Lint", description: "Workspace lint skill",
  };
  const importedSkill = {
    ...skill, id: "imported-id", name: "local-deploy", description: "Deploy helper", content: "# Deploy", source_kind: "runtime", files: [],
  };
  let agentBoundRows = [boundSkillRow];
  let workspaceSkills = [{ ...skill, id: "bound-id", name: "team-rules", auto_bind: true }, catalogueSkill];

  const { writes, unmount } = mountAgents(<AgentDetailPage id={claudeAgent.id} />, (path, method) => {
    if (path === `/api/agents/${claudeAgent.id}` && method === "GET") return Response.json(claudeAgent);
    if (path === `/api/agents/${claudeAgent.id}/skills` && method === "GET") return Response.json({ skills: agentBoundRows });
    if (path === `/api/agents/${claudeAgent.id}/mcp-servers` && method === "GET") return Response.json({ mcp_servers: [] });
    if (path === `/api/agents/${claudeAgent.id}/private-mcp-servers` && method === "GET") return Response.json({ private_mcp_servers: [] });
    if (path === "/api/skills" && method === "GET") return Response.json({ skills: workspaceSkills });
    if (path === `/api/runtimes/${claudeRuntime.id}/local-skills` && method === "GET") {
      return Response.json({
        skills: [
          { candidate_id: "c-bound", name: "TEAM-RULES", description: "Already bound", file_count: 1, total_bytes: 10, source: "claude" },
          { candidate_id: "c-cat", name: "shared-lint", description: "In workspace", file_count: 2, total_bytes: 20, source: "agents" },
          { candidate_id: "c-new", name: "local-deploy", description: "Only on machine", file_count: 1, total_bytes: 15, source: "claude" },
          { candidate_id: "c-codex", name: "codex-only", description: "Other CLI skill", file_count: 1, total_bytes: 12, source: "codex" },
        ],
      });
    }
    if (path === "/api/skills/import/runtime" && method === "POST") {
      workspaceSkills = [...workspaceSkills, importedSkill];
      return Response.json({ action: "created", skill: importedSkill }, { status: 201 });
    }
    if (path === `/api/agents/${claudeAgent.id}/skills/${catalogueSkill.id}` && method === "PUT") {
      agentBoundRows = [...agentBoundRows, {
        workspace_id: workspace.id, agent_id: claudeAgent.id, skill_id: catalogueSkill.id,
        name: catalogueSkill.name, description: catalogueSkill.description, source_kind: "manual",
        auto_bind: false, enabled: true, created_at: timestamp, updated_at: timestamp,
      }];
      return Response.json(agentBoundRows.at(-1));
    }
    if (path === `/api/agents/${claudeAgent.id}/skills/${importedSkill.id}` && method === "PUT") {
      agentBoundRows = [...agentBoundRows, {
        workspace_id: workspace.id, agent_id: claudeAgent.id, skill_id: importedSkill.id,
        name: importedSkill.name, description: importedSkill.description, source_kind: "runtime",
        auto_bind: false, enabled: true, created_at: timestamp, updated_at: timestamp,
      }];
      return Response.json(agentBoundRows.at(-1));
    }
  }, { runtimes: [claudeRuntime] });

  await screen.findByText(t("agentLocalSkillsTitle"));
  // Section 1 shows the autoBind pill on the bound workspace skill.
  expect(await screen.findByText(t("skillAutoBindBadge"))).toBeTruthy();

  // Section 2 shows claude + agents candidates (3), hiding codex until "显示本机全部技能" is clicked.
  expect(await screen.findByText("TEAM-RULES")).toBeTruthy();
  expect(screen.getByText("shared-lint")).toBeTruthy();
  expect(screen.getByText("local-deploy")).toBeTruthy();
  expect(screen.queryByText("codex-only")).toBeNull();
  expect(screen.getByText(t("agentLocalSkillsNote"))).toBeTruthy();
  expect(screen.getByText(t("agentLocalSkillBound"))).toBeTruthy();

  // Toggle "显示本机全部技能" to reveal the codex skill.
  fireEvent.click(screen.getByRole("button", { name: t("agentLocalSkillsShowAll") }));
  expect(screen.getByText("codex-only")).toBeTruthy();

  // 1-click "绑定" for a local skill already present in workspace catalogue (case-insensitive match).
  fireEvent.click(screen.getByRole("button", { name: t("agentLocalSkillBindNamed", { name: "shared-lint" }) }));
  await waitFor(() => expect(writes).toContainEqual({
    path: `/api/agents/${claudeAgent.id}/skills/${catalogueSkill.id}`,
    method: "PUT",
    body: { enabled: true },
  }));

  // 1-click "导入并绑定" for a local-only skill imports with on_conflict: "skip" and binds the returned skill ID.
  const importAndBindBtn = screen.getByRole("button", { name: t("agentLocalSkillImportAndBindNamed", { name: "local-deploy" }) });
  await waitFor(() => expect(importAndBindBtn).toHaveProperty("disabled", false));
  fireEvent.click(importAndBindBtn);
  await waitFor(() => expect(writes).toContainEqual({
    path: `/api/agents/${claudeAgent.id}/skills/${importedSkill.id}`,
    method: "PUT",
    body: { enabled: true },
  }));
  expect(writes).toContainEqual({
    path: "/api/skills/import/runtime",
    method: "POST",
    body: { runtime_id: claudeRuntime.id, candidate_id: "c-new", on_conflict: "skip" },
  });
  unmount();

  // Offline runtime hides the local CLI auto-loaded skills section.
  mountAgents(<AgentDetailPage id={archived.id} />, path => {
    if (path === `/api/agents/${archived.id}`) return Response.json(archived);
    if (path === `/api/agents/${archived.id}/skills`) return Response.json({ skills: [] });
    if (path === `/api/agents/${archived.id}/mcp-servers`) return Response.json({ mcp_servers: [] });
    if (path === `/api/agents/${archived.id}/private-mcp-servers`) return Response.json({ private_mcp_servers: [] });
  });
  await screen.findByRole("heading", { name: archived.name });
  expect(screen.queryByText(t("agentLocalSkillsTitle"))).toBeNull();
});

test("AgentsPage shows native CLI logos, model pills, run counts, last active times, and busy status", async () => {
  const fiveMinutesAgo = new Date(Date.now() - 5 * 60_000).toISOString();
  const defaultModelAgent = {
    ...agent,
    id: "agent-default-model",
    name: "Default Runner",
    model: "",
    runtime_id: runtime.id,
  };

  mountAgents(<AgentsPage />, path => {
    if (path === agentsPath) return Response.json({ agents: [agent, defaultModelAgent] });
    if (path === "/api/agents/workload") {
      return Response.json({
        agents: [
          {
            agent_id: agent.id,
            online: true,
            queued: 0,
            running: 1,
            run_count: 12,
            last_active_at: fiveMinutesAgo,
          },
          {
            agent_id: defaultModelAgent.id,
            online: true,
            queued: 0,
            running: 0,
            run_count: 0,
            last_active_at: null,
          },
        ],
      });
    }
  });

  const atlasRow = await screen.findByRole("row", { name: /Atlas/u });
  expect(atlasRow.querySelector('[data-cli-logo="pi"]')).toBeTruthy();
  expect(within(atlasRow).getByText(agent.model)).toBeTruthy();
  expect(await within(atlasRow).findByText(t("agentRunCountValue", { count: "12" }))).toBeTruthy();
  expect(within(atlasRow).getByText(t("agentActiveMinutesAgo", { count: 5 }))).toBeTruthy();
  expect(within(atlasRow).getByText(t("agentStatusOnlineRunning"))).toBeTruthy();

  const defaultRow = screen.getByRole("row", { name: /Default Runner/u });
  expect(within(defaultRow).getByText(t("agentModelDefault"))).toBeTruthy();
  expect(within(defaultRow).getByText(t("agentRunCountValue", { count: "0" }))).toBeTruthy();
  expect(within(defaultRow).getByText(t("agentNeverRun"))).toBeTruthy();
  expect(within(defaultRow).getByText(t("runtimeOnline"))).toBeTruthy();
});

test("AgentSettingsDialog organizes settings and capabilities, toggles inherited skills, and manages WeChat channels", async () => {
  const claudeRuntime = { ...runtime, id: "rt-claude", cli_kind: "claude", cli_version: "2.1.0", online: true };
  let storedAgent = { ...agent, runtime_id: claudeRuntime.id };
  let boundRows = [
    {
      workspace_id: workspace.id,
      agent_id: storedAgent.id,
      skill_id: skill.id,
      name: skill.name,
      description: "Checks PRs",
      source_kind: "manual",
      auto_bind: false,
      enabled: true,
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];
  const importedSkill = {
    ...skill,
    id: "imported-cli-skill",
    name: "cli-review",
    description: "Inherited from Claude",
    content: "# Review",
    source_kind: "runtime",
    files: [],
  };
  let channels = [
    {
      id: "ch-wx-1",
      workspace_id: workspace.id,
      agent_id: storedAgent.id,
      owner_user_id: "alice",
      provider: "weixin",
      external_bot_id: "wx-bot-99",
      external_user_id: "wx-user-1",
      active_chat_id: null,
      status: "connected",
      last_message_at: timestamp,
      last_error: "",
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];

  const { writes } = mountAgents(<AgentDetailPage id={storedAgent.id} />, (path, method) => {
    if (path === agentPath && method === "GET") return Response.json(storedAgent);
    if (path === agentPath && method === "PATCH") {
      storedAgent = { ...storedAgent, name: "Atlas Prime" };
      return Response.json(storedAgent);
    }
    if (path === `${agentPath}/skills` && method === "GET") return Response.json({ skills: boundRows });
    if (path === `/api/runtimes/${claudeRuntime.id}/local-skills` && method === "GET") {
      return Response.json({
        skills: [
          { candidate_id: "cand-1", name: "cli-review", description: "Inherited from Claude", file_count: 1, total_bytes: 120, source: "claude" },
        ],
      });
    }
    if (path === "/api/skills/import/runtime" && method === "POST") {
      return Response.json({ action: "created", skill: importedSkill }, { status: 201 });
    }
    if (path === `${agentPath}/skills/${importedSkill.id}` && method === "PUT") {
      boundRows = [...boundRows, {
        workspace_id: workspace.id,
        agent_id: storedAgent.id,
        skill_id: importedSkill.id,
        name: importedSkill.name,
        description: importedSkill.description,
        source_kind: "runtime",
        auto_bind: false,
        enabled: true,
        created_at: timestamp,
        updated_at: timestamp,
      }];
      return Response.json(boundRows.at(-1));
    }
    if (path === "/api/messaging-channels" && method === "GET") {
      return Response.json({ channels });
    }
    if (path === "/api/messaging-channels/ch-wx-1" && method === "DELETE") {
      channels = [];
      return new Response(null, { status: 204 });
    }
    if (path === `${agentPath}/weixin/qr` && method === "POST") {
      return Response.json({
        session_id: "sess-1",
        qrcode_content: "https://weixin.example/qr/1",
        qr_svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>',
        status: "wait",
        expires_in_seconds: 300,
      });
    }
  }, { runtimes: [claudeRuntime] });

  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));

  const dialog = within(screen.getByRole("dialog", { name: t("agentSettingsDialogLabel") }));
  expect(dialog.getByText(t("agentSettingsGroupCapabilities"))).toBeTruthy();
  expect(dialog.getByLabelText(t("agentName"))).toHaveProperty("value", agent.name);
  fireEvent.change(dialog.getByLabelText(t("agentName")), { target: { value: "Atlas Prime" } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(await dialog.findByText(t("agentSettingsSaved"))).toBeTruthy();
  expect(writes).toContainEqual({ path: agentPath, method: "PATCH", body: { name: "Atlas Prime" } });

  // Switch to Capabilities -> Skills and toggle an inherited runtime skill.
  fireEvent.click(dialog.getAllByRole("button", { name: t("agentSettingsTabSkills") })[0]!);
  expect(await dialog.findByText(t("agentSettingsSkillsAssigned"))).toBeTruthy();
  expect(dialog.getByText(t("agentSettingsSkillsInherited"))).toBeTruthy();
  expect(dialog.getByText(t("agentSettingsSkillsInheritedHint", { cli: "Claude Code", host: claudeRuntime.machine_name }))).toBeTruthy();
  const inheritedSwitch = await dialog.findByRole("switch", {
    name: t("agentSettingsSkillsInheritedToggleNamed", { name: "cli-review" }),
  });
  expect(inheritedSwitch.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(inheritedSwitch);
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/skills/import/runtime",
    method: "POST",
    body: { runtime_id: claudeRuntime.id, candidate_id: "cand-1", on_conflict: "skip" },
  }));
  await waitFor(() => expect(writes).toContainEqual({
    path: `${agentPath}/skills/${importedSkill.id}`,
    method: "PUT",
    body: { enabled: true },
  }));

  // Switch to Capabilities -> Messaging Channels, open WeChat QR modal, and disconnect existing channel.
  fireEvent.click(dialog.getAllByRole("button", { name: t("agentSettingsTabChannels") })[0]!);
  expect(await dialog.findByText(t("agentSettingsChannelProviderWeixin"))).toBeTruthy();
  expect(dialog.getByText(t("agentSettingsChannelStatusConnected"))).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("agentSettingsConnectWeixin") }));
  const qrDialog = within(await screen.findByRole("dialog", { name: t("weixinDialogTitle") }));
  const qrImg = await qrDialog.findByAltText(t("weixinQrAlt"));
  expect(qrImg.getAttribute("src")).toContain("data:image/svg+xml;charset=utf-8,");
  fireEvent.click(qrDialog.getByRole("button", { name: t("close") }));

  fireEvent.click(dialog.getByRole("button", { name: t("agentSettingsChannelDisconnect") }));
  const confirm = within(screen.getByRole("dialog", { name: t("agentSettingsChannelDisconnectConfirm") }));
  fireEvent.click(confirm.getByRole("button", { name: t("agentSettingsChannelDisconnectConfirm") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/messaging-channels/ch-wx-1",
    method: "DELETE",
    body: undefined,
  }));
});

test("WeixinConnectDialog polls scan status through scanned to confirmed and supports regenerating expired QR codes", async () => {
  vi.useFakeTimers();
  try {
    let startCount = 0;
    let pollStep = 0;
    const onConnected = vi.fn();
    const connectedChannel = {
      id: "ch-wx-new",
      workspace_id: workspace.id,
      agent_id: agent.id,
      owner_user_id: "alice",
      provider: "weixin",
      external_bot_id: "bot-new",
      external_user_id: "user-new",
      active_chat_id: null,
      status: "connected" as const,
      last_message_at: null,
      last_error: "",
      created_at: timestamp,
      updated_at: timestamp,
    };

    mountAgents(
      <WeixinConnectDialog
        agentId={agent.id}
        agentName={agent.name}
        open
        onClose={vi.fn()}
        onConnected={onConnected}
      />,
      (path, method) => {
        if (path === `${agentPath}/weixin/qr` && method === "POST") {
          startCount += 1;
          return Response.json({
            session_id: `sess-${startCount}`,
            qrcode_content: `https://weixin.example/qr/${startCount}`,
            qr_svg: `<svg xmlns="http://www.w3.org/2000/svg"><text>${startCount}</text></svg>`,
            status: "wait",
            expires_in_seconds: 300,
          });
        }
        if (path === `${agentPath}/weixin/qr/sess-1` && method === "GET") {
          return Response.json({ status: "expired", channel: null });
        }
        if (path === `${agentPath}/weixin/qr/sess-2` && method === "GET") {
          pollStep += 1;
          if (pollStep === 1) return Response.json({ status: "scanned", channel: null });
          return Response.json({ status: "confirmed", channel: connectedChannel });
        }
      },
    );

    await act(async () => { await vi.advanceTimersByTimeAsync(10); });
    const dialog = within(screen.getByRole("dialog", { name: t("weixinDialogTitle") }));
    expect(dialog.getByText(t("weixinDialogSubtitle", { agentName: agent.name }))).toBeTruthy();
    expect(dialog.getByText(t("weixinStatusWait"))).toBeTruthy();
    expect(dialog.getByAltText(t("weixinQrAlt")).getAttribute("src")).toContain("data:image/svg+xml;charset=utf-8,");

    // Toggle configuration guide.
    fireEvent.click(dialog.getByRole("button", { name: t("weixinGuideToggle") }));
    expect(dialog.getByText(t("weixinGuideTitle"))).toBeTruthy();

    // First poll expires the QR and displays regenerate action.
    await act(async () => { await vi.advanceTimersByTimeAsync(2_100); });
    expect(dialog.getByText(t("weixinStatusExpired"))).toBeTruthy();
    fireEvent.click(dialog.getByRole("button", { name: t("weixinQrRegenerate") }));
    await act(async () => { await vi.advanceTimersByTimeAsync(10); });
    expect(startCount).toBe(2);
    expect(dialog.getByText(t("weixinStatusWait"))).toBeTruthy();

    // Next two polls move wait -> scanned -> confirmed and invoke onConnected.
    await act(async () => { await vi.advanceTimersByTimeAsync(2_100); });
    expect(dialog.getByText(t("weixinStatusScanned"))).toBeTruthy();
    await act(async () => { await vi.advanceTimersByTimeAsync(2_100); });
    expect(dialog.getByText(t("weixinStatusConfirmed"))).toBeTruthy();
    expect(onConnected).toHaveBeenCalledWith(expect.objectContaining({ id: "ch-wx-new", provider: "weixin" }));
  } finally {
    vi.useRealTimers();
  }
});

test("AgentDetailPage shows connected WeChat status pill when agent has a connected WeChat channel", async () => {
  mountAgents(<AgentDetailPage id={agent.id} />, path => {
    if (path === "/api/messaging-channels") {
      return Response.json({
        channels: [{
          id: "ch-wx-detail",
          workspace_id: workspace.id,
          agent_id: agent.id,
          owner_user_id: "alice",
          provider: "weixin",
          external_bot_id: "bot-1",
          external_user_id: "user-1",
          active_chat_id: null,
          status: "connected",
          last_message_at: null,
          last_error: "",
          created_at: timestamp,
          updated_at: timestamp,
        }],
      });
    }
  });

  await screen.findByRole("heading", { name: agent.name });
  expect(await screen.findByText(t("agentWeixinConnectedBadge"))).toBeTruthy();
});

test("AgentSettingsDialog shows unsaved changes indicator across tabs and manages agent plugin bindings", async () => {
  const workspacePlugin = {
    id: "plg-review",
    workspace_id: workspace.id,
    name: "code-review-harness",
    version: "1.0.0",
    description: "Review harness pack",
    source_kind: "template",
    template_key: "code-review-harness",
    enabled: true,
    auto_bind: true,
    manifest_json: {},
    hooks_json: { hooks: { Stop: [{ type: "prompt", prompt: "Review architecture and security." }] } },
    mcp_json: {},
    file_count: 2,
    created_by: "alice",
    created_at: timestamp,
    updated_at: timestamp,
  };
  const tddPlugin = {
    id: "plg-tdd",
    workspace_id: workspace.id,
    name: "tdd-verification-gate",
    version: "1.0.0",
    description: "原始说明",
    source_kind: "template",
    template_key: "tdd-verification-gate",
    enabled: true,
    auto_bind: false,
    manifest_json: {},
    hooks_json: { hooks: { PreComplete: [{ matcher: "*", hooks: [{ type: "check", name: "tests", description: "Run unit tests", when: "on_code_change" }] }] } },
    mcp_json: {},
    file_count: 2,
    created_by: "alice",
    created_at: timestamp,
    updated_at: timestamp,
  };
  let agentPlugins: {
    plugin_id: string;
    name: string;
    version: string;
    description: string;
    enabled: boolean;
    template_key: string;
  }[] = [];

  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") {
      return Response.json({ plugins: [workspacePlugin, tddPlugin] });
    }
    if (path === "/api/plugins/catalog" && method === "GET") {
      return Response.json({
        templates: [{
          key: "tdd-verification-gate",
          name: "tdd-verification-gate",
          version: "1.0.0",
          description: "原始说明",
          localized: {
            "zh-CN": { name: "TDD 验证门禁", description: "改了代码的运行必须有检查命令（项目的或任务的）通过。" },
            en: { name: "TDD verification gate", description: "Runs that change code fail unless a check command (the project's or the issue's) passes." },
          },
          manifest_json: {},
          hooks_json: tddPlugin.hooks_json,
          mcp_json: {},
          skill_count: 1,
          file_count: 2,
        }],
      });
    }
    if (path === `${agentPath}/plugins` && method === "GET") {
      return Response.json({ plugins: agentPlugins });
    }
    if (path === `${agentPath}/plugins/${workspacePlugin.id}` && method === "PUT") {
      const next = {
        plugin_id: workspacePlugin.id,
        name: workspacePlugin.name,
        version: workspacePlugin.version,
        description: workspacePlugin.description,
        enabled: true,
        template_key: workspacePlugin.template_key,
      };
      agentPlugins = [next];
      return Response.json(next);
    }
    if (path === `${agentPath}/plugins/${workspacePlugin.id}` && method === "DELETE") {
      agentPlugins = [];
      return new Response(null, { status: 204 });
    }
    if (path === agentPath && method === "PATCH") {
      return Response.json({ ...agent, name: "Atlas Prime" });
    }
  });

  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const dialog = within(await screen.findByRole("dialog", { name: t("agentSettingsDialogLabel") }));

  // Editing General tab triggers unsaved changes badge and banner when switching tabs.
  expect(dialog.queryByText(t("agentSettingsUnsavedBadge"))).toBeNull();
  fireEvent.change(dialog.getByLabelText(t("agentName")), { target: { value: "Atlas Prime" } });
  expect(dialog.getByText(t("agentSettingsUnsavedBadge"))).toBeTruthy();

  // Switch to Capabilities -> Plugins tab; unsaved banner stays visible with a jump-back action.
  fireEvent.click(dialog.getAllByRole("button", { name: t("agentSettingsTabPlugins") })[0]!);
  expect(dialog.getByText(t("agentSettingsUnsavedBanner"))).toBeTruthy();
  expect(await dialog.findByText("code-review-harness")).toBeTruthy();
  expect(await dialog.findByText("TDD 验证门禁")).toBeTruthy();
  expect(dialog.queryByText("tdd-verification-gate")).toBeNull();
  expect(dialog.getAllByText(t("pluginHooksNoCommands")).length).toBeGreaterThan(0);
  const instructionLists = dialog.getAllByRole("list", { name: t("pluginHooksInstructions") });
  expect(within(instructionLists[0]!).getByText("Review architecture and security.")).toBeTruthy();
  expect(within(instructionLists[1]!).getByText(t("pluginHooksRequiresCheck"))).toBeTruthy();

  // Toggle plugin binding on and then unbind.
  const pluginSwitch = dialog.getByRole("switch", { name: t("agentPluginToggleNamed", { name: "code-review-harness" }) });
  expect(pluginSwitch.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(pluginSwitch);
  await waitFor(() => expect(pluginSwitch.getAttribute("aria-checked")).toBe("true"));

  fireEvent.click(dialog.getByRole("button", { name: t("agentPluginUnbindNamed", { name: "code-review-harness" }) }));
  await waitFor(() => expect(pluginSwitch.getAttribute("aria-checked")).toBe("false"));

  // Jump back to General tab and save -> clears unsaved indicator.
  fireEvent.click(dialog.getByRole("button", { name: t("agentSettingsUnsavedJump") }));
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(dialog.queryByText(t("agentSettingsUnsavedBadge"))).toBeNull());

  expect(writes).toEqual([
    { path: `${agentPath}/plugins/${workspacePlugin.id}`, method: "PUT", body: { enabled: true } },
    { path: `${agentPath}/plugins/${workspacePlugin.id}`, method: "DELETE", body: undefined },
    { path: agentPath, method: "PATCH", body: { name: "Atlas Prime" } },
  ]);
});

test("AgentSettingsDialog edits, reorders, validates, and saves failover routing hops up to 3", async () => {
  const backupRuntimeA = {
    ...runtime,
    id: "rt-backup-a",
    machine_id: "machine-a",
    machine_name: "Backup Claude",
    cli_kind: "claude",
    cli_version: "2.1.0",
    online: true,
  };
  const backupRuntimeB = {
    ...runtime,
    id: "rt-backup-b",
    machine_id: "machine-b",
    machine_name: "Backup Codex",
    cli_kind: "codex",
    cli_version: "1.3.0",
    online: false,
  };
  let storedAgent = { ...agent, fallback_routes: [] as Record<string, unknown>[] };

  const { writes } = mountAgents(
    <AgentDetailPage id={agent.id} />,
    (path, method) => {
      if (path === agentPath && method === "GET") return Response.json(storedAgent);
      if (path === agentPath && method === "PATCH") {
        const lastWrite = writes.at(-1)?.body as { fallback_routes?: Record<string, unknown>[] } | undefined;
        storedAgent = { ...storedAgent, fallback_routes: lastWrite?.fallback_routes ?? storedAgent.fallback_routes };
        return Response.json(storedAgent);
      }
    },
    { runtimes: [runtime, backupRuntimeA, backupRuntimeB] },
  );

  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const dialog = within(await screen.findByRole("dialog", { name: t("agentSettingsDialogLabel") }));

  // Navigate to Settings -> Failover Routing tab.
  fireEvent.click(dialog.getAllByRole("button", { name: t("agentSettingsTabFailover") })[0]!);
  expect(dialog.getByText(t("agentFailoverHeading"))).toBeTruthy();
  expect(dialog.getByText(t("agentFailoverPrimaryRoute"))).toBeTruthy();

  // Add 3 fallback hops and confirm the add button disables at max 3 hops.
  const addButton = dialog.getByRole("button", { name: t("agentFailoverAddHop") });
  fireEvent.click(addButton);
  fireEvent.click(addButton);
  fireEvent.click(addButton);
  expect(addButton).toHaveProperty("disabled", true);
  expect(dialog.getByText(t("agentFailoverMaxReached"))).toBeTruthy();

  // Configure hop 1 & hop 2, then remove hop 3 so 2 hops remain.
  const hop1 = within(document.querySelector('[data-failover-hop="1"]') as HTMLElement);
  fireEvent.change(hop1.getByLabelText(t("agentFailoverRuntime")), { target: { value: backupRuntimeA.id } });
  fireEvent.change(hop1.getByLabelText(t("agentFailoverModel")), { target: { value: "claude-sonnet-4-6" } });
  fireEvent.change(hop1.getByLabelText(t("agentFailoverThinking")), { target: { value: "high" } });
  fireEvent.click(hop1.getByRole("checkbox", { name: t("agentFailoverErrorAuthFailed") }));

  const hop2 = within(document.querySelector('[data-failover-hop="2"]') as HTMLElement);
  fireEvent.change(hop2.getByLabelText(t("agentFailoverRuntime")), { target: { value: backupRuntimeB.id } });
  fireEvent.change(hop2.getByLabelText(t("agentFailoverModel")), { target: { value: "gpt-5.4" } });
  fireEvent.change(hop2.getByLabelText(t("agentFailoverThinking")), { target: { value: "medium" } });

  fireEvent.click(dialog.getByRole("button", { name: t("agentFailoverRemoveHop", { index: 3 }) }));
  expect(document.querySelector('[data-failover-hop="3"]')).toBeNull();
  expect(addButton).toHaveProperty("disabled", false);

  // Move hop 2 up to position 1 and verify unsaved changes badge is shown.
  fireEvent.click(dialog.getByRole("button", { name: t("agentFailoverMoveUp", { index: 2 }) }));
  expect(dialog.getByText(t("agentSettingsUnsavedBadge"))).toBeTruthy();

  // Verify validation rejects a hop with zero checked error codes before saving.
  const firstHopAfterMove = within(document.querySelector('[data-failover-hop="1"]') as HTMLElement);
  for (const label of [
    t("agentFailoverErrorQuotaExceeded"),
    t("agentFailoverErrorRuntimeOffline"),
    t("agentFailoverErrorTransient"),
  ]) {
    fireEvent.click(firstHopAfterMove.getByRole("checkbox", { name: label }));
  }
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(dialog.getByRole("alert").textContent).toBe(t("agentFailoverValidationErrorsRequired", { index: 1 }));
  expect(writes).toHaveLength(0);
  // Restore the default triggers on hop 1.
  for (const label of [
    t("agentFailoverErrorQuotaExceeded"),
    t("agentFailoverErrorRuntimeOffline"),
    t("agentFailoverErrorTransient"),
  ]) {
    fireEvent.click(firstHopAfterMove.getByRole("checkbox", { name: label }));
  }

  // Save failover routes via useUpdateAgentMutation and verify PATCH payload ordering.
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(await dialog.findByText(t("agentSettingsSaved"))).toBeTruthy();
  await waitFor(() => expect(dialog.queryByText(t("agentSettingsUnsavedBadge"))).toBeNull());

  expect(writes).toContainEqual({
    path: agentPath,
    method: "PATCH",
    body: {
      fallback_routes: [
        {
          runtime_id: backupRuntimeB.id,
          model: "gpt-5.4",
          thinking_level: "medium",
          on_errors: ["quota_exceeded", "runtime_offline", "transient"],
        },
        {
          runtime_id: backupRuntimeA.id,
          model: "claude-sonnet-4-6",
          thinking_level: "high",
          on_errors: ["quota_exceeded", "runtime_offline", "transient", "auth_failed"],
        },
      ],
    },
  });
});

test("AgentSettingsDialog rejects failover hops whose blank model resolves to the primary model", async () => {
  const backupRuntime = {
    ...runtime,
    id: "rt-backup-dup",
    machine_id: "machine-dup",
    machine_name: "Backup Pi",
    online: true,
  };
  const { writes } = mountAgents(
    <AgentDetailPage id={agent.id} />,
    undefined,
    { runtimes: [runtime, backupRuntime] },
  );

  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const dialog = within(await screen.findByRole("dialog", { name: t("agentSettingsDialogLabel") }));

  fireEvent.click(dialog.getAllByRole("button", { name: t("agentSettingsTabFailover") })[0]!);
  const addButton = dialog.getByRole("button", { name: t("agentFailoverAddHop") });

  // Hop 1 uses the primary runtime with a blank model -> effective model equals primary agent.model ("test/model").
  fireEvent.click(addButton);
  const hop1 = within(document.querySelector('[data-failover-hop="1"]') as HTMLElement);
  fireEvent.change(hop1.getByLabelText(t("agentFailoverRuntime")), { target: { value: runtime.id } });
  expect((hop1.getByLabelText(t("agentFailoverModel")) as HTMLInputElement).value).toBe("");

  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(dialog.getByRole("alert").textContent).toBe(t("agentFailoverValidationDupPrimary", { index: 1 }));
  expect(writes).toHaveLength(0);

  // Also reject two hops on the same backup runtime when one leaves model blank and the other specifies the primary model.
  fireEvent.change(hop1.getByLabelText(t("agentFailoverRuntime")), { target: { value: backupRuntime.id } });
  fireEvent.click(addButton);
  const hop2 = within(document.querySelector('[data-failover-hop="2"]') as HTMLElement);
  fireEvent.change(hop2.getByLabelText(t("agentFailoverRuntime")), { target: { value: backupRuntime.id } });
  fireEvent.change(hop2.getByLabelText(t("agentFailoverModel")), { target: { value: agent.model } });

  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(dialog.getByRole("alert").textContent).toBe(t("agentFailoverValidationDupHop", { index: 2 }));
  expect(writes).toHaveLength(0);
});

test("a chief has a collapsible read-only built-in role and editable workspace notes", async () => {
  const builtIn = "你是「总管」。\n<strong>按字面显示</strong>";
  mountAgents(<AgentDetailPage id={agent.id} />, path => path === agentPath
    ? Response.json({ ...agent, is_chief_of_staff: true, builtin_instructions: builtIn }) : undefined);
  const summary = await screen.findByText("内置角色说明");
  const section = summary.closest("details")!;
  fireEvent.click(summary);
  expect(section.open).toBe(true);
  expect(within(section).getByText("随产品提供，不可修改。你可以在下面的「工作区备注」里追加本工作区的要求。")).toBeTruthy();
  expect(section.querySelector("pre")?.textContent).toBe(builtIn);
  expect(section.querySelector("button, input, textarea, [contenteditable=true]")).toBeNull();
  const notes = screen.getByRole("heading", { name: "工作区备注" }).closest("section")!;
  expect(within(notes).getByText(/Review the change/u)).toBeTruthy();
  fireEvent.click(within(notes).getByRole("button", { name: t("edit") }));
  expect(screen.getByLabelText("工作区备注")).toHaveProperty("value", agent.instructions);
});

test("an ordinary agent shows instructions without a built-in role section", async () => {
  mountAgents(<AgentDetailPage id={agent.id} />);
  expect(await screen.findByRole("heading", { name: "指令" })).toBeTruthy();
  expect(screen.queryByText("内置角色说明")).toBeNull();
});

test("agent detail page edits conversation starters and allows archiving Chief of Staff", async () => {
  let savedPayload: unknown = null;
  let currentAgent = { ...agent, is_chief_of_staff: true, conversation_starters: [] as { label: string; prompt: string }[] };
  mountSettings(<AgentDetailPage id={agent.id} />, (path, method, body) => {
    if (path === agentPath && method === "GET") {
      return Response.json(currentAgent);
    }
    if (path === agentPath && method === "PATCH") {
      savedPayload = body;
      currentAgent = { ...currentAgent, ...(body as { conversation_starters?: { label: string; prompt: string }[] }) };
      return Response.json(currentAgent);
    }
    if (method !== "GET") return failure("unexpected", 500);
    switch (path) {
      case agentsPath: return Response.json({ agents: [currentAgent] });
      case "/api/runtimes": return Response.json({ runtimes: [runtime] });
      case "/api/runs": return Response.json({ runs: [], next_cursor: null });
      case "/api/members": return Response.json({ members: [{ user_id: agent.created_by, name: "Alice Chen", email: "alice@example.test", role: "owner" }] });
      case `${agentPath}/skills`: return Response.json({ skills: [] });
      case "/api/mcp-servers":
      case `${agentPath}/mcp-servers`: return Response.json({ mcp_servers: [] });
      case `${agentPath}/private-mcp-servers`: return Response.json({ private_mcp_servers: [] });
      case "/api/skills": return Response.json({ skills: [] });
      case "/api/squads": return Response.json({ squads: [] });
      default: return Response.json({ channels: [] });
    }
  });

  // Chief of Staff now exposes archive in more actions menu.
  await screen.findByRole("heading", { name: t("agentConversationStarters") });
  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  expect(screen.getByRole("menuitem", { name: t("agentArchive") })).toBeTruthy();

  // Edit conversation starters inline.
  const section = screen.getByRole("heading", { name: t("agentConversationStarters") }).closest("section")!;
  expect(within(section).getByText(t("agentConversationStartersEmpty"))).toBeTruthy();
  fireEvent.click(within(section).getByRole("button", { name: t("agentConversationStartersEdit") }));
  fireEvent.click(within(section).getByRole("button", { name: t("agentConversationStarterAdd") }));
  fireEvent.change(within(section).getByPlaceholderText(t("agentConversationStarterLabelPlaceholder")), { target: { value: "项目体检" } });
  fireEvent.change(within(section).getByPlaceholderText(t("agentConversationStarterPromptPlaceholder")), { target: { value: "检查当前项目阻塞项" } });
  fireEvent.click(within(section).getByRole("button", { name: t("save") }));

  expect(await within(section).findByText("项目体检")).toBeTruthy();
  expect(savedPayload).toEqual({
    conversation_starters: [{ label: "项目体检", prompt: "检查当前项目阻塞项" }],
  });
});

const releaseStarter = { label: "Release check", prompt: "Check the next release" };
const notesStarter = { label: "Notes", prompt: "Draft the release notes" };
const binding = (skillId: string) => Response.json({
  workspace_id: workspace.id, agent_id: agent.id, skill_id: skillId, enabled: true, created_at: timestamp, updated_at: timestamp,
});
const starterRow = (number: number) =>
  within(screen.getByRole("group", { name: t("agentConversationStarterNumber", { number }) }));

test("the builder converses, keeps manual edits and creates the agent in one click", async () => {
  const drafted = {
    ...generated, reply: "Drafted a release reviewer.", model: "anthropic/haiku", visibility: "private",
    suggested_skill_ids: ["one-skill"], conversation_starters: [releaseStarter],
  };
  // The server keeps the draft's model, visibility and starters when an older daemon leaves them out.
  const revised = {
    name: "Release reviewer", description: "Checks releases", instructions: "Check the notes strictly.",
    suggested_skill_ids: ["one-skill", "other-skill", "third-skill"], model: "anthropic/haiku", visibility: "private",
    conversation_starters: [releaseStarter, notesStarter],
  };
  const { writes, navigation } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") {
      return Response.json(writes.filter(write => write.path === generatePath).length === 1 ? drafted : revised);
    }
    if (path === "/api/skills") return Response.json({ skills: [skill, { ...otherSkill, auto_bind: true }, thirdSkill] });
    if (path === modelsPath) return Response.json(models);
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, name: revised.name });
    if (method === "PUT" && path.startsWith(`${agentPath}/skills/`)) return binding(path.split("/").at(-1)!);
  });
  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  click(t("agentBuilderRoleReviewer"));
  const composer = screen.getByLabelText(t("agentGeneratePrompt"));
  expect(composer).toHaveProperty("value", t("agentBuilderRoleReviewerPrompt"));
  fireEvent.keyDown(composer, { key: "Enter", shiftKey: true });
  fireEvent.compositionStart(composer);
  fireEvent.keyDown(composer, { key: "Enter" });
  fireEvent.compositionEnd(composer);
  fireEvent.keyDown(composer, { key: "Enter", keyCode: 229 });
  expect(writes).toEqual([]);
  fireEvent.keyDown(composer, { key: "Enter" });
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  expect(writes).toEqual([{ path: generatePath, method: "POST", body: {
    runtime_id: runtime.id, prompt: t("agentBuilderRoleReviewerPrompt"),
  } }]);
  const conversation = within(screen.getByRole("list", { name: t("agentBuilderConversation") }));
  expect(conversation.getByText("Drafted a release reviewer.")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: t("agentModel") })).toHaveProperty("value", "anthropic/haiku");
  expect(screen.getByLabelText(t("agentVisibility"))).toHaveProperty("value", "private");
  expect(starterRow(1).getByLabelText(t("agentConversationStarterLabel"))).toHaveProperty("value", releaseStarter.label);
  const checkbox = (name: string) => screen.getByRole("checkbox", { name: new RegExp(name, "u") });
  await waitFor(() => expect(checkbox(otherSkill.name)).toHaveProperty("checked", true));
  expect(checkbox(skill.name)).toHaveProperty("checked", true);
  expect(checkbox(thirdSkill.name)).toHaveProperty("checked", false);
  expect(JSON.parse(localStorage.getItem(builderKey)!)).toMatchObject({ version: 1, session: { runtimeId: runtime.id } });

  // Manual edits, including a starter still being written, survive the next message.
  click(t("agentConversationStarterAdd"));
  fireEvent.change(starterRow(2).getByLabelText(t("agentConversationStarterLabel")), { target: { value: notesStarter.label } });
  fireEvent.change(starterRow(2).getByLabelText(t("agentConversationStarterPrompt")), { target: { value: notesStarter.prompt } });
  click(t("agentConversationStarterAdd"));
  fireEvent.change(starterRow(3).getByLabelText(t("agentConversationStarterLabel")), { target: { value: "Half written" } });
  expect(screen.getByRole("button", { name: t("agentConversationStarterAdd") })).toHaveProperty("disabled", true);
  fireEvent.click(checkbox(thirdSkill.name));
  fill(t("agentGeneratePrompt"), "Also check release notes");
  fireEvent.keyDown(composer, { key: "Enter" });
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", revised.name));
  expect(writes[1]).toEqual({ path: generatePath, method: "POST", body: {
    runtime_id: runtime.id, prompt: "Also check release notes",
    current_draft: {
      name: generated.name, description: generated.description, instructions: generated.instructions,
      suggested_skill_ids: ["one-skill", "other-skill", "third-skill"], model: "anthropic/haiku", visibility: "private",
      conversation_starters: [releaseStarter, notesStarter],
    },
    history: [
      { role: "user", text: t("agentBuilderRoleReviewerPrompt") },
      { role: "assistant", text: "Drafted a release reviewer." },
    ],
  } });
  expect(conversation.getByText(t("agentBuilderReplyFallback", { name: revised.name }))).toBeTruthy();
  expect(starterRow(3).getByLabelText(t("agentConversationStarterLabel"))).toHaveProperty("value", "Half written");
  expect(document.activeElement).toBe(composer);

  click(t("agentCreateSubmit"));
  expect(screen.getByRole("alert").textContent).toBe(t("agentConversationStarterInvalid"));
  expect(writes).toHaveLength(2);
  click(t("agentConversationStarterRemoveNumber", { number: 3 }));
  click(t("agentCreateSubmit"));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/agents/agent-1"));
  expect(writes.slice(2)).toEqual([
    { path: agentsPath, method: "POST", body: {
      name: revised.name, description: revised.description, instructions: revised.instructions, runtime_id: runtime.id,
      model: "anthropic/haiku", visibility: "private", conversation_starters: [releaseStarter, notesStarter],
      auto_bind_defaults: false,
    } },
    ...[skill.id, otherSkill.id, thirdSkill.id].map(id => ({ path: `${agentPath}/skills/${id}`, method: "PUT", body: { enabled: true } })),
  ]);
  expect(localStorage.getItem(builderKey)).toBeNull();
  expect(screen.queryByRole("dialog", { name: t("agentGenerate") })).toBeNull();
});

test("the builder keeps an unfinished draft until it is resumed, replaced or discarded", async () => {
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json({ ...generated, reply: "Drafted it." });
  });
  const offered = () => screen.queryByRole("button", { name: t("agentBuilderResume") });
  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  expect(offered()).toBeNull();
  fill(t("agentGeneratePrompt"), "Review changes");
  click(t("agentGenerateDraft"));
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  fill(t("agentName"), "Kept name");
  click(t("cancel"));

  click(t("agentGenerate"));
  expect(screen.getByText(t("agentDraftEmpty"))).toBeTruthy();
  expect(screen.getByText(/Kept name/u)).toBeTruthy();
  click(t("agentBuilderResume"));
  expect(offered()).toBeNull();
  expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", "Kept name");
  fill(t("agentGeneratePrompt"), "Make it stricter");
  click(t("agentGenerateRevise"));
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]?.body).toMatchObject({
    prompt: "Make it stricter",
    current_draft: { name: "Kept name" },
    history: [{ role: "user", text: "Review changes" }, { role: "assistant", text: "Drafted it." }],
  });
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  click(t("cancel"));

  // A new conversation replaces the saved one once its first draft arrives.
  click(t("agentGenerate"));
  expect(offered()).toBeTruthy();
  fill(t("agentGeneratePrompt"), "Another agent");
  click(t("agentGenerateDraft"));
  await waitFor(() => expect(offered()).toBeNull());
  expect(JSON.parse(localStorage.getItem(builderKey)!).session.turns[0]).toEqual({ role: "user", text: "Another agent" });
  click(t("cancel"));

  click(t("agentGenerate"));
  click(t("agentBuilderDiscard"));
  expect(offered()).toBeNull();
  expect(localStorage.getItem(builderKey)).toBeNull();
  click(t("cancel"));
  click(t("agentGenerate"));
  expect(offered()).toBeNull();
});

test("more settings hands the whole draft to the wizard, which clears the saved draft once created", async () => {
  const drafted = {
    ...generated, model: "anthropic/opus", visibility: "private", suggested_skill_ids: ["one-skill"],
    conversation_starters: [releaseStarter],
  };
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json(drafted);
    if (path === modelsPath) return Response.json(models);
    if (path === agentsPath && method === "POST") return Response.json(agent);
    if (method === "PUT" && path.startsWith(`${agentPath}/skills/`)) return binding(path.split("/").at(-1)!);
  });
  await generateDraft("Review releases");
  expect(screen.getByRole("combobox", { name: t("agentModel") })).toHaveProperty("value", "anthropic/opus");
  expect(screen.getByLabelText(t("agentVisibility"))).toHaveProperty("value", "private");
  expect(starterRow(1).getByLabelText(t("agentConversationStarterPrompt"))).toHaveProperty("value", releaseStarter.prompt);
  expect(await screen.findByRole("checkbox", { name: new RegExp(skill.name, "u") })).toHaveProperty("checked", true);
  expect(screen.getByRole("checkbox", { name: new RegExp(otherSkill.name, "u") })).toHaveProperty("checked", false);
  expect(localStorage.getItem(builderKey)).not.toBeNull();

  click(t("agentCreateSubmit"));
  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(writes.slice(1)).toEqual([
    { path: agentsPath, method: "POST", body: {
      name: generated.name, description: generated.description, instructions: generated.instructions, runtime_id: runtime.id,
      model: "anthropic/opus", visibility: "private", thinking_level: "", max_concurrency: 6, custom_args: [],
      conversation_starters: [releaseStarter], auto_bind_defaults: false,
    } },
    { path: `${agentPath}/skills/${skill.id}`, method: "PUT", body: { enabled: true } },
  ]);
  expect(localStorage.getItem(builderKey)).toBeNull();
});

test("one-click creation shows failed skill bindings and retries them", async () => {
  let attempts = 0;
  const { writes, navigation } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json({ ...generated, suggested_skill_ids: ["one-skill", "other-skill"] });
    if (path === agentsPath && method === "POST") return Response.json(agent);
    if (method === "PUT" && path === `${agentPath}/skills/${otherSkill.id}` && attempts++ === 0) return failure("not_found", 404);
    if (method === "PUT" && path.startsWith(`${agentPath}/skills/`)) return binding(path.split("/").at(-1)!);
  });
  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  fill(t("agentGeneratePrompt"), "Review changes");
  click(t("agentGenerateDraft"));
  await waitFor(() => expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name));
  click(t("agentCreateSubmit"));
  const done = within(await screen.findByRole("dialog", { name: t("agentCreated") }));
  expect(done.getByText(t("agentBindingFailure", { name: otherSkill.name, message: t("errorNotFound") }))).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
  fireEvent.click(done.getByRole("button", { name: t("agentRetryBindings") }));
  await waitFor(() => expect(screen.queryByText(t("agentBindingsFailed"))).toBeNull());
  fireEvent.click(done.getByRole("button", { name: t("agentOpenCreated") }));
  expect(navigation.push).toHaveBeenCalledWith("/acme-inc/agents/agent-1");
  expect(writes.map(write => write.path)).toEqual([
    generatePath, agentsPath, `${agentPath}/skills/${skill.id}`, `${agentPath}/skills/${otherSkill.id}`, `${agentPath}/skills/${otherSkill.id}`,
  ]);
});

function promptHistoryResponder() {
  const hashes = { first: "a".repeat(64), second: "b".repeat(64) };
  const revision = (number: number, source: string, hash: string, author = { type: "member", id: "alice" }) => ({
    id: `prompt-${number}`, revision: number, source_kind: source, description: agent.description, conversation_starter_count: 0,
    content_sha256: hash, created_by_type: author.type, created_by_id: author.id, created_at: timestamp,
  });
  const instructions: Record<number, string> = { 1: "Review the change.", 2: agent.instructions, 3: "Review the change." };
  const state = {
    agent: { ...agent },
    currentHash: hashes.second,
    revisions: [revision(2, "update", hashes.second, { type: "agent", id: agent.id }), revision(1, "create", hashes.first)],
  };
  const respond = (path: string, method: string) => {
    if (path === agentPath && method === "GET") return Response.json(state.agent);
    if (path === `${agentPath}/prompt-revisions`) return Response.json({ current_sha256: state.currentHash, revisions: state.revisions });
    const match = /\/prompt-revisions\/(\d+)(\/rollback)?$/u.exec(path);
    if (match && method === "GET") {
      const number = Number(match[1]);
      return Response.json({ ...state.revisions.find(item => item.revision === number), instructions: instructions[number], conversation_starters: [] });
    }
    if (match?.[2] && method === "POST") {
      state.agent = { ...state.agent, instructions: instructions[1]!, updated_at: "2026-11-28T00:00:00Z" };
      state.currentHash = hashes.first;
      state.revisions = [revision(3, "rollback", hashes.first), ...state.revisions];
      return Response.json(state.agent);
    }
    return undefined;
  };
  return { state, respond };
}

test("agent prompt history diffs instructions and restores an earlier version on the agent page", async () => {
  const { respond } = promptHistoryResponder();
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, respond);
  await screen.findByRole("heading", { name: agent.name });
  click(t("agentPromptHistoryTitle"));
  const dialog = within(await screen.findByRole("dialog", { name: t("agentPromptHistoryTitle") }));
  const list = within(dialog.getByRole("complementary", { name: t("revisionListLabel") }));
  const latest = await list.findByRole("button", { name: /#2/u });
  expect(latest.getAttribute("aria-current")).toBe("true");
  await waitFor(() => expect(latest.textContent).toContain(agent.name));
  const instructions = within(await dialog.findByRole("region", { name: t("agentInstructions") }));
  expect(instructions.getByText("Write a summary.").parentElement?.className).toContain("bg-success-surface");
  expect(within(dialog.getByRole("region", { name: t("agentDescription") })).getByText(t("revisionDiffUnchanged"))).toBeTruthy();

  fireEvent.click(list.getByRole("button", { name: /#1/u }));
  fireEvent.click(await dialog.findByRole("button", { name: t("revisionRestore") }));
  const confirm = within(await screen.findByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }) }));
  expect(confirm.queryByText(t("agentPromptHistoryRestoreUnsaved"))).toBeNull();
  fireEvent.click(confirm.getByRole("button", { name: t("revisionRestore") }));
  await waitFor(() => expect(list.getByRole("button", { name: /#3/u }).getAttribute("aria-current")).toBe("true"));
  expect(writes).toEqual([{ path: `${agentPath}/prompt-revisions/1/rollback`, method: "POST", body: undefined }]);

  fireEvent.click(dialog.getByRole("button", { name: t("close") }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("agentPromptHistoryTitle") })).toBeNull());
  const section = screen.getByRole("heading", { name: t("agentInstructions") }).closest("section");
  await waitFor(() => expect(section?.textContent).toContain("Review the change."));
  expect(section?.textContent).not.toContain("Write a summary.");
});

test("restoring a prompt from agent settings replaces unsaved instruction edits in the form", async () => {
  const { respond } = promptHistoryResponder();
  mountAgents(<AgentDetailPage id={agent.id} />, respond);
  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const settings = within(await screen.findByRole("dialog", { name: t("agentSettingsDialogLabel") }));
  const field = settings.getByLabelText(t("agentInstructions")) as HTMLTextAreaElement;
  fireEvent.change(field, { target: { value: "Draft that is not saved" } });
  expect(settings.getByText(t("agentSettingsUnsavedBadge"))).toBeTruthy();

  fireEvent.click(settings.getByRole("button", { name: t("agentPromptHistoryTitle") }));
  const history = within(await screen.findByRole("dialog", { name: t("agentPromptHistoryTitle") }));
  fireEvent.click(await history.findByRole("button", { name: /#1/u }));
  fireEvent.click(await history.findByRole("button", { name: t("revisionRestore") }));
  const confirm = within(await screen.findByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }) }));
  expect(confirm.getByText(t("agentPromptHistoryRestoreUnsaved"))).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: t("revisionRestore") }));
  await waitFor(() => expect(field.value).toBe("Review the change."));
  expect(settings.queryByText(t("agentSettingsUnsavedBadge"))).toBeNull();
});

test("the creation wizard sends tool call details visibility only when it is restricted", async () => {
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, tool_details_visibility: "restricted" });
  }, { runtimes: [offlineRuntime] });

  await screen.findByText(t("agentGenerateOfflineHint"));
  openCreateDetails();
  fill(t("agentName"), "Vault reader");
  expect(screen.getByLabelText(t("agentToolDetailsVisibility"))).toHaveProperty("value", "everyone");
  fill(t("agentToolDetailsVisibility"), "restricted");
  click(t("agentCreateSubmit"));
  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(writes[0]).toMatchObject({ path: agentsPath, method: "POST", body: { name: "Vault reader", tool_details_visibility: "restricted" } });
});

test("the settings dialog saves a changed tool call details visibility on its own", async () => {
  let stored = { ...agent, tool_details_visibility: "restricted" };
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath && method === "GET") return Response.json(stored);
    if (path === agentPath && method === "PATCH") {
      stored = { ...stored, tool_details_visibility: "everyone" };
      return Response.json(stored);
    }
  });

  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const dialog = within(screen.getByRole("dialog", { name: t("agentSettingsDialogLabel") }));
  const field = dialog.getByLabelText(t("agentToolDetailsVisibility"));
  expect(field).toHaveProperty("value", "restricted");
  fireEvent.change(field, { target: { value: "everyone" } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(await dialog.findByText(t("agentSettingsSaved"))).toBeTruthy();
  expect(writes).toEqual([{ path: agentPath, method: "PATCH", body: { tool_details_visibility: "everyone" } }]);
  expect(dialog.getByLabelText(t("agentToolDetailsVisibility"))).toHaveProperty("value", "everyone");
});

test("the creation wizard submits the selected workspace members and excludes guests", async () => {
  const recipient = "b4372bd1-a9a4-4436-8e07-42a55cf032eb";
  const { writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === "/api/members") return Response.json({ members: [
      { user_id: recipient, name: "Evan", email: "evan@example.test", role: "member" },
      { user_id: "guest", name: "Guest", email: "guest@example.test", role: "guest" },
    ] });
    if (path === agentsPath && method === "POST") return Response.json({ ...agent, visibility: "members", shared_user_ids: [recipient] });
  });
  await screen.findByText(agent.name);
  openCreateDetails();
  fill(t("agentName"), "Shared reviewer");
  fireEvent.change(screen.getByLabelText(t("agentVisibility")), { target: { value: "members" } });
  fireEvent.click(await screen.findByRole("checkbox", { name: /Evan/u }));
  expect(screen.queryByRole("checkbox", { name: /Guest/u })).toBeNull();
  click(t("agentCreateSubmit"));
  await screen.findByRole("dialog", { name: t("agentCreated") });
  expect(writes.find(write => write.path === agentsPath)?.body).toMatchObject({ visibility: "members", shared_user_ids: [recipient] });
});

test("a named agent's creator can remove a grant in General after becoming an ordinary member", async () => {
  const recipient = "b4372bd1-a9a4-4436-8e07-42a55cf032eb";
  let grants = [recipient];
  const { writes } = mountAgents(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath) {
      if (method === "PATCH") grants = [];
      return Response.json({ ...agent, visibility: "members", shared_user_ids: grants });
    }
    if (path === "/api/members") return Response.json({ members: [
      { user_id: recipient, name: "Evan", email: "evan@example.test", role: "member" },
    ] });
  }, { role: "member" });
  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const dialog = within(await screen.findByRole("dialog", { name: t("agentSettingsDialogLabel") }));
  const evan = await dialog.findByRole("checkbox", { name: /Evan/u });
  expect(evan).toHaveProperty("checked", true);
  fireEvent.click(evan);
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toContainEqual({ method: "PATCH", path: agentPath, body: { shared_user_ids: [] } }));
});

test("the create form and the settings dialog say when the runtime's per-CLI limit is lower than the agent's", async () => {
  const limited = { ...runtime, max_concurrency: 2 };
  const note = t("agentConcurrencyRuntimeLimit", { limit: 2 });

  const created = mountAgents(<AgentsPage />, undefined, { runtimes: [limited] });
  await screen.findByText(agent.name);
  openCreateDetails();
  expect(screen.getByLabelText(t("agentConcurrency"))).toHaveProperty("value", "6");
  expect(screen.getByText(note)).toBeTruthy();
  fill(t("agentConcurrency"), "2");
  expect(screen.queryByText(note)).toBeNull();
  created.unmount();

  mountAgents(<AgentDetailPage id={agent.id} />, undefined, { runtimes: [limited] });
  await screen.findByRole("heading", { name: agent.name });
  selectAgentAction(t("agentRuntimeSettings"));
  const dialog = within(screen.getByRole("dialog", { name: t("agentSettingsDialogLabel") }));
  fireEvent.click(dialog.getAllByRole("button", { name: t("agentSettingsTabGuardrails") })[0]!);
  expect(await dialog.findByText(note)).toBeTruthy();
  fireEvent.change(dialog.getByLabelText(t("agentConcurrency")), { target: { value: "1" } });
  expect(dialog.queryByText(note)).toBeNull();
});
