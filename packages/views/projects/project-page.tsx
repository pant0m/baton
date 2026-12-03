"use client";

import { ApiError, membersQueryOptions, paths, projectQueryOptions, useDeleteProjectMutation,
  useUpdateProjectMutation, workflowsQueryOptions, type Project, type ProjectContents } from "@baton/core";
import { Avatar, Badge, Button, ConfirmDialog, FlowchartIcon, Icon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useId, useState, type ReactNode } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import {
  ProjectDate, ProjectIcon, projectLeadLabel, projectPriorityLabel, ProjectProgressBar, projectStatusLabel, projectStatusTones,
} from "./project-display";
import { ProjectForm } from "./project-form";
import { getProjectVisibility, ProjectMembersDialog } from "./project-members-dialog";
import { ResourcesPanel } from "./resources-panel";
import { ProjectWorkflowSwitch } from "./workflow-switch-dialog";
import { findMember } from "../shared/actor-directory";

const ProjectDocsTab = lazy(() =>
  import("./project-docs-tab").then(({ ProjectDocsTab }) => ({ default: ProjectDocsTab })),
);
const ProjectActivityTab = lazy(() =>
  import("./project-activity-tab").then(({ ProjectActivityTab }) => ({ default: ProjectActivityTab })),
);

type ProjectTab = "tasks" | "overview" | "docs" | "activity";

export function ProjectPage({ id, board }: { id: string; board?: ReactNode }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const remove = useDeleteProjectMutation(api, workspace.id);
  const [deletingId, setDeletingId] = useState<string>();
  const deleting = deletingId === id;
  const deleted = remove.variables?.id === id && remove.isSuccess;
  // Suspend the detail readers as soon as the user confirms, before mutation notifications.
  const query = useQuery({ ...projectQueryOptions(api, workspace.id, id), enabled: !deleting && !deleted });
  const notFound = query.error instanceof ApiError && query.error.status === 404;
  function confirmDelete(acknowledgement?: ProjectContents) {
    setDeletingId(id);
    remove.mutate({ id, acknowledgement }, {
      onError: () => setDeletingId(current => current === id ? undefined : current),
      onSuccess: () => push(paths.projects(workspace.slug)),
    });
  }

  return (
    <section className="grid min-w-0 gap-5">
      <div className="justify-self-start">
        <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.projects(workspace.slug)}>{t("projectBackToList")}</NavigationLink>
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
  onConfirmDelete: (acknowledgement?: ProjectContents) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const workflows = useQuery(workflowsQueryOptions(api, workspace.id));
  const update = useUpdateProjectMutation(api, workspace.id);
  const [dialog, setDialog] = useState<"edit" | "delete" | "members">();
  const [activeTab, setActiveTab] = useState<ProjectTab>("tasks");
  // Component state on purpose: the panel reopens on the next visit.
  const [detailsOpen, setDetailsOpen] = useState(true);
  const progressHeading = useId();
  const detailsId = useId();
  const canAdminister = workspace.role === "owner" || workspace.role === "admin";
  const canSwitch = canAdminister || (project.lead?.type === "member" && project.lead.id === me.user.id);
  const canDelete = canAdminister || (project.creator.type === "member" && project.creator.id === me.user.id);
  const canChangeLead = canSwitch || canDelete;
  const { done, total, cancelled, percent } = project.progress;
  const close = () => setDialog(undefined);
  const leadMember = project.lead?.type === "member" && members.data
    ? findMember(members.data.members, project.lead?.id) : undefined;
  const activeWorkflow = workflows.data?.workflows.find(workflow => workflow.id === project.workflowId);

  const details = remove.variables?.id === project.id && remove.error instanceof ApiError ? remove.error.details : undefined;
  const retained = details && "tasks" in details ? details : undefined;
  const isPrivate = getProjectVisibility(project as Project & { visibility?: string }) === "private";

  return (
    <>
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
          <h1 className="flex min-w-0 items-center gap-2 text-title font-semibold tracking-tight wrap-anywhere">
            <ProjectIcon icon={project.icon} />
            <span className="min-w-0">{project.name}</span>
          </h1>
          {isPrivate && (
            <Badge tone="warning">
              <Icon className="size-3 shrink-0">
                <rect x="5" y="11" width="14" height="10" rx="2" />
                <path d="M8 11V7a4 4 0 0 1 8 0v4" />
              </Icon>
              <span>{t("projectVisibilityPrivateBadge")}</span>
            </Badge>
          )}
          {activeWorkflow && (
            <NavigationLink
              variant="title"
              href={paths.settingsWorkflow(workspace.slug, activeWorkflow.id)}
              className="inline-flex shrink-0 items-center gap-1.5 rounded-full! bg-surface-subtle px-2.5 py-0.5 text-caption font-medium text-muted! ring-1 ring-divider transition-colors hover:bg-info-surface hover:text-info-ink! hover:ring-info-ink/30"
            >
              <span aria-hidden="true" className="inline-flex shrink-0 [&_svg]:size-3.5"><FlowchartIcon /></span>
              <span>{t("workflowHeaderBadge", { name: activeWorkflow.name })}</span>
            </NavigationLink>
          )}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" disabled={!members.data} onClick={() => setDialog("members")}>
            {t("projectManageAccess")}
          </Button>
          <Button variant="secondary" disabled={!members.data} onClick={() => setDialog("edit")}>{t("projectEdit")}</Button>
          {canDelete && <Button variant="ghost" className="text-danger-ink! hover:bg-danger-surface!"
            onClick={() => setDialog("delete")}>{t("projectDelete")}</Button>}
          <Button variant="secondary" className="aria-expanded:border-border-strong aria-expanded:bg-surface-subtle" aria-expanded={detailsOpen}
            aria-controls={detailsOpen ? detailsId : undefined} onClick={() => setDetailsOpen(open => !open)}>
            {t("projectDetails")}
          </Button>
        </div>
      </header>
      <LoadFeedback queries={[members]} />
      <div role="tablist" aria-label={project.name} className="flex flex-wrap items-center gap-1 border-b border-divider pb-1">
        {([
          ["tasks", "projectTabTasks"],
          ["overview", "projectTabOverview"],
          ["docs", "projectTabDocs"],
          ["activity", "projectTabActivity"],
        ] as const).map(([tabKey, labelKey]) => {
          const selected = activeTab === tabKey;
          return (
            <button
              key={tabKey}
              type="button"
              role="tab"
              aria-selected={selected}
              onClick={() => setActiveTab(tabKey)}
              className={`cursor-pointer rounded-control px-3 py-1.5 text-control font-medium transition-colors ${
                selected
                  ? "bg-surface-subtle text-ink shadow-xs ring-1 ring-divider"
                  : "text-muted hover:bg-surface-subtle/60 hover:text-ink"
              }`}
            >
              {t(labelKey)}
            </button>
          );
        })}
      </div>

      {activeTab === "tasks" && (
        <div className={`grid items-start gap-5 ${detailsOpen ? "lg:grid-cols-[minmax(0,1fr)_20rem]" : ""}`}>
          <div className="min-w-0">{!deleting && board}</div>
          {detailsOpen && <aside id={detailsId} aria-label={t("projectDetails")} className="grid min-w-0 gap-4">
            <div className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
              {project.description && <p className="text-[13.5px] whitespace-pre-wrap wrap-anywhere">{project.description}</p>}
              <dl className="grid grid-cols-2 gap-x-4 gap-y-3">
                <div><dt className="text-caption text-muted">{t("projectStatus")}</dt>
                  <dd><Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge></dd></div>
                <div><dt className="text-caption text-muted">{t("projectPriority")}</dt><dd>{projectPriorityLabel(project.priority)}</dd></div>
                {members.data && <div className="col-span-2">
                  <dt className="text-caption text-muted">{t("projectLead")}</dt>
                  <dd className="flex min-w-0 items-center gap-2 wrap-anywhere">
                    {leadMember && <Avatar name={leadMember.name} kind="member" size="xs" avatar={leadMember.avatar} seed={leadMember.userId} />}
                    <span className="min-w-0">{projectLeadLabel(project.lead, members.data.members, members.data.truncated)}</span>
                  </dd>
                </div>}
                <div><dt className="text-caption text-muted">{t("projectStartDate")}</dt><dd><ProjectDate value={project.startDate} /></dd></div>
                <div><dt className="text-caption text-muted">{t("projectTargetDate")}</dt><dd><ProjectDate value={project.targetDate} /></dd></div>
                {!canSwitch && activeWorkflow && (
                  <div className="col-span-2">
                    <dt className="text-caption text-muted">{t("workflows")}</dt>
                    <dd className="mt-0.5 flex min-w-0 flex-wrap items-center gap-1.5 wrap-anywhere">
                      <NavigationLink variant="inline" href={paths.settingsWorkflow(workspace.slug, activeWorkflow.id)} className="min-w-0 wrap-anywhere">
                        {activeWorkflow.name}
                      </NavigationLink>
                      {activeWorkflow.isDefault && <Badge tone="info">{t("workflowDefault")}</Badge>}
                    </dd>
                  </div>
                )}
              </dl>
              {canSwitch && <ProjectWorkflowSwitch project={project} />}
            </div>
            <section aria-labelledby={progressHeading}
              className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 id={progressHeading} className="text-heading font-semibold">{t("projectProgress")}</h2>
                <p className="font-medium tabular-nums">{t("projectPercent", { percent })}</p>
              </div>
              <ProjectProgressBar project={project} />
              <dl className="flex flex-wrap gap-x-6 gap-y-2 tabular-nums">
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
          </aside>}
        </div>
      )}

      {activeTab === "overview" && (
        <div data-project-overview-tab="" className="grid max-w-4xl gap-5">
          <section className="grid gap-2.5 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card)">
            <h2 className="text-heading font-semibold">{t("projectOverviewDescription")}</h2>
            {project.description ? (
              <p className="text-[14px] leading-relaxed whitespace-pre-wrap wrap-anywhere text-ink">{project.description}</p>
            ) : (
              <p className="text-control text-muted">{t("projectOverviewNoDescription")}</p>
            )}
          </section>
          <section className="grid gap-3.5 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card)">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-heading font-semibold">{t("projectOverviewStats")}</h2>
              <p className="font-medium tabular-nums">{t("projectPercent", { percent })}</p>
            </div>
            <ProjectProgressBar project={project} />
            <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
              <div><dt className="text-caption text-muted">{t("projectStatus")}</dt><dd className="mt-1"><Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge></dd></div>
              <div><dt className="text-caption text-muted">{t("projectPriority")}</dt><dd className="mt-1 font-medium">{projectPriorityLabel(project.priority)}</dd></div>
              <div><dt className="text-caption text-muted">{t("projectDoneCount")}</dt><dd className="mt-1 font-medium tabular-nums">{done} / {total}</dd></div>
              <div><dt className="text-caption text-muted">{t("projectTargetDate")}</dt><dd className="mt-1 tabular-nums"><ProjectDate value={project.targetDate} /></dd></div>
            </dl>
            {canSwitch && <ProjectWorkflowSwitch project={project} />}
          </section>
          <ResourcesPanel projectId={project.id} deleting={deleting} />
        </div>
      )}

      {activeTab === "docs" && (
        <Suspense fallback={<LoadFeedback queries={[]} pending />}>
          <ProjectDocsTab projectId={project.id} />
        </Suspense>
      )}

      {activeTab === "activity" && (
        <Suspense fallback={<LoadFeedback queries={[]} pending />}>
          <ProjectActivityTab
            projectId={project.id}
            members={members.data?.members}
            membersTruncated={members.data?.truncated}
          />
        </Suspense>
      )}
      {dialog === "edit" && members.data && <ProjectForm project={project} members={members.data.members}
        membersTruncated={members.data.truncated} canChangeLead={canChangeLead}
        pending={update.isPending} onClose={close} onSave={input => update.mutateAsync({ id: project.id, input })} />}
      {dialog === "members" && members.data && (
        <ProjectMembersDialog
          project={project}
          workspaceMembers={members.data.members}
          canManage={canChangeLead}
          updatingProject={update.isPending}
          onUpdateVisibility={visibility =>
            update.mutateAsync({
              id: project.id,
              input: { visibility } as unknown as Parameters<typeof update.mutateAsync>[0]["input"],
            })}
          onClose={close}
        />
      )}
      {dialog === "delete" && canDelete && <ConfirmDialog title={t("projectConfirmDelete")} cancelLabel={t("cancel")}
        pending={deleting} error={remove.isError && !retained ? errorMessage(remove.error) : undefined}
        onClose={() => { remove.reset(); close(); }} onConfirm={() => onConfirmDelete(retained)}>
        <p className="text-muted">{retained ? t("projectDeleteVisibilityWarning", retained) : t("projectDeleteWarning")}</p>
        {retained && <p className="text-muted" lang="en">{t("projectDeleteVisibilityWarningEn", retained)}</p>}
      </ConfirmDialog>}
    </>
  );
}
