import { paths } from "@baton/core";
import { screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { me, setup, workspace } from "../test-support";
import { getSettingsSections } from "../settings/settings-sections";
import { settingsViewOf } from "../settings/settings-dialog";
import { AppShell } from "./app-shell";

test("a guest's shell keeps their projects' work and leaves out members' tools", async () => {
  const getChatSummary = vi.fn();
  const listMyReviews = vi.fn();
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>, {
    cachedMe: { ...me, workspaces: [{ ...workspace, role: "guest" }] },
    api: { listPins: vi.fn().mockResolvedValue({ pins: [] }), getChatSummary, listMyReviews },
  });
  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  expect(within(nav).getAllByRole("link").map(link => link.getAttribute("href"))).toEqual([
    "/acme-inc/issues", "/acme-inc/projects", "/acme-inc/docs", "/acme-inc/settings",
  ]);
  expect(within(nav).queryByRole("button", { name: t("navNewProject") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("quickChatLauncher") })).toBeNull();
  expect(screen.getByText("content")).toBeTruthy();
  expect(getChatSummary).not.toHaveBeenCalled();
  expect(listMyReviews).not.toHaveBeenCalled();
});

test("a guest's settings hold their own preferences only", () => {
  expect(getSettingsSections(false, true).map(section => section.key)).toEqual(["profile", "appearance", "notifications", "tokens"]);
  expect(settingsViewOf(workspace.slug, paths.settingsMembers(workspace.slug), false, true)).toEqual({ section: "profile" });
  expect(settingsViewOf(workspace.slug, paths.settingsWorkflows(workspace.slug) + "/wf-1", false, true)).toEqual({ section: "profile" });
  expect(settingsViewOf(workspace.slug, paths.settingsTokens(workspace.slug), false, true)).toEqual({ section: "tokens" });
});
