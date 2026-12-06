import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { mountSettings } from "../settings/settings-test-support";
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
