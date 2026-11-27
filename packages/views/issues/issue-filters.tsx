import type { Agent, IssueViewFilters, Member, ProjectListItem, Squad } from "@baton/core";
import { Button, Field, Input, Menu, Select } from "@baton/ui";
import { selectableActor, useWorkspaceSquads } from "../agents/actor-options";
import { format, t } from "../i18n";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { issuePriorityLabel, priorities } from "./issue-priority";

export function IssueFilters({ filters, projectId, projects, members, agents, squads: squadsProp, statusKeys, statusName, onChange }: {
  filters: IssueViewFilters;
  projectId?: string;
  projects: readonly ProjectListItem[];
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  statusKeys: readonly string[];
  statusName: (key: string) => string;
  onChange: (filters: IssueViewFilters) => void;
}) {
  const squadQuery = useWorkspaceSquads(squadsProp === undefined);
  const squads = squadsProp ?? squadQuery.data?.squads;
  const selected = filters.statusKey ?? [];
  const hasFilters = Boolean(selected.length || filters.q || filters.assignee || filters.priority || (!projectId && filters.projectId));
  const missingSquadFilter = filters.assignee?.startsWith("squad:") &&
    !squads?.some(squad => `squad:${squad.id}` === filters.assignee);
  return (
    <div className="flex flex-wrap items-end gap-3">
      <Field label={t("issueSearch")}>{props => <Input {...props} type="search" value={filters.q ?? ""}
        onChange={event => onChange({ ...filters, q: event.currentTarget.value })} />}</Field>
      {!projectId && <Field label={t("projects")}>{props => <Select {...props} value={filters.projectId ?? ""}
        onChange={event => onChange({ ...filters, projectId: event.currentTarget.value || undefined })}>
        <option value="">{t("issueAnyProject")}</option>
        <option value="none">{t("issueNoProject")}</option>
        {projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
      </Select>}</Field>}
      <Field label={t("issueAssignee")}>{props => <Select {...props} value={filters.assignee ?? ""}
        onChange={event => {
          const value = event.currentTarget.value;
          const actor = selectableActor(value);
          const assignee = value === "none" ? value : actor ? `${actor.type}:${actor.id}` as const : undefined;
          onChange({ ...filters, assignee });
        }}>
        <option value="">{t("issueAnyAssignee")}</option>
        <option value="none">{t("issueUnassigned")}</option>
        {missingSquadFilter && <option value={filters.assignee} disabled>{tSquads("squadUnavailable")}</option>}
        {members.length > 0 && <optgroup label={t("actorMembers")}>
          {members.map(member => <option key={member.userId} value={`member:${member.userId}`}>{member.name}</option>)}
        </optgroup>}
        {!!agents?.length && <optgroup label={t("agents")}>
          {agents.map(agent => <option key={agent.id} value={`agent:${agent.id}`}>
            {agent.archivedAt === null ? agent.name : format(t("agentArchivedName"), { name: agent.name })}
          </option>)}
        </optgroup>}
        {!!squads?.length && <optgroup label={tSquads("actorSquads")}>
          {squads.map(squad => <option key={squad.id} value={`squad:${squad.id}`}>
            {squad.archivedAt === null
              ? formatSquads("squadOptionLabel", { name: squad.name })
              : formatSquads("squadArchivedName", { name: squad.name })}
          </option>)}
        </optgroup>}
      </Select>}</Field>
      <Field label={t("issuePriority")}>{props => <Select {...props} value={filters.priority ?? ""}
        onChange={event => onChange({ ...filters, priority: priorities.find(priority => priority === event.currentTarget.value) })}>
        <option value="">{t("issueAnyPriority")}</option>
        {priorities.map(priority => <option key={priority} value={priority}>{issuePriorityLabel(priority)}</option>)}
      </Select>}</Field>
      <Menu label={t("issueStatusFilter") + (selected.length > 0 ? ` (${selected.length})` : "")}
        triggerClassName="border border-divider bg-surface px-3 text-ink"
        items={statusKeys.map(key => ({
          id: key, label: statusName(key), checked: selected.includes(key),
          onSelect: () => onChange({ ...filters, statusKey: selected.includes(key)
            ? selected.filter(item => item !== key) : [...selected, key] }),
        }))} />
      <Button variant="ghost" disabled={!hasFilters} onClick={() => onChange({})}>
        {t("issueClearFilters")}
      </Button>
    </div>
  );
}
