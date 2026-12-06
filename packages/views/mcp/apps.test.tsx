import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { AppsPage } from "./apps-page";

const app = { id: "remote", name: "Remote", description: "", transport: "http", assigned_agent_count: 1,
  created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", allowed_accounts: "both", oauth_enabled: true,
  agents: [{ id: "reviewer", name: "Reviewer", account_scope: "personal" }] };

test("members choose the machine policy before personal authorization", async () => {
  mountSettings(<AppsPage />, path => path === "/api/apps" ? Response.json({ apps: [app], catalog: [] }) : Response.json({}), "member");
  fireEvent.click(await screen.findByRole("button", { name: t("appConnectPersonal") }));
  expect(screen.queryByRole("button", { name: t("appAdd") })).toBeNull();
  const dialog = within(await screen.findByRole("dialog"));
  expect(dialog.getByRole("radio", { name: t("appOwnMachines") })).toHaveProperty("checked", true);
  fireEvent.click(dialog.getByRole("radio", { name: t("appSharedMachines") }));
  expect(dialog.getByRole("radio", { name: t("appSharedMachines") })).toHaveProperty("checked", true);
});
test("administrators can add apps and review affected grants before removal", async () => {
  mountSettings(<AppsPage />, path => path === "/api/apps" ? Response.json({ apps: [app], catalog: [] }) : Response.json({}), "admin");
  expect(await screen.findByRole("button", { name: t("appAdd") })).toBeTruthy();
  fireEvent.click(await screen.findByRole("button", { name: t("appRemove") }));
  expect(within(await screen.findByRole("dialog")).getByText("Reviewer")).toBeTruthy();
});

test("a personal disconnect lists only the agents using that account scope", async () => {
  const connected = { ...app, personal_connected: true,
    agents: [...app.agents, { id: "team-agent", name: "Team analyst", account_scope: "team" }] };
  mountSettings(<AppsPage />, () => Response.json({ apps: [connected], catalog: [] }), "member");
  fireEvent.click(await screen.findByRole("button", { name: t("appDisconnectPersonal") }));
  const confirm = within(await screen.findByRole("dialog"));
  expect(confirm.getByText("Reviewer")).toBeTruthy();
  expect(confirm.queryByText("Team analyst")).toBeNull();
});

test("catalog apps show the localized description until an administrator edits it", async () => {
  const catalog = [{ id: "linear", name: "Linear", description: "Issues, projects and teams in Linear", icon: "connector", url: "https://mcp.linear.app/mcp", auth: "oauth" }];
  const installed = { ...app, id: "linear-app", name: "Linear", catalog_id: "linear", description: catalog[0]!.description };
  const edited = { ...app, id: "edited-app", name: "Tracker", catalog_id: "linear", description: "Our tracker" };
  mountSettings(<AppsPage />, () => Response.json({ apps: [installed, edited], catalog }), "member");
  expect(within(await screen.findByRole("article", { name: "Linear" })).getByText(t("appCatalogLinear"))).toBeTruthy();
  expect(within(screen.getByRole("article", { name: "Tracker" })).getByText("Our tracker")).toBeTruthy();
});

test("an expired account asks for reconnection on both account types", async () => {
  const expired = { ...app, oauth_status: "expired", personal_connected: true, personal_needs_reconnect: true };
  mountSettings(<AppsPage />, () => Response.json({ apps: [expired], catalog: [] }), "admin");
  const card = within(await screen.findByRole("article", { name: "Remote" }));
  expect(card.getByText(t("appPersonalExpired"))).toBeTruthy();
  expect(card.getByText(t("appTeamExpired"))).toBeTruthy();
  expect(card.getByRole("button", { name: t("appReconnect") })).toBeTruthy();
  expect(card.getByRole("button", { name: t("appReconnectTeam") })).toBeTruthy();
});

test("reconnecting opens a dialog titled for reconnection", async () => {
  const expired = { ...app, oauth_status: "expired", personal_connected: true, personal_needs_reconnect: true };
  mountSettings(<AppsPage />, () => Response.json({ apps: [expired], catalog: [] }), "admin");
  for (const label of ["appReconnect", "appReconnectTeam"] as const) {
    fireEvent.click(await screen.findByRole("button", { name: t(label) }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("heading", { name: t(label) })).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: t("cancel") }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  }
});

test("cards show the machine option and the account each agent uses", async () => {
  const connected = { ...app, personal_connected: true, allow_shared_machines: true,
    agents: [...app.agents, { id: "team-agent", name: "Team analyst", account_scope: "team" }] };
  mountSettings(<AppsPage />, () => Response.json({ apps: [connected], catalog: [] }), "member");
  const card = within(await screen.findByRole("article", { name: "Remote" }));
  expect(card.getByText(t("appSharedMachines"))).toBeTruthy();
  expect(card.getByText(t("appAgentAccount", { account: t("appAccountPersonal") }))).toBeTruthy();
  expect(card.getByText(t("appAgentAccount", { account: t("appAccountTeam") }))).toBeTruthy();
});

test("cards mark grants whose account type the app no longer allows", async () => {
  const narrowed = { ...app, allowed_accounts: "personal",
    agents: [...app.agents, { id: "team-agent", name: "Team analyst", account_scope: "team" }] };
  mountSettings(<AppsPage />, () => Response.json({ apps: [narrowed], catalog: [] }), "member");
  const card = within(await screen.findByRole("article", { name: "Remote" }));
  const stale = card.getByText(t("appGrantInvalid"));
  expect(stale.closest("li")?.textContent).toContain("Team analyst");
  expect(card.getAllByText(t("appGrantInvalid"))).toHaveLength(1);
});

test("members learn that an administrator adds apps", async () => {
  mountSettings(<AppsPage />, () => Response.json({ apps: [], catalog: [] }), "member");
  expect(await screen.findByText(t("appEmptyMember"))).toBeTruthy();
});

test("narrowing the account types lists the grants that stop working", async () => {
  const both = { ...app, agents: [...app.agents, { id: "team-agent", name: "Team analyst", account_scope: "team" }] };
  const { writes } = mountSettings(<AppsPage />, (path, method) => method === "PATCH" ? Response.json(both)
    : Response.json({ apps: [both], catalog: [] }), "admin");
  fireEvent.click(await screen.findByRole("button", { name: t("appAccountPolicy") }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(dialog.queryByText("Team analyst")).toBeNull();
  fireEvent.change(dialog.getByLabelText(t("appAccountPolicy")), { target: { value: "personal" } });
  expect(dialog.getByText("Team analyst")).toBeTruthy();
  expect(dialog.queryByText("Reviewer")).toBeNull();
  expect(dialog.getByText(t("appPolicyAffected"))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("appPolicyConfirm") }));
  await waitFor(() => expect(writes).toContainEqual({ path: "/api/mcp-servers/remote", method: "PATCH", body: { allowed_accounts: "personal" } }));
});

test("removing an app warns that personal connections are deleted", async () => {
  mountSettings(<AppsPage />, () => Response.json({ apps: [app], catalog: [] }), "admin");
  fireEvent.click(await screen.findByRole("button", { name: t("appRemove") }));
  expect(within(await screen.findByRole("dialog")).getByText(t("appRemoveConnections"))).toBeTruthy();
});

test("the team account connects from the Apps page and returns there", async () => {
  const redirectExternal = vi.fn();
  const { writes } = mountSettings(<AppsPage />, (path, method) => method === "POST"
    ? Response.json({ authorize_url: "https://provider.example.test/authorize", state: "s" })
    : Response.json({ apps: [app], catalog: [] }), "admin", { navigation: { redirectExternal } });
  fireEvent.click(await screen.findByRole("button", { name: t("appConnectTeam") }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: t("appConnectTeam") }));
  await waitFor(() => expect(redirectExternal).toHaveBeenCalledWith("https://provider.example.test/authorize"));
  expect(writes).toContainEqual({ path: "/api/mcp-servers/remote/oauth/start", method: "POST", body: { return_to: "apps" } });
});

test("a declined authorization shows a notice on return", async () => {
  mountSettings(<AppsPage />, () => Response.json({ apps: [app], catalog: [] }), "member",
    { navigation: { search: "?app=remote&oauth=denied" } });
  expect(await screen.findByText(t("appOAuthDenied"))).toBeTruthy();
});

test("a completed authorization shows a success notice on return", async () => {
  mountSettings(<AppsPage />, () => Response.json({ apps: [app], catalog: [] }), "member",
    { navigation: { search: "?app=remote&oauth=connected" } });
  expect(await screen.findByText(t("appOAuthConnected"))).toBeTruthy();
});

test("the catalog stays open after adding and reports errors beside the entry", async () => {
  const catalog = [
    { id: "linear", name: "Linear", description: "Issues", icon: "connector", url: "https://mcp.linear.app/mcp", auth: "none" },
    { id: "notion", name: "Notion", description: "Pages", icon: "connector", url: "https://mcp.notion.com/mcp", auth: "none" },
  ];
  let installed: (typeof app & { catalog_id: string })[] = [];
  mountSettings(<AppsPage />, (path, method) => {
    if (path === "/api/apps/catalog/linear" && method === "POST") {
      installed = [{ ...app, id: "linear-app", name: "Linear", catalog_id: "linear" }];
      return Response.json(installed[0], { status: 201 });
    }
    if (path === "/api/apps/catalog/notion") return failure("mcp_name_conflict", 409);
    return Response.json({ apps: installed, catalog });
  }, "admin");
  fireEvent.click(await screen.findByRole("button", { name: t("appAdd") }));
  const dialog = within(await screen.findByRole("dialog"));
  const linearGroup = dialog.getByRole("group", { name: "Linear" });
  expect(dialog.getByRole("button", { name: t("appCustom") }).compareDocumentPosition(linearGroup) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  const linear = within(linearGroup);
  fireEvent.click(linear.getByRole("button", { name: t("appInstall") }));
  expect(await linear.findByRole("button", { name: t("appAdded") })).toHaveProperty("disabled", true);
  const notion = within(dialog.getByRole("group", { name: "Notion" }));
  fireEvent.click(notion.getByRole("button", { name: t("appInstall") }));
  expect(await notion.findByRole("alert")).toBeTruthy();
  expect(screen.getByRole("dialog")).toBeTruthy();
});

test("the custom app form names apps, shows the address and asks for account types", async () => {
  const { writes } = mountSettings(<AppsPage />, (path, method) => method === "POST"
    ? Response.json({ ...app, id: "custom" }, { status: 201 })
    : Response.json({ apps: [], catalog: [] }), "admin");
  fireEvent.click(await screen.findByRole("button", { name: t("appAdd") }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: t("appCustom") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("appCustom") }));
  expect(dialog.getByLabelText(t("mcpUrl"))).toHaveProperty("type", "url");
  fireEvent.change(dialog.getByLabelText(t("mcpName")), { target: { value: "calendar" } });
  fireEvent.change(dialog.getByLabelText(t("mcpUrl")), { target: { value: "https://calendar.example.test/mcp" } });
  fireEvent.click(dialog.getByRole("checkbox", { name: t("mcpOAuthEnable") }));
  fireEvent.change(dialog.getByLabelText(t("mcpOAuthClientId")), { target: { value: "client" } });
  fireEvent.change(dialog.getByLabelText(t("mcpOAuthAuthUrl")), { target: { value: "https://calendar.example.test/authorize" } });
  fireEvent.change(dialog.getByLabelText(t("mcpOAuthTokenUrl")), { target: { value: "https://calendar.example.test/token" } });
  fireEvent.change(dialog.getByLabelText(t("appAccountPolicy")), { target: { value: "both" } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes[0]?.body).toMatchObject({ name: "calendar", allowed_accounts: "both", url: "https://calendar.example.test/mcp" }));
});
