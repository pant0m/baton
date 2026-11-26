import type { Actor, Member } from "@baton/core";
import { t } from "../i18n";
import { memberName } from "./issue-card";

export function actorLabel(actor: Actor | null, members: readonly Member[] | undefined, truncated = false) {
  if (!actor) return t("issueUnassigned");
  if (actor.type === "member") return memberName(actor.id, members, truncated);
  return t(actor.type === "agent" ? "workflowAgentHandler" :
    actor.type === "squad" ? "workflowSquadHandler" : "workflowUnknownHandler");
}

export function IssueTime({ value }: { value: string }) {
  const date = new Date(value);
  const pad = (part: number) => String(part).padStart(2, "0");
  return <time className="tabular-nums" dateTime={value} title={value}>
    {`${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`}
  </time>;
}
