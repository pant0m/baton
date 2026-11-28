import { paths } from "@baton/core";
import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../layout/auth-guard";
import { WorkspaceGuard } from "../layout/workspace-guard";
import { me, setup, workspace } from "../test-support";
import { SettingsShell } from "./settings-shell";

test("SettingsShell renders workspace and personal settings navigation and highlights the active section", async () => {
  setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><SettingsShell><div>settings body</div></SettingsShell></WorkspaceGuard></AuthGuard>,
    { cachedMe: me, navigation: { pathname: paths.settingsWorkflows(workspace.slug) } },
  );

  expect(await screen.findByText("settings body")).toBeTruthy();
  const navs = screen.getAllByRole("navigation", { name: t("settingsNav") });
  expect(navs.length).toBeGreaterThanOrEqual(1);
  for (const nav of navs) {
    expect(within(nav).getByRole("link", { name: t("settingsGeneral") }).getAttribute("href")).toBe("/acme-inc/settings/general");
    expect(within(nav).getByRole("link", { name: t("statuses") }).getAttribute("href")).toBe("/acme-inc/settings/statuses");
    expect(within(nav).getByRole("link", { name: t("labels") }).getAttribute("href")).toBe("/acme-inc/settings/labels");
    expect(within(nav).getByRole("link", { name: t("settingsProfile") }).getAttribute("href")).toBe("/acme-inc/settings/profile");
    expect(within(nav).getByRole("link", { name: t("workflows") }).getAttribute("aria-current")).toBe("page");
    expect(within(nav).getByRole("link", { name: t("mcpSettings") }).getAttribute("href")).toBe("/acme-inc/settings/mcp");
    expect(within(nav).getByRole("link", { name: t("usage") }).getAttribute("href")).toBe("/acme-inc/settings/usage");
    expect(within(nav).getByRole("link", { name: t("tokens") }).getAttribute("href")).toBe("/acme-inc/settings/tokens");
    expect(within(nav).getByRole("link", { name: t("appearance") }).getAttribute("href")).toBe("/acme-inc/settings/appearance");
  }
});
