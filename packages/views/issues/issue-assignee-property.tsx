import { actorKeyOf, decodeActorKey, encodeActorKey, type Agent, type AgentWorkload,
  type IssueDetail, type Member, type Squad, type Status } from "@baton/core";
import { useState } from "react";
import { t } from "../i18n";
import { isSquadSelectable, useAssignable } from "../shared/actor-options";
import { workloadOptionLabel } from "../shared/agent-workload";
import { useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import { actorLabel } from "./issue-display";
import { IssueProperty, IssuePropertyChip, useFieldSave, type IssueSave, type PropertyOption } from "./issue-property-field";
import { useIssueStartConfirmation } from "./issue-start-confirm";

export function IssueAssigneeProperty({ issue, statuses, members, membersTruncated, agents, squads, workload, save, variant = "row", align }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  workload: ReadonlyMap<string, AgentWorkload>;
  save: IssueSave;
  variant?: "row" | "chip";
  align?: "start" | "end";
}) {
  const { recentPicks, recordPick } = useWorkspaceAssigneePicks();
  const field = useFieldSave();
  const assignment = useIssueStartConfirmation(statuses, agents, squads);
  const current = actorKeyOf(issue.assignee);
  const [selected, setSelected] = useState(current);
  const value = field.pending ? selected : current;
  const display = actorLabel(field.pending ? decodeActorKey(selected) : issue.assignee, members, membersTruncated, agents, squads);
  const assignableAgents = useAssignable(agents);
  const assignableSquads = useAssignable(squads);
  const actors: PropertyOption[] = [
    ...(members ?? []).map(member => ({ id: encodeActorKey("member", member.userId), label: member.name, group: t("actorMembers") })),
    ...(assignableAgents ?? []).filter(agent => agent.archivedAt === null).map(agent => ({
      id: encodeActorKey("agent", agent.id), label: workloadOptionLabel(agent.name, workload.get(agent.id)), group: t("agents"),
    })),
    ...(assignableSquads ?? []).filter(squad => isSquadSelectable(squad, agents)).map(squad => ({
      id: encodeActorKey("squad", squad.id), label: t("squadOptionLabel", { name: squad.name }), group: t("actorSquads"),
    })),
  ];
  const byId = new Map(actors.map(actor => [actor.id, actor]));
  const recent = recentPicks.flatMap(pick => {
    const option = byId.get(encodeActorKey(pick.type, pick.id));
    return option ? [{ ...option, group: t("actorGroupRecent") }] : [];
  }).slice(0, 5);
  const recentIds = new Set(recent.map(option => option.id));
  const options: PropertyOption[] = [{ id: "", label: t("issueUnassigned") }, ...recent,
    ...actors.filter(actor => !recentIds.has(actor.id))];
  if (current && !byId.has(current)) options.splice(1, 0, { id: current, label: display, disabled: true });

  const disabled = !members && !agents && !squads;
  function handleSelect(next: string) {
    if (next === current) return;
    const decoded = decodeActorKey(next);
    assignment.confirmAssignment([issue], decoded, statusKey => {
      if (decoded) recordPick(decoded);
      setSelected(next);
      void field.run(() => save({ assignee: decoded, ...(statusKey && { statusKey }) }));
    });
  }

  return <>
    {variant === "chip" ? (
      <IssuePropertyChip
        label={t("issueAssignee")}
        display={display}
        value={value}
        options={options}
        disabled={disabled}
        loading={field.pending}
        align={align}
        onSelect={handleSelect}
      />
    ) : (
      <IssueProperty
        label={t("issueAssignee")}
        display={display}
        value={value}
        options={options}
        error={field.error}
        disabled={disabled}
        loading={field.pending}
        onSelect={handleSelect}
      />
    )}
    {assignment.dialog}
  </>;
}
