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
      cancelled_runs: 3, private_views: 1, shared_views: 2, private_quick_actions: 4, app_connections: 2, autopilots: 2, workflows: 0, pending_reviews: 1, squads: 0, private_agents: 0, runtimes: 0, workspace_agents: 0,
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
  expect(within(dialog).getByText(t("inviteLinkShownOnce"))).toBeTruthy();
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
    ["departureDeleteQuickActions", 4], ["departureDeleteAppConnections", 2]] as const) {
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

const shareableInvite = {
  id: "share", workspace_id: workspace.id, email: "", role: "guest", project_ids: ["project"],
  token_prefix: "bati_share", invited_by: "alice", max_uses: 10, use_count: 5, expires_at: futureExpiry, created_at: now,
};

test("resolved invitations disclose read-only outcomes and dates even when there are no pending rows", async () => {
  const invites = [
    { ...shareableInvite, id: "declined", email: "declined@example.test", declined_at: now },
    { ...shareableInvite, id: "full", accepted_at: now, use_count: 10 },
    { ...shareableInvite, id: "accepted", email: "accepted@example.test", accepted_at: now, use_count: 1 },
    { ...shareableInvite, id: "revoked", revoked_at: now },
    { ...shareableInvite, id: "expired", expires_at: "2001-01-01T00:00:00Z" },
  ];
  mountSettings(<MembersSettingsPage />, path => path === "/api/workspace/invites" ? Response.json({ invites }) : Response.json({ members: [] }));
  const summary = await screen.findByText("已处理的邀请（5）");
  const details = summary.closest("details")!;
  expect(details.open).toBe(false);
  fireEvent.click(summary);
  for (const status of ["已拒绝", "名额已满", "已接受", "已撤销", "已过期"]) {
    expect(within(details).getByText(status)).toBeTruthy();
  }
  expect(within(details).getByText("10 / 10")).toBeTruthy();
  expect(within(details).getAllByRole("time")).toHaveLength(5);
  expect(within(details).queryByRole("button")).toBeNull();
});

test.each([[10, 5, 4], [null, 2, 0]] as const)("replacing an invite with limit %s requires confirmation and preserves unused guest access", async (maxUses, used, remaining) => {
  const old = { ...shareableInvite, max_uses: maxUses, use_count: used };
  const fresh = { ...old, id: "replacement", max_uses: maxUses === null ? null : remaining, use_count: 0 };
  let revoked = false;
  let created = false;
  const { writes } = mountSettings(<MembersSettingsPage />, (path, method) => {
    if (path === "/api/workspace/invites" && method === "GET") {
      return Response.json({ invites: [...(created ? [fresh] : []), { ...old, use_count: revoked ? used + 1 : used, revoked_at: revoked ? now : null }] });
    }
    if (path === "/api/workspace/invites/share" && method === "DELETE") {
      revoked = true;
      return new Response(null, { status: 204 });
    }
    if (path === "/api/workspace/invites" && method === "POST") {
      created = true;
      return Response.json({ invite: fresh, invite_url: "https://baton.test/invite/new" });
    }
    return Response.json({ members: [] });
  });
  fireEvent.click(await screen.findByRole("button", { name: "重新生成链接" }));
  const confirm = within(await screen.findByRole("dialog", { name: "重新生成链接" }));
  expect(confirm.getByText(/bati_share/u)).toBeTruthy();
  expect(confirm.getByText(new RegExp(used + " / " + (maxUses ?? "∞"), "u"))).toBeTruthy();
  expect(writes).toEqual([]);
  fireEvent.click(confirm.getByRole("button", { name: t("cancel") }));
  expect(writes).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: "重新生成链接" }));
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "重新生成链接" }));
  expect(await screen.findByRole("button", { name: t("inviteCopyLink") })).toBeTruthy();
  expect(writes).toEqual([
    { path: "/api/workspace/invites/share", method: "DELETE", body: undefined },
    { path: "/api/workspace/invites", method: "POST", body: { email: "", role: "guest", project_ids: ["project"], max_uses: remaining } },
  ]);
});

test("retrying a replacement after a creation error uses the revoked link's remaining quota", async () => {
  let revoked = false;
  let attempts = 0;
  const { writes } = mountSettings(<MembersSettingsPage />, (path, method) => {
    if (path === "/api/workspace/invites" && method === "GET") {
      return Response.json({ invites: [{ ...shareableInvite, revoked_at: revoked ? now : null }] });
    }
    if (path === "/api/workspace/invites/share" && method === "DELETE") {
      revoked = true;
      return new Response(null, { status: 204 });
    }
    if (path === "/api/workspace/invites" && method === "POST" && ++attempts === 2) {
      return Response.json({ invite: { ...shareableInvite, id: "replacement" }, invite_url: "https://baton.test/invite/new" });
    }
    if (path === "/api/members") return Response.json({ members: [] });
    return failure("internal", 500);
  });
  fireEvent.click(await screen.findByRole("button", { name: t("inviteReplaceLink") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("inviteReplaceLink") }));
  fireEvent.click(dialog.getByRole("button", { name: t("inviteReplaceLink") }));
  expect(await dialog.findByRole("alert")).toBeTruthy();
  expect(dialog.getByText(t("inviteReplaceRevoked", { prefix: shareableInvite.token_prefix }))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("inviteReplaceLink") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.map(write => write.method)).toEqual(["DELETE", "POST", "POST"]);
  expect(writes[2]?.body).toMatchObject({ max_uses: 5, project_ids: ["project"], role: "guest" });
});

test("an administrator signs a member out everywhere after confirming, and sees why a refusal happened", async () => {
  let refuse = true;
  const { writes } = mountSettings(<MembersSettingsPage />, (path, method) => {
    if (path === "/api/members" && method === "GET") {
      return Response.json({
        members: [
          { user_id: "owner-1", name: "Olivia", email: "owner@example.test", role: "owner", created_at: now },
          { user_id: "alice", name: "Alice", email: "alice@example.test", role: "admin", created_at: now },
          { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member", created_at: now },
        ],
      });
    }
    if (path === "/api/workspace/invites") return Response.json({ invites: [] });
    if (path === "/api/members/bob/sign-out" && method === "POST") {
      if (refuse) {
        refuse = false;
        return failure("member_in_unmanaged_workspace", 403);
      }
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  }, "admin");

  expect(await screen.findByText("Bob")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("memberSignOutNamed", { name: "Olivia" }) })).toBeNull();
  expect(screen.queryByRole("button", { name: t("memberSignOutNamed", { name: "Alice" }) })).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: t("memberSignOutNamed", { name: "Bob" }) }));
  const dialog = await screen.findByRole("dialog", { name: t("memberConfirmSignOut") });
  expect(within(dialog).getByText(t("memberSignOutWarning", { name: "Bob" }))).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: t("memberSignOut") }));
  expect(await within(dialog).findByText(t("errorMemberInUnmanagedWorkspace"))).toBeTruthy();

  fireEvent.click(within(dialog).getByRole("button", { name: t("memberSignOut") }));
  expect(await screen.findByText(t("memberSignOutDone", { name: "Bob" }))).toBeTruthy();
  expect(screen.queryByRole("dialog", { name: t("memberConfirmSignOut") })).toBeNull();
  expect(writes.filter(write => write.path === "/api/members/bob/sign-out")).toHaveLength(2);
});
