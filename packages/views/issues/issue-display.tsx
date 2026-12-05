import type { Actor, Agent, Issue, Member, Squad } from "@baton/core";
import { Badge } from "@baton/ui";
import { formatDateTimeShort, t } from "../i18n";
import { agentName, isSquadSelectable, squadName } from "../shared/actor-options";
import { findById, findMember } from "../shared/actor-directory";

export function memberName(id: string, members: readonly Member[] | undefined, truncated = false) {
  if (!members) return t("issueMemberUnavailable");
  return findMember(members, id)?.name ?? t(truncated ? "issueMemberUnavailable" : "issueFormerMember");
}

export function actorLabel(
  actor: Actor | null,
  members: readonly Member[] | undefined,
  truncated = false,
  agents?: readonly Agent[],
  squads?: readonly Squad[],
) {
  if (!actor) return t("issueUnassigned");
  if (actor.type === "member") return memberName(actor.id, members, truncated);
  if (actor.type === "agent") return agentName(actor.id, agents);
  if (actor.type === "squad") return squads ? squadName(actor.id, squads, agents) : t("issueSquadAssignee");
  return t("workflowUnknownHandler");
}

export function assigneeActivityText({ actor, from, to, reason }: {
  actor: string;
  from: string;
  to: string | null;
  reason?: string;
}) {
  if (reason === "squad_archived") {
    return to === null ? t("issueActivityAssigneeSquadArchivedUnassigned", { actor, from })
      : t("issueActivityAssigneeSquadArchived", { actor, from, to });
  }
  return t("issueActivityAssignee", { actor, from, to: to ?? t("issueUnassigned") });
}

export function issueCreationText(
  issue: Pick<Issue, "creator" | "onBehalfOfUserId">, members?: readonly Member[],
  truncated = false, agents?: readonly Agent[],
) {
  const name = actorLabel(issue.creator, members, truncated, agents);
  return issue.onBehalfOfUserId
    ? t("issueCreatedOnBehalf", { agent: name, user: memberName(issue.onBehalfOfUserId, members, truncated) })
    : t("issueCreatedBy", { name });
}

export function SquadAssigneeBadge({ squadId, squads, agents }: {
  squadId: string;
  squads?: readonly Squad[];
  agents?: readonly Agent[];
}) {
  const squad = findById(squads, squadId);
  const leaderArchived = Boolean(squad && squad.archivedAt === null && !isSquadSelectable(squad, agents));
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-caption">
      <Badge>{t("squadBadge")}</Badge>
      <span className="wrap-anywhere text-ink">{squad ? squad.name : t("squadUnavailable")}</span>
      {squad?.archivedAt && <Badge>{t("squadArchived")}</Badge>}
      {leaderArchived && <span className="text-muted">{t("issueSquadLeaderInactiveHint")}</span>}
    </div>
  );
}

export function IssueTime({ value }: { value: string }) {
  return <time className="tabular-nums" dateTime={value} title={value}>
    {formatDateTimeShort(value)}
  </time>;
}
