import {
  decodeActorKey,
  type Agent,
  type Autopilot,
  type AutopilotConditionsInput,
  type AutopilotExecutionMode,
  type AutopilotTriggerKind,
  type CreateAutopilotInput,
  type Squad,
  type Status,
} from "@baton/core";
import type { BadgeTone } from "@baton/ui";
import { t, type MessageKey } from "../i18n";
import { agentName, squadName } from "../shared/actor-options";
import { statusKeyLabel, statusLabel } from "../shared/status-label";

export const CRON_PRESETS: readonly { expr: string; labelKey: MessageKey }[] = [
  { expr: "0 9 * * *", labelKey: "autopilotPresetDaily9" },
  { expr: "0 9 * * 1-5", labelKey: "autopilotPresetWeekday9" },
  { expr: "0 9 * * 1", labelKey: "autopilotPresetMonday9" },
  { expr: "0 * * * *", labelKey: "autopilotPresetHourly" },
];

export const COMMON_TIMEZONES = [
  "Asia/Shanghai",
  "UTC",
  "Asia/Tokyo",
  "America/New_York",
  "America/Los_Angeles",
  "Europe/London",
] as const;

export const FALLBACK_STATUS_KEYS = [
  "backlog",
  "todo",
  "in_progress",
  "in_review",
  "blocked",
  "done",
  "cancelled",
] as const;

export type AutopilotFormErrors = {
  name?: string;
  cron?: string;
  statusTo?: string;
  phrase?: string;
  assignee?: string;
  title?: string;
  prompt?: string;
  general?: string;
};

export interface AutopilotFormDraft {
  name: string;
  description: string;
  executionMode: AutopilotExecutionMode;
  triggerKind: AutopilotTriggerKind;
  cronExpression: string;
  timezone: string;
  payloadFilterPath: string;
  payloadFilterValue: string;
  fromStatusKey: string;
  toStatusKey: string;
  commentPhrase: string;
  multiSchedule: boolean;
  multiWebhook: boolean;
  multiStatus: boolean;
  multiComment: boolean;
  projectId: string;
  assigneeKey: string;
  issueTitleTemplate: string;
  issueDescriptionTemplate: string;
}

export function defaultTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Shanghai";
  } catch {
    return "Asia/Shanghai";
  }
}

export function maskWebhookToken(token: string): string {
  if (!token) return "****";
  if (token.length <= 8) return `${token.slice(0, 2)}••••`;
  return `${token.slice(0, 6)}••••${token.slice(-4)}`;
}

export function executionModeMeta(mode: AutopilotExecutionMode): { labelKey: MessageKey; tone: BadgeTone } {
  if (mode === "run_only") {
    return { labelKey: "autopilotExecutionModeRunOnly", tone: "info" };
  }
  return { labelKey: "autopilotExecutionModeCreateIssue", tone: "neutral" };
}

export function triggerKindMeta(kind: AutopilotTriggerKind): { labelKey: MessageKey; tone: BadgeTone } {
  switch (kind) {
    case "webhook":
      return { labelKey: "autopilotTriggerWebhook", tone: "info" };
    case "issue_status":
      return { labelKey: "autopilotTriggerIssueStatus", tone: "warning" };
    case "comment_phrase":
      return { labelKey: "autopilotTriggerCommentPhrase", tone: "info" };
    case "multi":
      return { labelKey: "autopilotTriggerMulti", tone: "info" };
    case "schedule":
    default:
      return { labelKey: "autopilotTriggerSchedule", tone: "neutral" };
  }
}

export function runStatusMeta(status: string): { labelKey: MessageKey; tone: BadgeTone } {
  if (status === "completed" || status === "succeeded") {
    return { labelKey: "autopilotRunStatusCompleted", tone: "success" };
  }
  if (status === "failed") {
    return { labelKey: "autopilotRunStatusFailed", tone: "danger" };
  }
  return { labelKey: "autopilotRunStatusSkipped", tone: "neutral" };
}

export function runTriggerSourceMeta(source: string): { label: string; tone: BadgeTone } {
  switch (source) {
    case "schedule":
      return { label: t("autopilotRunSourceSchedule"), tone: "neutral" };
    case "webhook":
      return { label: t("autopilotRunSourceWebhook"), tone: "info" };
    case "status_change":
      return { label: t("autopilotRunSourceStatusChange"), tone: "warning" };
    case "comment_phrase":
      return { label: t("autopilotRunSourceCommentPhrase"), tone: "info" };
    case "manual":
    default:
      return { label: t("autopilotRunSourceManual"), tone: "neutral" };
  }
}

export function formatStatusName(key: string, statusByKey: ReadonlyMap<string, Status>): string {
  if (!key) return t("autopilotStatusFromAny");
  const found = statusByKey.get(key);
  return found ? statusLabel(found) : statusKeyLabel(key);
}

export function assigneeLabel(autopilot: Autopilot, agents?: readonly Agent[], squads?: readonly Squad[]): string | null {
  if (!autopilot.assigneeId) return null;
  if (autopilot.assigneeType === "agent") return agentName(autopilot.assigneeId, agents);
  if (autopilot.assigneeType === "squad") return squadName(autopilot.assigneeId, squads, agents);
  return null;
}

export function buildAutopilotPayload(
  draft: AutopilotFormDraft,
  existing?: Autopilot,
): { payload: CreateAutopilotInput } | { errors: AutopilotFormErrors } {
  const isRunOnly = draft.executionMode === "run_only";
  const scheduleActive = draft.triggerKind === "schedule" || (draft.triggerKind === "multi" && draft.multiSchedule);
  const webhookActive = draft.triggerKind === "webhook" || (draft.triggerKind === "multi" && draft.multiWebhook);
  const statusActive = draft.triggerKind === "issue_status" || (draft.triggerKind === "multi" && draft.multiStatus);
  const commentActive = draft.triggerKind === "comment_phrase" || (draft.triggerKind === "multi" && draft.multiComment);

  const trimmedName = draft.name.trim();
  const trimmedCron = draft.cronExpression.trim();
  const trimmedTitle = draft.issueTitleTemplate.trim();
  const trimmedDesc = draft.issueDescriptionTemplate.trim();
  const trimmedPhrase = draft.commentPhrase.trim();
  const decodedAssignee = decodeActorKey(draft.assigneeKey);
  const errors: AutopilotFormErrors = {};

  if (!trimmedName) errors.name = t("autopilotNameRequired");
  if (draft.triggerKind === "multi" && !draft.multiSchedule && !draft.multiWebhook && !draft.multiStatus && !draft.multiComment) {
    errors.general = t("autopilotMultiAtLeastOneRequired");
  }
  if (scheduleActive && !trimmedCron) errors.cron = t("autopilotCronRequired");
  if (statusActive && !draft.toStatusKey) errors.statusTo = t("autopilotStatusToRequired");
  if (commentActive && Array.from(trimmedPhrase).length < 3) {
    errors.phrase = t("autopilotCommentPhraseTooShort");
  }
  if (isRunOnly) {
    if (!decodedAssignee || decodedAssignee.type !== "agent") {
      errors.assignee = t("autopilotRunOnlyAgentRequired");
    }
    if (!trimmedDesc) {
      errors.prompt = t("autopilotPromptRequired");
    }
  } else if (!trimmedTitle) {
    errors.title = t("autopilotTitleTemplateRequired");
  }

  if (
    errors.name
    || errors.cron
    || errors.statusTo
    || errors.phrase
    || errors.assignee
    || errors.title
    || errors.prompt
    || errors.general
  ) {
    return { errors };
  }

  let conditions: AutopilotConditionsInput | null | undefined;
  if (draft.triggerKind === "issue_status") {
    conditions = {
      status_trigger: {
        enabled: true,
        ...(draft.fromStatusKey ? { from_status_key: draft.fromStatusKey } : {}),
        to_status_key: draft.toStatusKey,
      },
    };
  } else if (draft.triggerKind === "comment_phrase") {
    conditions = {
      comment_trigger: {
        enabled: true,
        phrase: trimmedPhrase,
      },
    };
  } else if (draft.triggerKind === "multi") {
    conditions = {
      enable_schedule: draft.multiSchedule,
      enable_webhook: draft.multiWebhook,
      status_trigger: draft.multiStatus
        ? {
            enabled: true,
            ...(draft.fromStatusKey ? { from_status_key: draft.fromStatusKey } : {}),
            to_status_key: draft.toStatusKey,
          }
        : null,
      comment_trigger: draft.multiComment
        ? {
            enabled: true,
            phrase: trimmedPhrase,
          }
        : null,
    };
  } else if (existing?.conditions) {
    conditions = null;
  }

  return {
    payload: {
      name: trimmedName,
      description: draft.description.trim() || undefined,
      executionMode: draft.executionMode,
      triggerKind: draft.triggerKind,
      enabled: existing ? existing.enabled : true,
      ...(scheduleActive ? { cronExpression: trimmedCron, timezone: draft.timezone } : {}),
      ...(webhookActive
        ? {
            payloadFilterPath: draft.payloadFilterPath.trim() || undefined,
            payloadFilterValue: draft.payloadFilterValue.trim() || undefined,
          }
        : {}),
      ...(conditions !== undefined ? { conditions } : {}),
      projectId: draft.projectId || null,
      assigneeType: decodedAssignee ? decodedAssignee.type : "",
      assigneeId: decodedAssignee ? decodedAssignee.id : null,
      ...(!isRunOnly ? { issueTitleTemplate: trimmedTitle } : {}),
      issueDescriptionTemplate: trimmedDesc || undefined,
    },
  };
}
