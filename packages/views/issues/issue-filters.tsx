"use client";

import {
  decodeActorKey,
  type Agent, type IssueType, type IssueViewFilters, type LabelSummary, type Member, type ProjectListItem, type Squad,
} from "@baton/core";
import { Button, Field, Input } from "@baton/ui";
import { lazy, Suspense, useRef, useState } from "react";
import { useWorkspaceSquads } from "../shared/actor-options";
import { t, type MessageKey } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { actorLabel } from "./issue-display";
import {
  AGENT_STATUS_LABELS, ASSIGNEE_TYPE_LABELS, DATE_WINDOW_LABELS, DUE_LABELS,
  PROJECT_STATUS_LABELS, READ_STATE_LABELS, RELATION_LABELS, issueFilterChoices,
} from "./issue-filter-facets";
import { issuePriorityLabel } from "../shared/issue-priority";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const IssueFilterMenu = lazy(() =>
  import("./issue-filter-menu").then(({ IssueFilterMenu }) => ({ default: IssueFilterMenu })),
);
const IssueAdvancedFilter = lazy(() =>
  import("./issue-advanced-filter").then(({ IssueAdvancedFilter }) => ({ default: IssueAdvancedFilter })),
);

export type IssueFiltersProps = {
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
};

export function useIssueFilters({
  filters, projectId, projects, members, agents, squads: squadsProp, labels: labelsProp, issueTypes: issueTypesProp, statusKeys, statusName, onChange,
}: IssueFiltersProps) {
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [filterMenuOpen, setFilterMenuOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const squadQuery = useWorkspaceSquads(squadsProp === undefined);
  const squads = squadsProp ?? squadQuery.data?.squads;
  const labelQuery = useWorkspaceLabels(labelsProp === undefined);
  const labels = labelsProp ?? labelQuery.data?.labels ?? [];
  const issueTypesQuery = useWorkspaceIssueTypes(issueTypesProp === undefined);
  const issueTypes = issueTypesProp ?? issueTypesQuery.data?.issueTypes ?? [];
  const pills: { key: string; label: string; onRemove: () => void }[] = [];

  function addPill(key: keyof IssueViewFilters, label: string, value: string) {
    pills.push({ key, label: `${label}: ${value}`, onRemove: () => onChange({ ...filters, [key]: undefined }) });
  }

  function addChoices<T extends string>(
    facet: MessageKey, choices: { values: ReadonlySet<T>; toggle: (value: T) => void },
    name: (value: T) => string,
  ) {
    for (const value of choices.values) {
      pills.push({ key: `${facet}:${value}`, label: `${t(facet)}: ${name(value)}`, onRemove: () => choices.toggle(value) });
    }
  }

  const choices = issueFilterChoices(filters, onChange);
  const projectName = (id: string) => id === "none" ? t("issueNoProject")
    : projects.find(project => project.id === id)?.name ?? t("issueFilterProjectUnavailable");
  const labelName = (id: string) => labels.find(label => label.id === id)?.name ?? t("labelUnavailable");
  const actorName = (key: string) => actorLabel(decodeActorKey(key), members, false, agents, squads ?? []);

  const statuses = filters.statusKey ?? [];
  for (const key of new Set(statuses)) {
    pills.push({
      key: `status:${key}`, label: `${t("issueFilterFacetStatus")}: ${statusName(key)}`,
      onRemove: () => onChange({ ...filters, statusKey: statuses.filter(status => status !== key) }),
    });
  }
  if (!projectId) addChoices("issueFilterFacetProject", choices.project, projectName);
  addChoices("issueFilterFacetAssignee", choices.assignee, actorName);
  addChoices("issueFilterFacetPriority", choices.priority, issuePriorityLabel);
  addChoices("issueFilterFacetLabel", choices.label, labelName);
  if (filters.typeKey) addPill("typeKey", t("issueTypeFieldLabel"),
    issueTypes.find(type => type.key === filters.typeKey)?.name ?? t("typeFilterUnavailable"));
  if (filters.createdWindow) addPill("createdWindow", t("createdWindowFilterLabel"), t(DATE_WINDOW_LABELS[filters.createdWindow]));
  if (filters.updatedWindow) addPill("updatedWindow", t("updatedWindowFilterLabel"), t(DATE_WINDOW_LABELS[filters.updatedWindow]));
  if (filters.assigneeType) addPill("assigneeType", t("issueFilterFacetAssigneeType"), t(ASSIGNEE_TYPE_LABELS[filters.assigneeType]));
  if (filters.agentStatus) addPill("agentStatus", t("issueFilterFacetAgentStatus"), t(AGENT_STATUS_LABELS[filters.agentStatus]));
  if (filters.readState) addPill("readState", t("issueFilterFacetReadState"), t(READ_STATE_LABELS[filters.readState]));
  if (filters.subscribed !== undefined) pills.push({
    key: "subscribed", label: t(filters.subscribed ? "issueSubscribedOnly" : "issueUnsubscribedOnly"),
    onRemove: () => onChange({ ...filters, subscribed: undefined }),
  });
  if (filters.selfCompleted !== undefined) pills.push({
    key: "selfCompleted", label: t(filters.selfCompleted ? "issueSelfCompletedOnly" : "issueNotSelfCompletedOnly"),
    onRemove: () => onChange({ ...filters, selfCompleted: undefined }),
  });
  if (filters.relation) addPill("relation", t("issueFilterFacetRelation"), t(RELATION_LABELS[filters.relation]));
  if (filters.projectStatus) addPill("projectStatus", t("issueFilterFacetProjectStatus"), t(PROJECT_STATUS_LABELS[filters.projectStatus]));
  if (filters.due) addPill("due", t("issueFilterFacetDue"), t(DUE_LABELS[filters.due]));
  addChoices("issueFilterFacetCreator", choices.creator, actorName);
  if (filters.filterRules?.conditions.length) pills.push({
    key: "filterRules", label: t("issueAdvancedFilterPill", { count: filters.filterRules.conditions.length }),
    onRemove: () => onChange({ ...filters, filterRules: undefined }),
  });
  const hasFilters = pills.length > 0 || Boolean(filters.q);

  const filterTrigger = (
    <div className="relative shrink-0">
      <Button
        ref={triggerRef}
        variant="secondary"
        size="sm"
        aria-expanded={filterMenuOpen}
        aria-haspopup="dialog"
        className={`min-h-7! px-2.5! ${pills.length > 0 ? "border-action bg-info-surface/60 text-info-ink" : ""}`}
        onClick={() => setFilterMenuOpen(open => !open)}
      >
        {t("issueFilterButton")}
        {pills.length > 0 ? ` (${pills.length})` : ""}
      </Button>
      {filterMenuOpen && (
        <Suspense fallback={null}>
          <IssueFilterMenu
            choices={choices}
            triggerRef={triggerRef}
            issueTypes={issueTypes}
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
  );

  const searchInput = (
    <div className="min-w-36 flex-1 sm:w-48 sm:flex-none">
      <Field label={t("issueSearch")} hideLabel>
        {props => (
          <Input
            {...props}
            type="search"
            className="h-7!"
            placeholder={t("issueSearch")}
            value={filters.q ?? ""}
            onChange={event => onChange({ ...filters, q: event.currentTarget.value })}
          />
        )}
      </Field>
    </div>
  );

  const activeBar = (pills.length > 0 || hasFilters || advancedOpen) ? (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
      {pills.length > 0 && (
        <div data-active-filter-pills="" className="flex min-w-0 flex-wrap items-center gap-1.5">
          {pills.map(pill => (
            <span
              key={pill.key}
              className="inline-flex max-w-full items-center gap-1 rounded-full border border-action/30 bg-info-surface/70 px-2.5 py-0.5 text-dense font-medium text-info-ink"
            >
              <span className="truncate" title={pill.label}>{pill.label}</span>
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

      {hasFilters && (
        <Button variant="ghost" size="sm" className="sm:ms-auto" onClick={() => onChange({})}>
          {t("issueClearFilters")}
        </Button>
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
    </div>
  ) : null;

  return { filterTrigger, searchInput, activeBar };
}

export function IssueFilters(props: IssueFiltersProps) {
  const { filterTrigger, searchInput, activeBar } = useIssueFilters(props);
  return (
    <>
      {filterTrigger}
      {searchInput}
      {activeBar}
    </>
  );
}
