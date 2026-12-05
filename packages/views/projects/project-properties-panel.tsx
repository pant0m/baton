"use client";

import {
  paths, type Member, type Project, type ProjectFolder, type UpdateProjectInput, type Workflow,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, FolderIcon, Input, Menu, PropertyRow } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { findMember } from "../shared/actor-directory";
import { errorMessage } from "../shared/error-message";
import {
  ProjectDate, projectLeadLabel, projectPriorities, projectPriorityLabel,
  projectStatuses, projectStatusLabel, projectStatusTones,
} from "./project-display";
import { isProjectOverdue } from "./project-list-model";
import { getProjectVisibility } from "./project-members-dialog";
import { ProjectWorkflowSwitch } from "./workflow-switch-dialog";

const statusKeys = Object.keys(projectStatuses) as Exclude<Project["status"], "unknown">[];
const priorityKeys = ["urgent", "high", "medium", "low", "none"] as const satisfies readonly Exclude<Project["priority"], "unknown">[];

function InlineDateControl({
  ariaLabel,
  value,
  overdue,
  disabled,
  readOnly,
  onSave,
}: {
  ariaLabel: string;
  value: string | null;
  overdue?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
  onSave: (next: string | null) => Promise<void>;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value ?? "");

  if (readOnly) {
    return (
      <span className={`inline-flex min-h-7 items-center gap-1.5 px-1.5 py-0.5 text-caption tabular-nums ${
        overdue ? "font-medium text-danger-ink" : value ? "text-ink" : "text-muted"
      }`}>
        <ProjectDate value={value} />
        {overdue && <Badge tone="danger">{t("projectOverdue")}</Badge>}
      </span>
    );
  }

  if (!editing) {
    return (
      <button
        type="button"
        aria-label={ariaLabel}
        disabled={disabled}
        onClick={() => {
          setDraft(value ?? "");
          setEditing(true);
        }}
        className={`inline-flex min-h-7 cursor-pointer items-center gap-1.5 rounded-control px-1.5 py-0.5 text-caption tabular-nums transition-colors hover:bg-surface-subtle ${
          overdue ? "font-medium text-danger-ink" : value ? "text-ink" : "text-muted"
        }`}
      >
        <ProjectDate value={value} />
        {overdue && <Badge tone="danger">{t("projectOverdue")}</Badge>}
      </button>
    );
  }

  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <Input
        type="date"
        aria-label={ariaLabel}
        className="h-7! w-36 text-caption!"
        value={draft}
        autoFocus
        onChange={event => setDraft(event.currentTarget.value)}
        onKeyDown={event => {
          if (event.key === "Escape") setEditing(false);
          if (event.key === "Enter") {
            event.preventDefault();
            void onSave(draft || null).then(() => setEditing(false));
          }
        }}
      />
      <Button
        size="sm"
        variant="secondary"
        className="min-h-7! px-2!"
        disabled={disabled}
        onClick={() => {
          void onSave(draft || null).then(() => setEditing(false));
        }}
      >
        {t("save")}
      </Button>
      {value && (
        <Button
          size="sm"
          variant="ghost"
          className="min-h-7! px-2!"
          disabled={disabled}
          onClick={() => {
            void onSave(null).then(() => setEditing(false));
          }}
        >
          {t("projectDateClear")}
        </Button>
      )}
    </div>
  );
}

export function ProjectPropertiesPanel({
  project,
  workspaceSlug,
  members,
  membersTruncated,
  folders,
  activeWorkflow,
  canEdit,
  canSwitch,
  canChangeLead,
  showDescription,
  pending,
  onUpdate,
  onOpenAccess,
}: {
  project: Project;
  workspaceSlug: string;
  members?: readonly Member[];
  membersTruncated?: boolean;
  folders?: readonly ProjectFolder[];
  activeWorkflow?: Workflow;
  canEdit: boolean;
  canSwitch: boolean;
  canChangeLead: boolean;
  showDescription: boolean;
  pending: boolean;
  onUpdate: (input: UpdateProjectInput) => Promise<unknown>;
  onOpenAccess: () => void;
}) {
  const [inlineError, setInlineError] = useState<string>();
  const isPrivate = getProjectVisibility(project as Project & { visibility?: string }) === "private";
  const overdue = isProjectOverdue(project);
  const leadMember = project.lead?.type === "member" && members
    ? findMember(members, project.lead.id)
    : undefined;

  async function save(input: UpdateProjectInput) {
    setInlineError(undefined);
    try {
      await onUpdate(input);
    } catch (cause) {
      setInlineError(errorMessage(cause));
    }
  }

  async function saveDate(field: "startDate" | "targetDate", next: string | null) {
    const start = field === "startDate" ? next : project.startDate;
    const target = field === "targetDate" ? next : project.targetDate;
    if (start && target && target < start) {
      setInlineError(t("projectDateOrder"));
      return;
    }
    await save({ [field]: next });
  }

  const currentLeadId = project.lead?.type === "member" ? project.lead.id : "";
  const hasStoredLead = Boolean(project.lead && members && !members.some(member => member.userId === currentLeadId));

  return (
    <div className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      {showDescription && project.description && (
        <p className="text-[13.5px] whitespace-pre-wrap wrap-anywhere text-ink/90">{project.description}</p>
      )}
      {inlineError && <Callout tone="warning" role="alert">{inlineError}</Callout>}

      <div className="grid gap-2">
        <PropertyRow label={t("projectStatus")}>
          {canEdit ? <Menu
            label={t("projectInlineStatusAria")}
            description={projectStatusLabel(project.status)}
            disabled={pending}
            align="end"
            triggerClassName="min-h-7! px-0! py-0! bg-transparent! hover:bg-transparent!"
            panelClassName="w-44"
            icon={<Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge>}
            items={statusKeys.map(key => ({
              id: key,
              label: t(projectStatuses[key]),
              selected: project.status === key,
              onSelect: () => {
                if (project.status !== key) void save({ status: key });
              },
            }))}
          /> : (
            <span className="py-1"><Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge></span>
          )}
        </PropertyRow>

        <PropertyRow label={t("projectPriority")}>
          {canEdit ? <Menu
            label={t("projectInlinePriorityAria")}
            description={projectPriorityLabel(project.priority)}
            disabled={pending}
            align="end"
            triggerClassName="min-h-7! px-1.5! py-0.5! text-caption text-ink! bg-transparent! hover:bg-surface-subtle!"
            panelClassName="w-40"
            icon={<span>{projectPriorityLabel(project.priority)}</span>}
            items={priorityKeys.map(key => ({
              id: key,
              label: t(projectPriorities[key]),
              selected: project.priority === key,
              onSelect: () => {
                if (project.priority !== key) void save({ priority: key });
              },
            }))}
          /> : <span className="px-1.5 py-1 text-caption text-ink">{projectPriorityLabel(project.priority)}</span>}
        </PropertyRow>

        {members && (
          <PropertyRow label={t("projectLead")}>
            {canChangeLead ? (
              <Menu
                label={t("projectInlineLeadAria")}
                description={projectLeadLabel(project.lead, members, membersTruncated)}
                disabled={pending}
                align="end"
                search={members.length > 6 ? { label: t("projectLead"), empty: t("commandEmpty") } : undefined}
                triggerClassName="max-w-full min-h-7! px-1.5! py-0.5! text-caption text-ink! bg-transparent! hover:bg-surface-subtle!"
                panelClassName="w-56"
                icon={(
                  <span className="inline-flex min-w-0 items-center gap-2 wrap-anywhere">
                    {leadMember && <Avatar name={leadMember.name} kind="member" size="xs" avatar={leadMember.avatar} seed={leadMember.userId} />}
                    <span className="truncate">{projectLeadLabel(project.lead, members, membersTruncated)}</span>
                  </span>
                )}
                items={[
                  {
                    id: "unset",
                    label: t("projectUnset"),
                    selected: !project.lead,
                    onSelect: () => {
                      if (project.lead !== null) void save({ lead: null });
                    },
                  },
                  ...members.map(member => ({
                    id: member.userId,
                    label: member.name,
                    description: member.email,
                    selected: !hasStoredLead && currentLeadId === member.userId,
                    onSelect: () => {
                      if (currentLeadId !== member.userId || hasStoredLead) {
                        void save({ lead: { type: "member", id: member.userId } });
                      }
                    },
                  })),
                ]}
              />
            ) : (
              <div className="flex min-w-0 items-center gap-2 py-1 text-caption wrap-anywhere">
                {leadMember && <Avatar name={leadMember.name} kind="member" size="xs" avatar={leadMember.avatar} seed={leadMember.userId} />}
                <span className="min-w-0">{projectLeadLabel(project.lead, members, membersTruncated)}</span>
              </div>
            )}
          </PropertyRow>
        )}

        <PropertyRow label={t("projectVisibilityLabel")}>
          <button
            type="button"
            disabled={!members}
            onClick={onOpenAccess}
            className="inline-flex min-h-7 cursor-pointer items-center gap-1.5 rounded-control px-1.5 py-0.5 text-caption text-ink transition-colors hover:bg-surface-subtle"
          >
            <span>{isPrivate ? t("projectVisibilityPrivateOption") : t("projectVisibilityWorkspaceShort")}</span>
          </button>
        </PropertyRow>

        {((folders && folders.length > 0) || project.folderId !== null) && (() => {
          const currentFolder = folders?.find(folder => folder.id === project.folderId);
          const currentLabel = currentFolder?.name ?? t("projectFolderNone");
          return (
            <PropertyRow label={t("projectFolderLabel")}>
              {canEdit ? <Menu
                label={t("projectInlineFolderAria")}
                description={currentLabel}
                disabled={pending}
                align="end"
                triggerClassName="max-w-full min-h-7! px-1.5! py-0.5! text-caption text-ink! bg-transparent! hover:bg-surface-subtle!"
                panelClassName="w-48"
                icon={(
                  <span className={`inline-flex min-w-0 items-center gap-1.5 ${currentFolder ? "text-ink" : "text-muted"}`}>
                    {currentFolder && <FolderIcon className="size-3.5 shrink-0 text-muted" />}
                    <span className="truncate">{currentLabel}</span>
                  </span>
                )}
                items={[
                  {
                    id: "folder-none",
                    label: t("projectFolderNone"),
                    selected: project.folderId === null,
                    onSelect: () => {
                      if (project.folderId !== null) void save({ folderId: null });
                    },
                  },
                  ...(folders ?? []).map(folder => ({
                    id: `folder-${folder.id}`,
                    label: folder.name,
                    selected: project.folderId === folder.id,
                    onSelect: () => {
                      if (project.folderId !== folder.id) void save({ folderId: folder.id });
                    },
                  })),
                ]}
              /> : (
                <span className={`inline-flex min-w-0 items-center gap-1.5 px-1.5 py-1 text-caption ${currentFolder ? "text-ink" : "text-muted"}`}>
                  {currentFolder && <FolderIcon className="size-3.5 shrink-0 text-muted" />}
                  <span className="truncate">{currentLabel}</span>
                </span>
              )}
            </PropertyRow>
          );
        })()}

        <PropertyRow label={t("projectStartDate")}>
          <InlineDateControl
            ariaLabel={t("projectInlineStartDateAria")}
            value={project.startDate}
            disabled={pending}
            readOnly={!canEdit}
            onSave={next => saveDate("startDate", next)}
          />
        </PropertyRow>

        <PropertyRow label={t("projectTargetDate")}>
          <InlineDateControl
            ariaLabel={t("projectInlineTargetDateAria")}
            value={project.targetDate}
            overdue={overdue}
            disabled={pending}
            readOnly={!canEdit}
            onSave={next => saveDate("targetDate", next)}
          />
        </PropertyRow>

        {!canSwitch && activeWorkflow && (
          <PropertyRow label={t("workflows")}>
            <div className="flex min-w-0 flex-wrap items-center gap-1.5 py-1 text-caption wrap-anywhere">
              {canEdit ? (
                <NavigationLink variant="inline" href={paths.settingsWorkflow(workspaceSlug, activeWorkflow.id)} className="min-w-0 wrap-anywhere">
                  {activeWorkflow.name}
                </NavigationLink>
              ) : <span className="min-w-0 wrap-anywhere">{activeWorkflow.name}</span>}
              {activeWorkflow.isDefault && <Badge tone="info">{t("workflowDefault")}</Badge>}
            </div>
          </PropertyRow>
        )}
      </div>

      {canSwitch && <ProjectWorkflowSwitch project={project} />}
    </div>
  );
}
