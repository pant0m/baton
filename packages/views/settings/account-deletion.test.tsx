import { authKeys, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { fill, me, workspace } from "../test-support";
import { DeleteAccountCard } from "./account-deletion";
import { failure, mountSettings } from "./settings-test-support";

const solo = { id: "solo", name: "Solo Lab", slug: "solo-lab", role: "owner", member_count: 1 };
const team = { id: workspace.id, name: workspace.name, slug: workspace.slug, role: "owner", member_count: 2 };
const wireMe = { ...me, user: { ...me.user, about_me: "" }, workspaces: [{ ...workspace, issue_prefix: workspace.issuePrefix }] };

function plan(overrides: object = {}) {
  return { email: me.user.email, can_delete: true, blockers: [], workspaces_to_delete: [solo], workspaces_to_leave: [team], ...overrides };
}

function openDialog() {
  fireEvent.click(screen.getByRole("button", { name: t("accountDeletionTitle") }));
  return within(screen.getByRole("dialog", { name: t("accountDeletionTitle") }));
}

test("a sole owner sees the blocking workspaces and cannot confirm", async () => {
  const { writes } = mountSettings(<DeleteAccountCard />, (path, method) => {
    if (path === "/api/me/deletion/preflight" && method === "GET") return Response.json(plan({
      can_delete: false, blockers: [{ kind: "sole_owner", workspace: team }], workspaces_to_leave: [],
    }));
    return failure("not_found", 404);
  });
  await screen.findByRole("button", { name: t("accountDeletionTitle") });
  const dialog = openDialog();

  expect((await dialog.findAllByRole("alert"))[0]?.textContent).toBe(t("accountDeletionBlocked"));
  const blocked = dialog.getByRole("list", { name: t("accountDeletionBlockedWorkspaces") });
  expect(within(blocked).getByText(workspace.name)).toBeTruthy();
  expect(within(blocked).getByText(t("accountDeletionMemberCount", { count: 2 }))).toBeTruthy();
  expect(dialog.queryByLabelText(t("accountDeletionEmail", { email: me.user.email }))).toBeNull();
  expect(dialog.getByRole("button", { name: t("accountDeletionConfirm") })).toHaveProperty("disabled", true);
  expect(writes).toEqual([]);
});

test("deleting the account confirms the email and code, then signs out to the sign-in page", async () => {
  let deleted = false;
  const { writes, navigation, client } = mountSettings(<DeleteAccountCard />, (path, method, body) => {
    if (deleted) return failure("unauthorized", 401);
    if (path === "/api/me") return Response.json(wireMe);
    if (path === "/api/me/deletion/preflight" && method === "GET") return Response.json(plan());
    if (path === "/api/me/deletion/code" && method === "POST") return Response.json({ sent: true, expires_in: 600, dev_code: "888888" });
    if (path === "/api/me/deletion" && method === "POST") {
      if ((body as { code?: string }).code !== "888888") return failure("validation", 400, { field: "code" });
      deleted = true;
      return Response.json({ deleted: true });
    }
    return failure("not_found", 404);
  });
  await screen.findByRole("button", { name: t("accountDeletionTitle") });
  const dialog = openDialog();

  const removed = await dialog.findByRole("list", { name: t("accountDeletionWorkspacesToDelete") });
  expect(within(removed).getByText(solo.name)).toBeTruthy();
  expect(within(dialog.getByRole("list", { name: t("accountDeletionWorkspacesToLeave") })).getByText(workspace.name)).toBeTruthy();
  const send = dialog.getByRole("button", { name: t("sendCode") });
  const confirm = dialog.getByRole("button", { name: t("accountDeletionConfirm") });
  expect(send).toHaveProperty("disabled", true);
  fill(t("accountDeletionEmail", { email: me.user.email }), "someone@example.test");
  expect(send).toHaveProperty("disabled", true);
  fill(t("accountDeletionEmail", { email: me.user.email }), ` ${me.user.email.toUpperCase()} `);
  fireEvent.click(send);

  expect(await dialog.findByText(t("devCode", { code: "888888" }))).toBeTruthy();
  expect(dialog.getByRole("status").textContent).toBe(t("accountDeletionCodeSent", { email: me.user.email }));
  expect(writes).toEqual([{ path: "/api/me/deletion/code", method: "POST", body: { email: me.user.email.toUpperCase() } }]);
  expect(confirm).toHaveProperty("disabled", true);
  fill(t("verificationCode"), "12a3456");
  expect(dialog.getByLabelText(t("verificationCode"), { exact: true })).toHaveProperty("value", "123456");
  fireEvent.click(confirm);
  expect(await dialog.findByText(t("errorInvalidCode"))).toBeTruthy();
  expect(navigation.replace).not.toHaveBeenCalled();

  fill(t("verificationCode"), "888888");
  fireEvent.click(confirm);
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(paths.login()));
  expect(writes.at(-1)).toEqual({
    path: "/api/me/deletion", method: "POST",
    body: { email: me.user.email.toUpperCase(), code: "888888", workspace_ids_to_delete: [solo.id] },
  });
  expect(client.getQueryData(authKeys.me)).toBeUndefined();
});

test("a plan that changed before confirmation is shown again with the code kept", async () => {
  const shared = { id: "shared", name: "Shared Lab", slug: "shared-lab", role: "owner", member_count: 1 };
  let previews = 0;
  let confirmations = 0;
  const { writes, navigation } = mountSettings(<DeleteAccountCard />, (path, method) => {
    if (path === "/api/me") return confirmations > 1 ? failure("unauthorized", 401) : Response.json(wireMe);
    if (path === "/api/me/deletion/preflight" && method === "GET") {
      previews += 1;
      return Response.json(previews === 1 ? plan() : plan({ workspaces_to_delete: [solo, shared], workspaces_to_leave: [] }));
    }
    if (path === "/api/me/deletion/code" && method === "POST") return Response.json({ sent: true, expires_in: 600 });
    if (path === "/api/me/deletion" && method === "POST") {
      confirmations += 1;
      return confirmations === 1 ? failure("account_deletion_changed", 409) : Response.json({ deleted: true });
    }
    return failure("not_found", 404);
  });
  await screen.findByRole("button", { name: t("accountDeletionTitle") });
  const dialog = openDialog();
  await dialog.findByRole("list", { name: t("accountDeletionWorkspacesToDelete") });
  fill(t("accountDeletionEmail", { email: me.user.email }), me.user.email);
  fireEvent.click(dialog.getByRole("button", { name: t("sendCode") }));
  await dialog.findByLabelText(t("verificationCode"), { exact: true });
  fill(t("verificationCode"), "654321");
  fireEvent.click(dialog.getByRole("button", { name: t("accountDeletionConfirm") }));

  expect(await dialog.findByText(t("accountDeletionChanged"))).toBeTruthy();
  await waitFor(() => expect(within(dialog.getByRole("list", { name: t("accountDeletionWorkspacesToDelete") }))
    .getByText(shared.name)).toBeTruthy());
  expect(dialog.queryByRole("list", { name: t("accountDeletionWorkspacesToLeave") })).toBeNull();
  expect(dialog.getByLabelText(t("verificationCode"), { exact: true })).toHaveProperty("value", "654321");
  expect(navigation.replace).not.toHaveBeenCalled();

  fireEvent.click(dialog.getByRole("button", { name: t("accountDeletionConfirm") }));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(paths.login()));
  expect(writes.filter(write => write.path === "/api/me/deletion").map(write => write.body)).toEqual([
    { email: me.user.email, code: "654321", workspace_ids_to_delete: [solo.id] },
    { email: me.user.email, code: "654321", workspace_ids_to_delete: [solo.id, shared.id] },
  ]);
});
