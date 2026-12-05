"use client";

import { projectMembersQueryOptions, type Member, type Project } from "@baton/core";
import { Avatar, Badge, Button, Callout, Dialog, Field, SegmentedControl, Select } from "@baton/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorDescriber, errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";

export type ProjectVisibility = "workspace" | "private";
export type ProjectMemberRole = "lead" | "member";

export function getProjectVisibility(project: { visibility?: string } | undefined): ProjectVisibility {
  return project?.visibility === "private" ? "private" : "workspace";
}

const describeRemovalError = errorDescriber({ project_lead_active: "projectLeadRemovalHint" });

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
  const workspace = useWorkspace();
  const { me } = useAuth();

  const [selectedUserId, setSelectedUserId] = useState("");
  const [selectedRole, setSelectedRole] = useState<ProjectMemberRole>("member");
  const [actionError, setActionError] = useState<string>();

  const projectMembersQuery = useQuery(projectMembersQueryOptions(api, workspace.id, project.id));
  const projectMembers = projectMembersQuery.data?.members ?? [];
  const isExplicitLead = projectMembers.some(member => member.userId === me.user.id && member.role === "lead");
  const allowManage = canManage || isExplicitLead;
  const visibility = getProjectVisibility(project);

  const existingIds = new Set(projectMembers.map(member => member.userId));
  const candidateMembers = workspaceMembers.filter(member => !existingIds.has(member.userId));

  const addMember = useMutation({
    mutationFn: (input: { userId: string; role: ProjectMemberRole }) =>
      api.addProjectMember(project.id, input, { workspaceId: workspace.id }),
    onSuccess: async () => {
      setSelectedUserId("");
      setActionError(undefined);
      await projectMembersQuery.refetch();
    },
    onError: cause => setActionError(errorMessage(cause)),
  });

  const removeMember = useMutation({
    mutationFn: (userId: string) =>
      api.removeProjectMember(project.id, userId, { workspaceId: workspace.id }),
    onSuccess: async () => {
      setActionError(undefined);
      await projectMembersQuery.refetch();
    },
    onError: cause => setActionError(describeRemovalError(cause)),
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

  const leadId = project.lead?.type === "member" ? project.lead.id : null;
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
                          disabled={removeMember.isPending || member.userId === leadId}
                          aria-describedby={member.userId === leadId ? "project-lead-removal-hint" : undefined}
                          aria-label={t("projectMemberRemoveNamed", { name: member.name })}
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => removeMember.mutate(member.userId)}
                        >
                          {t("memberRemove")}
                        </Button>
                      )}
                    </div>
                    {allowManage && member.userId === leadId && <p id="project-lead-removal-hint" className="w-full text-caption text-muted">{t("projectLeadRemovalHint")}</p>}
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
