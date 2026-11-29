import type { SquadHandoffOutcome, SquadMode } from "@baton/core";
import { Badge, type BadgeTone } from "@baton/ui";
import { t, type MessageKey } from "../i18n";

type OutcomeOrUnknown = SquadHandoffOutcome | "unknown";

const outcomeLabelKeys = {
  direct: "squadHandoffOutcomeDirect",
  escalated_pair_limit: "squadHandoffOutcomePairLimit",
  escalated_window_limit: "squadHandoffOutcomeWindowLimit",
  escalated_no_next: "squadHandoffOutcomeNoNext",
  escalated_failure: "squadHandoffOutcomeFailure",
  leader_return: "squadHandoffOutcomeLeaderReturn",
  leader_intervention: "squadHandoffOutcomeLeaderIntervention",
  parallel_fanout: "squadHandoffOutcomeParallelFanout",
  parallel_synthesis: "squadHandoffOutcomeParallelSynthesis",
  maker_checker_review: "squadHandoffOutcomeMakerCheckerReview",
  maker_checker_return: "squadHandoffOutcomeMakerCheckerReturn",
  maker_checker_pass: "squadHandoffOutcomeMakerCheckerPass",
  unknown: "squadHandoffOutcomeUnknown",
} as const satisfies Record<OutcomeOrUnknown, MessageKey>;

const outcomeTimelineKeys = {
  direct: "squadHandoffTimelineDirect",
  escalated_pair_limit: "squadHandoffTimelinePairLimit",
  escalated_window_limit: "squadHandoffTimelineWindowLimit",
  escalated_no_next: "squadHandoffTimelineNoNext",
  escalated_failure: "squadHandoffTimelineFailure",
  leader_return: "squadHandoffTimelineLeaderReturn",
  leader_intervention: "squadHandoffTimelineLeaderIntervention",
  parallel_fanout: "squadHandoffTimelineParallelFanout",
  parallel_synthesis: "squadHandoffTimelineParallelSynthesis",
  maker_checker_review: "squadHandoffTimelineMakerCheckerReview",
  maker_checker_return: "squadHandoffTimelineMakerCheckerReturn",
  maker_checker_pass: "squadHandoffTimelineMakerCheckerPass",
  unknown: "squadHandoffTimelineUnknown",
} as const satisfies Record<OutcomeOrUnknown, MessageKey>;

const outcomeTones = {
  direct: "success",
  escalated_pair_limit: "warning",
  escalated_window_limit: "warning",
  escalated_no_next: "warning",
  escalated_failure: "danger",
  leader_return: "info",
  leader_intervention: "info",
  parallel_fanout: "info",
  parallel_synthesis: "success",
  maker_checker_review: "info",
  maker_checker_return: "warning",
  maker_checker_pass: "success",
  unknown: "neutral",
} as const satisfies Record<OutcomeOrUnknown, BadgeTone>;

export function squadHandoffOutcomeLabel(outcome: OutcomeOrUnknown): string {
  return t(outcomeLabelKeys[outcome]);
}

export function squadHandoffOutcomeTone(outcome: OutcomeOrUnknown): BadgeTone {
  return outcomeTones[outcome];
}

export function squadHandoffTimelineDescription(
  outcome: OutcomeOrUnknown,
  actors: { from: string; to: string },
): string {
  return t(outcomeTimelineKeys[outcome], actors);
}

export function squadModeHandoffOutcomes(mode: SquadMode | "unknown"): readonly SquadHandoffOutcome[] {
  switch (mode) {
    case "leader_dispatch":
      return ["leader_return"];
    case "direct_handoff":
      return ["direct", "escalated_pair_limit", "escalated_window_limit", "leader_intervention"];
    case "parallel_review":
      return ["parallel_fanout", "parallel_synthesis"];
    case "maker_checker":
      return ["maker_checker_review", "maker_checker_return", "maker_checker_pass"];
    case "unknown":
      return [];
  }
}

export function SquadHandoffBadge({ outcome }: { outcome: OutcomeOrUnknown }) {
  return <Badge tone={squadHandoffOutcomeTone(outcome)}>{squadHandoffOutcomeLabel(outcome)}</Badge>;
}
