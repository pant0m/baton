"use client";

import { ApiError, membersQueryOptions, paths, projectQueryOptions, useDeleteProjectMutation,
  useUpdateProjectMutation, type Project } from "@baton/core";
import { Badge, Button, ConfirmDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState, type ReactNode } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../settings/settings-controls";
import { ProjectDate, ProjectIcon, projectLeadLabel, projectPriorityLabel, ProjectProgressBar, projectStatusLabel } from "./project-display";
import { ProjectForm } from "./project-form";
import { ResourcesPanel } from "./resources-panel";
import { ProjectWorkflowSwitch } from "./workflow-switch-dialog";

export function ProjectPage({ id, board }: { id: string; board?: ReactNode }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const remove = useDeleteProjectMutation(api, workspace.id);
  const [deletingId, setDeletingId] = useState<string>();
  const deleting = deletingId === id;
  const deleted = remove.variables === id && remove.isSuccess;
  // Suspend the detail readers as soon as the user confirms, before mutation notifications.
  const query = useQuery({ ...projectQueryOptions(api, workspace.id, id), enabled: !deleting && !deleted });
  const notFound = query.error instanceof ApiError && query.error.status === 404;
  function confirmDelete() {
    setDeletingId(id);
    remove.mutate(id, {
      onError: () => setDeletingId(current => current === id ? undefined : current),
      onSuccess: () => push(paths.projects(workspace.slug)),
    });
  }

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <div className="justify-self-start">
        <NavigationLink href={paths.projects(workspace.slug)}>{t("projectBackToList")}</NavigationLink>
      </div>
      {!deleted && (notFound && !deleting ? <h1 className="text-title font-semibold tracking-tight">{t("projectNotFound")}</h1> : (
        <>
          {!query.data && <h1 className="text-title font-semibold tracking-tight">{t("projects")}</h1>}
          {!deleting && <LoadFeedback queries={[query]} />}
          {query.data && <ProjectContent key={`${workspace.id}:${id}`} project={query.data} board={board}
            remove={remove} deleting={deleting} onConfirmDelete={confirmDelete} />}
        </>
      ))}
    </section>
  );
}

function ProjectContent({ project, board, remove, deleting, onConfirmDelete }: {
  project: Project;
  board?: ReactNode;
  remove: ReturnType<typeof useDeleteProjectMutation>;
  deleting: boolean;
  onConfirmDelete: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const update = useUpdateProjectMutation(api, workspace.id);
  const [dialog, setDialog] = useState<"edit" | "delete">();
  const progressHeading = useId();
  const canAdminister = workspace.role === "owner" || workspace.role === "admin";
  const canSwitch = canAdminister || (project.lead?.type === "member" && project.lead.id === me.user.id);
  const canDelete = canAdminister || (project.creator.type === "member" && project.creator.id === me.user.id);
  const canChangeLead = canSwitch || canDelete;
  const { done, total, cancelled, percent } = project.progress;
  const close = () => setDialog(undefined);

  return (
    <>
      <header className="grid gap-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <h1 className="flex min-w-0 items-center gap-2 text-title font-semibold tracking-tight wrap-anywhere">
            <ProjectIcon icon={project.icon} />
            <span className="min-w-0">{project.name}</span>
          </h1>
          <div className="flex flex-wrap gap-2">
            <Button variant="ghost" disabled={!members.data} onClick={() => setDialog("edit")}>{t("projectEdit")}</Button>
            {canDelete && <Button variant="ghost" onClick={() => setDialog("delete")}>{t("projectDelete")}</Button>}
          </div>
        </div>
        {project.description && <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{project.description}</p>}
        <LoadFeedback queries={[members]} />
        <dl className="flex flex-wrap gap-x-8 gap-y-3">
          <div><dt className="text-caption text-muted">{t("projectStatus")}</dt><dd><Badge>{projectStatusLabel(project.status)}</Badge></dd></div>
          <div><dt className="text-caption text-muted">{t("projectPriority")}</dt><dd>{projectPriorityLabel(project.priority)}</dd></div>
          {members.data && <div>
            <dt className="text-caption text-muted">{t("projectLead")}</dt>
            <dd className="wrap-anywhere">{projectLeadLabel(project.lead, members.data.members, members.data.truncated)}</dd>
          </div>}
          <div><dt className="text-caption text-muted">{t("projectStartDate")}</dt><dd><ProjectDate value={project.startDate} /></dd></div>
          <div><dt className="text-caption text-muted">{t("projectTargetDate")}</dt><dd><ProjectDate value={project.targetDate} /></dd></div>
        </dl>
      </header>
      {canSwitch && <ProjectWorkflowSwitch project={project} />}
      <section aria-labelledby={progressHeading} className="grid gap-3 rounded-panel border border-divider bg-surface p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id={progressHeading} className="text-heading font-semibold">{t("projectProgress")}</h2>
          <p className="font-medium tabular-nums">{format(t("projectPercent"), { percent })}</p>
        </div>
        <ProjectProgressBar project={project} />
        <dl className="flex flex-wrap gap-x-8 gap-y-2 tabular-nums">
          {([
            ["projectDoneCount", done], ["projectTotalCount", total], ["projectCancelledCountLabel", cancelled],
          ] as const).map(([label, value]) => (
            <div key={label}>
              <dt className="text-caption text-muted">{t(label)}</dt>
              <dd className="font-medium">{value}</dd>
            </div>
          ))}
        </dl>
      </section>
      <ResourcesPanel projectId={project.id} deleting={deleting} />
      {!deleting && board}
      {dialog === "edit" && members.data && <ProjectForm project={project} members={members.data.members}
        membersTruncated={members.data.truncated} canChangeLead={canChangeLead}
        pending={update.isPending} onClose={close} onSave={input => update.mutateAsync({ id: project.id, input })} />}
      {dialog === "delete" && canDelete && <ConfirmDialog title={t("projectConfirmDelete")} cancelLabel={t("cancel")}
        pending={deleting} error={remove.isError ? errorMessage(remove.error) : undefined}
        onClose={() => { remove.reset(); close(); }} onConfirm={onConfirmDelete}>
        <p className="text-muted">{t("projectDeleteWarning")}</p>
      </ConfirmDialog>}
    </>
  );
}
