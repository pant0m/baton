import type { Wakeup } from "./wakeups-schema";

export function describeWakeup({ kind, condition }: Pick<Wakeup, "kind" | "condition">) {
  if (kind === "time") return { key: "wakeupDescriptionTime" } as const;

  const issue = condition?.issueIdentifier || condition?.issueTitle || "";
  switch (condition?.type) {
    case "issue_status":
      return { key: "wakeupDescriptionIssueStatus", values: { issue, statuses: condition.statuses } } as const;
    case "children_done":
      return { key: "wakeupDescriptionChildren", values: { issue } } as const;
    case "pull_request":
      return { key: "wakeupDescriptionPullRequest", values: { issue, states: condition.prStates } } as const;
    case "run_finished":
      return { key: "wakeupDescriptionRun" } as const;
    case "member_comment":
      return { key: "wakeupDescriptionComment", values: { issue } } as const;
    default:
      return { key: "wakeupDescriptionCondition" } as const;
  }
}
