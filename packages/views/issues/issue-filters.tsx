import type { IssueViewFilters, Member, Project } from "@baton/core";
import { Button, Checkbox, Field, Input, Select } from "@baton/ui";
import { t } from "../i18n";
import { projectPriorities, projectPriorityLabel } from "../projects/project-display";

export const priorities = Object.keys(projectPriorities) as (keyof typeof projectPriorities)[];

export function IssueFilters({ filters, projectId, projects, members, statusKeys, statusName, onChange }: {
  filters: IssueViewFilters;
  projectId?: string;
  projects: readonly Project[];
  members: readonly Member[];
  statusKeys: readonly string[];
  statusName: (key: string) => string;
  onChange: (filters: IssueViewFilters) => void;
}) {
  const selected = filters.statusKey ?? [];
  const hasFilters = Boolean(selected.length || filters.q || filters.assignee || filters.priority || (!projectId && filters.projectId));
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
      <Field label={t("projectLead")}>{props => <Select {...props} value={filters.assignee ?? ""}
        onChange={event => {
          const value = event.currentTarget.value;
          const assignee = value === "none" ? value : value.startsWith("member:") ? `member:${value.slice(7)}` as const : undefined;
          onChange({ ...filters, assignee });
        }}>
        <option value="">{t("issueAnyAssignee")}</option>
        <option value="none">{t("issueUnassigned")}</option>
        {members.map(member => <option key={member.userId} value={`member:${member.userId}`}>{member.name}</option>)}
      </Select>}</Field>
      <Field label={t("projectPriority")}>{props => <Select {...props} value={filters.priority ?? ""}
        onChange={event => onChange({ ...filters, priority: priorities.find(priority => priority === event.currentTarget.value) })}>
        <option value="">{t("issueAnyPriority")}</option>
        {priorities.map(priority => <option key={priority} value={priority}>{projectPriorityLabel(priority)}</option>)}
      </Select>}</Field>
      <details className="relative">
        <summary className="min-h-10 cursor-pointer rounded-control border border-divider bg-surface px-3 py-2 font-medium">
          {t("issueStatusFilter")}{selected.length > 0 && ` (${selected.length})`}
        </summary>
        <div className="absolute z-20 mt-1 grid max-h-64 w-48 gap-2 overflow-auto rounded-control border border-divider bg-surface p-3 shadow-md">
          {statusKeys.map(key => <label key={key} className="flex items-center gap-2">
            <Checkbox checked={selected.includes(key)} onChange={event => onChange({ ...filters, statusKey: event.currentTarget.checked
              ? [...selected, key] : selected.filter(item => item !== key) })} />
            {statusName(key)}
          </label>)}
        </div>
      </details>
      <Button variant="ghost" disabled={!hasFilters} onClick={() => onChange(projectId ? { projectId: filters.projectId } : {})}>
        {t("issueClearFilters")}
      </Button>
    </div>
  );
}
