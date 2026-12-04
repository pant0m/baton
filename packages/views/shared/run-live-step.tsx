import { describeRunEventPayload, normalizeRunEvent, payloadObject, type LogStep, type RunEventPayload } from "@baton/core";
import { t } from "../i18n";

export type VisibleStepCategory = "tool" | "thinking" | "text" | "status" | "error";

const TOOL_PREVIEW_KEYS = [
  "command",
  "CommandLine",
  "cmd",
  "path",
  "Path",
  "file_path",
  "filePath",
  "TargetFile",
  "DirectoryPath",
  "file",
  "query",
  "Query",
  "SearchPath",
  "term",
  "pattern",
  "url",
  "target",
  "prompt",
  "title",
  "name",
] as const;

function truncateLine(value: string, maxLength = 96): string {
  const collapsed = value.replace(/\s+/gu, " ").trim();
  if (collapsed.length <= maxLength) return collapsed;
  return `${collapsed.slice(0, maxLength - 1)}…`;
}

function firstNonEmptyLine(value: string, maxLength = 96): string {
  for (const line of value.split(/\r?\n/u)) {
    const trimmed = line.trim();
    if (trimmed.length > 0) return truncateLine(trimmed, maxLength);
  }
  return "";
}

function extractToolArgPreview(args: RunEventPayload | undefined): string {
  if (args === undefined || args === null) return "";
  if (typeof args === "string") return firstNonEmptyLine(args);
  const obj = payloadObject(args);
  if (obj) {
    for (const key of TOOL_PREVIEW_KEYS) {
      const value = obj[key];
      if (typeof value === "string" && value.trim().length > 0) {
        return firstNonEmptyLine(value);
      }
    }
    if (Object.keys(obj).length === 0) return "";
    return truncateLine(JSON.stringify(obj));
  }
  return truncateLine(describeRunEventPayload(args));
}

export function isVisibleStep(step: LogStep): boolean {
  return !(step.kind === "other" && step.event.kind !== "status" && step.event.kind !== "error");
}

export function stepKey(step: LogStep): string {
  if (step.kind === "other") return `event-${step.event.kind}-${step.event.seq}`;
  return step.kind === "tool" ? `tool-${step.seq}` : step.key;
}

export function describeVisibleStep(step: LogStep): {
  category: VisibleStepCategory;
  title: string;
  subtitle?: string;
} {
  if (step.kind === "tool") {
    const subtitle = extractToolArgPreview(step.args);
    return {
      category: "tool",
      title: step.name || t("runTool"),
      ...(subtitle ? { subtitle } : {}),
    };
  }
  if (step.kind === "other") {
    const normalized = normalizeRunEvent(step.event);
    if (normalized.kind === "error") {
      return {
        category: "error",
        title: firstNonEmptyLine(normalized.message ?? "") || t("runLogError"),
      };
    }
    if (normalized.kind === "status") {
      if (normalized.phase === "turn_end") {
        return {
          category: "status",
          title: t(normalized.willRetry ? "runStatusRetrying" : "runStatusAgentEnded"),
        };
      }
      if (normalized.phase === "settled") {
        return {
          category: "status",
          title: t(normalized.aborted ? "runStatusAborted" : "runStatusSettled"),
        };
      }
      return {
        category: "status",
        title: normalized.phase || firstNonEmptyLine(describeRunEventPayload(step.event.payload)) || t("runEventStatus"),
      };
    }
    return {
      category: "status",
      title: step.event.kind || t("runEventStatus"),
    };
  }
  if (step.kind === "thinking") {
    return {
      category: "thinking",
      title: firstNonEmptyLine(step.text) || t("runThinking"),
    };
  }
  return {
    category: "text",
    title: firstNonEmptyLine(step.text) || t("runStepReply"),
  };
}

export function formatActionLine(title: string, subtitle?: string): string {
  return subtitle ? `${title} ${subtitle}` : title;
}

export function StepKindChip({ step, category }: { step: LogStep; category: VisibleStepCategory }) {
  if (step.kind === "tool") {
    return (
      <span
        className={`inline-flex shrink-0 items-center rounded-control px-1.5 py-0.5 font-mono text-[11px] font-medium leading-none ${
          step.isError ? "bg-danger-surface text-danger-ink" : "bg-info-surface text-info-ink"
        }`}
      >
        <span aria-hidden="true">&gt;_</span>
      </span>
    );
  }
  if (category === "thinking") {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-control bg-success-surface px-1.5 py-0.5 text-[11px] font-medium leading-none text-success-ink">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-emerald-500" />
        {t("runLogLegendThinking")}
      </span>
    );
  }
  if (category === "text") {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-control bg-info-surface px-1.5 py-0.5 text-[11px] font-medium leading-none text-info-ink">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-sky-500" />
        {t("runLogReply")}
      </span>
    );
  }
  if (category === "error") {
    return (
      <span className="inline-flex shrink-0 items-center rounded-control bg-danger-surface px-1.5 py-0.5 text-[11px] font-medium leading-none text-danger-ink">
        {t("runLogError")}
      </span>
    );
  }
  return (
    <span className="inline-flex shrink-0 items-center rounded-control bg-surface-subtle px-1.5 py-0.5 text-[11px] font-medium leading-none text-muted">
      {t("runEventStatus")}
    </span>
  );
}
