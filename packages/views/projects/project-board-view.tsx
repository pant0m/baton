"use client";

import { paths, type Member, type Project, type ProjectListItem, type UpdateProjectInput, type WorkspaceRole } from "@baton/core";
import { Badge, Icon } from "@baton/ui";
import { t } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { ProjectDate, ProjectIcon, ProjectProgressBar } from "./project-display";
import {
  canArchiveProject, canChangeProjectLead, canDeleteProject, groupProjects, isProjectOverdue, type ProjectGroupBy,
} from "./project-list-model";
import { getProjectVisibility } from "./project-members-dialog";
import {
  ProjectInlineLeadPicker, ProjectInlinePriorityPicker, ProjectInlineStatusPicker, ProjectRowActionsMenu,
} from "./project-row-menu";

export function ProjectBoardView({
  projects,
  groupBy,
  members,
  membersTruncated,
  workspaceSlug,
  role,
  userId,
  pinnedIds,
  onUpdate,
  onTogglePin,
  onCopyLink,
  onCopyMarkdown,
  onEdit,
  onArchive,
  onRestore,
  onDelete,
  onContextMenu,
}: {
  projects: readonly ProjectListItem[];
  groupBy: ProjectGroupBy;
  members: readonly Member[];
  membersTruncated?: boolean;
  workspaceSlug: string;
  role: WorkspaceRole;
  userId: string;
  pinnedIds: ReadonlySet<string>;
  onUpdate: (project: ProjectListItem, input: UpdateProjectInput) => void;
  onTogglePin: (project: ProjectListItem) => void;
  onCopyLink: (project: ProjectListItem) => void;
  onCopyMarkdown: (project: ProjectListItem) => void;
  onEdit: (project: ProjectListItem) => void;
  onArchive?: (project: ProjectListItem) => void;
  onRestore?: (project: ProjectListItem) => void;
  onDelete: (project: ProjectListItem) => void;
  onContextMenu: (project: ProjectListItem, x: number, y: number) => void;
}) {
  const effectiveGroup = groupBy === "none" ? "status" : groupBy;
  const groups = groupProjects(projects, effectiveGroup, members, membersTruncated);

  return (
    <div className="flex min-w-0 items-stretch gap-3 overflow-x-auto pb-2">
      {groups.map(group => (
        <section
          key={group.id}
          role="region"
          aria-label={group.label}
          className="flex min-h-40 min-w-[17rem] max-w-[22rem] flex-1 flex-col gap-2.5 rounded-panel border border-divider/70 bg-surface-subtle/55 p-3"
        >
          <header className="flex items-center justify-between gap-2 px-0.5">
            <h2 className="min-w-0 truncate text-control font-semibold text-ink">{group.label}</h2>
            <span className="shrink-0 rounded-full bg-surface px-2 py-0.5 text-dense font-medium tabular-nums text-muted ring-1 ring-divider">
              {group.projects.length}
            </span>
          </header>
          <ul className="grid gap-2.5">
            {group.projects.map(project => {
              const overdue = isProjectOverdue(project);
              const isPrivate = getProjectVisibility(project as Project & { visibility?: string }) === "private";
              return (
                <li
                  key={project.id}
                  onContextMenu={event => {
                    event.preventDefault();
                    onContextMenu(project, event.clientX, event.clientY);
                  }}
                  className="grid gap-2.5 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card) transition-colors hover:border-border-strong"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <ProjectIcon icon={project.icon} />
                      <NavigationLink
                        variant="title"
                        href={paths.project(workspaceSlug, project.id)}
                        className="min-w-0 font-medium wrap-anywhere"
                      >
                        {project.name}
                      </NavigationLink>
                      {project.archivedAt && (
                        <Badge tone="neutral">{t("projectArchivedBadge")}</Badge>
                      )}
                      {isPrivate && (
                        <Badge tone="warning">
                          <Icon className="size-3 shrink-0">
                            <rect x="5" y="11" width="14" height="10" rx="2" />
                            <path d="M8 11V7a4 4 0 0 1 8 0v4" />
                          </Icon>
                          <span>{t("projectVisibilityPrivateBadge")}</span>
                        </Badge>
                      )}
                    </div>
                    <ProjectRowActionsMenu
                      project={project}
                      workspaceSlug={workspaceSlug}
                      pinned={pinnedIds.has(project.id)}
                      canArchive={canArchiveProject(project, role, userId)}
                      canDelete={canDeleteProject(project, role, userId)}
                      onUpdate={input => onUpdate(project, input)}
                      onTogglePin={() => onTogglePin(project)}
                      onCopyLink={() => onCopyLink(project)}
                      onCopyMarkdown={() => onCopyMarkdown(project)}
                      onEdit={() => onEdit(project)}
                      onArchive={onArchive ? () => onArchive(project) : undefined}
                      onRestore={onRestore ? () => onRestore(project) : undefined}
                      onDelete={() => onDelete(project)}
                    />
                  </div>
                  <div className="grid gap-1 text-caption tabular-nums">
                    <ProjectProgressBar project={project} />
                    <div className="flex items-center justify-between gap-2 text-muted">
                      <span>{t("projectProgressValue", project.progress)}</span>
                      <span>{t("projectPercent", { percent: project.progress.percent })}</span>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider/60 pt-2 text-caption">
                    <div className="flex flex-wrap items-center gap-1.5">
                      {effectiveGroup !== "status" && (
                        <ProjectInlineStatusPicker
                          project={project}
                          onChange={status => onUpdate(project, { status })}
                        />
                      )}
                      {effectiveGroup !== "priority" && (
                        <ProjectInlinePriorityPicker
                          project={project}
                          onChange={priority => onUpdate(project, { priority })}
                        />
                      )}
                    </div>
                    <div className="flex items-center gap-2">
                      {effectiveGroup !== "lead" && (
                        <ProjectInlineLeadPicker
                          project={project}
                          members={members}
                          membersTruncated={membersTruncated}
                          canChangeLead={canChangeProjectLead(project, role, userId)}
                          onChange={lead => onUpdate(project, { lead })}
                        />
                      )}
                      {project.targetDate && (
                        <span className={overdue ? "font-medium text-danger-ink" : "text-muted"}>
                          <ProjectDate value={project.targetDate} />
                        </span>
                      )}
                    </div>
                  </div>
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </div>
  );
}
