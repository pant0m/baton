import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { workspace } from "../test-support";
import { MembersSettingsPage } from "./members-settings-page";
import { failure, mountSettings } from "./settings-test-support";

const now = "2026-12-01T00:00:00Z";
const project = (id: string, name: string) => ({
  id, workspace_id: workspace.id, name, icon: "", status: "planned", priority: "none", visibility: "workspace",
  lead: null, start_date: null, target_date: null, workflow_id: "wf", creator: { type: "member", id: "alice" },
  created_at: now, updated_at: now, progress: { done: 0, total: 0, cancelled: 0, percent: 0 }, member_count: 0,
});

test("owners see a guest's projects, change them, and promote the guest", async () => {
  const members = [
    { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner", created_at: now },
    { user_id: "gia", name: "Gia", email: "gia@example.test", role: "guest", created_at: now, project_count: 1 },
  ];
  let granted = ["portal"];
  const { writes } = mountSettings(<MembersSettingsPage />, (path, method, body) => {
    if (path === "/api/members" && method === "GET") return Response.json({ members });
    if (path === "/api/workspace/invites") return Response.json({ invites: [] });
    if (path === "/api/projects") return Response.json({ projects: [project("portal", "Client portal"), project("roadmap", "Roadmap")] });
    if (path === "/api/members/gia/projects" && method === "GET") return Response.json({ project_ids: granted });
    if (path === "/api/members/gia/projects" && method === "PUT") {
      granted = (body as { project_ids: string[] }).project_ids;
      members[1] = { ...members[1]!, project_count: granted.length };
      return Response.json({ project_ids: granted });
    }
    if (path === "/api/members/gia" && method === "PATCH") {
      members[1] = { ...members[1]!, role: (body as { role: string }).role, project_count: undefined as never };
      return Response.json({ member: members[1] });
    }
    return failure("not_found", 404);
  });

  expect(await screen.findByText(t("memberGuestProjectCount", { count: 1 }))).toBeTruthy();
  const roleSelect = screen.getByRole("combobox", { name: t("memberChangeRole", { name: "Gia" }) });
  expect(within(roleSelect).getAllByRole("option").map(option => option.textContent))
    .toEqual([t("roleGuest"), t("roleOwner"), t("roleAdmin"), t("roleMember")]);

  fireEvent.click(screen.getByRole("button", { name: t("memberEditGuestProjectsNamed", { name: "Gia" }) }));
  const dialog = await screen.findByRole("dialog", { name: t("guestProjectsDialogTitle", { name: "Gia" }) });
  const portal = await within(dialog).findByRole("checkbox", { name: "Client portal" });
  expect((portal as HTMLInputElement).checked).toBe(true);
  fireEvent.click(within(dialog).getByRole("checkbox", { name: "Roadmap" }));
  fireEvent.click(within(dialog).getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toContainEqual({ path: "/api/members/gia/projects", method: "PUT", body: { project_ids: ["portal", "roadmap"] } }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText(t("memberGuestProjectCount", { count: 2 }))).toBeTruthy();

  fireEvent.change(screen.getByRole("combobox", { name: t("memberChangeRole", { name: "Gia" }) }), { target: { value: "member" } });
  await waitFor(() => expect(writes).toContainEqual({ path: "/api/members/gia", method: "PATCH", body: { role: "member" } }));
});

test("a guest invite needs at least one project and sends the chosen ones", async () => {
  const { writes } = mountSettings(<MembersSettingsPage />, (path, method, body) => {
    if (path === "/api/members") return Response.json({ members: [] });
    if (path === "/api/workspace/invites" && method === "GET") return Response.json({ invites: [] });
    if (path === "/api/projects") return Response.json({ projects: [project("portal", "Client portal")] });
    if (path === "/api/workspace/invites" && method === "POST") {
      const input = body as { role: string; project_ids?: string[] };
      return Response.json({
        invite: {
          id: "inv", workspace_id: workspace.id, email: "", role: input.role, token_prefix: "bati_guest01", invited_by: "alice",
          expires_at: now, created_at: now, project_ids: input.project_ids ?? [],
        },
        invite_url: "https://baton.test/invite/bati_guest01secret",
      }, { status: 201 });
    }
    return failure("not_found", 404);
  });

  fireEvent.click(await screen.findByRole("button", { name: t("membersInviteAction") }));
  const dialog = await screen.findByRole("dialog", { name: t("inviteDialogTitle") });
  fireEvent.change(within(dialog).getByLabelText(t("inviteRoleLabel")), { target: { value: "guest" } });
  expect(await within(dialog).findByText(t("guestInviteHint"))).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: t("inviteCreateSubmit") }));
  expect(await within(dialog).findByText(t("guestProjectsRequired"))).toBeTruthy();
  expect(writes).toEqual([]);

  fireEvent.click(within(dialog).getByRole("checkbox", { name: "Client portal" }));
  fireEvent.click(within(dialog).getByRole("button", { name: t("inviteCreateSubmit") }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/workspace/invites", method: "POST", body: { email: "", role: "guest", project_ids: ["portal"] },
  }]));
  expect(await screen.findByText("https://baton.test/invite/bati_guest01secret")).toBeTruthy();
});
