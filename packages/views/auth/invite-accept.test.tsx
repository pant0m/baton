import { ApiError, paths, type PublicInvite } from "@baton/core";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { me, setup, workspace } from "../test-support";
import { InviteAcceptPage } from "./invite-accept-page";
import { LoginPage } from "./login-page";

const pendingInvite: PublicInvite = {
  id: "inv-1",
  workspaceId: workspace.id,
  workspaceName: workspace.name,
  workspaceSlug: workspace.slug,
  email: "",
  role: "admin",
  inviterName: "Alice",
  status: "pending",
  maxUses: null,
  useCount: 0,
  expiresAt: "2099-12-31T00:00:00Z",
};

test("unauthenticated visitor sees invite details and is sent to /login?next=/invite/token", async () => {
  const { navigation } = setup(<InviteAcceptPage token="bati_tok123" />, {
    api: {
      getPublicInvite: vi.fn().mockResolvedValue(pendingInvite),
      getMe: vi.fn().mockRejectedValue(new ApiError("unauthenticated", { status: 401, code: "unauthorized" })),
    },
  });

  expect(await screen.findByRole("heading", { name: t("inviteAcceptHeading", { workspace: workspace.name }) })).toBeTruthy();
  expect(screen.getByText(t("inviteInvitedBy", { inviter: "Alice" }))).toBeTruthy();
  expect(screen.getByText(t("roleAdmin"))).toBeTruthy();

  fireEvent.click(await screen.findByRole("button", { name: t("inviteLoginToJoin") }));
  expect(navigation.push).toHaveBeenCalledWith(
    `${paths.login()}?next=${encodeURIComponent(paths.inviteAccept("bati_tok123"))}`,
  );
});

test("authenticated user joins the workspace in one click and navigates to its issues board", async () => {
  const acceptInvite = vi.fn().mockResolvedValue(workspace);
  const { navigation } = setup(<InviteAcceptPage token="bati_tok123" />, {
    api: {
      getPublicInvite: vi.fn().mockResolvedValue(pendingInvite),
      getMe: vi.fn().mockResolvedValue({ ...me, workspaces: [] }),
      acceptInvite,
    },
  });

  fireEvent.click(await screen.findByRole("button", { name: t("inviteJoinWorkspace") }));
  await waitFor(() => expect(acceptInvite).toHaveBeenCalledWith("bati_tok123"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(paths.issues(workspace.slug)));
});

test("a current member opens the workspace without accepting the link", async () => {
  const acceptInvite = vi.fn();
  setup(<InviteAcceptPage token="bati_member" />, {
    api: { getPublicInvite: vi.fn().mockResolvedValue(pendingInvite), getMe: vi.fn().mockResolvedValue(me), acceptInvite },
  });
  const link = await screen.findByRole("link", { name: t("inviteOpenWorkspace") });
  expect(link.getAttribute("href")).toBe(paths.issues(workspace.slug));
  expect(screen.getByRole("heading", { name: t("inviteAlreadyMember", { workspace: workspace.name }) })).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("inviteJoinWorkspace") })).toBeNull();
  fireEvent.click(link);
  expect(acceptInvite).not.toHaveBeenCalled();
});

test("the invited guest can decline an email invitation and sees its terminal state", async () => {
  const invite = { ...pendingInvite, email: me.user.email.toUpperCase() };
  const getPublicInvite = vi.fn().mockResolvedValue(invite);
  const declineInvite = vi.fn().mockImplementation(async () => {
    getPublicInvite.mockResolvedValue({ ...invite, status: "declined" });
  });
  setup(<InviteAcceptPage token="bati_email" />, {
    api: { getPublicInvite, declineInvite, getMe: vi.fn().mockResolvedValue({ ...me, workspaces: [{ ...workspace, role: "guest" }] }) },
  });
  fireEvent.click(await screen.findByRole("button", { name: t("inviteDecline") }));
  expect(await screen.findByRole("heading", { name: t("inviteDeclinedTitle") })).toBeTruthy();
  expect(declineInvite).toHaveBeenCalledWith("bati_email");
});

test("email mismatch blocks acceptance and offers account switching", async () => {
  const logout = vi.fn().mockResolvedValue({ endSessionUrl: null });
  const { navigation } = setup(<InviteAcceptPage token="bati_tok123" />, {
    api: {
      getPublicInvite: vi.fn().mockResolvedValue({ ...pendingInvite, email: "other@example.test" }),
      getMe: vi.fn().mockResolvedValue(me),
      logout,
    },
  });

  expect(await screen.findByText(t("inviteEmailMismatch", {
    current: me.user.email, expected: "other@example.test",
  }))).toBeTruthy();
  expect(screen.getByRole("heading", { name: t("inviteAlreadyMember", { workspace: workspace.name }) })).toBeTruthy();
  expect(screen.getByRole("link", { name: t("inviteOpenWorkspace") }).getAttribute("href")).toBe(paths.issues(workspace.slug));
  expect(screen.queryByRole("button", { name: t("inviteDecline") })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("inviteSwitchAccount") }));
  await waitFor(() => expect(logout).toHaveBeenCalledOnce());
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(
    `${paths.login()}?next=${encodeURIComponent(paths.inviteAccept("bati_tok123"))}&email=${encodeURIComponent("other@example.test")}`,
  ));
});

test("switching away from an account the identity provider signed in also signs out of the provider", async () => {
  const endSessionUrl = "https://sso.example.com/logout?id_token_hint=x";
  const { navigation } = setup(<InviteAcceptPage token="bati_tok123" />, {
    api: {
      getPublicInvite: vi.fn().mockResolvedValue({ ...pendingInvite, email: "other@example.test" }),
      getMe: vi.fn().mockResolvedValue(me),
      logout: vi.fn().mockResolvedValue({ endSessionUrl }),
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: t("inviteSwitchAccount") }));
  // The provider hands `state` back to the sign-in page, which returns to this invitation.
  await waitFor(() => expect(navigation.redirectExternal).toHaveBeenCalledWith(`${endSessionUrl}&state=%2Finvite%2Fbati_tok123`));
  expect(navigation.push).not.toHaveBeenCalled();
});

test("the sign-in page returns to the invitation the provider's sign-out came from", async () => {
  setup(<LoginPage />, {
    navigation: { search: "?state=%2Finvite%2Fbati_tok123" },
    api: {
      getAuthProviders: vi.fn().mockResolvedValue({ emailCode: false, providers: [{ id: "oidc", name: "Company SSO" }] }),
    },
  });
  const signIn = await screen.findByRole("link", { name: t("loginWithSso", { name: "Company SSO" }) });
  expect(signIn.getAttribute("href")).toBe("/api/auth/oauth/oidc/start?next=%2Finvite%2Fbati_tok123");
});

test("LoginPage prefills the email field when ?email= is present in the URL", () => {
  setup(<LoginPage />, {
    navigation: { search: "?next=%2Finvite%2Fbati_tok123&email=invitee%40example.test" },
  });
  expect(screen.getByLabelText<HTMLInputElement>(t("email")).value).toBe("invitee@example.test");
});

test.each([
  ["expired", "inviteExpiredTitle"],
  ["revoked", "inviteRevokedTitle"],
  ["accepted", "inviteAcceptedTitle"],
] as const)("non-pending %s invite shows dedicated status screen", async (status, titleKey) => {
  setup(<InviteAcceptPage token="bati_old" />, {
    api: {
      getPublicInvite: vi.fn().mockResolvedValue({ ...pendingInvite, status }),
      getMe: vi.fn().mockRejectedValue(new ApiError("unauthenticated", { status: 401, code: "unauthorized" })),
    },
  });
  expect(await screen.findByRole("heading", { name: t(titleKey) })).toBeTruthy();
});
