"use client";

import {
  assembleRunLog,
  describeRunEventPayload,
  normalizeRunEvent,
  payloadObject,
  runEventsQueryOptions,
  type LogStep,
  type Run,
  type RunEventPayload,
} from "@baton/core";
import { StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useMemo, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { formatStepDuration, isActiveRun } from "../runs/run-display";

type VisibleStepCategory = "tool" | "thinking" | "text" | "status" | "error";

const RECENT_STEP_LIMIT = 6;
const POLL_INTERVAL_MS = 4_000;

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

function isVisibleStep(step: LogStep): boolean {
  return !(step.kind === "other" && step.event.kind !== "status" && step.event.kind !== "error");
}

function stepKey(step: LogStep): string {
  if (step.kind === "other") return `event-${step.event.kind}-${step.event.seq}`;
  return step.kind === "tool" ? `tool-${step.seq}` : step.key;
}

function describeVisibleStep(step: LogStep): {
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

function formatActionLine(title: string, subtitle?: string): string {
  return subtitle ? `${title} ${subtitle}` : title;
}

function StepKindChip({ step, category }: { step: LogStep; category: VisibleStepCategory }) {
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

function StepStatusIndicator({ step, category }: { step: LogStep; category: VisibleStepCategory }) {
  if (step.kind === "tool") {
    if (step.isError) {
      return <span className="shrink-0 text-[11px] font-medium text-danger-ink">{t("runToolError")}</span>;
    }
    if (!step.end) {
      return (
        <span className="inline-flex shrink-0 items-center gap-1 text-[11px] font-medium text-info-ink">
          <StatusDot tone="busy" pulse />
          <span>{t("runToolRunning")}</span>
        </span>
      );
    }
    return (
      <span
        className="inline-flex shrink-0 items-center gap-1 text-[11px] text-success-ink tabular-nums"
        title={t("runToolCompleted")}
      >
        <span aria-hidden="true">✓</span>
        {step.durationMs !== undefined ? (
          <>
            <span className="font-mono text-muted">{formatStepDuration(step.durationMs)}</span>
            <span className="sr-only">{t("runToolCompleted")}</span>
          </>
        ) : (
          <span>{t("runToolCompleted")}</span>
        )}
      </span>
    );
  }
  if (category === "error") {
    return <span className="shrink-0 text-[11px] font-medium text-danger-ink">{t("runLogError")}</span>;
  }
  return (
    <span aria-hidden="true" className="shrink-0 text-[11px] text-muted">
      ✓
    </span>
  );
}

export interface RunLiveActivityProps {
  run: Pick<Run, "id" | "status">;
  onOpenFullLog: () => void;
}

export function RunLiveActivity({ run, onOpenFullLog }: RunLiveActivityProps) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const panelId = useId();
  const [expanded, setExpanded] = useState(false);

  const isRunning = run.status === "running";
  const eventsQuery = useQuery({
    ...runEventsQueryOptions(api, workspaceId, run.id),
    enabled: isRunning,
    refetchInterval: isRunning ? POLL_INTERVAL_MS : false,
  });

  const visibleSteps = useMemo(() => {
    const events = eventsQuery.data?.events ?? [];
    return assembleRunLog(events).filter(isVisibleStep);
  }, [eventsQuery.data?.events]);

  if (!isActiveRun(run.status)) return null;

  if (run.status === "queued") {
    return (
      <div className="flex min-w-0 items-center gap-2 rounded-control border border-divider/80 bg-canvas/70 px-2.5 py-1.5 text-caption text-muted">
        <StatusDot tone="offline" />
        <span className="truncate">{t("runLiveQueued")}</span>
      </div>
    );
  }

  if (run.status === "claimed") {
    return (
      <div className="flex min-w-0 items-center gap-2 rounded-control border border-divider/80 bg-canvas/70 px-2.5 py-1.5 text-caption text-muted">
        <StatusDot tone="busy" pulse />
        <span className="truncate">{t("runLiveClaimed")}</span>
      </div>
    );
  }

  if (visibleSteps.length === 0) {
    return (
      <div className="flex min-w-0 items-center gap-2 rounded-control border border-divider/80 bg-canvas/70 px-2.5 py-1.5 text-caption text-muted">
        <StatusDot tone="busy" pulse />
        <span className="truncate">{t("runLiveAwaitingOutput")}</span>
      </div>
    );
  }

  const activeTool = [...visibleSteps].reverse().find(
    (step): step is Extract<LogStep, { kind: "tool" }> => step.kind === "tool" && !step.end,
  );
  const latestStep = visibleSteps.at(-1)!;
  const completedCount = visibleSteps.filter(step => step.kind !== "tool" || Boolean(step.end)).length;
  const recentSteps = visibleSteps.slice(-RECENT_STEP_LIMIT);

  const activeToolInfo = activeTool ? describeVisibleStep(activeTool) : null;
  const activeToolLine = activeToolInfo ? formatActionLine(activeToolInfo.title, activeToolInfo.subtitle) : "";
  const latestInfo = describeVisibleStep(latestStep);
  const latestLine = formatActionLine(latestInfo.title, latestInfo.subtitle);

  return (
    <div className="grid min-w-0 gap-2 rounded-control border border-divider/80 bg-canvas/70 px-2.5 py-2">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-2 gap-y-1">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <StatusDot tone="busy" pulse />
          {activeTool ? (
            <p className="min-w-0 truncate text-caption" title={activeToolLine}>
              <span className="text-muted">{t("runLiveExecutingPrefix")}</span>
              <span className="font-mono text-ink">{activeToolLine}</span>
            </p>
          ) : (
            <div className="flex min-w-0 flex-1 items-center gap-1.5">
              <StepKindChip step={latestStep} category={latestInfo.category} />
              <p
                className={`min-w-0 truncate text-caption text-ink ${latestStep.kind === "tool" ? "font-mono" : ""}`}
                title={latestLine}
              >
                {latestLine}
              </p>
            </div>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted tabular-nums">
            {completedCount > 0
              ? t("runLiveCompletedSteps", { count: completedCount })
              : t("runLiveStepCount", { count: visibleSteps.length })}
          </span>
          <button
            type="button"
            aria-expanded={expanded}
            aria-controls={panelId}
            onClick={() => setExpanded(prev => !prev)}
            className="cursor-pointer rounded-control px-1.5 py-0.5 text-dense font-medium text-action transition-colors hover:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action"
          >
            {t(expanded ? "runLiveCollapse" : "runLiveExpand")}
          </button>
        </div>
      </div>

      {expanded && (
        <div id={panelId} className="grid min-w-0 gap-2 border-t border-divider/70 pt-2">
          <ol aria-label={t("runLiveRecentSteps")} className="grid min-w-0 list-none gap-1">
            {recentSteps.map(step => {
              const info = describeVisibleStep(step);
              const fullLine = formatActionLine(info.title, info.subtitle);
              return (
                <li
                  key={stepKey(step)}
                  className="flex min-w-0 items-center justify-between gap-2 text-dense"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-1.5">
                    <StepKindChip step={step} category={info.category} />
                    {step.kind === "tool" ? (
                      <p className="flex min-w-0 flex-1 items-baseline gap-1.5 font-mono" title={fullLine}>
                        <span className="shrink-0 font-medium text-ink">{info.title}</span>
                        {info.subtitle && <span className="min-w-0 truncate text-muted">{info.subtitle}</span>}
                      </p>
                    ) : (
                      <p className="min-w-0 flex-1 truncate text-ink" title={info.title}>
                        {info.title}
                      </p>
                    )}
                  </div>
                  <StepStatusIndicator step={step} category={info.category} />
                </li>
              );
            })}
          </ol>

          <div className="flex justify-end border-t border-divider/60 pt-1.5">
            <button
              type="button"
              onClick={onOpenFullLog}
              className="cursor-pointer rounded-control text-dense font-medium text-action transition-colors hover:underline focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action"
            >
              {t("runLiveViewAllSteps", { count: visibleSteps.length })}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
