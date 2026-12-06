"use client";

import {
  ApiError, DEFAULT_PROJECT_LIST_DISPLAY, membersQueryOptions, paths, pinsQueryOptions, projectFoldersQueryOptions, projectQueryOptions,
  projectsQueryOptions, refreshProjectResources, refreshWorkspaceRepositories, useArchiveProjectMutation,
  useCreatePinMutation, useCreateProjectFolderMutation, useCreateProjectMutation, useDeletePinMutation,
  useDeleteProjectFolderMutation, useReorderProjectFoldersMutation, useDeleteProjectMutation, useRestoreProjectMutation,
  useUpdateProjectFolderMutation, useUpdateProjectMutation, workflowsQueryOptions,
  type Project, type ProjectContents, type ProjectFolder, type ProjectListDisplay, type ProjectListItem,
  type UpdateProjectInput,
} from "@baton/core";
import {
  Badge, Button, Callout, ConfirmDialog, DataTable, Dialog, DialogBody, DialogFooter, DialogForm,
  EmptyState, Field, FolderIcon, Icon, Input, Menu, MoreHorizontalIcon, ProjectBoardIcon, SegmentedControl,
  TableBody, TableCell, TableHead, TableHeaderCell, TableRow, useCopy,
  type MenuItem,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { formatCalendarDate, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { ChiefEmptyAction } from "../shared/chief-empty-action";
import { errorMessage, validationField } from "../shared/error-message";
import { useOptionalIssueView } from "../shared/issue-view-provider";
import { LoadFeedback } from "../shared/load-feedback";
import { ProjectBoardView } from "./project-board-view";
import {
  ProjectDate, ProjectIcon, projectLeadLabel, projectPriorities, projectPriorityLabel,
  ProjectProgressBar, projectStatuses, projectStatusLabel,
} from "./project-display";
import { ProjectForm } from "./project-form";
import {
  canArchiveProject, canChangeProjectLead, canCreateProjectFolder, canDeleteProject, canEditProject, canManageProjectFolder,
  filterProjects, groupProjects, isProjectOverdue, orderedProjectFolders, projectScopeCounts, sortProjects,
  type ProjectColumnKey, type ProjectGroupBy, type ProjectLayout, type ProjectScope,
  type ProjectSortDir, type ProjectSortField,
} from "./project-list-model";
import { getProjectVisibility } from "./project-members-dialog";
import {
  buildProjectActionItems, ProjectInlineLeadPicker, ProjectInlinePriorityPicker,
  ProjectInlineStatusPicker, ProjectRowActionsMenu,
} from "./project-row-menu";

const statusOrder = Object.keys(projectStatuses) as Exclude<Project["status"], "unknown">[];
const priorityOrder = ["urgent", "high", "medium", "low", "none"] as const satisfies readonly Exclude<Project["priority"], "unknown">[];

const toolbarMenuClass = "min-h-8! border border-divider bg-surface! px-2.5! text-control text-ink! shadow-xs hover:border-border-strong hover:bg-surface-subtle!";

type ContextMenuState = { project: ProjectListItem; x: number; y: number };
type FolderDialogState =
  | { type: "create" }
  | { type: "rename"; folder: ProjectFolder }
  | { type: "delete"; folder: ProjectFolder };

export function ProjectsPage() {
  useLanguage();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const queryClient = useQueryClient();
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const { push, replace, pathname, search } = useNavigation();

  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const workflowsQuery = useQuery(workflowsQueryOptions(api, workspace.id));
  const foldersQuery = useQuery({ ...projectFoldersQueryOptions(api, workspace.id), retry: false });
  const pinsQuery = useQuery({ ...pinsQueryOptions(api, workspace.id), retry: false });

  const create = useCreateProjectMutation(api, workspace.id);
  const update = useUpdateProjectMutation(api, workspace.id);
  const archive = useArchiveProjectMutation(api, workspace.id);
  const restore = useRestoreProjectMutation(api, workspace.id);
  const remove = useDeleteProjectMutation(api, workspace.id);
  const reorderFolders = useReorderProjectFoldersMutation(api, workspace.id);
  const createFolder = useCreateProjectFolderMutation(api, workspace.id);
  const updateFolder = useUpdateProjectFolderMutation(api, workspace.id);
  const deleteFolder = useDeleteProjectFolderMutation(api, workspace.id);
  const createPin = useCreatePinMutation(api, workspace.id);
  const deletePin = useDeletePinMutation(api, workspace.id);

  const [creating, setCreating] = useState(false);
  const [editingId, setEditingId] = useState<string>();
  const [deletingProject, setDeletingProject] = useState<ProjectListItem>();
  const [createdFolderIds, setCreatedFolderIds] = useState<string[]>([]);
  const [folderDialog, setFolderDialog] = useState<FolderDialogState>();
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({});
  const [draggingProjectId, setDraggingProjectId] = useState<string | null>(null);
  const [dragOverGroupId, setDragOverGroupId] = useState<string | null>(null);
  const [contextMenu, setContextMenu] = useState<ContextMenuState | null>(null);
  const contextAnchorRef = useRef<HTMLButtonElement>(null);

  const [scope, setScope] = useState<ProjectScope>("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState("");
  const [priorityFilter, setPriorityFilter] = useState("");
  const [leadFilter, setLeadFilter] = useState("");

  const issueView = useOptionalIssueView(workspace.id);
  const [localDisplay, setLocalDisplay] = useState<ProjectListDisplay>(DEFAULT_PROJECT_LIST_DISPLAY);
  const display = issueView?.projectList ?? localDisplay;
  const setDisplay = (patch: Partial<ProjectListDisplay>) => {
    if (issueView) issueView.setProjectListDisplay(patch);
    else setLocalDisplay(current => ({ ...current, ...patch }));
  };
  const { layout, groupBy, sortField, sortDir } = display;
  const visibleColumns: readonly ProjectColumnKey[] = display.columns;
  const setLayout = (next: ProjectLayout) => setDisplay({ layout: next });
  const setGroupBy = (next: ProjectGroupBy | ((current: ProjectGroupBy) => ProjectGroupBy)) =>
    setDisplay({ groupBy: typeof next === "function" ? next(groupBy) : next });
  const setSortField = (next: ProjectSortField) => setDisplay({ sortField: next });
  const setSortDir = (next: ProjectSortDir | ((current: ProjectSortDir) => ProjectSortDir)) =>
    setDisplay({ sortDir: typeof next === "function" ? next(sortDir) : next });
  const setVisibleColumns = (next: readonly ProjectColumnKey[] | ((current: readonly ProjectColumnKey[]) => readonly ProjectColumnKey[])) =>
    setDisplay({ columns: [...(typeof next === "function" ? next(visibleColumns) : next)] });

  const [linkingResource, setLinkingResource] = useState(false);
  const [actionNotice, setActionNotice] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const [resourceLinkError, setResourceLinkError] = useState<{
    projectId: string;
    projectName: string;
    message: string;
  }>();

  const editingProjectQuery = useQuery({
    ...projectQueryOptions(api, workspace.id, editingId ?? ""),
    enabled: Boolean(editingId),
    retry: false,
  });

  const projects = projectsQuery.data?.projects;
  const members = membersQuery.data?.members;
  const workflows = workflowsQuery.data?.workflows;
  const folders = useMemo(() => foldersQuery.data?.folders ?? [], [foldersQuery.data?.folders]);
  const canCreateFolder = canCreateProjectFolder(workspace.role);
  const canEdit = canEditProject(workspace.role);

  const pinnedIds = useMemo(
    () => new Set((pinsQuery.data?.pins ?? []).filter(pin => pin.itemType === "project").map(pin => pin.itemId)),
    [pinsQuery.data?.pins],
  );

  useEffect(() => {
    if (!members || !workflows?.length) return;
    const params = new URLSearchParams(search);
    if (params.get("new") === "1") {
      if (canEdit) setCreating(true);
      params.delete("new");
      const next = params.toString();
      replace(next ? `${pathname}?${next}` : pathname);
    }
  }, [canEdit, members, pathname, replace, search, workflows]);

  const scopeCounts = useMemo(() => projectScopeCounts(projects ?? []), [projects]);

  const filteredProjects = useMemo(() => {
    if (!projects) return undefined;
    const narrowed = filterProjects(projects, {
      scope,
      search: searchQuery,
      status: statusFilter,
      priority: priorityFilter,
      lead: leadFilter,
    });
    return sortProjects(narrowed, sortField, sortDir);
  }, [leadFilter, priorityFilter, projects, scope, searchQuery, sortDir, sortField, statusFilter]);

  const hasPropertyFilters = Boolean(searchQuery.trim() || statusFilter || priorityFilter || leadFilter);
  const hasActiveFilters = hasPropertyFilters || scope !== "all";
  const visibleCreatedFolderIds = hasPropertyFilters ? undefined : createdFolderIds;
  const lastCreatedFolder = folders.find(folder => folder.id === createdFolderIds.at(-1));
  const showColumn = (key: ProjectColumnKey) => visibleColumns.includes(key);
  const toggleColumn = (key: ProjectColumnKey) => {
    setVisibleColumns(current =>
      current.includes(key) ? current.filter(item => item !== key) : [...current, key],
    );
  };

  function toggleSort(field: Exclude<ProjectSortField, "default">) {
    if (sortField === field) {
      setSortDir(current => (current === "asc" ? "desc" : "asc"));
    } else {
      setSortField(field);
      setSortDir(field === "updatedAt" || field === "progress" ? "desc" : "asc");
    }
  }

  function resetFilters() {
    setScope("all");
    setSearchQuery("");
    setStatusFilter("");
    setPriorityFilter("");
    setLeadFilter("");
  }

  function flashNotice(message: string) {
    setActionNotice(message);
  }

  function handleInlineUpdate(project: ProjectListItem, input: UpdateProjectInput) {
    setActionError(undefined);
    void update.mutateAsync({ id: project.id, input }).catch(cause => {
      setActionError(errorMessage(cause));
    });
  }

  function handleArchive(project: ProjectListItem) {
    setActionError(undefined);
    void archive.mutateAsync({ id: project.id }).then(
      ({ pausedAutopilotIds }) => {
        flashNotice(pausedAutopilotIds.length > 0
          ? t("projectArchivedPausedAutopilots", { count: pausedAutopilotIds.length })
          : t("projectArchivedNotice"));
      },
      cause => setActionError(errorMessage(cause)),
    );
  }

  function handleRestore(project: ProjectListItem) {
    setActionError(undefined);
    void restore.mutateAsync({ id: project.id }).then(
      () => flashNotice(t("projectRestoredNotice")),
      cause => setActionError(errorMessage(cause)),
    );
  }

  function handleTogglePin(project: ProjectListItem) {
    setActionError(undefined);
    const pinned = pinnedIds.has(project.id);
    const work = pinned
      ? deletePin.mutateAsync({ itemType: "project", itemId: project.id })
      : createPin.mutateAsync({ itemType: "project", itemId: project.id });
    void work.catch(cause => setActionError(errorMessage(cause)));
  }

  function handleCopyLink(project: ProjectListItem, markdown = false) {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    const url = `${base}${paths.project(workspace.slug, project.id)}`;
    const payload = markdown ? `[${project.name}](${url})` : url;
    void copy(payload).then(ok => {
      if (ok) flashNotice(t(markdown ? "projectMarkdownCopied" : "projectLinkCopied"));
    });
  }

  function handleConfirmDelete(acknowledgement?: ProjectContents) {
    if (!deletingProject) return;
    const targetId = deletingProject.id;
    void remove.mutateAsync({ id: targetId, acknowledgement }).then(
      () => {
        setDeletingProject(undefined);
      },
      () => {
        // Error surfaced in ConfirmDialog via remove.error.
      },
    );
  }

  const deleteErrorDetails = deletingProject && remove.variables?.id === deletingProject.id && remove.error instanceof ApiError
    ? remove.error.details
    : undefined;
  const retained = deleteErrorDetails && "tasks" in deleteErrorDetails ? deleteErrorDetails : undefined;

  const leadFilterLabel = !leadFilter
    ? t("projectFilterAllLeads")
    : leadFilter === "none"
      ? `${t("projectLead")}: ${t("projectFilterNoLead")}`
      : `${t("projectLead")}: ${projectLeadLabel({ type: "member", id: leadFilter.slice("member:".length) }, members ?? [], membersQuery.data?.truncated)}`;

  const displayMenuItems: MenuItem[] = [
    {
      id: "group-none", group: t("projectGroupByLabel"), label: t("projectGroupNone"),
      selected: groupBy === "none", onSelect: () => setGroupBy("none"),
    },
    {
      id: "group-folder", group: t("projectGroupByLabel"), label: t("projectGroupFolder"),
      selected: groupBy === "folder", onSelect: () => setGroupBy("folder"),
    },
    {
      id: "group-status", group: t("projectGroupByLabel"), label: t("projectStatus"),
      selected: groupBy === "status", onSelect: () => setGroupBy("status"),
    },
    {
      id: "group-priority", group: t("projectGroupByLabel"), label: t("projectPriority"),
      selected: groupBy === "priority", onSelect: () => setGroupBy("priority"),
    },
    {
      id: "group-lead", group: t("projectGroupByLabel"), label: t("projectLead"),
      selected: groupBy === "lead", onSelect: () => setGroupBy("lead"),
    },
    {
      id: "sort-default", group: t("projectSortByLabel"), label: t("projectSortDefault"),
      selected: sortField === "default", onSelect: () => setSortField("default"),
    },
    {
      id: "sort-name", group: t("projectSortByLabel"), label: t("projectName"),
      selected: sortField === "name", onSelect: () => toggleSort("name"),
    },
    {
      id: "sort-status", group: t("projectSortByLabel"), label: t("projectStatus"),
      selected: sortField === "status", onSelect: () => toggleSort("status"),
    },
    {
      id: "sort-priority", group: t("projectSortByLabel"), label: t("projectPriority"),
      selected: sortField === "priority", onSelect: () => toggleSort("priority"),
    },
    {
      id: "sort-progress", group: t("projectSortByLabel"), label: t("projectProgress"),
      selected: sortField === "progress", onSelect: () => toggleSort("progress"),
    },
    {
      id: "sort-target", group: t("projectSortByLabel"), label: t("projectTargetDate"),
      selected: sortField === "targetDate", onSelect: () => toggleSort("targetDate"),
    },
    {
      id: "sort-updated", group: t("projectSortByLabel"), label: t("projectSortUpdated"),
      selected: sortField === "updatedAt", onSelect: () => toggleSort("updatedAt"),
    },
    ...(layout === "table" ? ([
      {
        id: "col-priority", group: t("projectColumnsLabel"), label: t("projectPriority"),
        checked: showColumn("priority"), onSelect: () => toggleColumn("priority"),
      },
      {
        id: "col-lead", group: t("projectColumnsLabel"), label: t("projectLead"),
        checked: showColumn("lead"), onSelect: () => toggleColumn("lead"),
      },
      {
        id: "col-progress", group: t("projectColumnsLabel"), label: t("projectProgress"),
        checked: showColumn("progress"), onSelect: () => toggleColumn("progress"),
      },
      {
        id: "col-start", group: t("projectColumnsLabel"), label: t("projectStartDate"),
        checked: showColumn("startDate"), onSelect: () => toggleColumn("startDate"),
      },
      {
        id: "col-target", group: t("projectColumnsLabel"), label: t("projectTargetDate"),
        checked: showColumn("targetDate"), onSelect: () => toggleColumn("targetDate"),
      },
      {
        id: "col-updated", group: t("projectColumnsLabel"), label: t("projectUpdatedAt"),
        checked: showColumn("updatedAt"), onSelect: () => toggleColumn("updatedAt"),
      },
    ] satisfies MenuItem[]) : []),
  ];

  const createButton = canEdit && <Button disabled={!members || !workflows?.length} onClick={() => {
    setResourceLinkError(undefined);
    setCreating(true);
  }}>{t("projectCreate")}</Button>;

  const tableGroups = useMemo(() => {
    if (!filteredProjects || groupBy === "none") return null;
    if (groupBy !== "folder" && filteredProjects.length === 0) return null;
    return groupProjects(filteredProjects, groupBy, members ?? [], membersQuery.data?.truncated, folders, {
      includeEmptyFolders: groupBy === "folder" && !hasActiveFilters,
      createdFolderIds: visibleCreatedFolderIds,
    });
  }, [filteredProjects, folders, groupBy, hasActiveFilters, visibleCreatedFolderIds, members, membersQuery.data?.truncated]);

  const visibleFolders = tableGroups?.flatMap(group => group.folder ? [group.folder.id] : []) ?? [];
  function moveFolder(source: string, target: string | undefined) {
    if (!target || source === target || reorderFolders.isPending) return;
    const folderOrder = orderedProjectFolders(folders).map(folder => folder.id);
    const from = folderOrder.indexOf(source);
    const targetIndex = folderOrder.indexOf(target);
    if (from < 0 || targetIndex < 0) return;
    const next = [...folderOrder];
    next.splice(from, 1);
    next.splice(targetIndex, 0, source);
    reorderFolders.mutate(next);
  }

  function renderFolderHeader(folder: ProjectFolder, heading: ReactNode) {
    const index = visibleFolders.indexOf(folder.id);
    const previous = visibleFolders[index - 1];
    const next = visibleFolders[index + 1];
    const draggable = canCreateFolder && !reorderFolders.isPending;
    return <header className="flex items-center justify-between gap-2" draggable={draggable}
      onDragStart={event => {
        if (!draggable) return;
        event.dataTransfer.setData("application/x-baton-project-folder-id", folder.id);
        event.dataTransfer.effectAllowed = "move";
      }}
      onDragOver={event => {
        if (!draggable || !event.dataTransfer.types?.includes("application/x-baton-project-folder-id")) return;
        event.preventDefault();
        event.stopPropagation();
        event.dataTransfer.dropEffect = "move";
      }}
      onDrop={event => {
        const source = event.dataTransfer.getData("application/x-baton-project-folder-id");
        if (!draggable || !source) return;
        event.preventDefault();
        event.stopPropagation();
        moveFolder(source, folder.id);
      }}>
      {heading}
      {canManageProjectFolder(folder, workspace.role, me.user.id) && (
        <Menu
          label={t("projectFolderActionsNamed", { name: folder.name })}
          icon={<MoreHorizontalIcon />}
          triggerClassName="size-7! px-0! text-muted hover:text-ink"
          panelClassName="end-0 w-44"
          items={[
            ...(canCreateFolder ? ([
              { id: "move-up", label: t("projectFolderMoveUp"), disabled: !previous || reorderFolders.isPending, onSelect: () => moveFolder(folder.id, previous) },
              { id: "move-down", label: t("projectFolderMoveDown"), disabled: !next || reorderFolders.isPending, onSelect: () => moveFolder(folder.id, next) },
            ] satisfies MenuItem[]) : []),
            {
              id: "rename-folder",
              label: t("projectFolderRename"),
              onSelect: () => setFolderDialog({ type: "rename", folder }),
            },
            {
              id: "delete-folder",
              label: t("projectFolderDelete"),
              danger: true,
              separatorBefore: true,
              onSelect: () => {
                deleteFolder.reset();
                setFolderDialog({ type: "delete", folder });
              },
            },
          ]}
        />
      )}
    </header>;
  }

  function toggleGroupCollapsed(groupId: string) {
    setCollapsedGroups(current => ({ ...current, [groupId]: !current[groupId] }));
  }

  function handleDropOnFolderGroup(groupId: string, folderId: string | null, rawProjectId: string) {
    setDragOverGroupId(null);
    setDraggingProjectId(null);
    const projectId = rawProjectId || draggingProjectId;
    if (!projectId || !projects) return;
    const dragged = projects.find(item => item.id === projectId);
    if (!dragged || dragged.folderId === folderId) return;
    handleInlineUpdate(dragged, { folderId });
    // Expand the target folder if it was collapsed so the moved project is visible.
    if (collapsedGroups[groupId]) {
      setCollapsedGroups(current => ({ ...current, [groupId]: false }));
    }
  }

  function renderSortableHeader(field: Exclude<ProjectSortField, "default">, label: string) {
    const active = sortField === field;
    return (
      <TableHeaderCell key={field} aria-sort={active ? (sortDir === "asc" ? "ascending" : "descending") : undefined}>
        <button
          type="button"
          onClick={() => toggleSort(field)}
          className="inline-flex cursor-pointer items-center gap-1 font-medium text-muted transition-colors hover:text-ink"
        >
          <span>{label}</span>
          {active && <span aria-hidden="true" className="text-[10px]">{sortDir === "asc" ? "↑" : "↓"}</span>}
        </button>
      </TableHeaderCell>
    );
  }

  function renderTable(rows: readonly ProjectListItem[], dragToFolder = false) {
    const draggableRows = canEdit && dragToFolder;
    return (
      <DataTable>
        <TableHead>
          {renderSortableHeader("name", t("projectName"))}
          {renderSortableHeader("status", t("projectStatus"))}
          {showColumn("priority") && renderSortableHeader("priority", t("projectPriority"))}
          {showColumn("lead") && <TableHeaderCell>{t("projectLead")}</TableHeaderCell>}
          {showColumn("progress") && renderSortableHeader("progress", t("projectProgress"))}
          {showColumn("startDate") && renderSortableHeader("startDate", t("projectStartDate"))}
          {showColumn("targetDate") && renderSortableHeader("targetDate", t("projectTargetDate"))}
          {showColumn("updatedAt") && renderSortableHeader("updatedAt", t("projectUpdatedAt"))}
          <TableHeaderCell><span className="sr-only">{t("projectRowActions")}</span></TableHeaderCell>
        </TableHead>
        <TableBody>
          {rows.map(project => {
            const overdue = isProjectOverdue(project);
            return (
              <TableRow
                key={project.id}
                draggable={draggableRows}
                className={draggableRows ? "cursor-grab active:cursor-grabbing" : undefined}
                onDragStart={draggableRows ? event => {
                  event.dataTransfer.effectAllowed = "move";
                  event.dataTransfer.setData("application/x-baton-project-id", project.id);
                  event.dataTransfer.setData("text/plain", project.id);
                  setDraggingProjectId(project.id);
                } : undefined}
                onDragEnd={draggableRows ? () => {
                  setDraggingProjectId(null);
                  setDragOverGroupId(null);
                } : undefined}
                onContextMenu={event => {
                  event.preventDefault();
                  setContextMenu({ project, x: event.clientX, y: event.clientY });
                }}
              >
                <TableHeaderCell scope="row" className="wrap-anywhere">
                  <div className="flex flex-wrap items-center gap-2">
                    <ProjectIcon icon={project.icon} />
                    <NavigationLink variant="title" href={paths.project(workspace.slug, project.id)}>{project.name}</NavigationLink>
                    {project.archivedAt && (
                      <Badge tone="neutral">{t("projectArchivedBadge")}</Badge>
                    )}
                    {getProjectVisibility(project as Project & { visibility?: string }) === "private" && (
                      <Badge tone="warning">
                        <Icon className="size-3 shrink-0">
                          <rect x="5" y="11" width="14" height="10" rx="2" />
                          <path d="M8 11V7a4 4 0 0 1 8 0v4" />
                        </Icon>
                        <span>{t("projectVisibilityPrivateBadge")}</span>
                      </Badge>
                    )}
                  </div>
                </TableHeaderCell>
                <TableCell className="whitespace-nowrap">
                  <ProjectInlineStatusPicker
                    project={project}
                    readOnly={!canEdit}
                    onChange={status => handleInlineUpdate(project, { status })}
                  />
                </TableCell>
                {showColumn("priority") && (
                  <TableCell className="whitespace-nowrap">
                    <ProjectInlinePriorityPicker
                      project={project}
                      readOnly={!canEdit}
                      onChange={priority => handleInlineUpdate(project, { priority })}
                    />
                  </TableCell>
                )}
                {showColumn("lead") && (
                  <TableCell className="wrap-anywhere">
                    {members ? (
                      <ProjectInlineLeadPicker
                        project={project}
                        members={members}
                        membersTruncated={membersQuery.data?.truncated}
                        canChangeLead={canChangeProjectLead(project, workspace.role, me.user.id)}
                        onChange={lead => handleInlineUpdate(project, { lead })}
                      />
                    ) : null}
                  </TableCell>
                )}
                {showColumn("progress") && (
                  <TableCell className="text-caption whitespace-nowrap tabular-nums">
                    <div className="grid gap-1">
                      <ProjectProgressBar project={project} />
                      <span>{t("projectProgressValue", project.progress)}</span>
                      {project.progress.cancelled !== 0 && (
                        <span className="text-muted">
                          {t("projectCancelledCount", { count: project.progress.cancelled })}
                        </span>
                      )}
                    </div>
                  </TableCell>
                )}
                {showColumn("startDate") && (
                  <TableCell className="whitespace-nowrap tabular-nums text-muted">
                    <ProjectDate value={project.startDate} />
                  </TableCell>
                )}
                {showColumn("targetDate") && (
                  <TableCell className={`whitespace-nowrap tabular-nums ${overdue ? "font-medium text-danger-ink" : "text-muted"}`}>
                    <span className="inline-flex items-center gap-1.5">
                      <ProjectDate value={project.targetDate} />
                      {overdue && <Badge tone="danger">{t("projectOverdue")}</Badge>}
                    </span>
                  </TableCell>
                )}
                {showColumn("updatedAt") && (
                  <TableCell className="whitespace-nowrap tabular-nums text-muted">
                    <time dateTime={project.updatedAt}>{formatCalendarDate(project.updatedAt.slice(0, 10))}</time>
                  </TableCell>
                )}
                <TableCell className="w-10 text-right">
                  <ProjectRowActionsMenu
                    project={project}
                    workspaceSlug={workspace.slug}
                    pinned={pinnedIds.has(project.id)}
                    folders={folders}
                    canEdit={canEdit}
                    canArchive={canArchiveProject(project, workspace.role, me.user.id)}
                    canDelete={canDeleteProject(project, workspace.role, me.user.id)}
                    onUpdate={input => handleInlineUpdate(project, input)}
                    onTogglePin={() => handleTogglePin(project)}
                    onCopyLink={() => handleCopyLink(project, false)}
                    onCopyMarkdown={() => handleCopyLink(project, true)}
                    onEdit={() => setEditingId(project.id)}
                    onArchive={() => handleArchive(project)}
                    onRestore={() => handleRestore(project)}
                    onDelete={() => {
                      remove.reset();
                      setDeletingProject(project);
                    }}
                  />
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </DataTable>
    );
  }

  return (
    <section className="mx-auto grid max-w-6xl min-w-0 gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-title font-semibold tracking-tight">{t("projects")}</h1>
          {!!projects?.length && (
            <SegmentedControl
              label={t("projectScopeLabel")}
              value={scope}
              onChange={setScope}
              options={[
                { value: "all", label: t("projectScopeAll"), count: scopeCounts.all },
                { value: "active", label: t("projectScopeActive"), count: scopeCounts.active },
                { value: "closed", label: t("projectScopeClosed"), count: scopeCounts.closed },
                { value: "archived", label: t("projectScopeArchived"), count: scopeCounts.archived },
              ]}
            />
          )}
        </div>
        {projects?.length !== 0 && (
          <div className="flex flex-wrap items-center gap-2">
            {canCreateFolder && (
              <Button variant="secondary" onClick={() => setFolderDialog({ type: "create" })}>
                {t("projectFolderCreate")}
              </Button>
            )}
            {createButton}
          </div>
        )}
      </header>

      <LoadFeedback queries={[projectsQuery, membersQuery, workflowsQuery]} />

      {lastCreatedFolder && (groupBy !== "folder" || hasPropertyFilters) && <Callout tone="info">
        <div className="flex flex-wrap items-center gap-2">
          <span>{t("projectFolderCreated", { name: lastCreatedFolder.name })}</span>
          <Button size="sm" variant="secondary" onClick={() => {
            if (hasPropertyFilters) resetFilters();
            setGroupBy("folder");
          }}>{t("projectFolderReveal")}</Button>
        </div>
      </Callout>}
      {reorderFolders.isError && <Callout tone="warning" role="alert">{errorMessage(reorderFolders.error)}</Callout>}
      {actionNotice && (
        <p role="status" className="justify-self-start rounded-control border border-divider bg-surface px-3 py-1.5 text-caption text-ink shadow-xs">
          {actionNotice}
        </p>
      )}
      {actionError && (
        <Callout tone="warning" role="alert">{actionError}</Callout>
      )}
      {resourceLinkError && (
        <Callout tone="warning" role="alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{t("projectResourceLinkFailed", { name: resourceLinkError.projectName, error: resourceLinkError.message })}</span>
            <div className="flex flex-wrap items-center gap-2">
              <NavigationLink href={paths.project(workspace.slug, resourceLinkError.projectId)}>
                {t("projectOpenCreated")}
              </NavigationLink>
              <Button variant="ghost" size="sm" onClick={() => setResourceLinkError(undefined)}>
                {t("close")}
              </Button>
            </div>
          </div>
        </Callout>
      )}

      {projectsQuery.data?.truncated && <p className="text-caption text-muted">{t("projectsTruncated")}</p>}

      {projects?.length === 0 && (
        <EmptyState
          icon={<ProjectBoardIcon />}
          title={t("projectEmptyTitle")}
          description={t("projectEmpty")}
          action={(
            <div className="flex flex-wrap items-center justify-center gap-2">
              {createButton}
              <ChiefEmptyAction prompt={t("emptyAskChiefProjectPrompt")} />
            </div>
          )}
        />
      )}

      {!!projects?.length && (
        <div className="flex flex-wrap items-center gap-2">
          <div className="min-w-44 flex-1 sm:max-w-64">
            <Input
              type="search"
              className="h-8!"
              aria-label={t("projectSearchPlaceholder")}
              placeholder={t("projectSearchPlaceholder")}
              value={searchQuery}
              onChange={event => setSearchQuery(event.currentTarget.value)}
            />
          </div>
          <Menu
            label={statusFilter ? `${t("projectStatus")}: ${projectStatusLabel(statusFilter as Project["status"])}` : t("projectFilterAllStatuses")}
            triggerClassName={toolbarMenuClass}
            panelClassName="end-0 w-44"
            items={[
              { id: "all", label: t("projectFilterAllStatuses"), selected: statusFilter === "", onSelect: () => setStatusFilter("") },
              ...statusOrder.map(st => ({
                id: st,
                label: projectStatusLabel(st),
                selected: statusFilter === st,
                onSelect: () => setStatusFilter(st),
              })),
            ]}
          />
          <Menu
            label={priorityFilter ? `${t("projectPriority")}: ${projectPriorityLabel(priorityFilter as Project["priority"])}` : t("projectFilterAllPriorities")}
            triggerClassName={toolbarMenuClass}
            panelClassName="end-0 w-44"
            items={[
              { id: "all", label: t("projectFilterAllPriorities"), selected: priorityFilter === "", onSelect: () => setPriorityFilter("") },
              ...priorityOrder.map(pr => ({
                id: pr,
                label: t(projectPriorities[pr]),
                selected: priorityFilter === pr,
                onSelect: () => setPriorityFilter(pr),
              })),
            ]}
          />
          {members && (
            <Menu
              label={leadFilterLabel}
              triggerClassName={toolbarMenuClass}
              panelClassName="end-0 w-48"
              items={[
                { id: "all", label: t("projectFilterAllLeads"), selected: leadFilter === "", onSelect: () => setLeadFilter("") },
                { id: "none", label: t("projectFilterNoLead"), selected: leadFilter === "none", onSelect: () => setLeadFilter("none") },
                ...members.map(member => {
                  const key = `member:${member.userId}`;
                  return {
                    id: key,
                    label: member.name,
                    selected: leadFilter === key,
                    onSelect: () => setLeadFilter(key),
                  };
                }),
              ]}
            />
          )}
          {hasActiveFilters && (
            <Button variant="ghost" size="sm" onClick={resetFilters}>
              {t("projectFilterReset")}
            </Button>
          )}
          <div className="flex flex-wrap items-center gap-1.5 sm:ms-auto">
            {sortField !== "default" && (
              <Button
                variant="secondary"
                size="sm"
                aria-label={t("projectSortDirection")}
                title={t("projectSortDirection")}
                onClick={() => setSortDir(current => (current === "asc" ? "desc" : "asc"))}
              >
                {sortDir === "asc" ? "↑" : "↓"}
              </Button>
            )}
            {folders.length > 0 && (
              <Button
                variant={groupBy === "folder" ? "secondary" : "ghost"}
                size="sm"
                aria-pressed={groupBy === "folder"}
                onClick={() => setGroupBy(current => (current === "folder" ? "none" : "folder"))}
              >
                <FolderIcon className="size-3.5 shrink-0" />
                <span>{t("projectGroupFolder")}</span>
              </Button>
            )}
            <SegmentedControl
              label={t("projectLayoutLabel")}
              value={layout}
              onChange={setLayout}
              options={[
                { value: "table", label: t("projectLayoutTable") },
                { value: "board", label: t("projectLayoutBoard") },
              ]}
            />
            <Menu
              label={t("projectDisplayButton")}
              triggerClassName={toolbarMenuClass}
              panelClassName="end-0 w-52"
              items={displayMenuItems}
            />
          </div>
        </div>
      )}

      {!!projects?.length && filteredProjects?.length === 0 && !tableGroups?.length && (
        <EmptyState
          icon={<ProjectBoardIcon />}
          title={t("projectFilterEmptyTitle")}
          description={t("projectFilterEmptyDesc")}
          action={hasActiveFilters ? (
            <Button variant="secondary" size="sm" onClick={resetFilters}>{t("projectFilterReset")}</Button>
          ) : undefined}
        />
      )}

      {!!filteredProjects?.length && layout === "table" && !tableGroups && renderTable(filteredProjects)}

      {layout === "table" && !!tableGroups?.length && (
        <div className="grid gap-5">
          {tableGroups.map(group => {
            const isFolderGroup = groupBy === "folder";
            const collapsed = isFolderGroup && Boolean(collapsedGroups[group.id]);
            const dropZone = isFolderGroup && canEdit;
            const dropActive = dropZone && dragOverGroupId === group.id;
            const folder = group.folder ?? null;

            const heading = <div className="flex min-w-0 items-center gap-2">
              {isFolderGroup ? (
                <h2 className="min-w-0 text-control font-semibold text-ink">
                  <button
                    type="button"
                    aria-expanded={!collapsed}
                    onClick={() => toggleGroupCollapsed(group.id)}
                    className="inline-flex min-w-0 cursor-pointer items-center gap-1.5 rounded-control px-1 py-0.5 text-left transition-colors hover:bg-surface-subtle"
                  >
                    <span aria-hidden="true" className="text-caption text-muted">{collapsed ? "▸" : "▾"}</span>
                    {folder && <FolderIcon className="size-4 shrink-0 text-muted" />}
                    <span className="truncate">{group.label}</span>
                  </button>
                </h2>
              ) : (
                <h2 className="text-control font-semibold text-ink">{group.label}</h2>
              )}
              <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense font-medium tabular-nums text-muted ring-1 ring-divider">
                {group.projects.length}
              </span>
            </div>;
            return (
              <section
                key={group.id}
                role="region"
                aria-label={group.label}
                onDragOver={dropZone ? event => {
                  if (event.dataTransfer.types?.includes("application/x-baton-project-folder-id")) return;
                  event.preventDefault();
                  event.dataTransfer.dropEffect = "move";
                  if (dragOverGroupId !== group.id) setDragOverGroupId(group.id);
                } : undefined}
                onDragLeave={dropZone ? event => {
                  if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
                    setDragOverGroupId(current => (current === group.id ? null : current));
                  }
                } : undefined}
                onDrop={dropZone ? event => {
                  event.preventDefault();
                  handleDropOnFolderGroup(
                    group.id,
                    folder ? folder.id : null,
                    event.dataTransfer.getData("application/x-baton-project-id"),
                  );
                } : undefined}
                className={`grid gap-2 transition-colors ${
                  dropActive ? "rounded-panel bg-surface-subtle/60 p-2 -m-2 ring-2 ring-action/50" : ""
                }`}
              >
                {folder ? renderFolderHeader(folder, heading) : <header>{heading}</header>}
                {!collapsed && (
                  group.projects.length > 0
                    ? renderTable(group.projects, isFolderGroup)
                    : (
                      <p className="rounded-panel border border-dashed border-divider px-4 py-3 text-caption text-muted">
                        {t("projectFolderEmpty")}
                      </p>
                    )
                )}
              </section>
            );
          })}
        </div>
      )}

      {filteredProjects && (filteredProjects.length > 0 || !!tableGroups?.length) && layout === "board" && (
        <ProjectBoardView
          projects={filteredProjects}
          folders={folders}
          includeEmptyFolders={groupBy === "folder" && !hasActiveFilters}
          createdFolderIds={visibleCreatedFolderIds}
          renderFolderHeader={renderFolderHeader}
          groupBy={groupBy}
          members={members ?? []}
          membersTruncated={membersQuery.data?.truncated}
          workspaceSlug={workspace.slug}
          role={workspace.role}
          userId={me.user.id}
          pinnedIds={pinnedIds}
          onUpdate={handleInlineUpdate}
          onTogglePin={handleTogglePin}
          onCopyLink={item => handleCopyLink(item, false)}
          onCopyMarkdown={item => handleCopyLink(item, true)}
          onEdit={item => setEditingId(item.id)}
          onArchive={handleArchive}
          onRestore={handleRestore}
          onDelete={item => {
            remove.reset();
            setDeletingProject(item);
          }}
          onContextMenu={(item, x, y) => setContextMenu({ project: item, x, y })}
        />
      )}

      <button ref={contextAnchorRef} type="button" tabIndex={-1} aria-hidden="true" className="sr-only" />
      {contextMenu && contextAnchorRef.current && (
        <Menu
          label={t("projectRowActionsNamed", { name: contextMenu.project.name })}
          anchor={{ trigger: contextAnchorRef.current, point: { x: contextMenu.x, y: contextMenu.y } }}
          onDismiss={() => setContextMenu(null)}
          items={buildProjectActionItems({
            project: contextMenu.project,
            workspaceSlug: workspace.slug,
            pinned: pinnedIds.has(contextMenu.project.id),
            folders,
            canEdit,
            canArchive: canArchiveProject(contextMenu.project, workspace.role, me.user.id),
            canDelete: canDeleteProject(contextMenu.project, workspace.role, me.user.id),
            onUpdate: input => handleInlineUpdate(contextMenu.project, input),
            onTogglePin: () => handleTogglePin(contextMenu.project),
            onCopyLink: () => handleCopyLink(contextMenu.project, false),
            onCopyMarkdown: () => handleCopyLink(contextMenu.project, true),
            onEdit: () => setEditingId(contextMenu.project.id),
            onArchive: () => handleArchive(contextMenu.project),
            onRestore: () => handleRestore(contextMenu.project),
            onDelete: () => {
              remove.reset();
              setDeletingProject(contextMenu.project);
            },
          })}
        />
      )}

      {creating && members && workflows && (
        <ProjectForm
          members={members}
          workflows={workflows}
          pending={create.isPending || linkingResource}
          onClose={() => setCreating(false)}
          onSave={async (input, initialResource) => {
            setResourceLinkError(undefined);
            const project = await create.mutateAsync(input);
            if (initialResource) {
              setLinkingResource(true);
              try {
                await api.addProjectResource(project.id, initialResource);
                await Promise.all([
                  refreshProjectResources(queryClient, workspace.id, project.id),
                  refreshWorkspaceRepositories(queryClient, workspace.id),
                ]);
              } catch (cause) {
                setResourceLinkError({
                  projectId: project.id,
                  projectName: project.name,
                  message: errorMessage(cause),
                });
                return;
              } finally {
                setLinkingResource(false);
              }
            }
            push(paths.project(workspace.slug, project.id));
          }}
        />
      )}

      {editingId && editingProjectQuery.data && members && (
        <ProjectForm
          project={editingProjectQuery.data}
          members={members}
          membersTruncated={membersQuery.data?.truncated}
          canChangeLead={canChangeProjectLead(editingProjectQuery.data, workspace.role, me.user.id)}
          pending={update.isPending}
          onClose={() => setEditingId(undefined)}
          onSave={input => update.mutateAsync({ id: editingProjectQuery.data.id, input })}
        />
      )}

      {deletingProject && (
        <ConfirmDialog
          title={t("projectConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={remove.isPending}
          error={remove.isError && !retained ? errorMessage(remove.error) : undefined}
          onClose={() => {
            remove.reset();
            setDeletingProject(undefined);
          }}
          onConfirm={() => handleConfirmDelete(retained)}
        >
          <p className="text-muted">
            {retained ? t("projectDeleteVisibilityWarning", retained) : t("projectDeleteWarning")}
          </p>
        </ConfirmDialog>
      )}

      {(folderDialog?.type === "create" || folderDialog?.type === "rename") && (
        <ProjectFolderDialog
          folder={folderDialog.type === "rename" ? folderDialog.folder : undefined}
          pending={createFolder.isPending || updateFolder.isPending}
          onClose={() => setFolderDialog(undefined)}
          onSave={async name => {
            if (folderDialog.type === "rename") {
              await updateFolder.mutateAsync({ id: folderDialog.folder.id, input: { name } });
            } else {
              const created = await createFolder.mutateAsync({ name });
              setCreatedFolderIds(current => [...current, created.id]);
              if (groupBy === "none") setGroupBy("folder");
            }
          }}
        />
      )}

      {folderDialog?.type === "delete" && (
        <ConfirmDialog
          title={t("projectFolderConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteFolder.isPending}
          error={deleteFolder.isError ? errorMessage(deleteFolder.error) : undefined}
          onClose={() => {
            deleteFolder.reset();
            setFolderDialog(undefined);
          }}
          onConfirm={() => {
            void deleteFolder.mutateAsync(folderDialog.folder.id).then(() => {
              setFolderDialog(undefined);
            }, () => {});
          }}
        >
          <p className="text-muted">{t("projectFolderDeleteWarning", { name: folderDialog.folder.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function ProjectFolderDialog({
  folder,
  pending,
  onClose,
  onSave,
}: {
  folder?: ProjectFolder;
  pending: boolean;
  onClose: () => void;
  onSave: (name: string) => Promise<void>;
}) {
  const [name, setName] = useState(folder?.name ?? "");
  const [errors, setErrors] = useState<{ name?: string; general?: string }>({});

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    const trimmed = name.trim();
    if (!trimmed) {
      setErrors({ name: t("projectFolderNameRequired") });
      return;
    }
    setErrors({});
    try {
      await onSave(trimmed);
      onClose();
    } catch (cause) {
      if (validationField(cause) === "name") {
        setErrors({ name: errorMessage(cause) });
      } else {
        setErrors({ general: errorMessage(cause) });
      }
    }
  }

  return (
    <Dialog
      title={t(folder ? "projectFolderRename" : "projectFolderCreate")}
      busy={pending}
      onClose={onClose}
    >
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid gap-3">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
            <Field label={t("projectFolderNameLabel")} error={errors.name}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  maxLength={80}
                  disabled={pending}
                  value={name}
                  onChange={event => {
                    setName(event.currentTarget.value);
                    setErrors({});
                  }}
                />
              )}
            </Field>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={pending}>{t("save")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
