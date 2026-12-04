import { describeWakeup, type Wakeup, type WakeupActorType, type WakeupStatus } from "@baton/core";
import type { BadgeTone } from "@baton/ui";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { statusKeyLabel } from "./status-label";

export interface WakeupDescriptionNames {
  localIssueId?: string;
  statusName?: (key: string) => string;
  actorName?: (type: WakeupActorType, id: string) => string;
  labelName?: (id: string) => string;
}

export const WAKEUP_STATUS_META: Record<WakeupStatus, { label: MessageKey; tone: BadgeTone }> = {
  pending: { label: "wakeupStatusPending", tone: "info" },
  fired: { label: "wakeupStatusFired", tone: "success" },
  cancelled: { label: "wakeupStatusCancelled", tone: "neutral" },
  failed: { label: "wakeupStatusFailed", tone: "danger" },
  expired: { label: "wakeupStatusExpired", tone: "neutral" },
  unknown: { label: "wakeupStatusUnknown", tone: "neutral" },
};

export function wakeupTimeLabel(wakeup: Wakeup) {
  const time = formatDateTimeShort(wakeup.fireAt);
  return wakeup.kind === "condition" ? t("wakeupDeadline", { time }) : time;
}

export function WakeupTime({ wakeup }: { wakeup: Wakeup }) {
  return <time dateTime={wakeup.fireAt} className="tabular-nums">{wakeupTimeLabel(wakeup)}</time>;
}

const prStates: Record<string, MessageKey> = {
  open: "wakeupPROpen", draft: "wakeupPRDraft", merged: "wakeupPRMerged", closed: "wakeupPRClosed", checks_finished: "wakeupPRChecksFinished",
};

const outcomes: Record<string, MessageKey> = {
  completed: "wakeupOutcomeCompleted", failed: "wakeupOutcomeFailed", cancelled: "wakeupOutcomeCancelled",
};

export function wakeupDescription(wakeup: Pick<Wakeup, "kind" | "condition">, names: WakeupDescriptionNames = {}) {
  const description = describeWakeup(wakeup);
  const local = Boolean(names.localIssueId && names.localIssueId === wakeup.condition?.issueId);
  const issue = local ? t("wakeupThisIssue") : description.values && "issue" in description.values && description.values.issue || t("wakeupDescriptionUnnamedIssue");
  const actor = (type: WakeupActorType, id: string | null, fallback: MessageKey) =>
    (id && names.actorName?.(type, id)) || t(fallback);
  const join = (items: string[]) => items.join(t("wakeupConditionOr"));
  switch (description.key) {
    case "wakeupDescriptionIssueStatus": {
      const statuses = description.values.statuses.map(key => t("wakeupStatusName", { name: names.statusName?.(key) ?? statusKeyLabel(key) }));
      if (!statuses.length) return t("wakeupDescriptionAnyStatus", { issue });
      return t(local ? "wakeupDescriptionLocalStatus" : description.key, { issue, statuses: join(statuses) });
    }
    case "wakeupDescriptionPullRequest": {
      const states = description.values.states.map(state => prStates[state] ? t(prStates[state]) : state);
      return states.length
        ? t(description.key, { issue, states: join(states) })
        : t("wakeupDescriptionAnyPR", { issue });
    }
    case "wakeupDescriptionAssignee":
      return t(description.key, { issue, assignee: actor(description.values.type, description.values.id, "wakeupSpecifiedAssignee") });
    case "wakeupDescriptionLabel":
      return t(description.key, { issue, label: (description.values.id && names.labelName?.(description.values.id)) || t("wakeupSpecifiedLabel") });
    case "wakeupDescriptionMemberComment":
      return t(description.key, { issue, member: actor("member", description.values.memberId, "wakeupSpecifiedMember") });
    case "wakeupDescriptionIssueRun": {
      const agent = actor("agent", description.values.agentId, "wakeupAnyAgent");
      const known = description.values.outcomes.flatMap(value => outcomes[value] ? [t(outcomes[value])] : []);
      return known.length && known.length < 3
        ? t("wakeupDescriptionIssueRunOutcome", { issue, agent, outcome: join(known) })
        : t(description.key, { issue, agent });
    }
    case "wakeupDescriptionChildren":
    case "wakeupDescriptionComment":
    case "wakeupDescriptionReviewDecision":
      return t(description.key, { issue });
    case "wakeupDescriptionInterval":
      return description.values.count === 60 ? t("wakeupDescriptionHourly") : t(description.key, { count: description.values.count });
    case "wakeupDescriptionDaily":
      return t(description.key, { time: description.values.time, zone: description.values.zone });
    case "wakeupDescriptionCondition":
    case "wakeupDescriptionRun":
    case "wakeupDescriptionTime":
      return t(description.key);
  }
}
