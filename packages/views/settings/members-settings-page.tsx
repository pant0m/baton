"use client";

import {
  canAdministerWorkspace,
  membersQueryOptions,
  paths,
  useCreateWorkspaceInviteMutation,
  useRemoveMemberMutation,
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
  Badge,
  Button,
  Callout,
  ConfirmDialog,
  CopyButton,
  DataTable,
  Dialog,
  Field,
  Input,
  SegmentedControl,
  Select,
  TableBody,
  TableCell,
  TableHead,
  TableHeaderCell,
  TableRow,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorDescriber, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { GuestInviteProjectsField, GuestProjectsCell } from "../shared/guest-access";
import { RoleBadge, roleLabel, SettingsCard } from "./settings-controls";

const memberErrorMessage = errorDescriber({
  last_owner: "errorLastOwner",
});

interface Phase5InviteFields {
  maxUses?: number | null;
  useCount?: number;
  max_uses?: number | null;
  use_count?: number;
}

interface Phase5CreateWorkspaceInviteInput {
  email?: string;
  role: Exclude<WorkspaceRole, "owner">;
  expiresInDays?: number;
  maxUses?: number;
  projectIds?: readonly string[];
}

function getInviteMaxUses(invite: WorkspaceInvite): number | null {
  const ext = invite as WorkspaceInvite & Phase5InviteFields;
  const raw = ext.maxUses !== undefined ? ext.maxUses : ext.max_uses;
  return raw == null || raw <= 0 ? null : raw;
}

function getInviteUseCount(invite: WorkspaceInvite): number {
  const ext = invite as WorkspaceInvite & Phase5InviteFields;
  return ext.useCount ?? ext.use_count ?? 0;
}

function isPendingInvite(invite: WorkspaceInvite): boolean {
  const maxUses = getInviteMaxUses(invite);
  const useCount = getInviteUseCount(invite);
  return (
    invite.revokedAt === null
    && Date.parse(invite.expiresAt) > Date.now()
    && invite.acceptedAt === null
    && (maxUses == null || useCount < maxUses)
  );
}

export function MembersSettingsPage() {
  const api = useApi();
  const { me } = useAuth();
  const { replace } = useNavigation();
  const workspace = useWorkspace();
  const canManage = canAdministerWorkspace(workspace.role);
  const isOwner = workspace.role === "owner";

  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const invitesQuery = useQuery({
    ...workspaceInvitesQueryOptions(api, workspace.id),
    enabled: canManage,
  });

  const updateRole = useUpdateMemberRoleMutation(api, workspace.id);
  const removeMember = useRemoveMemberMutation(api, workspace.id);
  const revokeInvite = useRevokeWorkspaceInviteMutation(api, workspace.id);

  const [inviteOpen, setInviteOpen] = useState(false);
  const [removing, setRemoving] = useState<Member>();
  const [revoking, setRevoking] = useState<WorkspaceInvite>();
  const [roleError, setRoleError] = useState<string>();
  const [createdUrls, setCreatedUrls] = useState<Readonly<Record<string, string>>>({});

  const members = membersQuery.data?.members ?? [];
  const ownerCount = members.filter(member => member.role === "owner").length;
  const pendingInvites = (invitesQuery.data?.invites ?? []).filter(isPendingInvite);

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
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsNavMembers")}</h1>
          <p className="text-[13.5px] text-muted">{t("membersIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setInviteOpen(true)}>{t("membersInviteAction")}</Button>
        )}
      </header>

      <LoadFeedback queries={[membersQuery, ...(canManage ? [invitesQuery] : [])]} />
      {!canManage && (
        <Callout tone="info">{t("membersReadOnly")}</Callout>
      )}
      {roleError && <Callout tone="warning" role="alert">{roleError}</Callout>}

      <SettingsCard title={t("membersListTitle")}>
        {members.length > 0 && (
          <DataTable>
            <TableHead>
              <TableHeaderCell>{t("memberColumnName")}</TableHeaderCell>
              <TableHeaderCell>{t("memberColumnEmail")}</TableHeaderCell>
              <TableHeaderCell>{t("memberColumnRole")}</TableHeaderCell>
              <TableHeaderCell>{t("memberColumnJoined")}</TableHeaderCell>
              {showActionsColumn && <TableHeaderCell>{t("memberColumnActions")}</TableHeaderCell>}
            </TableHead>
            <TableBody>
              {members.map(member => {
                const isSelf = member.userId === me.user.id;
                const editableRole = canChangeRole(member);
                const removable = canRemoveMember(member);
                const updatingThis = updateRole.isPending && updateRole.variables?.userId === member.userId;
                return (
                  <TableRow key={member.userId}>
                    <TableHeaderCell scope="row">
                      <div className="flex items-center gap-2.5">
                        <Avatar name={member.name} kind="member" size="xs" avatar={member.avatar} seed={member.userId} />
                        <span className="font-medium text-ink wrap-anywhere">{member.name}</span>
                        {isSelf && <Badge tone="neutral">{t("memberSelfBadge")}</Badge>}
                      </div>
                    </TableHeaderCell>
                    <TableCell className="text-caption text-muted wrap-anywhere">{member.email}</TableCell>
                    <TableCell>
                      {editableRole ? (
                        <Select
                          aria-label={t("memberChangeRole", { name: member.name })}
                          className="h-8 w-28 text-caption"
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
                      ) : (
                        <RoleBadge role={member.role} />
                      )}
                      {member.role === "guest" && (
                        <div className="mt-1 flex flex-wrap items-center gap-1.5">
                          <GuestProjectsCell workspaceId={workspace.id} member={member} canManage={canManage} />
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                      {member.createdAt ? (
                        <time dateTime={member.createdAt}>{formatDateTimeShort(member.createdAt)}</time>
                      ) : "—"}
                    </TableCell>
                    {showActionsColumn && (
                      <TableCell>
                        {removable && (
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={isSelf ? t("memberLeaveWorkspace") : t("memberRemoveNamed", { name: member.name })}
                            className="text-danger-ink! hover:bg-danger-surface!"
                            onClick={() => {
                              removeMember.reset();
                              setRemoving(member);
                            }}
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
      </SettingsCard>

      {canManage && (
        <SettingsCard title={t("membersPendingInvitesTitle")} description={t("membersPendingInvitesIntro")}>
          {pendingInvites.length === 0 ? (
            <p className="text-caption text-muted">{t("membersPendingInvitesEmpty")}</p>
          ) : (
            <DataTable>
              <TableHead>
                <TableHeaderCell>{t("inviteTargetLabel")}</TableHeaderCell>
                <TableHeaderCell>{t("memberColumnRole")}</TableHeaderCell>
                <TableHeaderCell>{t("inviteUsesColumn")}</TableHeaderCell>
                <TableHeaderCell>{t("invitePrefix")}</TableHeaderCell>
                <TableHeaderCell>{t("inviteExpiresAt")}</TableHeaderCell>
                <TableHeaderCell>{t("memberColumnActions")}</TableHeaderCell>
              </TableHead>
              <TableBody>
                {pendingInvites.map(invite => {
                  const targetLabel = invite.email || t("inviteGenericLink");
                  const fullUrl = createdUrls[invite.id];
                  const maxUses = getInviteMaxUses(invite);
                  const useCount = getInviteUseCount(invite);
                  return (
                    <TableRow key={invite.id}>
                      <TableHeaderCell scope="row" className="wrap-anywhere">
                        <span className="font-medium text-ink">{targetLabel}</span>
                      </TableHeaderCell>
                      <TableCell><RoleBadge role={invite.role} /></TableCell>
                      <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                        {`${useCount} / ${maxUses ?? "∞"}`}
                      </TableCell>
                      <TableCell>
                        <code className="text-caption text-muted">{invite.tokenPrefix}</code>
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                        <time dateTime={invite.expiresAt}>{formatDateTimeShort(invite.expiresAt)}</time>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {fullUrl && (
                            <CopyButton
                              variant="secondary"
                              size="sm"
                              value={fullUrl}
                              copyLabel={t("inviteCopyLink")}
                              copiedLabel={t("inviteLinkCopied")}
                              failedLabel={t("inviteLinkCopyFailed")}
                            />
                          )}
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={t("inviteRevokeNamed", { target: targetLabel })}
                            className="text-danger-ink! hover:bg-danger-surface!"
                            onClick={() => {
                              revokeInvite.reset();
                              setRevoking(invite);
                            }}
                          >
                            {t("inviteRevoke")}
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </DataTable>
          )}
        </SettingsCard>
      )}

      {inviteOpen && (
        <InviteMemberDialog
          workspaceId={workspace.id}
          onCreated={created => {
            setCreatedUrls(prev => ({ ...prev, [created.invite.id]: created.inviteUrl }));
          }}
          onClose={() => setInviteOpen(false)}
        />
      )}

      {removing && (() => {
        const leavingSelf = removing.userId === me.user.id;
        return (
          <ConfirmDialog
            title={t(leavingSelf ? "memberConfirmLeaveWorkspace" : "memberConfirmRemove")}
            cancelLabel={t("cancel")}
            pending={removeMember.isPending}
            error={removeMember.isError ? memberErrorMessage(removeMember.error) : undefined}
            onClose={() => {
              removeMember.reset();
              setRemoving(undefined);
            }}
            onConfirm={() => {
              void removeMember.mutateAsync(removing.userId).then(() => {
                setRemoving(undefined);
                if (leavingSelf) {
                  const nextWorkspace = me.workspaces.find(item => item.id !== workspace.id);
                  replace(nextWorkspace ? paths.workspace(nextWorkspace.slug) : paths.onboarding());
                }
              }).catch(() => undefined);
            }}
          >
            <p className="text-muted">
              {leavingSelf
                ? t("memberLeaveWorkspaceWarning", { workspace: workspace.name })
                : t("memberRemoveWarning", { name: removing.name })}
            </p>
          </ConfirmDialog>
        );
      })()}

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
  );
}

function InviteMemberDialog({ workspaceId, onCreated, onClose }: {
  workspaceId: string;
  onCreated: (result: CreateWorkspaceInviteResponse) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const createInvite = useCreateWorkspaceInviteMutation(api, workspaceId);
  const [mode, setMode] = useState<"email" | "link">("email");
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<"member" | "admin" | "guest">("member");
  const [projectIds, setProjectIds] = useState<readonly string[]>([]);
  const [maxUses, setMaxUses] = useState<number>(10);
  const [expiresInDays, setExpiresInDays] = useState<number>(7);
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
    const guestProjects = role === "guest" ? { projectIds } : {};
    try {
      const submitInvite = createInvite.mutateAsync as (
        input: Phase5CreateWorkspaceInviteInput,
      ) => Promise<CreateWorkspaceInviteResponse>;
      const result = mode === "link"
        ? await submitInvite({ role, maxUses, expiresInDays, ...guestProjects })
        : await createInvite.mutateAsync({ email: email.trim() || undefined, role, ...guestProjects });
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
          <div className="grid gap-1.5">
            <span className="text-caption font-medium text-muted">{t("inviteModeLabel")}</span>
            <SegmentedControl
              label={t("inviteModeLabel")}
              size="sm"
              value={mode}
              onChange={next => {
                setMode(next);
                setError(undefined);
              }}
              options={[
                { value: "email", label: t("inviteModeEmail"), disabled: createInvite.isPending },
                { value: "link", label: t("inviteModeShareLink"), disabled: createInvite.isPending },
              ]}
            />
          </div>
          {mode === "email" && (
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
          )}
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
          {mode === "link" && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("inviteMaxUsesLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={createInvite.isPending}
                    value={String(maxUses)}
                    onChange={event => {
                      setMaxUses(Number(event.currentTarget.value));
                      setError(undefined);
                    }}
                  >
                    <option value="1">{t("inviteMaxUsesSingle")}</option>
                    <option value="5">{t("inviteMaxUsesCount", { count: 5 })}</option>
                    <option value="10">{t("inviteMaxUsesCount", { count: 10 })}</option>
                    <option value="25">{t("inviteMaxUsesCount", { count: 25 })}</option>
                    <option value="100">{t("inviteMaxUsesCount", { count: 100 })}</option>
                    <option value="0">{t("inviteMaxUsesUnlimited")}</option>
                  </Select>
                )}
              </Field>
              <Field label={t("inviteExpiresInLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={createInvite.isPending}
                    value={String(expiresInDays)}
                    onChange={event => {
                      setExpiresInDays(Number(event.currentTarget.value));
                      setError(undefined);
                    }}
                  >
                    <option value="1">{t("inviteExpiresOneDay")}</option>
                    <option value="7">{t("inviteExpiresDays", { days: 7 })}</option>
                    <option value="14">{t("inviteExpiresDays", { days: 14 })}</option>
                    <option value="30">{t("inviteExpiresDays", { days: 30 })}</option>
                  </Select>
                )}
              </Field>
            </div>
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
