import { ApiError, WorkflowSchema, type ApiClient, type Me, type Member, type Project, type PublicInvite, type WorkspaceInvite } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { InviteAcceptPage } from "./auth/invite-accept-page";
import { t } from "./i18n";
import { WorkspaceGuard } from "./platform/workspace-guard";
import { ProjectPage } from "./projects/project-page";
import { ProjectsPage } from "./projects/projects-page";
import { MembersSettingsPage } from "./settings/members-settings-page";
import { TeamMembersPage } from "./team/team-members-page";
import { SecuritySettingsPage } from "./settings/security-settings-page";
import { settingsViewOf } from "./settings/settings-dialog";
import { SETTINGS_SECTIONS } from "./settings/settings-sections";
import { step, workflow } from "./settings/settings-test-support";
import { AuthGuard } from "./shared/auth-guard";
import { me, setup, workspace } from "./test-support";

const now = "2026-12-01T12:00:00Z";
const futureExpiry = "2099-12-31T00:00:00Z";

function mountWithRole(
  children: ReactNode,
  role: "owner" | "admin" | "member",
  apiOverrides: Record<string, unknown>,
) {
  const cachedMe: Me = {
    ...me,
    workspaces: [{ ...workspace, role }],
  };
  return setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe,
      api: apiOverrides as unknown as Partial<ApiClient>,
    },
  );
}

test("SecuritySettingsPage enforces role boundaries and executes live Owner DEK rotation with confirmation", async () => {
  const securitySection = SETTINGS_SECTIONS.find(item => item.key === "security");
  expect(securitySection?.href(workspace.slug)).toBe(`/${workspace.slug}/settings/security`);
  expect(settingsViewOf(workspace.slug, `/${workspace.slug}/settings/security`)).toEqual({ section: "security" });

  // 1. Regular member sees read-only encryption/redaction explanation without hitting admin endpoint.
  const memberGetStatus = vi.fn();
  const memberMount = mountWithRole(<SecuritySettingsPage />, "member", {
    getEncryptionStatus: memberGetStatus,
  });
  expect(await screen.findByText(t("securityMemberReadOnlyCallout"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("securityRotateDekAction") })).toBeNull();
  expect(memberGetStatus).not.toHaveBeenCalled();
  memberMount.unmount();

  // 2. Admin sees live DEK status card & redaction badge, with Rotate DEK disabled + Owner-only hint.
  const adminGetStatus = vi.fn().mockResolvedValue({
    activeKeyVersion: 2,
    activeKeyCreatedAt: now,
    lastRotatedAt: now,
    retiredKeyCount: 1,
    encryptedSecretCount: 14,
  });
  const adminMount = mountWithRole(<SecuritySettingsPage />, "admin", {
    getEncryptionStatus: adminGetStatus,
  });
  expect(await screen.findByText(t("securityDekVersionValue", { version: 2 }))).toBeTruthy();
  expect(screen.getByText("14")).toBeTruthy();
  expect(screen.getByText("1")).toBeTruthy();
  expect(screen.getByText(t("securityLogRedactionActive"))).toBeTruthy();
  expect(screen.getByText(t("securityRotateOwnerOnlyHint"))).toBeTruthy();
  const adminRotateBtn = screen.getByRole("button", { name: t("securityRotateDekAction") });
  expect((adminRotateBtn as HTMLButtonElement).disabled).toBe(true);
  adminMount.unmount();

  // 3. Owner views status, opens confirmation dialog, rotates DEK online, and sees updated v3 + banner.
  let currentStatus = {
    activeKeyVersion: 2,
    activeKeyCreatedAt: now,
    lastRotatedAt: null as string | null,
    retiredKeyCount: 1,
    encryptedSecretCount: 9,
  };
  const ownerGetStatus = vi.fn().mockImplementation(async () => currentStatus);
  const rotateWorkspaceDek = vi.fn().mockImplementation(async () => {
    currentStatus = {
      activeKeyVersion: 3,
      activeKeyCreatedAt: now,
      lastRotatedAt: now,
      retiredKeyCount: 2,
      encryptedSecretCount: 9,
    };
    return { activeKeyVersion: 3, reencryptedCount: 9 };
  });

  mountWithRole(<SecuritySettingsPage />, "owner", {
    getEncryptionStatus: ownerGetStatus,
    rotateWorkspaceDek,
  });

  expect(await screen.findByText(t("securityDekVersionValue", { version: 2 }))).toBeTruthy();
  expect(screen.getByText(t("securityNeverRotated"))).toBeTruthy();
  expect(ownerGetStatus).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: workspace.id }));

  const ownerRotateBtn = screen.getByRole("button", { name: t("securityRotateDekAction") });
  expect((ownerRotateBtn as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(ownerRotateBtn);

  const dialog = await screen.findByRole("dialog", { name: t("securityRotateConfirmTitle") });
  expect(within(dialog).getByText(t("securityRotateConfirmBody"))).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: t("securityRotateConfirmSubmit") }));

  await waitFor(() => expect(rotateWorkspaceDek).toHaveBeenCalledWith({ workspaceId: workspace.id }));
  expect(await screen.findByText(t("securityRotateSuccessBanner", { version: 3, count: 9 }))).toBeTruthy();
  expect(await screen.findByText(t("securityDekVersionValue", { version: 3 }))).toBeTruthy();
});

test("ProjectsPage, ProjectForm, ProjectPage, and ProjectMembersDialog manage private project visibility and explicit members", async () => {
  const workspaceMembers: Member[] = [
    { userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner", createdAt: now },
    { userId: "bob", name: "Bob", email: "bob@example.test", avatar: "", role: "member", createdAt: now },
    { userId: "carol", name: "Carol", email: "carol@example.test", avatar: "", role: "member", createdAt: now },
  ];

  const baseProject: Project & { visibility?: "workspace" | "private"; memberCount?: number } = {
    id: "proj-priv",
    name: "Secret Vault",
    icon: "S",
    description: "Confidential roadmap",
    status: "in_progress",
    priority: "high",
    lead: { type: "member", id: "alice" },
    creator: { type: "member", id: "alice" },
    startDate: null,
    targetDate: null,
    workflowId: "wf-default",
    folderId: null,
    createdAt: now,
    updatedAt: now,
    archivedAt: null,
    archivedBy: null,
    progress: { done: 1, total: 4, cancelled: 0, percent: 25 },
    visibility: "private",
    memberCount: 1,
  };

  const publicProject: Project & { visibility?: "workspace" | "private" } = {
    ...baseProject,
    id: "proj-pub",
    name: "Open Atlas",
    icon: "O",
    visibility: "workspace",
  };

  const createProject = vi.fn().mockImplementation(async input => ({
    ...baseProject,
    id: "proj-created",
    name: input.name,
    visibility: input.visibility ?? "workspace",
  }));
  const defaultWorkflow = WorkflowSchema.parse({
    ...workflow([step("todo", 0), step("done", 1)], true), id: baseProject.workflowId,
  });

  const listMount = mountWithRole(<ProjectsPage />, "owner", {
    listProjects: vi.fn().mockResolvedValue({ projects: [baseProject, publicProject], truncated: false }),
    listMembers: vi.fn().mockResolvedValue({ members: workspaceMembers, truncated: false }),
    listWorkflows: vi.fn().mockResolvedValue({ workflows: [defaultWorkflow] }),
    createProject,
  });

  await screen.findByRole("link", { name: "Secret Vault" });
  const secretRow = screen.getByRole("row", { name: /Secret Vault/ });
  const openRow = screen.getByRole("row", { name: /Open Atlas/ });
  expect(within(secretRow).getByText(t("projectVisibilityPrivateBadge"))).toBeTruthy();
  expect(within(openRow).queryByText(t("projectVisibilityPrivateBadge"))).toBeNull();

  // Create a new private project via ProjectForm visibility chip.
  fireEvent.click(screen.getByRole("button", { name: t("projectCreate") }));
  const createDialog = await screen.findByRole("dialog", { name: t("projectCreate") });
  fireEvent.change(within(createDialog).getByLabelText(t("projectCreateTitle")), { target: { value: "Stealth Core" } });
  fireEvent.click(within(createDialog).getByRole("button", { name: t("projectVisibilityLabel") }));
  fireEvent.click(within(within(createDialog).getByRole("menu", { name: t("projectVisibilityLabel") }))
    .getByRole("menuitemradio", { name: t("projectVisibilityPrivateOption") }));
  fireEvent.click(within(createDialog).getByRole("button", { name: t("projectCreateSubmit") }));

  await waitFor(() => expect(createProject).toHaveBeenCalledWith(expect.objectContaining({
    name: "Stealth Core",
    visibility: "private",
  })));
  listMount.unmount();

  // ProjectPage header badge + ProjectMembersDialog add/remove members & visibility toggle.
  let currentProject = { ...baseProject };
  let explicitMembers: Array<{
    projectId: string;
    userId: string;
    role: "lead" | "member";
    name: string;
    email: string;
    avatar: string;
    addedBy: string;
    createdAt: string;
  }> = [
    {
      projectId: currentProject.id,
      userId: "alice",
      role: "lead",
      name: "Alice",
      email: "alice@example.test",
      avatar: "",
      addedBy: "alice",
      createdAt: now,
    },
  ];

  const getProject = vi.fn().mockImplementation(async () => currentProject);
  const updateProject = vi.fn().mockImplementation(async (_id: string, input: { visibility?: "workspace" | "private" }) => {
    currentProject = { ...currentProject, ...input };
    return currentProject;
  });
  const listProjectMembers = vi.fn().mockImplementation(async () => ({ members: explicitMembers }));
  const addProjectMember = vi.fn().mockImplementation(async (_id: string, input: { userId: string; role: "lead" | "member" }) => {
    const found = workspaceMembers.find(item => item.userId === input.userId)!;
    const added = {
      projectId: currentProject.id,
      userId: found.userId,
      role: input.role,
      name: found.name,
      email: found.email,
      avatar: found.avatar,
      addedBy: "alice",
      createdAt: now,
    };
    explicitMembers = [...explicitMembers, added];
    return { member: added };
  });
  const removeProjectMember = vi.fn().mockImplementation(async (_id: string, userId: string) => {
    explicitMembers = explicitMembers.filter(item => item.userId !== userId);
  });

  mountWithRole(<ProjectPage id={currentProject.id} />, "owner", {
    getProject,
    updateProject,
    listMembers: vi.fn().mockResolvedValue({ members: workspaceMembers, truncated: false }),
    listWorkflows: vi.fn().mockResolvedValue({ workflows: [] }),
    listProjectResources: vi.fn().mockResolvedValue({ resources: [], truncated: false }),
    listProjectMembers,
    addProjectMember,
    removeProjectMember,
  });

  expect(await screen.findByRole("heading", { name: "Secret Vault" })).toBeTruthy();
  expect(screen.getByText(t("projectVisibilityPrivateBadge"))).toBeTruthy();

  await waitFor(() => expect((screen.getByRole("button", { name: t("projectManageAccess") }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: t("projectManageAccess") }));

  const membersDialog = await screen.findByRole("dialog", { name: t("projectManageAccess") });
  expect(await within(membersDialog).findByText("alice@example.test")).toBeTruthy();
  const leadRemove = within(membersDialog).getByRole("button", { name: t("projectMemberRemoveNamed", { name: "Alice" }) });
  expect(leadRemove).toHaveProperty("disabled", true);
  expect(within(membersDialog).getByText(t("projectLeadRemovalHint"))).toBeTruthy();
  expect(listProjectMembers).toHaveBeenCalledWith(currentProject.id, expect.objectContaining({ workspaceId: workspace.id }));

  // Add Bob as project lead.
  fireEvent.change(within(membersDialog).getByLabelText(t("projectMemberSelectLabel")), { target: { value: "bob" } });
  fireEvent.change(within(membersDialog).getByLabelText(t("projectMemberRoleLabel")), { target: { value: "lead" } });
  fireEvent.click(within(membersDialog).getByRole("button", { name: t("projectMemberAddAction") }));

  await waitFor(() => expect(addProjectMember).toHaveBeenCalledWith(
    currentProject.id,
    { userId: "bob", role: "lead" },
    { workspaceId: workspace.id },
  ));
  expect(await within(membersDialog).findByText("bob@example.test")).toBeTruthy();

  // Remove Bob from explicit project members.
  fireEvent.click(within(membersDialog).getByRole("button", { name: t("projectMemberRemoveNamed", { name: "Bob" }) }));
  await waitFor(() => expect(removeProjectMember).toHaveBeenCalledWith(
    currentProject.id,
    "bob",
    { workspaceId: workspace.id },
  ));
  await waitFor(() => expect(within(membersDialog).queryByText("bob@example.test")).toBeNull());

  // Toggle visibility from Private -> Workspace-wide right inside the dialog.
  fireEvent.click(within(membersDialog).getByRole("button", { name: t("projectVisibilityWorkspaceOption") }));
  await waitFor(() => expect(updateProject).toHaveBeenCalledWith(currentProject.id, { visibility: "workspace" }));
});

test("MembersSettingsPage and InviteAcceptPage support shareable maxUses links and live usage counters", async () => {
  type ExtendedInvite = WorkspaceInvite & { maxUses?: number | null; useCount?: number };
  let invites: ExtendedInvite[] = [
    {
      id: "inv-multi-active",
      workspaceId: workspace.id,
      email: "",
      role: "member",
      tokenPrefix: "bati_multi01",
      invitedBy: "alice",
      inviterName: "Alice",
      expiresAt: futureExpiry,
      acceptedBy: null,
      acceptedAt: null,
      revokedAt: null,
      declinedAt: null,
      createdAt: now,
      projectIds: [],
      maxUses: 5,
      useCount: 2,
    },
    {
      id: "inv-exhausted",
      workspaceId: workspace.id,
      email: "",
      role: "member",
      tokenPrefix: "bati_full001",
      invitedBy: "alice",
      inviterName: "Alice",
      expiresAt: futureExpiry,
      acceptedBy: null,
      acceptedAt: null,
      revokedAt: null,
      declinedAt: null,
      createdAt: now,
      projectIds: [],
      maxUses: 5,
      useCount: 5,
    },
  ];

  const createWorkspaceInvite = vi.fn().mockImplementation(async (input: {
    email?: string;
    role: "member" | "admin";
    maxUses?: number;
    expiresInDays?: number;
  }) => {
    const created: ExtendedInvite = {
      id: `inv-${invites.length + 1}`,
      workspaceId: workspace.id,
      email: input.email ?? "",
      role: input.role,
      tokenPrefix: "bati_share25",
      invitedBy: "alice",
      inviterName: "Alice",
      expiresAt: futureExpiry,
      acceptedBy: null,
      acceptedAt: null,
      revokedAt: null,
      declinedAt: null,
      createdAt: now,
      projectIds: [],
      maxUses: input.maxUses === 0 ? null : input.maxUses ?? null,
      useCount: 0,
    };
    invites = [created, ...invites];
    return {
      invite: created,
      inviteUrl: "https://baton.test/invite/bati_share25secret",
      emailSent: false,
    };
  });

  const membersMount = mountWithRole(<MembersSettingsPage />, "owner", {
    listMembers: vi.fn().mockResolvedValue({
      members: [{ userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner", createdAt: now }],
      truncated: false,
    }),
    listWorkspaceInvites: vi.fn().mockImplementation(async () => ({ invites, truncated: false })),
    createWorkspaceInvite,
  });

  // Exhausted links stay in the collapsed history.
  expect(await screen.findByText("bati_multi01")).toBeTruthy();
  expect(screen.getByText("2 / 5")).toBeTruthy();
  expect(screen.getByText("bati_full001").closest("details")).toHaveProperty("open", false);

  // Open Invite dialog, switch to Shareable Invite Link mode, configure 25 uses & 14 days.
  fireEvent.click(screen.getByRole("button", { name: t("membersInviteAction") }));
  const inviteDialog = await screen.findByRole("dialog", { name: t("inviteDialogTitle") });
  fireEvent.click(within(inviteDialog).getByRole("button", { name: t("inviteModeShareLink") }));
  expect(within(inviteDialog).queryByLabelText(t("inviteEmailLabel"))).toBeNull();

  fireEvent.change(within(inviteDialog).getByLabelText(t("inviteRoleLabel")), { target: { value: "admin" } });
  fireEvent.change(within(inviteDialog).getByLabelText(t("inviteMaxUsesLabel")), { target: { value: "25" } });
  fireEvent.change(within(inviteDialog).getByLabelText(t("inviteExpiresInLabel")), { target: { value: "14" } });
  fireEvent.click(within(inviteDialog).getByRole("button", { name: t("inviteCreateSubmit") }));

  await waitFor(() => expect(createWorkspaceInvite).toHaveBeenCalledWith(
    { role: "admin", maxUses: 25, expiresInDays: 14 },
    { workspaceId: workspace.id },
  ));
  expect(await within(inviteDialog).findByText("https://baton.test/invite/bati_share25secret")).toBeTruthy();
  fireEvent.click(within(inviteDialog).getByRole("button", { name: t("close") }));

  expect(await screen.findByText("0 / 25")).toBeTruthy();

  // Also verify Unlimited (value "0") sends maxUses: 0.
  fireEvent.click(screen.getByRole("button", { name: t("membersInviteAction") }));
  const unlimitedDialog = await screen.findByRole("dialog", { name: t("inviteDialogTitle") });
  fireEvent.click(within(unlimitedDialog).getByRole("button", { name: t("inviteModeShareLink") }));
  fireEvent.change(within(unlimitedDialog).getByLabelText(t("inviteMaxUsesLabel")), { target: { value: "0" } });
  fireEvent.change(within(unlimitedDialog).getByLabelText(t("inviteExpiresInLabel")), { target: { value: "1" } });
  fireEvent.click(within(unlimitedDialog).getByRole("button", { name: t("inviteCreateSubmit") }));

  await waitFor(() => expect(createWorkspaceInvite).toHaveBeenCalledWith(
    { role: "member", maxUses: 0, expiresInDays: 1 },
    { workspaceId: workspace.id },
  ));
  fireEvent.click(await within(unlimitedDialog).findByRole("button", { name: t("close") }));
  expect(await screen.findByText("0 / ∞")).toBeTruthy();
  membersMount.unmount();

  const declined = { ...invites[0]!, id: "declined", email: "declined@example.test", declinedAt: now };
  const teamMount = mountWithRole(<TeamMembersPage />, "owner", {
    listMembers: vi.fn().mockResolvedValue({ members: [] }),
    listWorkspaceInvites: vi.fn().mockResolvedValue({ invites: [...invites, declined], truncated: false }),
  });
  const pending = (await screen.findByText("bati_multi01")).closest("table")!;
  expect(within(pending).getByRole("columnheader", { name: t("inviteUsesColumn") })).toBeTruthy();
  expect(screen.getByText("2 / 5")).toBeTruthy();
  expect(within(pending).getByText("0 / ∞")).toBeTruthy();
  expect(screen.getByText(declined.email).closest("details")).toHaveProperty("open", false);
  teamMount.unmount();

  // InviteAcceptPage displays subtle usage badge when maxUses > 1 or useCount > 0.
  const multiUsePublicInvite: PublicInvite & { maxUses?: number | null; useCount?: number } = {
    id: "inv-pub-multi",
    workspaceId: workspace.id,
    workspaceName: workspace.name,
    workspaceSlug: workspace.slug,
    email: "",
    role: "member",
    inviterName: "Alice",
    status: "pending",
    expiresAt: futureExpiry,
    maxUses: 5,
    useCount: 2,
  };

  setup(<InviteAcceptPage token="bati_multi_tok" />, {
    api: {
      getPublicInvite: vi.fn().mockResolvedValue(multiUsePublicInvite),
      getMe: vi.fn().mockRejectedValue(new ApiError("unauthenticated", { status: 401, code: "unauthorized" })),
    },
  });

  expect(await screen.findByText(t("inviteUsesBadge", { used: 2, max: 5 }))).toBeTruthy();
});
