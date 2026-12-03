"use client";

import {
  ISSUE_AGENT_STATUSES,
  ISSUE_ASSIGNEE_TYPES,
  ISSUE_DATE_WINDOWS,
  ISSUE_DUE_FILTERS,
  ISSUE_PROJECT_STATUSES,
  ISSUE_READ_STATES,
  ISSUE_RELATIONS,
  encodeActorKey,
  type Agent,
  type IssueAgentStatus,
  type IssueAssigneeType,
  type IssueDateWindow,
  type IssueDueFilter,
  type IssueProjectStatus,
  type IssueReadState,
  type IssueRelation,
  type IssueViewFilters,
  type LabelSummary,
  type Member,
  type ProjectListItem,
  type Squad,
} from "@baton/core";
import { Button, Input } from "@baton/ui";
import { useEffect, useMemo, useRef, useState } from "react";
import { t, type MessageKey } from "../i18n";
import { issuePriorityLabel, priorities } from "./issue-priority";

type FacetId =
  | "assigneeType" | "status" | "agentStatus" | "readState" | "priority" | "date"
  | "assignee" | "creator" | "relation" | "project" | "projectStatus" | "label" | "due" | "subscribed";

type FacetOption = {
  value: string;
  label: string;
  active: boolean;
  onSelect: () => void;
};

type FacetGroup = {
  id: FacetId;
  label: string;
  options: FacetOption[];
};

const ASSIGNEE_TYPE_LABELS: Record<IssueAssigneeType, MessageKey> = {
  member: "issueAssigneeTypeMember",
  agent: "issueAssigneeTypeAgent",
  squad: "issueAssigneeTypeSquad",
  unassigned: "issueAssigneeTypeUnassigned",
};

const AGENT_STATUS_LABELS: Record<IssueAgentStatus, MessageKey> = {
  running: "issueAgentStatusRunning",
  waiting: "issueAgentStatusWaiting",
  failed: "issueAgentStatusFailed",
  idle: "issueAgentStatusIdle",
};

const READ_STATE_LABELS: Record<IssueReadState, MessageKey> = {
  unread: "issueReadStateUnread",
  read: "issueReadStateRead",
};

const RELATION_LABELS: Record<IssueRelation, MessageKey> = {
  blocking: "issueRelationBlocking",
  blocked: "issueRelationBlocked",
  has_subtasks: "issueRelationHasSubtasks",
  duplicate: "issueFilterRelationDuplicate",
};

const DUE_LABELS: Record<IssueDueFilter, MessageKey> = {
  overdue: "issueDueOverdue",
  today: "issueDueToday",
  week: "issueDueWeek",
  none: "issueDueNone",
};

const PROJECT_STATUS_LABELS: Record<IssueProjectStatus, MessageKey> = {
  planned: "projectPlanned",
  in_progress: "projectInProgress",
  paused: "projectPaused",
  completed: "projectCompleted",
  cancelled: "projectCancelled",
};

const DATE_WINDOW_LABELS: Record<IssueDateWindow, MessageKey> = {
  "24h": "dateWindow24h",
  "7d": "dateWindow7d",
  "30d": "dateWindow30d",
  "90d": "dateWindow90d",
};

export function IssueFilterMenu({
  filters,
  projectId,
  projects,
  members,
  agents,
  squads,
  labels,
  statusKeys,
  statusName,
  onChange,
  onOpenAdvanced,
  onClose,
}: {
  filters: IssueViewFilters;
  projectId?: string;
  projects: readonly ProjectListItem[];
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  labels: readonly LabelSummary[];
  statusKeys: readonly string[];
  statusName: (key: string) => string;
  onChange: (next: IssueViewFilters) => void;
  onOpenAdvanced: () => void;
  onClose: () => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);
  const [search, setSearch] = useState("");
  const [selectedFacet, setSelectedFacet] = useState<FacetId | null>(null);

  useEffect(() => {
    function onPointerDown(event: MouseEvent) {
      if (event.target instanceof Node && !panelRef.current?.contains(event.target)) {
        onClose();
      }
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
      }
    }
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [onClose]);

  const groups = useMemo<FacetGroup[]>(() => {
    const selectedStatuses = filters.statusKey ?? [];
    const list: FacetGroup[] = [
      {
        id: "assigneeType",
        label: t("issueFilterFacetAssigneeType"),
        options: ISSUE_ASSIGNEE_TYPES.map(kind => ({
          value: kind,
          label: t(ASSIGNEE_TYPE_LABELS[kind]),
          active: filters.assigneeType === kind,
          onSelect: () => onChange({ ...filters, assigneeType: filters.assigneeType === kind ? undefined : kind }),
        })),
      },
      {
        id: "status",
        label: t("issueFilterFacetStatus"),
        options: statusKeys.map(key => ({
          value: key,
          label: statusName(key),
          active: selectedStatuses.includes(key),
          onSelect: () => onChange({
            ...filters,
            statusKey: selectedStatuses.includes(key)
              ? selectedStatuses.filter(item => item !== key)
              : [...selectedStatuses, key],
          }),
        })),
      },
      {
        id: "agentStatus",
        label: t("issueFilterFacetAgentStatus"),
        options: ISSUE_AGENT_STATUSES.map(st => ({
          value: st,
          label: t(AGENT_STATUS_LABELS[st]),
          active: filters.agentStatus === st,
          onSelect: () => onChange({ ...filters, agentStatus: filters.agentStatus === st ? undefined : st }),
        })),
      },
      {
        id: "readState",
        label: t("issueFilterFacetReadState"),
        options: ISSUE_READ_STATES.map(state => ({
          value: state,
          label: t(READ_STATE_LABELS[state]),
          active: filters.readState === state,
          onSelect: () => onChange({ ...filters, readState: filters.readState === state ? undefined : state }),
        })),
      },
      {
        id: "priority",
        label: t("issueFilterFacetPriority"),
        options: priorities.map(p => ({
          value: p,
          label: issuePriorityLabel(p),
          active: filters.priority === p,
          onSelect: () => onChange({ ...filters, priority: filters.priority === p ? undefined : p }),
        })),
      },
      {
        id: "date",
        label: t("issueFilterFacetDate"),
        options: ISSUE_DATE_WINDOWS.map(win => ({
          value: win,
          label: t(DATE_WINDOW_LABELS[win]),
          active: filters.updatedWindow === win,
          onSelect: () => onChange({ ...filters, updatedWindow: filters.updatedWindow === win ? undefined : win }),
        })),
      },
      {
        id: "assignee",
        label: t("issueFilterFacetAssignee"),
        options: [
          {
            value: "none",
            label: t("issueUnassigned"),
            active: filters.assignee === "none",
            onSelect: () => onChange({ ...filters, assignee: filters.assignee === "none" ? undefined : "none" }),
          },
          ...members.map(m => {
            const key = encodeActorKey("member", m.userId);
            return {
              value: key,
              label: m.name,
              active: filters.assignee === key,
              onSelect: () => onChange({ ...filters, assignee: filters.assignee === key ? undefined : key }),
            };
          }),
          ...(agents ?? []).map(a => {
            const key = encodeActorKey("agent", a.id);
            return {
              value: key,
              label: a.name,
              active: filters.assignee === key,
              onSelect: () => onChange({ ...filters, assignee: filters.assignee === key ? undefined : key }),
            };
          }),
          ...(squads ?? []).map(s => {
            const key = encodeActorKey("squad", s.id);
            return {
              value: key,
              label: s.name,
              active: filters.assignee === key,
              onSelect: () => onChange({ ...filters, assignee: filters.assignee === key ? undefined : key }),
            };
          }),
        ],
      },
      {
        id: "creator",
        label: t("issueFilterFacetCreator"),
        options: [
          ...members.map(m => {
            const key = encodeActorKey("member", m.userId);
            return {
              value: key,
              label: m.name,
              active: filters.creator === key,
              onSelect: () => onChange({ ...filters, creator: filters.creator === key ? undefined : key }),
            };
          }),
          ...(agents ?? []).map(a => {
            const key = encodeActorKey("agent", a.id);
            return {
              value: key,
              label: a.name,
              active: filters.creator === key,
              onSelect: () => onChange({ ...filters, creator: filters.creator === key ? undefined : key }),
            };
          }),
        ],
      },
      {
        id: "relation",
        label: t("issueFilterFacetRelation"),
        options: ISSUE_RELATIONS.map(rel => ({
          value: rel,
          label: t(RELATION_LABELS[rel]),
          active: filters.relation === rel,
          onSelect: () => onChange({ ...filters, relation: filters.relation === rel ? undefined : rel }),
        })),
      },
      ...(!projectId ? [{
        id: "project" as const,
        label: t("issueFilterFacetProject"),
        options: [
          {
            value: "none",
            label: t("issueNoProject"),
            active: filters.projectId === "none",
            onSelect: () => onChange({ ...filters, projectId: filters.projectId === "none" ? undefined : "none" }),
          },
          ...projects.map(p => ({
            value: p.id,
            label: p.name,
            active: filters.projectId === p.id,
            onSelect: () => onChange({ ...filters, projectId: filters.projectId === p.id ? undefined : p.id }),
          })),
        ],
      }] : []),
      {
        id: "projectStatus",
        label: t("issueFilterFacetProjectStatus"),
        options: ISSUE_PROJECT_STATUSES.map(st => ({
          value: st,
          label: t(PROJECT_STATUS_LABELS[st]),
          active: filters.projectStatus === st,
          onSelect: () => onChange({ ...filters, projectStatus: filters.projectStatus === st ? undefined : st }),
        })),
      },
      {
        id: "label",
        label: t("issueFilterFacetLabel"),
        options: labels.map(l => ({
          value: l.id,
          label: l.name,
          active: filters.labelId === l.id,
          onSelect: () => onChange({ ...filters, labelId: filters.labelId === l.id ? undefined : l.id }),
        })),
      },
      {
        id: "due",
        label: t("issueFilterFacetDue"),
        options: ISSUE_DUE_FILTERS.map(d => ({
          value: d,
          label: t(DUE_LABELS[d]),
          active: filters.due === d,
          onSelect: () => onChange({ ...filters, due: filters.due === d ? undefined : d }),
        })),
      },
      {
        id: "subscribed",
        label: t("issueFilterFacetSubscribed"),
        options: [{
          value: "true",
          label: t("issueSubscribedOnly"),
          active: filters.subscribed === true,
          onSelect: () => onChange({ ...filters, subscribed: filters.subscribed ? undefined : true }),
        }],
      },
    ];
    return list;
  }, [agents, filters, labels, members, onChange, projectId, projects, squads, statusKeys, statusName]);

  const query = search.trim().toLowerCase();
  const activeGroup = selectedFacet ? groups.find(g => g.id === selectedFacet) : null;

  const searchMatches = useMemo(() => {
    if (!query) return [];
    const results: { groupLabel: string; option: FacetOption }[] = [];
    for (const group of groups) {
      const groupMatch = group.label.toLowerCase().includes(query);
      for (const option of group.options) {
        if (groupMatch || option.label.toLowerCase().includes(query)) {
          results.push({ groupLabel: group.label, option });
        }
      }
    }
    return results.slice(0, 30);
  }, [groups, query]);

  return (
    <div
      ref={panelRef}
      role="dialog"
      aria-label={t("issueFilterButton")}
      data-filter-menu=""
      className="absolute left-0 top-full z-40 mt-1.5 grid w-72 max-h-[min(28rem,75dvh)] gap-2 overflow-hidden rounded-panel border border-divider bg-surface p-2.5 shadow-(--shadow-popover)"
    >
      <Input
        autoFocus
        type="search"
        className="h-8!"
        aria-label={t("issueFilterSearchPlaceholder")}
        placeholder={t("issueFilterSearchPlaceholder")}
        value={search}
        onChange={event => setSearch(event.currentTarget.value)}
      />

      <div className="grid max-h-64 gap-0.5 overflow-y-auto">
        {query ? (
          searchMatches.length === 0 ? (
            <p className="px-2 py-3 text-center text-caption text-muted">{t("issueTableEmpty")}</p>
          ) : (
            searchMatches.map(({ groupLabel, option }) => (
              <button
                key={`${groupLabel}:${option.value}`}
                type="button"
                onClick={option.onSelect}
                className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-control px-2.5 py-1.5 text-left text-control transition-colors hover:bg-surface-subtle ${
                  option.active ? "bg-info-surface/70 font-medium text-info-ink" : "text-ink"
                }`}
              >
                <span className="truncate">
                  <span className="text-muted">{groupLabel} · </span>
                  {option.label}
                </span>
                {option.active && <span aria-hidden="true">✓</span>}
              </button>
            ))
          )
        ) : activeGroup ? (
          <>
            <button
              type="button"
              onClick={() => setSelectedFacet(null)}
              className="mb-1 flex cursor-pointer items-center gap-1 rounded-control px-2 py-1 text-caption font-medium text-muted hover:bg-surface-subtle hover:text-ink"
            >
              <span>← {activeGroup.label}</span>
            </button>
            {activeGroup.options.map(option => (
              <button
                key={option.value}
                type="button"
                onClick={option.onSelect}
                className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-control px-2.5 py-1.5 text-left text-control transition-colors hover:bg-surface-subtle ${
                  option.active ? "bg-info-surface/70 font-medium text-info-ink" : "text-ink"
                }`}
              >
                <span className="truncate">{option.label}</span>
                {option.active && <span aria-hidden="true">✓</span>}
              </button>
            ))}
          </>
        ) : (
          groups.map(group => {
            const activeCount = group.options.filter(o => o.active).length;
            return (
              <button
                key={group.id}
                type="button"
                onClick={() => setSelectedFacet(group.id)}
                className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-control px-2.5 py-1.5 text-left text-control text-ink transition-colors hover:bg-surface-subtle"
              >
                <span>{group.label}</span>
                <span className="flex items-center gap-1 text-caption text-muted">
                  {activeCount > 0 && (
                    <span className="rounded-full bg-info-surface px-1.5 py-0.5 text-dense font-medium text-info-ink">
                      {activeCount}
                    </span>
                  )}
                  <span aria-hidden="true">›</span>
                </span>
              </button>
            );
          })
        )}
      </div>

      <div className="border-t border-divider/80 pt-2">
        <Button
          variant="ghost"
          size="sm"
          className="w-full justify-start!"
          onClick={() => {
            onClose();
            onOpenAdvanced();
          }}
        >
          {t("issueFilterSwitchAdvanced")}
        </Button>
      </div>
    </div>
  );
}
