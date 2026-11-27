import { onlineManager } from "@tanstack/react-query";
import { setCurrentWorkspace, type Workspace } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { format, t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { click, fill, workspace } from "../test-support";
import { AgentDetailPage } from "./agent-detail-page";
import { AgentsPage } from "./agents-page";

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

function mountAgents(children: ReactNode, respond?: (path: string, method: string) => Response | Promise<Response> | undefined,
  { role = "owner", runtimes = [runtime, offlineRuntime] }: { role?: Workspace["role"]; runtimes?: typeof runtime[] } = {}) {
  return mountSettings(children, (path, method) => {
    const response = respond?.(path, method);
    if (response) return response;
    if (method !== "GET") return failure("unexpected", 500);
    switch (path) {
      case agentsPath: return Response.json({ agents: [agent, archived] });
      case agentPath: return Response.json({ ...agent, env_vars: { KEEP: "stored-secret" } });
      case "/api/runtimes": return Response.json({ runtimes });
      case "/api/members": return Response.json({ members: [{ user_id: agent.created_by, name: "Alice Chen", email: "alice@example.test", role: "owner" }] });
      case `${agentPath}/skills`: return Response.json({ skills: [] });
      case "/api/mcp-servers":
      case `${agentPath}/mcp-servers`: return Response.json({ mcp_servers: [] });
      case `${agentPath}/private-mcp-servers`: return Response.json({ private_mcp_servers: [] });
      case "/api/skills": return Response.json({ skills: [skill, otherSkill, thirdSkill] });
      default: return failure("unexpected", 500);
    }
  }, role);
}

test("filters active and archived agents and shows their runtime status", async () => {
  const { fetch } = mountAgents(<AgentsPage />);
  const row = await screen.findByRole("row", { name: /Atlas/u });
  expect(within(row).getByRole("link").getAttribute("href")).toBe("/acme-inc/agents/agent-1");
  expect(within(row).getByText(agent.description)).toBeTruthy();
  expect(within(row).getByText(agent.model)).toBeTruthy();
  expect(within(row).getByText("3")).toBeTruthy();
  expect(await within(row).findByText(t("runtimeOnline"))).toBeTruthy();
  expect(screen.queryByText(archived.name)).toBeNull();
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).searchParams.get("include_archived") === "true")).toBe(true);

  click(t("agentArchived"));
  const archivedRow = screen.getByRole("row", { name: /Beacon/u });
  expect(within(archivedRow).getByText(offlineRuntime.machine_name)).toBeTruthy();
  expect(within(archivedRow).getByText(t("runtimeOffline"))).toBeTruthy();
  expect(within(archivedRow).getByText(t("agentArchived"))).toBeTruthy();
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
  fill(t("agentName"), "  Altair  ");
  fill(t("agentDescription"), "Checks output");
  fill(t("agentInstructions"), "Verify format.\nFlag errors.");
  fill(t("agentModel"), "test/model");
  fill(t("agentThinking"), "max");
  fill(t("agentConcurrency"), "50");
  click(t("agentArgAdd"));
  fill(format(t("agentArgNumber"), { number: 1 }), "--label");
  click(t("agentArgAdd"));
  fill(format(t("agentArgNumber"), { number: 2 }), "${EXAMPLE} has spaces");
  click(t("agentEnvAdd"));
  fill(t("agentEnvKey"), "TOKEN");
  expect(screen.getByLabelText(t("agentEnvValue"))).toHaveProperty("type", "password");
  fill(t("agentEnvValue"), "new-secret=value");
  click(t("save"));

  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/agents/agent-1"));
  expect(writes).toEqual([{ path: agentsPath, method: "POST", body: {
    name: "Altair", description: "Checks output", instructions: "Verify format.\nFlag errors.",
    runtime_id: null, model: "test/model", thinking_level: "max", max_concurrency: 50,
    custom_args: ["--label", "${EXAMPLE} has spaces"], env_vars: { TOKEN: "new-secret=value" },
  } }]);
  expect(client.getMutationCache().getAll()).toHaveLength(0);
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
  expect(screen.getByText(format(t("agentEnvCount"), { count: 3 }))).toBeTruthy();
  expect(screen.getByText(t("agentThinkingXhigh"))).toBeTruthy();
  expect(screen.getByText("very quiet")).toBeTruthy();

  click(t("agentEdit"));
  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.getAllByText(t("agentEnvConfigured"))).toHaveLength(3);
  expect(dialog.queryByDisplayValue("stored-secret")).toBeNull();
  expect(dialog.queryByLabelText(t("agentEnvValue"))).toBeNull();
  click(format(t("agentEnvReplaceNamed"), { key: "REPLACE" }));
  const replacement = format(t("agentEnvValueNamed"), { key: "REPLACE" });
  expect(dialog.getByLabelText(replacement)).toHaveProperty("value", "");
  fill(replacement, "replacement-secret");
  click(format(t("agentEnvClearNamed"), { key: "REMOVE" }));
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
  click(t("agentArchive"));
  expect(screen.getByText(t("agentArchiveWarning"))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toEqual([]);
  click(t("agentArchive"));
  click(t("agentConfirmArchive"));
  await screen.findByRole("button", { name: t("agentRestore") });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByText(t("agentArchived"))).toBeTruthy();
  click(t("agentRestore"));
  expect(screen.getByText(t("agentRestoreHelp"))).toBeTruthy();
  click(t("agentConfirmRestore"));
  await screen.findByRole("button", { name: t("agentArchive") });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.map(({ path, method }) => [path, method])).toEqual([
    [`${agentPath}/archive`, "POST"], [`${agentPath}/restore`, "POST"],
  ]);
});

test("workspace members can read the list and details without write controls", async () => {
  mountAgents(<><AgentsPage /><AgentDetailPage id={agent.id} /></>, undefined, { role: "member" });
  await screen.findByRole("link", { name: agent.name });
  await screen.findByRole("heading", { name: agent.name });
  for (const key of ["agentCreate", "agentGenerate", "agentEdit", "agentArchive", "agentRestore"] as const) {
    expect(screen.queryByRole("button", { name: t(key) })).toBeNull();
  }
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
  await screen.findByRole("dialog", { name: t("agentReviewDraft") });
  expect(screen.getByLabelText(t("agentName"))).toHaveProperty("value", generated.name);
  expect(screen.getByLabelText(t("agentDescription"))).toHaveProperty("value", generated.description);
  expect(screen.getByLabelText(t("agentInstructions"))).toHaveProperty("value", generated.instructions);
  expect(writes).toEqual([{ path: generatePath, method: "POST", body: {
    runtime_id: runtime.id, prompt: "Review changes before release",
  } }]);

  fill(t("agentName"), "Reviewed draft");
  const review = await screen.findByRole("checkbox", { name: skill.name });
  const release = screen.getByRole("checkbox", { name: otherSkill.name });
  expect(screen.getByRole("checkbox", { name: thirdSkill.name })).toHaveProperty("checked", false);
  fireEvent.click(review);
  fireEvent.click(release);
  click(t("save"));
  await screen.findByText(t("agentBindingsFailed"));
  expect(screen.getByText(format(t("agentBindingFailure"), { name: otherSkill.name, message: t("errorNotFound") }))).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
  click(t("agentRetryBindings"));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/agents/agent-1"));
  expect(writes.slice(1)).toEqual([
    { path: agentsPath, method: "POST", body: {
      name: "Reviewed draft", description: generated.description, instructions: generated.instructions,
      runtime_id: runtime.id, model: "", thinking_level: "", max_concurrency: 6, custom_args: [],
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

  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  fill(t("agentGeneratePrompt"), "Review changes");
  click(t("agentGenerateDraft"));
  fireEvent.click(await screen.findByRole("checkbox", { name: skill.name }));
  fireEvent.click(screen.getByRole("checkbox", { name: otherSkill.name }));
  click(t("save"));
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
  { key: "BATON_API_URL", message: format(t("agentEnvKeyReserved"), { key: "BATON_API_URL" }) },
  { key: "PI_TOKEN", message: format(t("agentEnvKeyReserved"), { key: "PI_TOKEN" }) },
  { key: "LD_PRELOAD", message: format(t("agentEnvKeyReserved"), { key: "LD_PRELOAD" }) },
  { key: "DYLD_LIBRARY_PATH", message: format(t("agentEnvKeyReserved"), { key: "DYLD_LIBRARY_PATH" }) },
  { key: "A".repeat(129), message: t("agentEnvKeyTooLong") },
])("rejects a reserved or overlong environment variable key before saving ($key)", async ({ key, message }) => {
  const { writes } = mountAgents(<AgentsPage />);
  await screen.findByText(agent.name);
  click(t("agentCreate"));
  fill(t("agentName"), "New agent");
  click(t("agentEnvAdd"));
  fill(t("agentEnvKey"), key);
  fill(t("agentEnvValue"), "value");
  click(t("save"));
  expect(screen.getByRole("alert").textContent).toBe(message);
  expect(writes).toEqual([]);
});

test("a skill binding waiting for dispatch cannot cross an offline workspace switch", async () => {
  const { client, writes } = mountAgents(<AgentsPage />, (path, method) => {
    if (path === generatePath && method === "POST") return Response.json(generated);
    if (path === agentsPath && method === "POST") return Response.json(agent);
  });
  await screen.findByText(runtime.machine_name);
  click(t("agentGenerate"));
  fill(t("agentGeneratePrompt"), "Review changes");
  click(t("agentGenerateDraft"));
  fireEvent.click(await screen.findByRole("checkbox", { name: skill.name }));
  const unsubscribe = client.getMutationCache().subscribe(event => {
    if (event.type === "added") {
      onlineManager.setOnline(false);
      setCurrentWorkspace("other", "other");
    }
  });
  try {
    click(t("save"));
    await waitFor(() => expect(onlineManager.isOnline()).toBe(false));
    await act(async () => { onlineManager.setOnline(true); await client.resumePausedMutations(); });
    expect(writes.map(write => write.path)).toEqual([generatePath, agentsPath]);
  } finally {
    unsubscribe();
    setCurrentWorkspace(workspace.slug, workspace.id);
    onlineManager.setOnline(true);
  }
});
