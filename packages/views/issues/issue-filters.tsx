import {
  ISSUE_DATE_WINDOWS, decodeActorKey, encodeActorKey, isActorKeyOfKind,
  type Agent, type IssueDateWindow, type IssueType, type IssueViewFilters, type LabelSummary, type Member, type ProjectListItem, type Squad,
} from "@baton/core";
import { Button, Field, Input, Menu, Select } from "@baton/ui";
import { useWorkspaceSquads } from "../shared/actor-options";
import { t, type MessageKey } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { issuePriorityLabel, priorities } from "./issue-priority";
import { useWorkspaceIssueTypes } from "./use-issue-types";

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
    filters.createdWindow || filters.updatedWindow || (!projectId && filters.projectId),
  );
  const missingSquadFilter = isActorKeyOfKind(filters.assignee, "squad") &&
    !squads?.some(squad => encodeActorKey("squad", squad.id) === filters.assignee);
  // Items join the surrounding filter strip so it wraps as one line on narrow screens.
  return (
    <>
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
    </>
  );
}
