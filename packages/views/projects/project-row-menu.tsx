"use client";

import {
  paths, type Member, type Project, type ProjectFolder, type ProjectListItem, type UpdateProjectInput,
} from "@baton/core";
import {
  Avatar, Badge, Menu, MoreHorizontalIcon,
  type MenuItem,
} from "@baton/ui";
import { t } from "../i18n";
import { findMember } from "../shared/actor-directory";
import {
  projectLeadLabel, projectPriorities, projectPriorityLabel, projectStatuses,
  projectStatusLabel, projectStatusTones,
} from "./project-display";

const statusKeys = Object.keys(projectStatuses) as Exclude<Project["status"], "unknown">[];
const priorityKeys = ["urgent", "high", "medium", "low", "none"] as const satisfies readonly Exclude<Project["priority"], "unknown">[];

export function ProjectInlineStatusPicker({
  project,
  disabled,
  readOnly,
  onChange,
}: {
  project: ProjectListItem;
  disabled?: boolean;
  readOnly?: boolean;
  onChange: (status: Exclude<Project["status"], "unknown">) => void;
}) {
  const display = projectStatusLabel(project.status);
  if (readOnly) return <Badge tone={projectStatusTones[project.status]}>{display}</Badge>;
  return (
    <Menu
      label={t("projectStatus")}
      description={display}
      disabled={disabled}
      align="start"
      triggerClassName="min-h-7! px-0! py-0! bg-transparent! hover:bg-transparent!"
      panelClassName="w-44"
      icon={<Badge tone={projectStatusTones[project.status]}>{display}</Badge>}
      items={statusKeys.map(key => ({
        id: key,
        label: t(projectStatuses[key]),
        selected: project.status === key,
        onSelect: () => {
          if (project.status !== key) onChange(key);
        },
      }))}
    />
  );
}

export function ProjectInlinePriorityPicker({
  project,
  disabled,
  readOnly,
  onChange,
}: {
  project: ProjectListItem;
  disabled?: boolean;
  readOnly?: boolean;
  onChange: (priority: Exclude<Project["priority"], "unknown">) => void;
}) {
  const display = projectPriorityLabel(project.priority);
  const toneClass = project.priority === "urgent"
    ? "text-danger-ink!"
    : project.priority === "high"
      ? "text-warning-ink!"
      : project.priority === "none"
        ? "text-muted!"
        : "text-ink!";
  if (readOnly) return <span className={`text-caption ${toneClass}`}>{display}</span>;
  return (
    <Menu
      label={t("projectPriority")}
      description={display}
      disabled={disabled}
      align="start"
      triggerClassName={`min-h-7! px-1.5! py-0.5! text-caption bg-transparent! hover:bg-surface-subtle! ${toneClass}`}
      panelClassName="w-40"
      icon={<span>{display}</span>}
      items={priorityKeys.map(key => ({
        id: key,
        label: t(projectPriorities[key]),
        selected: project.priority === key,
        onSelect: () => {
          if (project.priority !== key) onChange(key);
        },
      }))}
    />
  );
}

export function ProjectLeadDisplay({
  lead,
  members,
  membersTruncated,
}: {
  lead: Project["lead"];
  members: readonly Member[];
  membersTruncated?: boolean;
}) {
  const label = projectLeadLabel(lead, members, membersTruncated);
  const member = lead?.type === "member" ? findMember(members, lead.id) : undefined;
  if (!member) return <span className="text-muted wrap-anywhere">{label}</span>;
  return (
    <span className="inline-flex min-w-0 items-center gap-2">
      <Avatar name={member.name} kind="member" size="xs" avatar={member.avatar} seed={member.userId} />
      <span className="truncate">{label}</span>
    </span>
  );
}

export function ProjectInlineLeadPicker({
  project,
  members,
  membersTruncated,
  canChangeLead,
  disabled,
  onChange,
}: {
  project: ProjectListItem;
  members: readonly Member[];
  membersTruncated?: boolean;
  canChangeLead: boolean;
  disabled?: boolean;
  onChange: (lead: UpdateProjectInput["lead"]) => void;
}) {
  if (!canChangeLead) {
    return <ProjectLeadDisplay lead={project.lead} members={members} membersTruncated={membersTruncated} />;
  }

  const currentId = project.lead?.type === "member" ? project.lead.id : "";
  const hasStoredLead = Boolean(project.lead && !members.some(m => m.userId === currentId));
  const display = projectLeadLabel(project.lead, members, membersTruncated);

  return (
    <Menu
      label={t("projectLead")}
      description={display}
      disabled={disabled}
      align="start"
      search={members.length > 6 ? { label: t("projectLead"), empty: t("commandEmpty") } : undefined}
      triggerClassName="max-w-full min-h-7! px-1! py-0.5! text-control text-ink! bg-transparent! hover:bg-surface-subtle!"
      panelClassName="w-56"
      icon={<ProjectLeadDisplay lead={project.lead} members={members} membersTruncated={membersTruncated} />}
      items={[
        {
          id: "unset",
          label: t("projectUnset"),
          selected: !project.lead,
          onSelect: () => {
            if (project.lead !== null) onChange(null);
          },
        },
        ...members.map(member => ({
          id: member.userId,
          label: member.name,
          description: member.email,
          selected: !hasStoredLead && currentId === member.userId,
          onSelect: () => {
            if (currentId !== member.userId || hasStoredLead) onChange({ type: "member", id: member.userId });
          },
        })),
      ]}
    />
  );
}

export function buildProjectActionItems({
  project,
  workspaceSlug,
  pinned,
  folders,
  canEdit = true,
  canArchive,
  canDelete,
  onUpdate,
  onTogglePin,
  onCopyLink,
  onCopyMarkdown,
  onEdit,
  onArchive,
  onRestore,
  onDelete,
}: {
  project: ProjectListItem;
  workspaceSlug: string;
  pinned: boolean;
  folders?: readonly ProjectFolder[];
  canEdit?: boolean;
  canArchive?: boolean;
  canDelete: boolean;
  onUpdate: (input: UpdateProjectInput) => void;
  onTogglePin: () => void;
  onCopyLink: () => void;
  onCopyMarkdown: () => void;
  onEdit: () => void;
  onArchive?: () => void;
  onRestore?: () => void;
  onDelete: () => void;
}): MenuItem[] {
  const showFolderSubmenu = canEdit && Boolean((folders && folders.length > 0) || project.folderId !== null);
  const items: MenuItem[] = [
    {
      id: "open-new-tab",
      label: t("openInNewTab"),
      onSelect: () => {
        window.open(paths.project(workspaceSlug, project.id), "_blank", "noopener,noreferrer");
      },
    },
    {
      id: "pin",
      label: t(pinned ? "projectActionUnpin" : "projectActionPin"),
      onSelect: onTogglePin,
    },
    ...(canEdit ? [{
      id: "status-sub",
      label: t("projectStatus"),
      separatorBefore: true,
      submenu: statusKeys.map(key => ({
        id: `status-${key}`,
        label: t(projectStatuses[key]),
        selected: project.status === key,
        onSelect: () => {
          if (project.status !== key) onUpdate({ status: key });
        },
      })),
    }, {
      id: "priority-sub",
      label: t("projectPriority"),
      submenu: priorityKeys.map(key => ({
        id: `priority-${key}`,
        label: t(projectPriorities[key]),
        selected: project.priority === key,
        onSelect: () => {
          if (project.priority !== key) onUpdate({ priority: key });
        },
      })),
    }] : []),
    ...(showFolderSubmenu ? [{
      id: "folder-sub",
      label: t("projectActionMoveToFolder"),
      submenu: [
        {
          id: "folder-none",
          label: t("projectFolderNone"),
          selected: project.folderId === null,
          onSelect: () => {
            if (project.folderId !== null) onUpdate({ folderId: null });
          },
        },
        ...(folders ?? []).map(folder => ({
          id: `folder-${folder.id}`,
          label: folder.name,
          selected: project.folderId === folder.id,
          onSelect: () => {
            if (project.folderId !== folder.id) onUpdate({ folderId: folder.id });
          },
        })),
      ],
    }] : []),
    {
      id: "copy-link",
      label: t("projectActionCopyLink"),
      separatorBefore: true,
      onSelect: onCopyLink,
    },
    {
      id: "copy-markdown",
      label: t("projectActionCopyMarkdown"),
      onSelect: onCopyMarkdown,
    },
    ...(canEdit ? [{
      id: "edit",
      label: t("projectEdit"),
      separatorBefore: true,
      onSelect: onEdit,
    }] : []),
  ];

  if (canArchive) {
    if (project.archivedAt) {
      if (onRestore) {
        items.push({
          id: "restore",
          label: t("projectRestore"),
          onSelect: onRestore,
        });
      }
    } else if (onArchive) {
      items.push({
        id: "archive",
        label: t("projectArchive"),
        onSelect: onArchive,
      });
    }
  }

  if (canDelete) {
    items.push({
      id: "delete",
      label: t("projectDelete"),
      danger: true,
      separatorBefore: true,
      onSelect: onDelete,
    });
  }

  return items;
}

export function ProjectRowActionsMenu({
  project,
  workspaceSlug,
  pinned,
  folders,
  canEdit = true,
  canArchive,
  canDelete,
  onUpdate,
  onTogglePin,
  onCopyLink,
  onCopyMarkdown,
  onEdit,
  onArchive,
  onRestore,
  onDelete,
}: {
  project: ProjectListItem;
  workspaceSlug: string;
  pinned: boolean;
  folders?: readonly ProjectFolder[];
  canEdit?: boolean;
  canArchive?: boolean;
  canDelete: boolean;
  onUpdate: (input: UpdateProjectInput) => void;
  onTogglePin: () => void;
  onCopyLink: () => void;
  onCopyMarkdown: () => void;
  onEdit: () => void;
  onArchive?: () => void;
  onRestore?: () => void;
  onDelete: () => void;
}) {
  const items = buildProjectActionItems({
    project,
    workspaceSlug,
    pinned,
    folders,
    canEdit,
    canArchive,
    canDelete,
    onUpdate,
    onTogglePin,
    onCopyLink,
    onCopyMarkdown,
    onEdit,
    onArchive,
    onRestore,
    onDelete,
  });

  return (
    <Menu
      label={t("projectRowActionsNamed", { name: project.name })}
      icon={<MoreHorizontalIcon />}
      triggerClassName="size-7! px-0! text-muted hover:text-ink"
      panelClassName="end-0 w-48"
      items={items}
    />
  );
}
