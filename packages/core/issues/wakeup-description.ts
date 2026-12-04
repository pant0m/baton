import type { Wakeup } from "./wakeups-schema";

export function describeWakeup({ kind, condition }: Pick<Wakeup, "kind" | "condition">) {
  if (kind === "time") return { key: "wakeupDescriptionTime" } as const;

  const issue = condition?.issueIdentifier || condition?.issueTitle || "";
  switch (condition?.type) {
    case "issue_status":
      return { key: "wakeupDescriptionIssueStatus", values: { issue, statuses: condition.statuses } } as const;
    case "issue_assignee":
      return { key: "wakeupDescriptionAssignee", values: { issue, type: condition.assigneeType, id: condition.assigneeId } } as const;
    case "issue_label":
      return { key: "wakeupDescriptionLabel", values: { issue, id: condition.labelId } } as const;
    case "review_decided":
      return { key: "wakeupDescriptionReviewDecision", values: { issue } } as const;
    case "periodic":
      return condition.dailyTime
        ? { key: "wakeupDescriptionDaily", values: { time: condition.dailyTime, zone: condition.timeZone } } as const
        : { key: "wakeupDescriptionInterval", values: { count: condition.intervalMinutes } } as const;
    case "children_done":
      return { key: "wakeupDescriptionChildren", values: { issue } } as const;
    case "pull_request":
      return { key: "wakeupDescriptionPullRequest", values: { issue, states: condition.prStates } } as const;
    case "run_finished":
      return condition.issueId || condition.agentId || condition.outcomes.length
        ? { key: "wakeupDescriptionIssueRun", values: { issue, agentId: condition.agentId, outcomes: condition.outcomes } } as const
        : { key: "wakeupDescriptionRun" } as const;
    case "member_comment":
      return condition.memberId
        ? { key: "wakeupDescriptionMemberComment", values: { issue, memberId: condition.memberId } } as const
        : { key: "wakeupDescriptionComment", values: { issue } } as const;
    default:
      return { key: "wakeupDescriptionCondition" } as const;
  }
}

export function wakeupRemainingTime(deadline: string, now: number) {
  const minutes = Math.ceil((Date.parse(deadline) - now) / 60_000);
  if (!(minutes > 0)) return { unit: "due", count: 0 } as const;
  if (minutes >= 1440) return { unit: "days", count: Math.ceil(minutes / 1440) } as const;
  if (minutes >= 60) return { unit: "hours", count: Math.ceil(minutes / 60) } as const;
  return { unit: "minutes", count: minutes } as const;
}
