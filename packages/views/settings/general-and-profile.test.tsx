import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { click, fill, me, workspace } from "../test-support";
import { GeneralSettingsPage } from "./general-settings-page";
import { ProfileSettingsPage } from "./profile-settings-page";
import { failure, mountSettings } from "./settings-test-support";

type Role = "owner" | "admin" | "member";
const other = { id: "two", name: "Beta Lab", slug: "beta-lab", issue_prefix: "BET", role: "member" };

function mountWith(page: ReactNode, role: Role = "owner") {
  let name: string = workspace.name;
  let userName = me.user.name;
  const wireWorkspace = () => ({ id: workspace.id, name, slug: workspace.slug, issue_prefix: workspace.issuePrefix, role });
  return mountSettings(page, (path, method, body) => {
    const input = (body ?? {}) as { name?: string };
    if (path === "/api/workspace" && method === "PATCH") {
      if (input.name === "Taken") return failure("validation", 400, { field: "name" });
      name = input.name ?? name;
      return Response.json(wireWorkspace());
    }
    if (path === "/api/me" && method === "PATCH") {
      userName = input.name ?? userName;
      return Response.json({ user: { ...me.user, name: userName } });
    }
    if (path === "/api/me") return Response.json({ user: { ...me.user, name: userName }, workspaces: [wireWorkspace(), other] });
    return failure("not_found", 404);
  }, role);
}

test("owners rename the workspace and see a saved confirmation and the fixed identity", async () => {
  const { writes, client } = mountWith(<GeneralSettingsPage />);
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsGeneral") })).toBeTruthy();
  const input = screen.getByLabelText(t("workspaceName"), { exact: true });
  expect(input).toHaveProperty("value", workspace.name);
  const save = screen.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);
  expect(screen.getByText(`/${workspace.slug}`)).toBeTruthy();
  expect(screen.getByText(workspace.issuePrefix)).toBeTruthy();
  expect(screen.getByText(t("roleOwner"))).toBeTruthy();

  fill(t("workspaceName"), "   ");
  fireEvent.click(save);
  expect(await screen.findByText(t("generalNameRequired"))).toBeTruthy();
  expect(writes).toEqual([]);

  fill(t("workspaceName"), "  Acme Labs  ");
  fireEvent.click(screen.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/workspace", method: "PATCH", body: { name: "Acme Labs" } }]));
  expect(await screen.findByRole("status")).toHaveProperty("textContent", t("saved"));
  await waitFor(() => expect(screen.getByLabelText(t("workspaceName"), { exact: true })).toHaveProperty("value", "Acme Labs"));
  const cached = client.getQueryData<typeof me>(["me"]);
  expect(cached?.workspaces.find(item => item.id === workspace.id)?.name).toBe("Acme Labs");

  fill(t("workspaceName"), "Taken");
  expect(screen.getByRole("status").textContent).toBe("");
  click(t("save"));
  expect(await screen.findByText(t("errorNameUnavailable"))).toBeTruthy();
});

test("members see workspace details read-only with an admin-only hint", async () => {
  const { writes } = mountWith(<GeneralSettingsPage />, "member");
  expect(await screen.findByText(t("generalAdminOnly"))).toBeTruthy();
  expect(screen.getByLabelText(t("workspaceName"), { exact: true })).toHaveProperty("disabled", true);
  expect(screen.getByRole("button", { name: t("save") })).toHaveProperty("disabled", true);
  expect(screen.getByText(t("roleMember"))).toBeTruthy();
  expect(writes).toEqual([]);
});

test("profile updates the display name and lists every joined workspace with its role", async () => {
  const { writes, client } = mountWith(<ProfileSettingsPage />);
  client.setQueryData(["me"], { ...me, workspaces: [{ ...workspace }, { ...other, issuePrefix: other.issue_prefix, role: "member" }] });
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsProfile") })).toBeTruthy();
  expect(screen.getByLabelText(t("profileEmail"), { exact: true })).toHaveProperty("value", me.user.email);

  const workspaces = await screen.findByRole("list", { name: t("profileWorkspaces") });
  const rows = within(workspaces).getAllByRole("listitem");
  expect(rows).toHaveLength(2);
  expect(within(rows[0]!).getByText(t("profileCurrentWorkspace"))).toBeTruthy();
  expect(within(rows[0]!).getByText(t("roleOwner"))).toBeTruthy();
  expect(within(rows[1]!).getByText(t("roleMember"))).toBeTruthy();
  expect(within(rows[1]!).getByRole("link", { name: format(t("profileOpenWorkspace"), { name: "Beta Lab" }) })
    .getAttribute("href")).toBe("/beta-lab/issues");

  const save = screen.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);
  fill(t("profileDisplayName"), "  Alice Chen ");
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/me", method: "PATCH", body: { name: "Alice Chen" } }]));
  expect(await screen.findByText(t("saved"))).toBeTruthy();
  await waitFor(() => expect(screen.getByLabelText(t("profileDisplayName"), { exact: true })).toHaveProperty("value", "Alice Chen"));
});
