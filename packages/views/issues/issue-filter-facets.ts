import type {
  IssueAgentStatus, IssueAssigneeType, IssueDateWindow, IssueDueFilter, IssueProjectStatus, IssueReadState, IssueRelation, IssueViewFilters,
} from "@baton/core";
import type { MessageKey } from "../i18n";

export const ASSIGNEE_TYPE_LABELS: Record<IssueAssigneeType, MessageKey> = {
  member: "issueAssigneeTypeMember",
  agent: "issueAssigneeTypeAgent",
  squad: "issueAssigneeTypeSquad",
  unassigned: "issueAssigneeTypeUnassigned",
};

export const AGENT_STATUS_LABELS: Record<IssueAgentStatus, MessageKey> = {
  running: "issueAgentStatusRunning",
  waiting: "issueAgentStatusWaiting",
  failed: "issueAgentStatusFailed",
  idle: "issueAgentStatusIdle",
};

export const READ_STATE_LABELS: Record<IssueReadState, MessageKey> = {
  unread: "issueReadStateUnread",
  read: "issueReadStateRead",
};

export const RELATION_LABELS: Record<IssueRelation, MessageKey> = {
  blocking: "issueRelationBlocking",
  blocked: "issueRelationBlocked",
  has_subtasks: "issueRelationHasSubtasks",
  duplicate: "issueFilterRelationDuplicate",
};

export const DUE_LABELS: Record<IssueDueFilter, MessageKey> = {
  overdue: "issueDueOverdue",
  today: "issueDueToday",
  week: "issueDueWeek",
  none: "issueDueNone",
};

export const PROJECT_STATUS_LABELS: Record<IssueProjectStatus, MessageKey> = {
  planned: "projectPlanned",
  in_progress: "projectInProgress",
  paused: "projectPaused",
  completed: "projectCompleted",
  cancelled: "projectCancelled",
};

export const DATE_WINDOW_LABELS: Record<IssueDateWindow, MessageKey> = {
  "24h": "dateWindow24h",
  "7d": "dateWindow7d",
  "30d": "dateWindow30d",
  "90d": "dateWindow90d",
};

export function issueFilterChoices(filters: IssueViewFilters, onChange: (next: IssueViewFilters) => void) {
  function choices<T extends string>(
    single: T | undefined, multiple: readonly T[] | undefined,
    update: (single: T | undefined, multiple: readonly T[] | undefined) => void,
  ) {
    // Saved views can use both the scalar and array fields for the same facet.
    const values = new Set(multiple);
    if (single !== undefined) values.add(single);
    function toggle(value: T) {
      const active = values.has(value);
      if (!multiple?.length) return update(active ? undefined : value, undefined);
      const next = active ? multiple.filter(item => item !== value) : [...multiple, value];
      update(single === value ? undefined : single, next.length ? next : undefined);
    }
    function option(value: T, label: string) {
      return { value, label, active: values.has(value), onSelect: () => toggle(value) };
    }
    return { values, option, toggle };
  }

  return {
    project: choices(filters.projectId, filters.projectIds, (projectId, projectIds) => onChange({ ...filters, projectId, projectIds })),
    assignee: choices(filters.assignee, filters.assignees, (assignee, assignees) => onChange({ ...filters, assignee, assignees })),
    priority: choices(filters.priority, filters.priorities, (priority, priorities) => onChange({ ...filters, priority, priorities })),
    label: choices(filters.labelId, filters.labelIds, (labelId, labelIds) => onChange({ ...filters, labelId, labelIds })),
    creator: choices(filters.creator, filters.creators, (creator, creators) => onChange({ ...filters, creator, creators })),
  };
}
