import {
  isWorkspaceGuest, type Member, type Project, type ProjectFolder, type ProjectListItem, type ProjectMember, type WorkspaceRole,
} from "@baton/core";
import { t } from "../i18n";
import { projectLeadLabel, projectPriorityLabel, projectStatusLabel } from "./project-display";

export type ProjectScope = "all" | "active" | "closed" | "archived";
export type ProjectLayout = "table" | "board";
export type ProjectGroupBy = "none" | "folder" | "status" | "priority" | "lead";
export type ProjectSortField = "default" | "name" | "status" | "priority" | "progress" | "startDate" | "targetDate" | "updatedAt";
export type ProjectSortDir = "asc" | "desc";
export type ProjectColumnKey = "priority" | "lead" | "progress" | "startDate" | "targetDate" | "updatedAt";


export type ProjectFilterState = {
  scope: ProjectScope;
  search: string;
  status: string;
  priority: string;
  lead: string;
};

const ACTIVE_STATUSES = new Set<string>(["planned", "in_progress", "paused"]);
const CLOSED_STATUSES = new Set<string>(["completed", "cancelled"]);

const STATUS_RANK: Record<string, number> = {
  in_progress: 0,
  planned: 1,
  paused: 2,
  completed: 3,
  cancelled: 4,
  unknown: 5,
};

const PRIORITY_RANK: Record<string, number> = {
  urgent: 0,
  high: 1,
  medium: 2,
  low: 3,
  none: 4,
  unknown: 5,
};

export function isProjectArchived(project: Pick<ProjectListItem, "archivedAt">): boolean {
  return Boolean(project.archivedAt);
}

export function isProjectActive(project: Pick<ProjectListItem, "status" | "archivedAt">): boolean {
  return !isProjectArchived(project) && ACTIVE_STATUSES.has(project.status);
}

export function isProjectClosed(project: Pick<ProjectListItem, "status" | "archivedAt">): boolean {
  return !isProjectArchived(project) && CLOSED_STATUSES.has(project.status);
}

export function projectScopeCounts(projects: readonly ProjectListItem[]): Record<ProjectScope, number> {
  let active = 0;
  let closed = 0;
  let archived = 0;
  for (const project of projects) {
    if (isProjectArchived(project)) archived += 1;
    else if (isProjectClosed(project)) closed += 1;
    else active += 1;
  }
  return { all: active + closed, active, closed, archived };
}

export function filterProjects(projects: readonly ProjectListItem[], filters: ProjectFilterState): ProjectListItem[] {
  const needle = filters.search.trim().toLocaleLowerCase();
  return projects.filter(project => {
    const archived = isProjectArchived(project);
    if (filters.scope === "archived") {
      if (!archived) return false;
    } else if (archived) {
      return false;
    }
    if (filters.scope === "active" && !isProjectActive(project)) return false;
    if (filters.scope === "closed" && !isProjectClosed(project)) return false;
    if (filters.status && project.status !== filters.status) return false;
    if (filters.priority && project.priority !== filters.priority) return false;
    if (filters.lead) {
      if (filters.lead === "none") {
        if (project.lead !== null) return false;
      } else {
        const key = project.lead ? `${project.lead.type}:${project.lead.id}` : "";
        if (key !== filters.lead) return false;
      }
    }
    if (needle && !project.name.toLocaleLowerCase().includes(needle)) return false;
    return true;
  });
}

function compareNullableDate(a: string | null, b: string | null, dir: number): number {
  if (!a && !b) return 0;
  if (!a) return 1;
  if (!b) return -1;
  return a.localeCompare(b) * dir;
}

export function sortProjects(
  projects: readonly ProjectListItem[],
  field: ProjectSortField,
  direction: ProjectSortDir,
): ProjectListItem[] {
  if (field === "default") return [...projects];
  const dir = direction === "asc" ? 1 : -1;
  return [...projects].sort((a, b) => {
    switch (field) {
      case "name":
        return a.name.localeCompare(b.name, undefined, { sensitivity: "base" }) * dir;
      case "status":
        return ((STATUS_RANK[a.status] ?? 99) - (STATUS_RANK[b.status] ?? 99)) * dir;
      case "priority":
        return ((PRIORITY_RANK[a.priority] ?? 99) - (PRIORITY_RANK[b.priority] ?? 99)) * dir;
      case "progress":
        return (a.progress.percent - b.progress.percent) * dir;
      case "startDate":
        return compareNullableDate(a.startDate, b.startDate, dir);
      case "targetDate":
        return compareNullableDate(a.targetDate, b.targetDate, dir);
      case "updatedAt":
        return a.updatedAt.localeCompare(b.updatedAt) * dir;
    }
  });
}

export type ProjectGroup = {
  id: string;
  label: string;
  projects: ProjectListItem[];
  folder?: ProjectFolder | null;
};

const STATUS_GROUP_ORDER: readonly Exclude<Project["status"], "unknown">[] = [
  "in_progress", "planned", "paused", "completed", "cancelled",
];
const PRIORITY_GROUP_ORDER: readonly Exclude<Project["priority"], "unknown">[] = [
  "urgent", "high", "medium", "low", "none",
];

export function orderedProjectFolders(folders: readonly ProjectFolder[]) {
  return [...folders].sort((a, b) => a.position - b.position || a.name.localeCompare(b.name, undefined, { sensitivity: "base" }));
}

export function groupProjects(
  projects: readonly ProjectListItem[],
  groupBy: Exclude<ProjectGroupBy, "none">,
  members: readonly Member[],
  membersTruncated = false,
  folders: readonly ProjectFolder[] = [],
  options?: { includeEmptyFolders?: boolean; createdFolderIds?: readonly string[] },
): ProjectGroup[] {
  if (groupBy === "folder") {
    const orderedFolders = orderedProjectFolders(folders);
    const folderIds = new Set(orderedFolders.map(folder => folder.id));
    const byFolder = new Map<string, ProjectListItem[]>();
    const unfiled: ProjectListItem[] = [];
    for (const project of projects) {
      if (project.folderId && folderIds.has(project.folderId)) {
        const list = byFolder.get(project.folderId) ?? [];
        list.push(project);
        byFolder.set(project.folderId, list);
      } else {
        unfiled.push(project);
      }
    }
    const includeEmpty = options?.includeEmptyFolders ?? false;
    const groups: ProjectGroup[] = [];
    for (const folder of orderedFolders) {
      const items = byFolder.get(folder.id) ?? [];
      if (items.length > 0 || includeEmpty || options?.createdFolderIds?.includes(folder.id)) {
        groups.push({ id: `folder:${folder.id}`, label: folder.name, projects: items, folder });
      }
    }
    if (unfiled.length > 0 || (includeEmpty && orderedFolders.length > 0)) {
      groups.push({ id: "folder:none", label: t("projectFolderNone"), projects: unfiled, folder: null });
    }
    return groups;
  }

  if (groupBy === "status") {
    const groups: ProjectGroup[] = [];
    for (const status of STATUS_GROUP_ORDER) {
      const items = projects.filter(p => p.status === status);
      if (items.length > 0) groups.push({ id: status, label: projectStatusLabel(status), projects: items });
    }
    const unknown = projects.filter(p => p.status === "unknown");
    if (unknown.length > 0) groups.push({ id: "unknown", label: projectStatusLabel("unknown"), projects: unknown });
    return groups;
  }

  if (groupBy === "priority") {
    const groups: ProjectGroup[] = [];
    for (const priority of PRIORITY_GROUP_ORDER) {
      const items = projects.filter(p => p.priority === priority);
      if (items.length > 0) groups.push({ id: priority, label: projectPriorityLabel(priority), projects: items });
    }
    const unknown = projects.filter(p => p.priority === "unknown");
    if (unknown.length > 0) groups.push({ id: "unknown", label: projectPriorityLabel("unknown"), projects: unknown });
    return groups;
  }

  const byLead = new Map<string, ProjectGroup>();
  for (const project of projects) {
    const id = project.lead ? `${project.lead.type}:${project.lead.id}` : "none";
    const label = project.lead
      ? projectLeadLabel(project.lead, members, membersTruncated)
      : t("projectFilterNoLead");
    const group = byLead.get(id) ?? { id, label, projects: [] };
    group.projects.push(project);
    byLead.set(id, group);
  }
  const list = [...byLead.values()];
  // Keep unassigned group last.
  return list.sort((a, b) => (a.id === "none" ? 1 : b.id === "none" ? -1 : 0));
}

export function isProjectOverdue(
  project: Pick<ProjectListItem, "status" | "targetDate" | "archivedAt">,
  todayIso = new Date().toISOString().slice(0, 10),
): boolean {
  if (!project.targetDate || !isProjectActive(project)) return false;
  return project.targetDate < todayIso;
}

export function canChangeProjectLead(
  project: Pick<ProjectListItem, "lead" | "creator">,
  role: WorkspaceRole,
  userId: string,
): boolean {
  if (role === "owner" || role === "admin") return true;
  // A guest may have led or created the project as a member before; that grants nothing now.
  if (isWorkspaceGuest(role)) return false;
  if (project.lead?.type === "member" && project.lead.id === userId) return true;
  if (project.creator.type === "member" && project.creator.id === userId) return true;
  return false;
}

export function canArchiveProject(
  project: Pick<ProjectListItem, "lead" | "creator">,
  role: WorkspaceRole,
  userId: string,
  projectMembers?: readonly ProjectMember[],
): boolean {
  if (canChangeProjectLead(project, role, userId)) return true;
  if (isWorkspaceGuest(role)) return false;
  return Boolean(projectMembers?.some(member => member.userId === userId && member.role === "lead"));
}

export function canDeleteProject(
  project: Pick<ProjectListItem, "creator">,
  role: WorkspaceRole,
  userId: string,
): boolean {
  if (role === "owner" || role === "admin") return true;
  return canEditProject(role) && project.creator.type === "member" && project.creator.id === userId;
}

/** Guests read the projects opened to them; changing a project's details is for members. */
export function canEditProject(role: WorkspaceRole): boolean {
  return !isWorkspaceGuest(role);
}

export function canCreateProjectFolder(role: WorkspaceRole): boolean {
  return role === "owner" || role === "admin";
}

export function canManageProjectFolder(
  folder: Pick<ProjectFolder, "createdBy">,
  role: WorkspaceRole,
  userId: string,
): boolean {
  return role === "owner" || role === "admin" || (canEditProject(role) && folder.createdBy === userId);
}
