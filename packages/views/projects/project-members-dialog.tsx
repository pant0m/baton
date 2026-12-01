"use client";

import type { Member, Project } from "@baton/core";
import { Avatar, Badge, Button, Callout, Dialog, Field, SegmentedControl, Select } from "@baton/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";

export type ProjectVisibility = "workspace" | "private";
export type ProjectMemberRole = "lead" | "member";

export interface ProjectMemberItem {
  projectId: string;
  userId: string;
  role: ProjectMemberRole;
  name: string;
  email: string;
  avatar: string;
  addedBy: string;
  createdAt: string;
}

interface RawProjectMember {
  projectId?: string;
  project_id?: string;
  userId?: string;
  user_id?: string;
  role: ProjectMemberRole;
  name: string;
  email: string;
  avatar?: string | null;
  addedBy?: string;
  added_by?: string;
  createdAt?: string;
  created_at?: string;
}

interface Phase5ProjectMembersApi {
  listProjectMembers(
    projectId: string,
    scope?: { workspaceId?: string; signal?: AbortSignal },
  ): Promise<{ members: readonly RawProjectMember[] }>;
  addProjectMember(
    projectId: string,
    input: { userId: string; role: ProjectMemberRole },
    scope?: { workspaceId?: string },
  ): Promise<{ member?: RawProjectMember } | RawProjectMember>;
  removeProjectMember(
    projectId: string,
    userId: string,
    scope?: { workspaceId?: string },
  ): Promise<void>;
}

function normalizeProjectMember(raw: RawProjectMember): ProjectMemberItem {
  return {
    projectId: raw.projectId ?? raw.project_id ?? "",
    userId: raw.userId ?? raw.user_id ?? "",
    role: raw.role === "lead" ? "lead" : "member",
    name: raw.name,
    email: raw.email,
    avatar: raw.avatar ?? "",
    addedBy: raw.addedBy ?? raw.added_by ?? "",
    createdAt: raw.createdAt ?? raw.created_at ?? "",
  };
}

export function getProjectVisibility(project: { visibility?: string } | undefined): ProjectVisibility {
  return project?.visibility === "private" ? "private" : "workspace";
}

export function ProjectMembersDialog({
  project,
  workspaceMembers,
  canManage,
  updatingProject,
  onUpdateVisibility,
  onClose,
}: {
  project: Project;
  workspaceMembers: readonly Member[];
  canManage: boolean;
  updatingProject: boolean;
  onUpdateVisibility: (visibility: ProjectVisibility) => Promise<unknown>;
  onClose: () => void;
}) {
  const api = useApi();
  const projectMembersApi = api as unknown as Phase5ProjectMembersApi;
  const workspace = useWorkspace();
  const { me } = useAuth();

  const [selectedUserId, setSelectedUserId] = useState("");
  const [selectedRole, setSelectedRole] = useState<ProjectMemberRole>("member");
  const [actionError, setActionError] = useState<string>();

  const projectMembersQuery = useQuery({
    queryKey: ["workspace", workspace.id, "projects", project.id, "members"],
    queryFn: async ({ signal }) => {
      const response = await projectMembersApi.listProjectMembers(project.id, { workspaceId: workspace.id, signal });
      return (response.members ?? []).map(normalizeProjectMember);
    },
  });

  const projectMembers = projectMembersQuery.data ?? [];
  const isExplicitLead = projectMembers.some(member => member.userId === me.user.id && member.role === "lead");
  const allowManage = canManage || isExplicitLead;
  const visibility = getProjectVisibility(project as Project & { visibility?: string });

  const existingIds = new Set(projectMembers.map(member => member.userId));
  const candidateMembers = workspaceMembers.filter(member => !existingIds.has(member.userId));

  const addMember = useMutation({
    mutationFn: (input: { userId: string; role: ProjectMemberRole }) =>
      projectMembersApi.addProjectMember(project.id, input, { workspaceId: workspace.id }),
    onSuccess: async () => {
      setSelectedUserId("");
      setActionError(undefined);
      await projectMembersQuery.refetch();
    },
    onError: cause => setActionError(errorMessage(cause)),
  });

  const removeMember = useMutation({
    mutationFn: (userId: string) =>
      projectMembersApi.removeProjectMember(project.id, userId, { workspaceId: workspace.id }),
    onSuccess: async () => {
      setActionError(undefined);
      await projectMembersQuery.refetch();
    },
    onError: cause => setActionError(errorMessage(cause)),
  });

  async function handleVisibilityChange(next: ProjectVisibility) {
    if (next === visibility || !allowManage || updatingProject) return;
    setActionError(undefined);
    try {
      await onUpdateVisibility(next);
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  function handleAddSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const targetId = selectedUserId || candidateMembers[0]?.userId;
    if (!targetId || addMember.isPending) return;
    addMember.mutate({ userId: targetId, role: selectedRole });
  }

  const busy = addMember.isPending || removeMember.isPending || updatingProject;

  return (
    <Dialog title={t("projectManageAccess")} onClose={onClose} busy={busy}>
      <div className="grid gap-4">
        <p className="text-caption text-muted">{t("projectMembersDialogIntro")}</p>

        {actionError && (
          <Callout tone="warning" role="alert">{actionError}</Callout>
        )}

        <div className="grid gap-2 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
          <span className="text-caption font-medium text-ink">{t("projectVisibilityLabel")}</span>
          <SegmentedControl
            label={t("projectVisibilityLabel")}
            size="sm"
            value={visibility}
            onChange={next => { void handleVisibilityChange(next); }}
            options={[
              {
                value: "workspace",
                label: t("projectVisibilityWorkspaceOption"),
                disabled: !allowManage || updatingProject,
              },
              {
                value: "private",
                label: t("projectVisibilityPrivateBadge"),
                disabled: !allowManage || updatingProject,
              },
            ]}
          />
        </div>

        {allowManage && candidateMembers.length > 0 && (
          <form className="grid gap-3 border-t border-divider pt-3.5 sm:grid-cols-[1fr_9rem_auto] sm:items-end" onSubmit={handleAddSubmit}>
            <Field label={t("projectMemberSelectLabel")}>
              {control => (
                <Select
                  {...control}
                  disabled={busy}
                  value={selectedUserId}
                  onChange={event => {
                    setSelectedUserId(event.currentTarget.value);
                    setActionError(undefined);
                  }}
                >
                  <option value="">{t("projectMemberSelectPlaceholder")}</option>
                  {candidateMembers.map(member => (
                    <option key={member.userId} value={member.userId}>
                      {member.name} ({member.email})
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            <Field label={t("projectMemberRoleLabel")}>
              {control => (
                <Select
                  {...control}
                  disabled={busy}
                  value={selectedRole}
                  onChange={event => {
                    setSelectedRole(event.currentTarget.value as ProjectMemberRole);
                    setActionError(undefined);
                  }}
                >
                  <option value="member">{t("projectMemberRoleMember")}</option>
                  <option value="lead">{t("projectMemberRoleLead")}</option>
                </Select>
              )}
            </Field>
            <Button
              type="submit"
              loading={addMember.isPending}
              disabled={!selectedUserId || busy}
            >
              {t("projectMemberAddAction")}
            </Button>
          </form>
        )}

        <div className="grid gap-2 border-t border-divider pt-3.5">
          <h3 className="text-caption font-semibold text-ink">{t("projectMembersListHeading")}</h3>
          <LoadFeedback queries={[projectMembersQuery]} />
          {projectMembersQuery.isSuccess && (
            projectMembers.length === 0 ? (
              <p className="text-caption text-muted">{t("projectMembersEmpty")}</p>
            ) : (
              <ul className="divide-y divide-divider rounded-control border border-divider bg-surface">
                {projectMembers.map(member => (
                  <li key={member.userId} className="flex flex-wrap items-center justify-between gap-3 px-3.5 py-2.5">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Avatar name={member.name} kind="member" size="xs" avatar={member.avatar} seed={member.userId} />
                      <div className="grid min-w-0">
                        <span className="truncate text-control font-medium text-ink">{member.name}</span>
                        <span className="truncate text-caption text-muted">{member.email}</span>
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <Badge tone={member.role === "lead" ? "info" : "neutral"}>
                        {t(member.role === "lead" ? "projectMemberRoleLead" : "projectMemberRoleMember")}
                      </Badge>
                      {allowManage && (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={removeMember.isPending}
                          aria-label={t("projectMemberRemoveNamed", { name: member.name })}
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => removeMember.mutate(member.userId)}
                        >
                          {t("memberRemove")}
                        </Button>
                      )}
                    </div>
                  </li>
                ))}
              </ul>
            )
          )}
        </div>

        <div className="flex justify-end">
          <Button variant="ghost" onClick={onClose}>{t("close")}</Button>
        </div>
      </div>
    </Dialog>
  );
}
