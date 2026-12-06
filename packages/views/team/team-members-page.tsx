"use client";

import {
  canAdministerWorkspace,
  useMemberDirectory,
  paths,
  useCreateWorkspaceInviteMutation,
  useRevokeWorkspaceInviteMutation,
  useUpdateMemberRoleMutation,
  workspaceInvitesQueryOptions,
  type CreateWorkspaceInviteResponse,
  type Member,
  type WorkspaceInvite,
  type WorkspaceRole,
} from "@baton/core";
import {
  Avatar,
  AvatarGroup,
  Badge,
  Button,
  Callout,
  ConfirmDialog,
  CopyButton,
  DataTable,
  Dialog,
  Field,
  Input,
  Select,
  SegmentedControl,
  TableBody,
  TableCell,
  TableHead,
  TableHeaderCell,
  TableRow,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { MemberDepartureDialog } from "../shared/member-departure-dialog";
import { useWorkspace } from "../platform/workspace-guard";
import { RoleBadge, roleLabel, SettingsCard } from "../settings/settings-controls";
import { errorDescriber, validationField } from "../shared/error-message";
import { GuestInviteProjectsField, GuestProjectsCell } from "../shared/guest-access";
import { PendingInvitesTable } from "../shared/pending-invites-table";
import { LoadFeedback } from "../shared/load-feedback";
import { TeamShell } from "../shared/team-shell";

const memberErrorMessage = errorDescriber({
  last_owner: "errorLastOwner",
  already_member: "inviteAlreadyMemberError",
  invite_already_pending: "inviteAlreadyPendingError",
});

export function TeamMembersPage() {
  useLanguage();
  const api = useApi();
  const { me } = useAuth();
  const { push } = useNavigation();
  const workspace = useWorkspace();
  const canManage = canAdministerWorkspace(workspace.role);
  const isOwner = workspace.role === "owner";

  const invitesQuery = useQuery({
    ...workspaceInvitesQueryOptions(api, workspace.id),
    enabled: canManage,
  });

  const updateRole = useUpdateMemberRoleMutation(api, workspace.id);
  const revokeInvite = useRevokeWorkspaceInviteMutation(api, workspace.id);

  const [filter, setFilter] = useState<"all" | "members" | "guests" | "invites">("all");
  const [search, setSearch] = useState("");
  const { directory: membersQuery, matching } = useMemberDirectory(api, workspace.id, search,
    filter === "members" || filter === "guests" ? filter : undefined);
  const [inviteOpen, setInviteOpen] = useState(false);
  const [removing, setRemoving] = useState<Member>();
  const [revoking, setRevoking] = useState<WorkspaceInvite>();
  const [roleError, setRoleError] = useState<string>();
  const [createdUrls, setCreatedUrls] = useState<Readonly<Record<string, string>>>({});
  function rememberInvite(created: CreateWorkspaceInviteResponse) {
    setCreatedUrls(prev => ({ ...prev, [created.invite.id]: created.inviteUrl }));
  }

  const members = membersQuery.data?.members ?? [];
  const ownerCount = members.filter(member => member.role === "owner").length;

  const needle = search.trim().toLocaleLowerCase();
  const shownMembers = (matching.data?.members ?? []).filter(member =>
    (filter === "all" || (filter === "guests" ? member.role === "guest" : member.role !== "guest"))
    && (member.name.toLocaleLowerCase().includes(needle) || member.email.toLocaleLowerCase().includes(needle)));
  const shownInvites = (invitesQuery.data?.invites ?? []).filter(invite => invite.email.toLocaleLowerCase().includes(needle));
  const memberAvatarItems = members.map(member => ({
    key: member.userId,
    name: member.name,
    kind: "member" as const,
    avatar: member.avatar,
    seed: member.userId,
  }));

  function canChangeRole(target: Member): boolean {
    if (!canManage) return false;
    if (!isOwner && target.role === "owner") return false;
    if (target.role === "owner" && ownerCount <= 1) return false;
    return true;
  }

  function canLeaveWorkspace(target: Member): boolean {
    if (target.userId !== me.user.id) return false;
    if (target.role === "owner" && ownerCount <= 1) return false;
    return true;
  }

  function canRemoveMember(target: Member): boolean {
    const isSelf = target.userId === me.user.id;
    if (isSelf) return canLeaveWorkspace(target);
    if (target.role === "owner" && ownerCount <= 1) return false;
    if (!canManage) return false;
    if (!isOwner && target.role === "owner") return false;
    return true;
  }

  const showActionsColumn = canManage || members.some(canLeaveWorkspace);

  function roleOptionsFor(target: Member): readonly WorkspaceRole[] {
    const roles: readonly WorkspaceRole[] = isOwner ? ["owner", "admin", "member"] : ["admin", "member"];
    // A guest can be promoted; a member cannot become a guest.
    return target.role === "guest" ? ["guest", ...roles] : roles;
  }

  async function handleRoleChange(member: Member, nextRole: WorkspaceRole) {
    if (nextRole === member.role) return;
    setRoleError(undefined);
    try {
      await updateRole.mutateAsync({ userId: member.userId, role: nextRole });
    } catch (cause) {
      setRoleError(memberErrorMessage(cause));
    }
  }

  return (
    <TeamShell activeSection="members">
      <section className="grid gap-6">
        <header className="flex flex-wrap items-start justify-between gap-4">
          <div className="grid gap-1">
            <h1 className="text-title font-semibold tracking-tight">{t("settingsNavMembers")}</h1>
            <p className="text-[13.5px] text-muted">{t("membersIntro")}</p>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            {memberAvatarItems.length > 0 && (
              <AvatarGroup items={memberAvatarItems} max={6} size="sm" />
            )}
            {canManage && (
              <Button onClick={() => setInviteOpen(true)}>{t("membersInviteAction")}</Button>
            )}
          </div>
        </header>

        <LoadFeedback queries={[matching, ...(canManage ? [invitesQuery] : [])]} />
        {!canManage && (
          <Callout tone="info">{t("membersReadOnly")}</Callout>
        )}
        {roleError && <Callout tone="warning" role="alert">{roleError}</Callout>}

        <div className="flex flex-wrap items-center gap-3">
          <Input type="search" className="max-w-72" aria-label={t("membersSearch")} placeholder={t("membersSearch")}
            value={search} onChange={event => setSearch(event.currentTarget.value)} />
          <SegmentedControl value={filter} onChange={setFilter} label={t("membersFilter")} options={[
            { value: "all", label: t("membersFilterAll") },
            { value: "members", label: t("membersFilterMembers") },
            { value: "guests", label: t("membersFilterGuests") },
            ...(canManage ? [{ value: "invites" as const, label: t("membersPendingInvitesTitle") }] : []),
          ]} />
        </div>

        {filter !== "invites" && <SettingsCard title={t("membersListTitle")}>
          {matching.data && shownMembers.length === 0 && <p className="text-caption text-muted">{t("runtimeSharingNoMembers")}</p>}
          {shownMembers.length > 0 && (
            <DataTable variant="flush">
              <TableHead>
                <TableHeaderCell>{t("memberColumnName")}</TableHeaderCell>
                <TableHeaderCell>{t("memberColumnEmail")}</TableHeaderCell>
                <TableHeaderCell>{t("memberColumnRole")}</TableHeaderCell>
                <TableHeaderCell>{t("memberColumnJoined")}</TableHeaderCell>
                {showActionsColumn && <TableHeaderCell align="end">{t("memberColumnActions")}</TableHeaderCell>}
              </TableHead>
              <TableBody>
                {shownMembers.map(member => {
                  const isSelf = member.userId === me.user.id;
                  const editableRole = canChangeRole(member);
                  const removable = canRemoveMember(member);
                  const updatingThis = updateRole.isPending && updateRole.variables?.userId === member.userId;
                  return (
                    <TableRow key={member.userId} className="cursor-pointer hover:bg-surface-subtle" onClick={event => {
                      if (event.target instanceof Element && !event.target.closest("a, button, select, input, label, [role=button]")) {
                        push(paths.member(workspace.slug, member.userId));
                      }
                    }}>
                      <TableHeaderCell scope="row" className="min-w-44">
                        <div className="flex items-center gap-3">
                          <Avatar name={member.name} kind="member" size="sm" avatar={member.avatar} seed={member.userId} />
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <NavigationLink variant="title" href={paths.member(workspace.slug, member.userId)} className="wrap-anywhere">{member.name}</NavigationLink>
                            {isSelf && <Badge tone="neutral">{t("memberSelfBadge")}</Badge>}
                          </div>
                        </div>
                      </TableHeaderCell>
                      <TableCell className="text-caption text-muted wrap-anywhere">{member.email}</TableCell>
                      <TableCell className="whitespace-nowrap">
                        <div className="flex items-center gap-2">
                          <RoleBadge role={member.role} />
                          {editableRole && (
                            <Select
                              aria-label={t("memberChangeRole", { name: member.name })}
                              className="h-7 w-24 text-caption"
                              value={member.role}
                              disabled={updatingThis}
                              onChange={event => {
                                void handleRoleChange(member, event.currentTarget.value as WorkspaceRole);
                              }}
                            >
                              {roleOptionsFor(member).map(role => (
                                <option key={role} value={role}>
                                  {roleLabel(role)}
                                </option>
                              ))}
                            </Select>
                          )}
                          {member.role === "guest" && (
                            <GuestProjectsCell workspaceId={workspace.id} member={member} canManage={canManage} />
                          )}
                        </div>
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                        {member.createdAt ? (
                          <time dateTime={member.createdAt}>{formatDateTimeShort(member.createdAt)}</time>
                        ) : "—"}
                      </TableCell>
                      {showActionsColumn && (
                        <TableCell align="end" className="whitespace-nowrap">
                          {removable && (
                            <Button
                              variant="ghost"
                              size="sm"
                              aria-label={isSelf ? t("memberLeaveWorkspace") : t("memberRemoveNamed", { name: member.name })}
                              className="text-danger-ink! hover:bg-danger-surface!"
                              onClick={() => setRemoving(member)}
                            >
                              {t(isSelf ? "memberLeaveWorkspace" : "memberRemove")}
                            </Button>
                          )}
                        </TableCell>
                      )}
                    </TableRow>
                  );
                })}
              </TableBody>
            </DataTable>
          )}
        </SettingsCard>}

        {canManage && (filter === "all" || filter === "invites") && (
          <SettingsCard title={t("membersPendingInvitesTitle")} description={t("membersPendingInvitesIntro")}>
            <PendingInvitesTable invites={shownInvites} createdUrls={createdUrls} onCreated={rememberInvite}
              onRevoke={invite => { revokeInvite.reset(); setRevoking(invite); }} />
          </SettingsCard>
        )}

        {inviteOpen && (
          <TeamInviteMemberDialog
            workspaceId={workspace.id}
            onCreated={rememberInvite}
            onClose={() => setInviteOpen(false)}
          />
        )}

        {removing && <MemberDepartureDialog member={removing} onClose={() => setRemoving(undefined)} />}

        {revoking && (
          <ConfirmDialog
            title={t("inviteConfirmRevoke")}
            cancelLabel={t("cancel")}
            pending={revokeInvite.isPending}
            error={revokeInvite.isError ? memberErrorMessage(revokeInvite.error) : undefined}
            onClose={() => {
              revokeInvite.reset();
              setRevoking(undefined);
            }}
            onConfirm={() => {
              revokeInvite.mutate(revoking.id, {
                onSuccess: () => setRevoking(undefined),
              });
            }}
          >
            <p className="font-medium wrap-anywhere">{revoking.email || t("inviteGenericLink")}</p>
            <p className="text-muted">{t("inviteRevokeWarning")}</p>
          </ConfirmDialog>
        )}
      </section>
    </TeamShell>
  );
}

function TeamInviteMemberDialog({ workspaceId, onCreated, onClose }: {
  workspaceId: string;
  onCreated: (result: CreateWorkspaceInviteResponse) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const createInvite = useCreateWorkspaceInviteMutation(api, workspaceId);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<"member" | "admin" | "guest">("member");
  const [projectIds, setProjectIds] = useState<readonly string[]>([]);
  const [created, setCreated] = useState<CreateWorkspaceInviteResponse>();
  const [error, setError] = useState<{ message: string; field?: string }>();

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (createInvite.isPending) return;
    setError(undefined);
    if (role === "guest" && projectIds.length === 0) {
      setError({ message: t("guestProjectsRequired"), field: "project_ids" });
      return;
    }
    try {
      const result = await createInvite.mutateAsync({
        email: email.trim() || undefined,
        role,
        ...(role === "guest" ? { projectIds } : {}),
      });
      setCreated(result);
      onCreated(result);
    } catch (cause) {
      setError({
        message: memberErrorMessage(cause),
        field: validationField(cause),
      });
    }
  }

  return (
    <Dialog
      title={created ? t("inviteDialogCreatedTitle") : t("inviteDialogTitle")}
      onClose={onClose}
      busy={createInvite.isPending}
    >
      {created ? (
        <div className="grid gap-4">
          <Callout tone={created.emailSent ? "success" : "info"} role="status">
            {created.emailSent
              ? t("inviteEmailSentNotice", { email: created.invite.email })
              : t("inviteLinkOnlyNotice")}
          </Callout>
          <div className="grid gap-1.5">
            <span className="text-caption font-medium text-muted">{t("inviteUrlLabel")}</span>
            <code className="rounded-control border border-divider bg-canvas p-3 text-caption wrap-anywhere select-all">
              {created.inviteUrl}
            </code>
            <p className="text-caption text-muted">{t("inviteLinkShownOnce")}</p>
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2">
            <CopyButton
              variant="primary"
              value={created.inviteUrl}
              copyLabel={t("inviteCopyLink")}
              copiedLabel={t("inviteLinkCopied")}
              failedLabel={t("inviteLinkCopyFailed")}
            />
            <Button variant="ghost" onClick={onClose}>{t("close")}</Button>
          </div>
        </div>
      ) : (
        <form className="grid gap-4" onSubmit={event => { void submit(event); }}>
          {error && error.field !== "email" && error.field !== "role" && error.field !== "project_ids" && (
            <Callout tone="warning" role="alert">{error.message}</Callout>
          )}
          <Field label={t("inviteEmailLabel")} error={error?.field === "email" ? error.message : undefined}>
            {props => (
              <Input
                {...props}
                type="email"
                autoFocus
                disabled={createInvite.isPending}
                placeholder={t("inviteEmailPlaceholder")}
                value={email}
                onChange={event => {
                  setEmail(event.currentTarget.value);
                  setError(undefined);
                }}
              />
            )}
          </Field>
          <Field label={t("inviteRoleLabel")} error={error?.field === "role" ? error.message : undefined}>
            {props => (
              <Select
                {...props}
                disabled={createInvite.isPending}
                value={role}
                onChange={event => {
                  setRole(event.currentTarget.value as "member" | "admin" | "guest");
                  setError(undefined);
                }}
              >
                <option value="member">{t("roleMember")}</option>
                <option value="admin">{t("roleAdmin")}</option>
                <option value="guest">{t("roleGuest")}</option>
              </Select>
            )}
          </Field>
          {role === "guest" && (
            <GuestInviteProjectsField workspaceId={workspaceId} selected={projectIds} disabled={createInvite.isPending}
              error={error?.field === "project_ids" ? error.message : undefined}
              onChange={next => {
                setProjectIds(next);
                setError(undefined);
              }} />
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" disabled={createInvite.isPending} onClick={onClose}>{t("cancel")}</Button>
            <Button type="submit" loading={createInvite.isPending}>{t("inviteCreateSubmit")}</Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}
