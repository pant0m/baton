"use client";

import {
  labelsQueryOptions, membersQueryOptions, projectsQueryOptions, quickActionsQueryOptions,
  statusesQueryOptions, useRunQuickActionMutation, useUpdateIssueMutation, useUpdateProjectMutation,
  type Agent, type IssueDetail, type Member, type Priority, type Project, type QuickAction, type Squad,
  type Status, type ThemePreference,
} from "@baton/core";
import {
  BotIcon, CheckIcon, MonitorIcon, MoonIcon, ProjectBoardIcon, SunIcon, TeamIcon,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useTheme } from "../platform/theme-provider";
import { useWorkspace } from "../platform/workspace-guard";
import { isSquadSelectable, useAssignable, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { scoreText } from "./command-palette-matching";

export type CommandPaletteSubpage =
  | "theme"
  | "project-status"
  | "issue-status"
  | "issue-assignee"
  | "issue-priority"
  | "issue-labels"
  | "issue-project"
  | "issue-quick-action";

export type SubpageOption = {
  id: string;
  label: string;
  detail?: string;
  warning?: string;
  color?: string;
  icon?: () => ReactNode;
  checked?: boolean;
  keepOpen?: boolean;
  run: () => void | Promise<void>;
};

export const PROJECT_STATUSES: readonly { value: Exclude<Project["status"], "unknown">; label: () => string }[] = [
  { value: "planned", label: () => t("projectPlanned") },
  { value: "in_progress", label: () => t("projectInProgress") },
  { value: "paused", label: () => t("projectPaused") },
  { value: "completed", label: () => t("projectCompleted") },
  { value: "cancelled", label: () => t("projectCancelled") },
];

const ISSUE_PRIORITIES: readonly { value: Exclude<Priority, "unknown">; label: () => string }[] = [
  { value: "urgent", label: () => t("issuePriorityUrgent") },
  { value: "high", label: () => t("issuePriorityHigh") },
  { value: "medium", label: () => t("issuePriorityMedium") },
  { value: "low", label: () => t("issuePriorityLow") },
  { value: "none", label: () => t("issuePriorityNone") },
];

const THEME_OPTIONS: readonly { value: ThemePreference; label: () => string; icon: () => ReactNode }[] = [
  { value: "light", label: () => t("commandSwitchLight"), icon: SunIcon },
  { value: "dark", label: () => t("commandSwitchDark"), icon: MoonIcon },
  { value: "system", label: () => t("commandSwitchSystem"), icon: MonitorIcon },
];

export function subpageTitle(page: CommandPaletteSubpage): string {
  switch (page) {
    case "theme": return t("appearance");
    case "project-status": return t("commandProjectChangeStatus");
    case "issue-status": return t("commandIssueChangeStatus");
    case "issue-assignee": return t("commandIssueAssign");
    case "issue-priority": return t("commandIssueSetPriority");
    case "issue-labels": return t("commandIssueEditLabels");
    case "issue-project": return t("commandIssueMoveProject");
    case "issue-quick-action": return t("commandIssueRunQuickAction");
  }
}

function quickActionTargetMeta(
  action: QuickAction,
  agents: readonly Agent[] | undefined,
  squads: readonly Squad[] | undefined,
): { label?: string; missing: boolean } {
  if (action.targetAgentId) {
    const found = agents?.find(a => a.id === action.targetAgentId);
    if (!found) return { missing: Boolean(agents) };
    return { label: found.name, missing: found.archivedAt !== null };
  }
  if (action.targetSquadId) {
    const found = squads?.find(s => s.id === action.targetSquadId);
    if (!found) return { missing: Boolean(squads) };
    return { label: found.name, missing: found.archivedAt !== null };
  }
  return { missing: false };
}

export function useSubpageOptions({
  page,
  query,
  issue,
  project,
  onDone,
  onError,
}: {
  page: CommandPaletteSubpage | null;
  query: string;
  issue?: IssueDetail;
  project?: Project;
  onDone: () => void;
  onError: (message: string | undefined) => void;
}): { options: SubpageOption[]; emptyMessage?: string; loading: boolean } {
  const api = useApi();
  const workspace = useWorkspace();
  const { theme, setTheme } = useTheme();
  const updateProject = useUpdateProjectMutation(api, workspace.id);
  const updateIssue = useUpdateIssueMutation(api, workspace.id);
  const runQuickAction = useRunQuickActionMutation(api, workspace.id);

  const statusesQuery = useQuery({
    ...statusesQueryOptions(api, workspace.id),
    enabled: page === "issue-status" || page === "issue-quick-action",
    retry: false,
  });
  const membersQuery = useQuery({
    ...membersQueryOptions(api, workspace.id),
    enabled: page === "issue-assignee",
    retry: false,
  });
  const agentsQuery = useWorkspaceAgents(page === "issue-assignee" || page === "issue-quick-action");
  const squadsQuery = useWorkspaceSquads(page === "issue-assignee" || page === "issue-quick-action");
  const assignableAgents = useAssignable(agentsQuery.data?.agents);
  const assignableSquads = useAssignable(squadsQuery.data?.squads);
  const labelsQuery = useQuery({
    ...labelsQueryOptions(api, workspace.id),
    enabled: page === "issue-labels",
    retry: false,
  });
  const projectsQuery = useQuery({
    ...projectsQueryOptions(api, workspace.id),
    enabled: page === "issue-project",
    retry: false,
  });
  const quickActionsQuery = useQuery({
    ...quickActionsQueryOptions(api, workspace.id),
    enabled: page === "issue-quick-action",
    retry: false,
  });

  if (!page) return { options: [], loading: false };

  const filterByQuery = (list: SubpageOption[]): SubpageOption[] => {
    const clean = query.trim();
    if (!clean) return list;
    return list
      .map(option => ({
        option,
        score: Math.max(scoreText(option.label, clean), option.detail ? scoreText(option.detail, clean) : 0),
      }))
      .filter(entry => entry.score > 0)
      .sort((a, b) => b.score - a.score)
      .map(entry => entry.option);
  };

  async function mutateAndClose(work: () => Promise<unknown>, keepOpen = false) {
    onError(undefined);
    try {
      await work();
      if (!keepOpen) onDone();
    } catch (cause) {
      onError(errorMessage(cause));
    }
  }

  if (page === "theme") {
    return {
      loading: false,
      options: filterByQuery(THEME_OPTIONS.map(entry => ({
        id: `sub-theme-${entry.value}`,
        label: entry.label(),
        icon: entry.icon,
        checked: theme === entry.value,
        run: () => {
          setTheme(entry.value);
          onDone();
        },
      }))),
    };
  }

  if (page === "project-status" && project) {
    return {
      loading: false,
      options: filterByQuery(PROJECT_STATUSES.map(entry => ({
        id: `sub-project-status-${entry.value}`,
        label: entry.label(),
        checked: project.status === entry.value,
        run: () => mutateAndClose(() => updateProject.mutateAsync({ id: project.id, input: { status: entry.value } })),
      }))),
    };
  }

  if (page === "issue-status" && issue) {
    const statuses: readonly Status[] = statusesQuery.data?.statuses ?? [];
    return {
      loading: statusesQuery.isLoading,
      options: filterByQuery(statuses.map(status => ({
        id: `sub-issue-status-${status.key}`,
        label: statusLabel(status),
        color: status.color,
        checked: issue.statusKey === status.key,
        run: () => mutateAndClose(() => updateIssue.mutateAsync({ id: issue.id, input: { statusKey: status.key } })),
      }))),
    };
  }

  if (page === "issue-priority" && issue) {
    return {
      loading: false,
      options: filterByQuery(ISSUE_PRIORITIES.map(entry => ({
        id: `sub-issue-priority-${entry.value}`,
        label: entry.label(),
        checked: issue.priority === entry.value,
        run: () => mutateAndClose(() => updateIssue.mutateAsync({ id: issue.id, input: { priority: entry.value } })),
      }))),
    };
  }

  if (page === "issue-assignee" && issue) {
    const members: readonly Member[] = membersQuery.data?.members ?? [];
    const activeAgents = (assignableAgents ?? []).filter(agent => agent.archivedAt === null);
    const activeSquads = (assignableSquads ?? []).filter(squad => isSquadSelectable(squad, agentsQuery.data?.agents));
    const items: SubpageOption[] = [
      {
        id: "sub-assignee-none",
        label: t("commandIssueUnassign"),
        checked: issue.assignee === null,
        run: () => mutateAndClose(() => updateIssue.mutateAsync({ id: issue.id, input: { assignee: null } })),
      },
      ...members.map(member => ({
        id: `sub-assignee-member-${member.userId}`,
        label: member.name,
        detail: member.email,
        checked: issue.assignee?.type === "member" && issue.assignee.id === member.userId,
        run: () => mutateAndClose(() =>
          updateIssue.mutateAsync({ id: issue.id, input: { assignee: { type: "member", id: member.userId } } })),
      })),
      ...activeAgents.map(agent => ({
        id: `sub-assignee-agent-${agent.id}`,
        label: agent.name,
        detail: t("commandGroupAgents"),
        icon: BotIcon,
        checked: issue.assignee?.type === "agent" && issue.assignee.id === agent.id,
        run: () => mutateAndClose(() =>
          updateIssue.mutateAsync({ id: issue.id, input: { assignee: { type: "agent", id: agent.id } } })),
      })),
      ...activeSquads.map(squad => ({
        id: `sub-assignee-squad-${squad.id}`,
        label: squad.name,
        detail: t("commandGroupSquads"),
        icon: TeamIcon,
        checked: issue.assignee?.type === "squad" && issue.assignee.id === squad.id,
        run: () => mutateAndClose(() =>
          updateIssue.mutateAsync({ id: issue.id, input: { assignee: { type: "squad", id: squad.id } } })),
      })),
    ];
    return {
      loading: membersQuery.isLoading || agentsQuery.isLoading,
      options: filterByQuery(items),
    };
  }

  if (page === "issue-labels" && issue) {
    const currentIds = issue.labels.map(label => label.id);
    const workspaceLabels = labelsQuery.data?.labels ?? [];
    return {
      loading: labelsQuery.isLoading,
      options: filterByQuery(workspaceLabels.map(label => {
        const selected = currentIds.includes(label.id);
        return {
          id: `sub-label-${label.id}`,
          label: label.name,
          color: label.color,
          checked: selected,
          keepOpen: true,
          run: () => {
            const nextIds = selected
              ? currentIds.filter(id => id !== label.id)
              : [...currentIds, label.id];
            return mutateAndClose(
              () => updateIssue.mutateAsync({ id: issue.id, input: { labelIds: nextIds } }),
              true,
            );
          },
        };
      })),
    };
  }

  if (page === "issue-project" && issue) {
    const list = (projectsQuery.data?.projects ?? []).filter(item => item.status !== "cancelled");
    const items: SubpageOption[] = [
      {
        id: "sub-project-none",
        label: t("commandIssueNoProject"),
        checked: issue.projectId === null,
        run: () => mutateAndClose(() => updateIssue.mutateAsync({ id: issue.id, input: { projectId: null } })),
      },
      ...list.map(item => ({
        id: `sub-project-${item.id}`,
        label: item.name,
        icon: ProjectBoardIcon,
        checked: issue.projectId === item.id,
        run: () => mutateAndClose(() => updateIssue.mutateAsync({ id: issue.id, input: { projectId: item.id } })),
      })),
    ];
    return {
      loading: projectsQuery.isLoading,
      options: filterByQuery(items),
    };
  }

  if (page === "issue-quick-action" && issue) {
    const actions = [...(quickActionsQuery.data?.quickActions ?? [])].sort((a, b) => b.useCount - a.useCount);
    const statuses = statusesQuery.data?.statuses ?? [];
    const statusByKey = new Map(statuses.map(status => [status.key, status]));
    const items: SubpageOption[] = actions.map(action => {
      const target = quickActionTargetMeta(action, agentsQuery.data?.agents, squadsQuery.data?.squads);
      const statusText = action.targetStatusKey
        ? statusLabel(statusByKey.get(action.targetStatusKey) ?? statusKeyLabel(action.targetStatusKey))
        : undefined;
      const parts = [
        action.visibility === "private" ? t("quickActionVisibilityPrivate") : undefined,
        target.label,
        statusText ? `→ ${statusText}` : undefined,
      ].filter(Boolean);
      return {
        id: `sub-qa-${action.id}`,
        label: action.name,
        detail: parts.length ? parts.join(" · ") : (action.description || undefined),
        warning: target.missing ? t("commandQuickActionMissingTarget") : undefined,
        run: () => mutateAndClose(() => runQuickAction.mutateAsync({ id: action.id, issueId: issue.id })),
      };
    });
    return {
      loading: quickActionsQuery.isLoading,
      options: filterByQuery(items),
      emptyMessage: actions.length === 0 ? t("commandQuickActionEmpty") : undefined,
    };
  }

  return { options: [], loading: false };
}

export function SubpageCheckmark({ checked }: { checked?: boolean }) {
  if (!checked) return null;
  return (
    <span aria-hidden="true" className="shrink-0 text-action">
      <CheckIcon />
    </span>
  );
}
