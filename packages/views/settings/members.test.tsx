import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { TeamMembersPage } from "../team/team-members-page";
import { failure, mountSettings } from "./settings-test-support";
import { MembersSettingsPage } from "./members-settings-page";
import { me, workspace } from "../test-support";

const now = "2026-11-28T00:00:00Z";
const futureExpiry = "2099-12-31T00:00:00Z";

test("owners manage member roles, remove members, create invites with copyable link, and revoke invites", async () => {
  const members = [
    { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner", created_at: now },
    { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member", created_at: now },
  ];
  let invites = [
    {
      id: "inv-existing",
      workspace_id: workspace.id,
      email: "carol@example.test",
      role: "member",
      token_prefix: "bati_exist01",
      invited_by: "alice",
      inviter_name: "Alice",
      expires_at: futureExpiry,
      accepted_by: null,
      accepted_at: null,
      revoked_at: null,
      created_at: now,
    },
  ];

  const { writes } = mountSettings(<MembersSettingsPage />, (path, method, body) => {
    if (path === "/api/members/bob/departure-impact") return Response.json({
      cancelled_runs: 3, private_views: 1, shared_views: 2, private_quick_actions: 4, autopilots: 2, workflows: 0, pending_reviews: 1, squads: 0, private_agents: 0, runtimes: 0, workspace_agents: 0,
    });
    if (path === "/api/members" && method === "GET") {
      return Response.json({ members });
    }
    if (path === "/api/members/bob" && method === "PATCH") {
      const next = (body as { role: string }).role;
      members[1] = { ...members[1]!, role: next };
      return Response.json({ member: members[1] });
    }
    if (path === "/api/members/bob" && method === "DELETE") {
      members.splice(1, 1);
      return new Response(null, { status: 204 });
    }
    if (path === "/api/workspace/invites" && method === "GET") {
      return Response.json({ invites });
    }
    if (path === "/api/workspace/invites" && method === "POST") {
      const input = body as { email: string; role: string };
      const created = {
        id: "inv-new",
        workspace_id: workspace.id,
        email: input.email,
        role: input.role,
        token_prefix: "bati_new0001",
        invited_by: "alice",
        inviter_name: "Alice",
        expires_at: futureExpiry,
        accepted_by: null,
        accepted_at: null,
        revoked_at: null,
        created_at: now,
      };
      invites = [created, ...invites];
      return Response.json({
        invite: created,
        invite_url: "https://baton.test/invite/bati_new0001secret",
        email_sent: false,
      }, { status: 201 });
    }
    if (path === "/api/workspace/invites/inv-existing" && method === "DELETE") {
      invites = invites.filter(item => item.id !== "inv-existing");
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  }, "owner");

  expect(await screen.findByText("Bob")).toBeTruthy();
  // Sole owner cannot change own role or be removed.
  expect(screen.queryByLabelText(t("memberChangeRole", { name: "Alice" }))).toBeNull();
  expect(screen.queryByRole("button", { name: t("memberRemoveNamed", { name: "Alice" }) })).toBeNull();

  // Promote Bob to admin.
  fireEvent.change(screen.getByLabelText(t("memberChangeRole", { name: "Bob" })), { target: { value: "admin" } });
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/members/bob", method: "PATCH", body: { role: "admin" },
  }));

  // Create generic invite link.
  fireEvent.click(screen.getByRole("button", { name: t("membersInviteAction") }));
  const dialog = await screen.findByRole("dialog", { name: t("inviteDialogTitle") });
  fireEvent.change(within(dialog).getByLabelText(t("inviteRoleLabel")), { target: { value: "admin" } });
  fireEvent.click(within(dialog).getByRole("button", { name: t("inviteCreateSubmit") }));

  expect(await within(dialog).findByText("https://baton.test/invite/bati_new0001secret")).toBeTruthy();
  expect(within(dialog).getByText(t("inviteLinkOnlyNotice"))).toBeTruthy();
  expect(within(dialog).getByRole("button", { name: t("inviteCopyLink") })).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: t("close") }));

  // Newly created generic invite appears in pending invites with copy button.
  expect(await screen.findByText(t("inviteGenericLink"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("inviteCopyLink") })).toBeTruthy();

  // Revoke existing invite.
  fireEvent.click(screen.getByRole("button", { name: t("inviteRevokeNamed", { target: "carol@example.test" }) }));
  const confirmRevoke = await screen.findByRole("dialog", { name: t("inviteConfirmRevoke") });
  fireEvent.click(within(confirmRevoke).getByRole("button", { name: t("inviteConfirmRevoke") }));
  await waitFor(() => expect(screen.queryByText("carol@example.test")).toBeNull());

  // Remove Bob with confirmation dialog.
  fireEvent.click(screen.getByRole("button", { name: t("memberRemoveNamed", { name: "Bob" }) }));
  const confirmRemove = await screen.findByRole("dialog", { name: t("memberConfirmRemove") });
  expect(await within(confirmRemove).findByText(t("departurePauseAutopilots", { count: 2 }))).toBeTruthy();
  expect(within(confirmRemove).getByText(t("departureTransferReviews", { count: 1 }))).toBeTruthy();
  for (const [key, count] of [["departureCancelRuns", 3], ["departureDeleteViews", 1], ["departureKeepSharedViews", 2],
    ["departureDeleteQuickActions", 4]] as const) {
    expect(within(confirmRemove).getByText(t(key, { count }))).toBeTruthy();
  }
  expect(within(confirmRemove).queryByText(t("departureArchiveAgents", { count: 0 }))).toBeNull();
  fireEvent.click(within(confirmRemove).getByRole("button", { name: t("memberConfirmRemove") }));
  await waitFor(() => expect(screen.queryByText("Bob")).toBeNull());
});

test.each([
  ["settings", MembersSettingsPage],
  ["team", TeamMembersPage],
] as const)("leaving the workspace from %s redirects after the membership refresh unmounts the page", async (_, MembersPage) => {
  let left = false;
  let finishRemoval!: () => void;
  const confirmed = new Promise<void>(resolve => { finishRemoval = resolve; });
  const { writes, navigation } = mountSettings(<MembersPage />, async (path, method) => {
    if (path === "/api/me" && left) return Response.json({ user: me.user, workspaces: [] });
    if (path === "/api/members/alice/departure-impact") return Response.json({
      autopilots: 0, workflows: 0, pending_reviews: 0, squads: 1, private_agents: 0, runtimes: 0, workspace_agents: 0,
    });
    if (path === "/api/members" && method === "GET") {
      return Response.json({
        members: [
          { user_id: "owner-1", name: "Owner", email: "owner@example.test", role: "owner", created_at: now },
          { user_id: "alice", name: "Alice", email: "alice@example.test", role: "member", created_at: now },
        ],
      });
    }
    if (path === "/api/members/alice" && method === "DELETE") {
      await confirmed;
      left = true;
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  }, "member");

  expect(await screen.findByText(t("membersReadOnly"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("membersInviteAction") })).toBeNull();
  expect(screen.queryByText(t("membersPendingInvitesTitle"))).toBeNull();

  // Regular member sees "退出工作区" on their own row, not on other rows.
  const leaveButton = await screen.findByRole("button", { name: t("memberLeaveWorkspace") });
  fireEvent.click(leaveButton);
  const confirm = await screen.findByRole("dialog", { name: t("memberConfirmLeaveWorkspace") });
  expect(await within(confirm).findByText(t("departureLeaveSquads", { count: 1 }))).toBeTruthy();
  fireEvent.click(within(confirm).getByRole("button", { name: t("memberConfirmLeaveWorkspace") }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/members/alice", method: "DELETE", body: undefined }]));
  expect(navigation.replace).not.toHaveBeenCalled();
  finishRemoval();
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/onboarding"));
  expect(screen.queryByRole("dialog", { name: t("memberConfirmLeaveWorkspace") })).toBeNull();
});
