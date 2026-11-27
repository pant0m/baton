import type { Actor, Agent, Member } from "@baton/core";
import { t } from "../i18n";
import { agentName } from "../agents/actor-options";

export function memberName(id: string, members: readonly Member[] | undefined, truncated = false) {
  if (!members) return t("issueMemberUnavailable");
  return members.find(member => member.userId === id)?.name ?? t(truncated ? "issueMemberUnavailable" : "issueFormerMember");
}

export function actorLabel(actor: Actor | null, members: readonly Member[] | undefined, truncated = false, agents?: readonly Agent[]) {
  if (!actor) return t("issueUnassigned");
  if (actor.type === "member") return memberName(actor.id, members, truncated);
  if (actor.type === "agent") return agentName(actor.id, agents);
  return t(actor.type === "squad" ? "workflowSquadHandler" : "workflowUnknownHandler");
}

export function IssueTime({ value }: { value: string }) {
  const date = new Date(value);
  const pad = (part: number) => String(part).padStart(2, "0");
  return <time className="tabular-nums" dateTime={value} title={value}>
    {`${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`}
  </time>;
}
