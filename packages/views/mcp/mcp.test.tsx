import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test } from "vitest";
import { AgentDetailPage } from "../agents/agent-detail-page";
import { t, type MessageKey } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { click, fill, workspace } from "../test-support";
import { AgentMCPPanel } from "./agent-mcp-panel";
import { MCPSettingsPage } from "./mcp-settings-page";

const time = "2026-11-27T00:00:00Z";
const serversPath = "/api/mcp-servers";
const sharedPath = `${serversPath}/shared`;
const agentPath = "/api/agents/atlas";
const skillsPath = `${agentPath}/skills`;
const assignmentsPath = `${agentPath}/mcp-servers`;
const privatePath = `${agentPath}/private-mcp-servers`;
const shared = {
  id: "shared", name: "shared-catalogue", transport: "stdio", description: "Looks up guides",
  env_keys: ["KEEP", "REPLACE", "REMOVE"], header_keys: [], assigned_agent_count: 2, created_at: time, updated_at: time,
};
const privateServer = {
  id: "private", agent_id: "atlas", name: "private-catalogue", transport: "http", description: "",
  env_keys: [], header_keys: ["Authorization"], enabled: true, created_at: time, updated_at: time,
};
const skill = {
  id: "review", workspace_id: workspace.id, name: "Review guide", description: "", source_kind: "manual",
  source_url: "", source_ref: "", created_by: "alice", created_at: time, updated_at: time,
};
const agent = {
  id: "atlas", workspace_id: workspace.id, runtime_id: null, name: "Atlas", description: "",
  instructions: "", model: "", thinking_level: "", env_var_keys: [], custom_args: [], max_concurrency: 3,
  archived_at: null, created_by: "alice", created_at: time, updated_at: time,
};

const named = (label: MessageKey, name: string) => t(label, { name });
const keyLabel = (label: MessageKey, key: string) => t(label, { key });

async function waitForClose() {
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
}

test("creates, edits, and deletes a shared stdio server with write-only key changes", async () => {
  let servers: (typeof shared)[] = [];
  const { writes, client } = mountSettings(<MCPSettingsPage />, (path, method) => {
    if (path === serversPath && method === "GET") return Response.json({
      mcp_servers: servers.map(server => ({
        ...server, command: "stored-command", env: { KEEP: "stored-secret" }, cwd: "stored-directory", args: ["stored-arg"],
      })),
    });
    if (path === serversPath && method === "POST") {
      servers = [shared];
      return Response.json(shared);
    }
    if (path === sharedPath && method === "PATCH") {
      const saved = { ...shared, name: "guide-server", env_keys: ["KEEP", "REPLACE"] };
      servers = [saved];
      return Response.json(saved);
    }
    if (path === sharedPath && method === "DELETE") {
      servers = [];
      return new Response(null, { status: 204 });
    }
    return failure("unexpected", 500);
  }, "admin");
  await screen.findByText(t("mcpEmpty"));
  click(t("mcpCreate"));
  fill(t("mcpName"), shared.name);
  fill(t("agentDescription"), shared.description);
  fill(t("mcpCommand"), "guide-cmd");
  fill(t("mcpCwd"), "/workspace");
  click(t("agentArgAdd"));
  expect(screen.getByLabelText(t("agentArgNumber", { number: 1 }))).toHaveProperty("type", "password");
  fill(t("agentArgNumber", { number: 1 }), "two words");
  click(t("agentEnvAdd"));
  expect(screen.queryByText(t("agentEnvHint"))).toBeNull();
  fill(t("agentEnvKey"), "TOKEN");
  expect(screen.getByLabelText(t("agentEnvValue"))).toHaveProperty("type", "password");
  fill(t("agentEnvValue"), "fresh-token");
  click(t("save"));
  await screen.findByText(shared.name);
  await waitForClose();
  expect(screen.getByText(t("mcpAgentCount", { count: 2 }))).toBeTruthy();
  expect(screen.getByText("KEEP")).toBeTruthy();
  click(named("mcpEditNamed", shared.name));
  expect(screen.getByText(t("agentEnvHint"))).toBeTruthy();
  expect(screen.getByLabelText(t("mcpCommand"))).toHaveProperty("value", "");
  expect(screen.queryByDisplayValue("stored-secret")).toBeNull();
  expect(screen.queryByDisplayValue("stored-arg")).toBeNull();
  expect(screen.queryByDisplayValue("stored-directory")).toBeNull();
  expect(screen.queryByDisplayValue("stored-command")).toBeNull();
  expect(screen.queryByLabelText(keyLabel("agentEnvValueNamed", "KEEP"))).toBeNull();
  fill(t("mcpName"), "guide-server");
  click(keyLabel("agentEnvReplaceNamed", "REPLACE"));
  fill(keyLabel("agentEnvValueNamed", "REPLACE"), "replacement-token");
  click(keyLabel("agentEnvClearNamed", "REMOVE"));
  click(t("save"));
  await screen.findByText("guide-server");
  await waitForClose();
  expect(client.getMutationCache().getAll()).toHaveLength(0);
  expect(JSON.stringify(client.getQueryCache().getAll().map(query => query.state.data))).not.toContain("stored-secret");
  click(named("mcpDeleteNamed", "guide-server"));
  expect(writes).toHaveLength(2);
  click(t("mcpConfirmDelete"));
  await screen.findByText(t("mcpEmpty"));
  expect(writes).toEqual([
    { path: serversPath, method: "POST", body: {
      name: shared.name, description: shared.description, transport: "stdio", command: "guide-cmd",
      args: ["two words"], cwd: "/workspace", env: { TOKEN: "fresh-token" },
    } },
    { path: sharedPath, method: "PATCH", body: {
      name: "guide-server",
      env: { REPLACE: "replacement-token", REMOVE: null },
    } },
    { path: sharedPath, method: "DELETE", body: undefined },
  ]);
});

function skillBinding(enabled: boolean) {
  return {
    workspace_id: workspace.id, agent_id: agent.id, skill_id: skill.id, name: skill.name,
    description: skill.description, source_kind: skill.source_kind, enabled, created_at: time, updated_at: time,
  };
}

function sharedBinding(enabled: boolean) {
  return { ...shared, mcp_server_id: shared.id, enabled };
}

test("binds, toggles, and unbinds skills and shared MCP from agent detail", async () => {
  let boundSkill: boolean | undefined;
  let boundServer: boolean | undefined;
  const { writes } = mountSettings(<AgentDetailPage id={agent.id} />, (path, method, body) => {
    const enabled = body !== null && typeof body === "object" && "enabled" in body && body.enabled === true;
    if (path === agentPath) return Response.json(agent);
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/skills") return Response.json({ skills: [skill] });
    if (path === serversPath) return Response.json({ mcp_servers: [shared] });
    if (path === privatePath) return Response.json({ private_mcp_servers: [] });
    if (path === skillsPath) return Response.json({ skills: boundSkill === undefined ? [] : [skillBinding(boundSkill)] });
    if (path === assignmentsPath) return Response.json({ mcp_servers: boundServer === undefined ? [] : [sharedBinding(boundServer)] });
    if (path === `${skillsPath}/${skill.id}`) {
      boundSkill = method === "DELETE" ? undefined : enabled;
      return method === "DELETE" ? new Response(null, { status: 204 }) : Response.json(skillBinding(enabled));
    }
    if (path === `${assignmentsPath}/${shared.id}`) {
      boundServer = method === "DELETE" ? undefined : enabled;
      return method === "DELETE" ? new Response(null, { status: 204 }) : Response.json(sharedBinding(enabled));
    }
    return failure("unexpected", 500);
  });

  for (const [label, item, resource] of [
    ["agentBindSkill", skill, skillsPath], ["agentAssignMCP", shared, assignmentsPath],
  ] as const) {
    await screen.findByRole("combobox", { name: t(label) });
    fill(t(label), item.id);
    click(t(label));
    const toggle = await screen.findByRole("switch", { name: named("bindingToggleNamed", item.name) });
    await waitFor(() => expect(toggle).toHaveProperty("disabled", false));
    expect(toggle).toHaveProperty("checked", true);
    fireEvent.click(toggle);
    await waitFor(() => {
      expect(toggle).toHaveProperty("checked", false);
      expect(toggle).toHaveProperty("disabled", false);
    });
    click(named("bindingRemoveNamed", item.name));
    await waitFor(() => expect(screen.queryByRole("switch", { name: named("bindingToggleNamed", item.name) })).toBeNull());
    const path = `${resource}/${item.id}`;
    expect(writes.filter(write => write.path === path)).toEqual([
      { path, method: "PUT", body: { enabled: true } },
      { path, method: "PUT", body: { enabled: false } },
      { path, method: "DELETE", body: undefined },
    ]);
  }
});

test("manages a private HTTP server with masked headers and an omitted stored URL", async () => {
  let servers: (typeof privateServer)[] = [];
  const { writes, client } = mountSettings(<AgentDetailPage id={agent.id} />, (path, method) => {
    if (path === agentPath) return Response.json(agent);
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/skills" || path === skillsPath) return Response.json({ skills: [] });
    if (path === serversPath || path === assignmentsPath) return Response.json({ mcp_servers: [] });
    if (path === privatePath && method === "GET") return Response.json({
      private_mcp_servers: servers.map(server => ({ ...server, url: "https://stored.test", headers: { Authorization: "stored-token" } })),
    });
    if (path === privatePath && method === "POST") {
      servers = [privateServer];
      return Response.json(privateServer);
    }
    if (path === `${privatePath}/private` && method === "PATCH") {
      const saved = { ...privateServer, enabled: false, header_keys: ["X-Trace"] };
      servers = [saved];
      return Response.json(saved);
    }
    if (path === `${privatePath}/private` && method === "DELETE") {
      servers = [];
      return new Response(null, { status: 204 });
    }
    return failure("unexpected", 500);
  });
  await screen.findByText(t("agentPrivateMCPEmpty"));
  expect(screen.getByText(t("agentMCPPrecedence"))).toBeTruthy();
  click(t("agentPrivateMCPCreate"));
  fill(t("mcpName"), privateServer.name);
  fill(t("mcpTransport"), "http");
  fill(t("mcpUrl"), "https://private.test/mcp");
  click(t("mcpHeaderAdd"));
  fill(t("mcpHeaderKey"), "Authorization");
  expect(screen.getByLabelText(t("mcpHeaderValue"))).toHaveProperty("type", "password");
  fill(t("mcpHeaderValue"), "Bearer test-token");
  click(t("save"));
  await screen.findByText(privateServer.name);
  await waitForClose();

  click(named("mcpEditNamed", privateServer.name));
  expect(screen.getByLabelText(t("mcpUrl"))).toHaveProperty("value", "");
  expect(screen.queryByDisplayValue("stored-token")).toBeNull();
  click(keyLabel("agentEnvClearNamed", "Authorization"));
  click(t("mcpHeaderAdd"));
  fill(t("mcpHeaderKey"), "authorization");
  fill(t("mcpHeaderValue"), "duplicate");
  click(t("save"));
  await screen.findByText(t("mcpHeaderDuplicate"));
  expect(writes).toHaveLength(1);
  fill(t("mcpHeaderKey"), "X-Trace");
  fill(t("mcpHeaderValue"), "trace");
  fireEvent.click(screen.getByRole("checkbox", { name: t("bindingEnabled") }));
  click(t("save"));
  await screen.findByText("X-Trace");
  await waitForClose();
  expect(client.getMutationCache().getAll()).toHaveLength(0);
  click(named("mcpDeleteNamed", privateServer.name));
  click(t("mcpConfirmDelete"));
  await screen.findByText(t("agentPrivateMCPEmpty"));
  expect(writes).toEqual([
    { path: privatePath, method: "POST", body: {
      name: privateServer.name, description: "", transport: "http", enabled: true,
      url: "https://private.test/mcp", headers: { Authorization: "Bearer test-token" },
    } },
    { path: `${privatePath}/private`, method: "PATCH", body: {
      enabled: false,
      headers: { Authorization: null, "X-Trace": "trace" },
    } },
    { path: `${privatePath}/private`, method: "DELETE", body: undefined },
  ]);
});

test("plain members see the catalogue and agent bindings without management controls", async () => {
  const { writes } = mountSettings(<><MCPSettingsPage /><AgentDetailPage id={agent.id} /></>, path => {
    if (path === agentPath) return Response.json(agent);
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === skillsPath) return Response.json({ skills: [skillBinding(false)] });
    if (path === serversPath) return Response.json({ mcp_servers: [shared] });
    if (path === assignmentsPath) return Response.json({ mcp_servers: [sharedBinding(true)] });
    if (path === privatePath) return Response.json({ private_mcp_servers: [privateServer] });
    return failure("unexpected", 500);
  }, "member");
  await screen.findByText(privateServer.name);
  await screen.findByRole("link", { name: skill.name });
  expect(screen.getAllByText(shared.name)).toHaveLength(2);
  expect(screen.queryByRole("switch")).toBeNull();
  for (const label of ["mcpCreate", "agentBindSkill", "agentAssignMCP", "agentPrivateMCPCreate"] as const) {
    expect(screen.queryByRole("button", { name: t(label) })).toBeNull();
  }
  for (const server of [shared, privateServer]) {
    expect(screen.queryByRole("button", { name: named("mcpEditNamed", server.name) })).toBeNull();
    expect(screen.queryByRole("button", { name: named("mcpDeleteNamed", server.name) })).toBeNull();
  }
  expect(writes).toEqual([]);
});

test.each(["shared", "private"] as const)("creating %s MCP refreshes a pending initial read", async kind => {
  const isPrivate = kind === "private";
  const pathToCreate = isPrivate ? privatePath : serversPath;
  const listKey = isPrivate ? "private_mcp_servers" : "mcp_servers";
  const saved = isPrivate ? privateServer : shared;
  let resolveEmpty!: (response: Response) => void;
  const initial = new Promise<Response>(resolve => { resolveEmpty = resolve; });
  let created = false;
  const { fetch } = mountSettings(isPrivate ? <AgentDetailPage id={agent.id} /> : <MCPSettingsPage />, (path, method) => {
    if (path === pathToCreate && method === "GET") return created ? Response.json({ [listKey]: [saved] }) : initial;
    if (path === pathToCreate && method === "POST") {
      created = true;
      return Response.json(saved);
    }
    if (path === agentPath) return Response.json(agent);
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/skills" || path === skillsPath) return Response.json({ skills: [] });
    if (path === serversPath || path === assignmentsPath) return Response.json({ mcp_servers: [] });
    return failure("unexpected", 500);
  });
  const create = t(isPrivate ? "agentPrivateMCPCreate" : "mcpCreate");
  await screen.findByRole("button", { name: create });
  const reads = () => fetch.mock.calls.filter(([url, init]) => new URL(String(url)).pathname === pathToCreate && init?.method === "GET");
  await waitFor(() => expect(reads()).toHaveLength(1));
  click(create);
  fill(t("mcpName"), saved.name);
  if (isPrivate) {
    fill(t("mcpTransport"), "http");
    fill(t("mcpUrl"), "https://private.test/mcp");
  } else fill(t("mcpCommand"), "guide-cmd");
  click(t("save"));
  await waitFor(() => expect(created).toBe(true));
  await act(async () => { resolveEmpty(Response.json({ [listKey]: [] })); });
  await screen.findByText(saved.name);
  expect(reads()).toHaveLength(2);
});

test("rotating a private MCP header preserves a concurrent disable", async () => {
  let current = privateServer;
  const { writes } = mountSettings(<AgentDetailPage id={agent.id} />, (path, method, body) => {
    if (path === agentPath) return Response.json(agent);
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/skills" || path === skillsPath) return Response.json({ skills: [] });
    if (path === serversPath || path === assignmentsPath) return Response.json({ mcp_servers: [] });
    if (path === privatePath) return Response.json({ private_mcp_servers: [current] });
    if (path === `${privatePath}/private` && method === "PATCH") {
      if (body && typeof body === "object") current = { ...current, ...body };
      return Response.json(current);
    }
    return failure("unexpected", 500);
  });
  await screen.findByText(privateServer.name);
  click(named("mcpEditNamed", privateServer.name));
  current = { ...current, enabled: false };
  click(keyLabel("agentEnvReplaceNamed", "Authorization"));
  fill(keyLabel("agentEnvValueNamed", "Authorization"), "rotated");
  click(t("save"));
  await waitForClose();
  expect(writes[0]?.body).toEqual({ headers: { Authorization: "rotated" } });
  expect(current.enabled).toBe(false);
});

test("the OAuth validation message names the fields by their labels", () => {
  for (const label of ["mcpOAuthClientId", "mcpOAuthAuthUrl", "mcpOAuthTokenUrl"] as const) {
    expect(t("mcpOAuthValidationRequired")).toContain(t(label));
  }
});

test("duplicate MCP name asks for a different name", async () => {
  mountSettings(<MCPSettingsPage />, (_, method) => method === "GET"
    ? Response.json({ mcp_servers: [] }) : failure("mcp_name_conflict"));
  await screen.findByText(t("mcpEmpty"));
  click(t("mcpCreate"));
  fill(t("mcpName"), shared.name);
  fill(t("mcpCommand"), "guide-cmd");
  click(t("save"));
  await screen.findByText(t("errorMCPNameConflict"));
});

test("renaming a shared MCP server preserves its untouched multiline description", async () => {
  let current = { ...shared, description: "First\r\nSecond\rThird" };
  const { writes } = mountSettings(<MCPSettingsPage />, (path, method, body) => {
    if (path === serversPath && method === "GET") return Response.json({ mcp_servers: [current] });
    if (path === sharedPath && method === "PATCH" && body && typeof body === "object") {
      current = { ...current, ...body };
      return Response.json(current);
    }
    return failure("unexpected", 500);
  });
  await screen.findByText(shared.name);
  click(named("mcpEditNamed", shared.name));
  fill(t("mcpName"), "renamed-server");
  click(t("save"));
  await waitForClose();
  expect(writes).toEqual([{ path: sharedPath, method: "PATCH", body: { name: "renamed-server" } }]);
});


test("an administrator can repair a grant after the app changes to personal accounts", async () => {
  const remote = { ...shared, transport: "http", allowed_accounts: "personal" };
  const { writes } = mountSettings(<AgentMCPPanel agentId="atlas" canManage />, (path, method) => {
    if (path === serversPath) return Response.json({ mcp_servers: [remote] });
    if (path === assignmentsPath) return Response.json({ mcp_servers: [{ ...sharedBinding(true), account_scope: "team" }] });
    if (path === privatePath) return Response.json({ private_mcp_servers: [] });
    if (method === "PUT") return Response.json({ ...sharedBinding(true), account_scope: "personal" });
    return failure("unexpected", 500);
  });
  const selection = await screen.findByLabelText(t("appGrantScope"));
  expect(screen.getByText(t("appGrantInvalid"))).toBeTruthy();
  fireEvent.change(selection, { target: { value: "personal" } });
  await waitFor(() => expect(writes).toContainEqual({ path: assignmentsPath + "/shared", method: "PUT", body: { enabled: true, account_scope: "personal" } }));
});
