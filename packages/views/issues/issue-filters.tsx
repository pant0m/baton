"use client";

import {
  ISSUE_DATE_WINDOWS, decodeActorKey, encodeActorKey, isActorKeyOfKind,
  type Agent, type IssueDateWindow, type IssueType, type IssueViewFilters, type LabelSummary, type Member, type ProjectListItem, type Squad,
} from "@baton/core";
import { Button, Field, Input, Menu, Select } from "@baton/ui";
import { lazy, Suspense, useState } from "react";
import { useWorkspaceSquads } from "../shared/actor-options";
import { t, type MessageKey } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { actorLabel } from "./issue-display";
import { issuePriorityLabel, priorities } from "./issue-priority";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const IssueFilterMenu = lazy(() =>
  import("./issue-filter-menu").then(({ IssueFilterMenu }) => ({ default: IssueFilterMenu })),
);
const IssueAdvancedFilter = lazy(() =>
  import("./issue-advanced-filter").then(({ IssueAdvancedFilter }) => ({ default: IssueAdvancedFilter })),
);

const dateWindowLabels = {
  "24h": "dateWindow24h",
  "7d": "dateWindow7d",
  "30d": "dateWindow30d",
  "90d": "dateWindow90d",
} as const satisfies Record<IssueDateWindow, MessageKey>;

// Compact 28px controls keep the whole filter strip on one calm line at desktop widths.
const selectBox = "min-w-[6.75rem] max-w-[11rem] flex-1 sm:flex-none";
const compactSelect = "h-7! py-0! text-control";
const stripTrigger = "min-h-7! border px-2.5! text-control text-ink! shadow-xs hover:border-border-strong hover:bg-surface-subtle!";

export function IssueFilters({
  filters, projectId, projects, members, agents, squads: squadsProp, labels: labelsProp, issueTypes: issueTypesProp, statusKeys, statusName, onChange,
}: {
  filters: IssueViewFilters;
  projectId?: string;
  projects: readonly ProjectListItem[];
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  labels?: readonly LabelSummary[];
  issueTypes?: readonly IssueType[];
  statusKeys: readonly string[];
  statusName: (key: string) => string;
  onChange: (filters: IssueViewFilters) => void;
}) {
  const [filterMenuOpen, setFilterMenuOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const squadQuery = useWorkspaceSquads(squadsProp === undefined);
  const squads = squadsProp ?? squadQuery.data?.squads;
  const labelQuery = useWorkspaceLabels(labelsProp === undefined);
  const labels = labelsProp ?? labelQuery.data?.labels ?? [];
  const issueTypesQuery = useWorkspaceIssueTypes(issueTypesProp === undefined);
  const issueTypes = issueTypesProp ?? issueTypesQuery.data?.issueTypes ?? [];
  const missingLabelFilter = filters.labelId !== undefined && !labels.some(label => label.id === filters.labelId);
  const missingTypeFilter = Boolean(filters.typeKey) && issueTypes.length > 0 && !issueTypes.some(item => item.key === filters.typeKey);
  const selected = filters.statusKey ?? [];
  const hasFilters = Boolean(
    selected.length || filters.q || filters.assignee || filters.priority || filters.labelId || filters.typeKey ||
    filters.createdWindow || filters.updatedWindow || (!projectId && filters.projectId) ||
    filters.assigneeType || filters.agentStatus || filters.readState || filters.subscribed !== undefined ||
    filters.relation || filters.projectStatus || filters.due || filters.creator ||
    (filters.filterRules && filters.filterRules.conditions.length > 0),
  );
  const missingSquadFilter = isActorKeyOfKind(filters.assignee, "squad") &&
    !squads?.some(squad => encodeActorKey("squad", squad.id) === filters.assignee);

  const extraPills: { key: string; label: string; onRemove: () => void }[] = [];
  if (filters.assigneeType) {
    const map = {
      member: t("issueAssigneeTypeMember"),
      agent: t("issueAssigneeTypeAgent"),
      squad: t("issueAssigneeTypeSquad"),
      unassigned: t("issueAssigneeTypeUnassigned"),
    };
    extraPills.push({
      key: "assigneeType",
      label: `${t("issueFilterFacetAssigneeType")}: ${map[filters.assigneeType]}`,
      onRemove: () => onChange({ ...filters, assigneeType: undefined }),
    });
  }
  if (filters.agentStatus) {
    const map = {
      running: t("issueAgentStatusRunning"),
      waiting: t("issueAgentStatusWaiting"),
      failed: t("issueAgentStatusFailed"),
      idle: t("issueAgentStatusIdle"),
    };
    extraPills.push({
      key: "agentStatus",
      label: `${t("issueFilterFacetAgentStatus")}: ${map[filters.agentStatus]}`,
      onRemove: () => onChange({ ...filters, agentStatus: undefined }),
    });
  }
  if (filters.readState) {
    extraPills.push({
      key: "readState",
      label: `${t("issueFilterFacetReadState")}: ${t(filters.readState === "unread" ? "issueReadStateUnread" : "issueReadStateRead")}`,
      onRemove: () => onChange({ ...filters, readState: undefined }),
    });
  }
  if (filters.subscribed) {
    extraPills.push({
      key: "subscribed",
      label: t("issueSubscribedOnly"),
      onRemove: () => onChange({ ...filters, subscribed: undefined }),
    });
  }
  if (filters.relation) {
    const map = {
      blocking: t("issueRelationBlocking"),
      blocked: t("issueRelationBlocked"),
      has_subtasks: t("issueRelationHasSubtasks"),
      duplicate: t("issueFilterRelationDuplicate"),
    };
    extraPills.push({
      key: "relation",
      label: `${t("issueFilterFacetRelation")}: ${map[filters.relation]}`,
      onRemove: () => onChange({ ...filters, relation: undefined }),
    });
  }
  if (filters.projectStatus) {
    const map = {
      planned: t("projectPlanned"),
      in_progress: t("projectInProgress"),
      paused: t("projectPaused"),
      completed: t("projectCompleted"),
      cancelled: t("projectCancelled"),
    };
    extraPills.push({
      key: "projectStatus",
      label: `${t("issueFilterFacetProjectStatus")}: ${map[filters.projectStatus]}`,
      onRemove: () => onChange({ ...filters, projectStatus: undefined }),
    });
  }
  if (filters.due) {
    const map = {
      overdue: t("issueDueOverdue"),
      today: t("issueDueToday"),
      week: t("issueDueWeek"),
      none: t("issueDueNone"),
    };
    extraPills.push({
      key: "due",
      label: `${t("issueFilterFacetDue")}: ${map[filters.due]}`,
      onRemove: () => onChange({ ...filters, due: undefined }),
    });
  }
  if (filters.creator) {
    const actor = decodeActorKey(filters.creator);
    const label = actor ? actorLabel(actor, members, false, agents) : filters.creator;
    extraPills.push({
      key: "creator",
      label: `${t("issueFilterFacetCreator")}: ${label}`,
      onRemove: () => onChange({ ...filters, creator: undefined }),
    });
  }
  if (filters.filterRules && filters.filterRules.conditions.length > 0) {
    extraPills.push({
      key: "filterRules",
      label: t("issueAdvancedFilterPill", { count: filters.filterRules.conditions.length }),
      onRemove: () => onChange({ ...filters, filterRules: undefined }),
    });
  }

  return (
    <>
      <div className="relative shrink-0">
        <Button
          variant="secondary"
          size="sm"
          aria-expanded={filterMenuOpen}
          aria-haspopup="dialog"
          className={`h-7! min-h-7! px-2.5! ${extraPills.length > 0 ? "border-action bg-info-surface/60 text-info-ink" : ""}`}
          onClick={() => setFilterMenuOpen(open => !open)}
        >
          {t("issueFilterButton")}
          {extraPills.length > 0 ? ` (${extraPills.length})` : ""}
        </Button>
        {filterMenuOpen && (
          <Suspense fallback={null}>
            <IssueFilterMenu
              filters={filters}
              projectId={projectId}
              projects={projects}
              members={members}
              agents={agents}
              squads={squads}
              labels={labels}
              statusKeys={statusKeys}
              statusName={statusName}
              onChange={onChange}
              onOpenAdvanced={() => setAdvancedOpen(true)}
              onClose={() => setFilterMenuOpen(false)}
            />
          </Suspense>
        )}
      </div>
      <div className="min-w-40 flex-1 sm:w-52 sm:flex-none"><Field label={t("issueSearch")} hideLabel>{props => <Input {...props} type="search"
        className="h-7!" placeholder={t("issueSearch")} value={filters.q ?? ""}
        onChange={event => onChange({ ...filters, q: event.currentTarget.value })} />}</Field></div>
      {!projectId && <div className={selectBox}><Field label={t("projects")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("projects")} value={filters.projectId ?? ""}
        onChange={event => onChange({ ...filters, projectId: event.currentTarget.value || undefined })}>
        <option value="">{t("issueAnyProject")}</option>
        <option value="none">{t("issueNoProject")}</option>
        {projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
      </Select>}</Field></div>}
      <div className={selectBox}><Field label={t("issueAssignee")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("issueAssignee")} value={filters.assignee ?? ""}
        onChange={event => {
          const value = event.currentTarget.value;
          const actor = decodeActorKey(value);
          const assignee = value === "none" ? value : actor ? encodeActorKey(actor.type, actor.id) : undefined;
          onChange({ ...filters, assignee });
        }}>
        <option value="">{t("issueAnyAssignee")}</option>
        <option value="none">{t("issueUnassigned")}</option>
        {missingSquadFilter && <option value={filters.assignee} disabled>{t("squadUnavailable")}</option>}
        {members.length > 0 && <optgroup label={t("actorMembers")}>
          {members.map(member => <option key={member.userId} value={encodeActorKey("member", member.userId)}>{member.name}</option>)}
        </optgroup>}
        {!!agents?.length && <optgroup label={t("agents")}>
          {agents.map(agent => <option key={agent.id} value={encodeActorKey("agent", agent.id)}>
            {agent.archivedAt === null ? agent.name : t("agentArchivedName", { name: agent.name })}
          </option>)}
        </optgroup>}
        {!!squads?.length && <optgroup label={t("actorSquads")}>
          {squads.map(squad => <option key={squad.id} value={encodeActorKey("squad", squad.id)}>
            {squad.archivedAt === null
              ? t("squadOptionLabel", { name: squad.name })
              : t("squadArchivedName", { name: squad.name })}
          </option>)}
        </optgroup>}
      </Select>}</Field></div>
      <div className={selectBox}><Field label={t("issuePriority")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("issuePriority")} value={filters.priority ?? ""}
        onChange={event => onChange({ ...filters, priority: priorities.find(priority => priority === event.currentTarget.value) })}>
        <option value="">{t("issueAnyPriority")}</option>
        {priorities.map(priority => <option key={priority} value={priority}>{issuePriorityLabel(priority)}</option>)}
      </Select>}</Field></div>
      <div className={selectBox}><Field label={t("labelFilter")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("labelFilter")} value={filters.labelId ?? ""}
        onChange={event => onChange({ ...filters, labelId: event.currentTarget.value || undefined })}>
        <option value="">{t("labelAny")}</option>
        {missingLabelFilter && <option value={filters.labelId} disabled>{t("labelUnavailable")}</option>}
        {labels.map(label => <option key={label.id} value={label.id}>{label.name}</option>)}
      </Select>}</Field></div>
      <div className={selectBox}><Field label={t("typeFilterLabel")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("typeFilterLabel")} value={filters.typeKey ?? ""}
        onChange={event => onChange({ ...filters, typeKey: event.currentTarget.value || undefined })}>
        <option value="">{t("typeFilterAny")}</option>
        {missingTypeFilter && <option value={filters.typeKey} disabled>{t("typeFilterUnavailable")}</option>}
        {issueTypes.map(item => <option key={item.key} value={item.key}>{item.name}</option>)}
      </Select>}</Field></div>
      <div className={selectBox}><Field label={t("createdWindowFilterLabel")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("createdWindowFilterLabel")} value={filters.createdWindow ?? ""}
        onChange={event => onChange({ ...filters, createdWindow: ISSUE_DATE_WINDOWS.find(win => win === event.currentTarget.value) })}>
        <option value="">{t("createdWindowAny")}</option>
        {ISSUE_DATE_WINDOWS.map(win => <option key={win} value={win}>{t(dateWindowLabels[win])}</option>)}
      </Select>}</Field></div>
      <div className={selectBox}><Field label={t("updatedWindowFilterLabel")} hideLabel>{props => <Select {...props} className={compactSelect} title={t("updatedWindowFilterLabel")} value={filters.updatedWindow ?? ""}
        onChange={event => onChange({ ...filters, updatedWindow: ISSUE_DATE_WINDOWS.find(win => win === event.currentTarget.value) })}>
        <option value="">{t("updatedWindowAny")}</option>
        {ISSUE_DATE_WINDOWS.map(win => <option key={win} value={win}>{t(dateWindowLabels[win])}</option>)}
      </Select>}</Field></div>
      <Menu label={t("issueStatusFilter") + (selected.length > 0 ? ` (${selected.length})` : "")}
        triggerClassName={`${stripTrigger} ${selected.length > 0 ? "border-border-strong bg-surface-subtle!" : "border-divider bg-surface!"}`}
        items={statusKeys.map(key => ({
          id: key, label: statusName(key), checked: selected.includes(key),
          onSelect: () => onChange({ ...filters, statusKey: selected.includes(key)
            ? selected.filter(item => item !== key) : [...selected, key] }),
        }))} />
      <Button variant="ghost" size="sm" className="sm:ms-auto" disabled={!hasFilters} onClick={() => onChange({})}>
        {t("issueClearFilters")}
      </Button>

      {extraPills.length > 0 && (
        <div data-active-filter-pills="" className="flex w-full flex-wrap items-center gap-1.5 border-t border-divider/60 pt-2">
          {extraPills.map(pill => (
            <span
              key={pill.key}
              className="inline-flex items-center gap-1 rounded-full border border-action/30 bg-info-surface/70 px-2.5 py-0.5 text-dense font-medium text-info-ink"
            >
              <span>{pill.label}</span>
              <button
                type="button"
                aria-label={t("issueFilterPillRemove", { label: pill.label })}
                onClick={pill.onRemove}
                className="ml-0.5 cursor-pointer rounded-full px-1 text-info-ink/80 hover:bg-info-surface hover:text-info-ink"
              >
                ×
              </button>
            </span>
          ))}
        </div>
      )}

      {advancedOpen && (
        <div className="w-full pt-1">
          <Suspense fallback={null}>
            <IssueAdvancedFilter
              rules={filters.filterRules}
              projects={projects}
              members={members}
              agents={agents}
              squads={squads}
              labels={labels}
              statusKeys={statusKeys}
              statusName={statusName}
              onApply={nextRules => onChange({ ...filters, filterRules: nextRules })}
              onClose={() => setAdvancedOpen(false)}
            />
          </Suspense>
        </div>
      )}
    </>
  );
}
