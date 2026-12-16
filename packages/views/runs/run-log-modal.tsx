"use client";

import {
  assembleRunLog,
  chatRunEventsQueryOptions,
  describeRunEventPayload,
  normalizeRunEvent,
  paths,
  payloadObject,
  runEventsQueryOptions,
  runQueryOptions,
  runUsageQueryOptions,
  type ChatRunSummary,
  type LogStep,
  type Run,
  type RunEvent,
  type RunEventPayload,
  type RunStatus,
} from "@baton/core";
import {
  Avatar,
  Badge,
  Callout,
  CloseIcon,
  CopyButton,
  prefersReducedMotion,
  IconButton,
  Input,
  PanelDialog,
  SearchIcon,
  StatusDot,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { formatCount, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { agentName, useWorkspaceAgents } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import {
  formatCompactDuration,
  formatRunCost,
  formatRunDuration,
  formatRunOffset,
  formatRunTimeWindow,
  formatStepDuration,
  isActiveRun,
  runFailureKind,
  runFailureMessage,
  RunDuration,
  RunPrLink,
  RunStatusBadge,
  runTriggerLabel,
} from "./run-display";
import { RunPurgeTranscriptButton, RunTranscriptPurgedNotice } from "./run-transcript-purge";

type ModalFilter = "all" | "tool" | "thinking" | "text" | "status_error";
type StepCategory = "tool" | "thinking" | "text" | "status" | "error" | "other";

const TOOL_PREVIEW_KEYS = [
  "command",
  "commandline",
  "cmd",
  "path",
  "filepath",
  "absolutepath",
  "targetfile",
  "directorypath",
  "searchpath",
  "query",
  "term",
  "pattern",
  "url",
  "target",
  "prompt",
  "title",
  "name",
] as const;

const WAIT_GAP_MIN_MS = 500;
const WAIT_LEGEND_MIN_MS = 1_000;

const FILTER_OPTIONS: readonly { key: ModalFilter; labelKey: "runLogFilterAll" | "runTool" | "runThinking" | "runLogReply" | "runLogFilterStatusError" }[] = [
  { key: "all", labelKey: "runLogFilterAll" },
  { key: "tool", labelKey: "runTool" },
  { key: "thinking", labelKey: "runThinking" },
  { key: "text", labelKey: "runLogReply" },
  { key: "status_error", labelKey: "runLogFilterStatusError" },
];

function parseTimeMs(value: string | null | undefined): number | undefined {
  if (!value) return undefined;
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

function truncateLine(value: string, maxLength = 120): string {
  const collapsed = value.replace(/\s+/gu, " ").trim();
  if (collapsed.length <= maxLength) return collapsed;
  return `${collapsed.slice(0, maxLength - 1)}…`;
}

function firstNonEmptyLine(value: string): string {
  for (const line of value.split(/\r?\n/u)) {
    const trimmed = line.trim();
    if (trimmed.length > 0) return truncateLine(trimmed);
  }
  return "";
}

const FENCE_LINE_RE = /^\s*(`{3,}|~{3,})([^\n]*)$/u;

function formatLogPreviewText(value: string): string {
  let activeFenceChar: string | null = null;
  let activeFenceLen = 0;
  for (const rawLine of value.split(/\r?\n/u)) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    const fenceMatch = FENCE_LINE_RE.exec(trimmed);
    if (fenceMatch) {
      const fence = fenceMatch[1]!;
      const rest = fenceMatch[2]!.trim();
      if (activeFenceChar === null) {
        activeFenceChar = fence[0]!;
        activeFenceLen = fence.length;
        continue;
      }
      if (fence[0] === activeFenceChar && fence.length >= activeFenceLen && rest.length === 0) {
        activeFenceChar = null;
        activeFenceLen = 0;
        continue;
      }
    }
    if (activeFenceChar !== null) {
      // Preserve code lines inside fenced blocks verbatim without Markdown stripping.
      return truncateLine(trimmed);
    }
    const stripped = stripMarkdownPreview(trimmed).replace(/^·\s+/u, "");
    if (stripped.length > 0) return truncateLine(stripped);
  }
  return "";
}

function stepKey(step: LogStep): string {
  if (step.kind === "other") return `event-${step.event.kind}-${step.event.seq}`;
  return step.kind === "tool" ? `tool-${step.seq}` : step.key;
}

function stepCategory(step: LogStep): StepCategory {
  if (step.kind !== "other") return step.kind;
  const normalized = normalizeRunEvent(step.event);
  if (normalized.kind === "status") return "status";
  if (normalized.kind === "error") return "error";
  if (normalized.kind === "tool") return "tool";
  return "other";
}

function matchesFilter(category: StepCategory, filter: ModalFilter): boolean {
  if (filter === "all") return true;
  if (filter === "status_error") return category === "status" || category === "error";
  return category === filter;
}

const VIRTUAL_STEP_THRESHOLD = 80;
const DEFAULT_STEP_ROW_HEIGHT = 44;
const VIRTUAL_OVERSCAN = 12;

function computeStaticStepTiming(step: LogStep) {
  if (step.kind === "other") {
    const startMs = parseTimeMs(step.event.createdAt);
    return { startMs, endMs: startMs, durationMs: 0 as number | undefined, isRunningTool: false };
  }
  if (step.kind === "tool") {
    const explicitStart = parseTimeMs(step.start);
    const explicitEnd = parseTimeMs(step.end);
    const observed = parseTimeMs(step.observedAt);
    const startMs = explicitStart
      ?? (explicitEnd !== undefined && step.durationMs !== undefined ? explicitEnd - step.durationMs : observed);
    const isRunningTool = explicitEnd === undefined && step.durationMs === undefined && !step.isError;
    const endMs = explicitEnd
      ?? (startMs !== undefined && step.durationMs !== undefined ? startMs + step.durationMs : undefined);
    const durationMs = step.durationMs
      ?? (startMs !== undefined && endMs !== undefined ? Math.max(0, endMs - startMs) : undefined);
    return { startMs, endMs, durationMs, isRunningTool };
  }
  const startMs = parseTimeMs(step.start);
  const endMs = parseTimeMs(step.end) ?? startMs;
  const durationMs = startMs !== undefined && endMs !== undefined ? Math.max(0, endMs - startMs) : 0;
  return { startMs, endMs, durationMs: durationMs as number | undefined, isRunningTool: false };
}

const LiveStepDuration = memo(function LiveStepDuration({
  startMs,
  durationMs,
  running,
}: {
  startMs: number | undefined;
  durationMs: number | undefined;
  running: boolean;
}) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running || startMs === undefined) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, [running, startMs]);

  const effectiveDuration = durationMs ?? (running && startMs !== undefined ? Math.max(0, now - startMs) : (startMs !== undefined ? 0 : undefined));
  return (
    <span className="w-16 text-right font-mono text-dense text-muted tabular-nums">
      {effectiveDuration !== undefined ? formatStepDuration(effectiveDuration) : "—"}
    </span>
  );
});

function normalizeToolArgKey(key: string): string {
  return key.replace(/_/gu, "").toLowerCase();
}

function extractToolArgPreview(args: RunEventPayload | undefined): string {
  if (args === undefined || args === null) return "";
  if (typeof args === "string") return firstNonEmptyLine(args);
  const obj = payloadObject(args);
  if (obj) {
    const byNormalizedKey = new Map<string, string>();
    for (const [key, value] of Object.entries(obj)) {
      if (typeof value !== "string" || value.trim().length === 0) continue;
      const normalized = normalizeToolArgKey(key);
      if (!byNormalizedKey.has(normalized)) {
        byNormalizedKey.set(normalized, value);
      }
    }
    for (const key of TOOL_PREVIEW_KEYS) {
      const value = byNormalizedKey.get(key);
      if (value !== undefined) {
        return firstNonEmptyLine(value);
      }
    }
    return truncateLine(JSON.stringify(obj));
  }
  return truncateLine(describeRunEventPayload(args));
}

function describeOtherStep(step: Extract<LogStep, { kind: "other" }>): { title: string; subtitle?: string; detail: string } {
  const normalized = normalizeRunEvent(step.event);
  if (normalized.kind === "status") {
    if (normalized.phase === "turn_end") {
      const message = t(normalized.willRetry ? "runStatusRetrying" : "runStatusAgentEnded");
      return { title: message, detail: message };
    }
    if (normalized.phase === "settled") {
      const message = t(normalized.aborted ? "runStatusAborted" : "runStatusSettled");
      return { title: message, detail: message };
    }
    const payload = describeRunEventPayload(step.event.payload);
    return {
      title: normalized.phase || t("runEventStatus"),
      subtitle: firstNonEmptyLine(payload) || undefined,
      detail: payload,
    };
  }
  if (normalized.kind === "error") {
    const message = normalized.message ?? "";
    return {
      title: firstNonEmptyLine(message) || t("runLogError"),
      detail: message || describeRunEventPayload(step.event.payload),
    };
  }
  const payload = describeRunEventPayload(step.event.payload);
  return {
    title: step.event.kind || t("runEventOther"),
    subtitle: firstNonEmptyLine(payload) || undefined,
    detail: payload,
  };
}

function stepSummary(step: LogStep): { title: string; subtitle?: string } {
  if (step.kind === "other") {
    const { title, subtitle } = describeOtherStep(step);
    return subtitle ? { title, subtitle } : { title };
  }
  if (step.kind === "tool") {
    const subtitle = extractToolArgPreview(step.args);
    return {
      title: step.name || t("runTool"),
      ...(subtitle ? { subtitle } : {}),
    };
  }
  if (step.kind === "thinking") {
    return { title: formatLogPreviewText(step.text) || t("runThinking") };
  }
  return { title: formatLogPreviewText(step.text) || t("runStepReply") };
}

function stepSearchText(step: LogStep, summaryTitle?: string): string {
  if (step.kind === "other") {
    const { title, detail } = describeOtherStep(step);
    return [title, step.event.kind, detail].join("\n").toLowerCase();
  }
  if (step.kind === "tool") {
    return [
      step.name ?? "",
      step.args !== undefined ? describeRunEventPayload(step.args) : "",
      step.result !== undefined ? describeRunEventPayload(step.result) : "",
    ].join("\n").toLowerCase();
  }
  const cleaned = stripMarkdownPreview(step.text);
  const title = summaryTitle ?? stepSummary(step).title;
  return [step.text, cleaned, title].join("\n").toLowerCase();
}

interface SwimlaneSpan {
  stepKey: string;
  track: "model" | "tool";
  tone: "thinking" | "text" | "tool" | "error" | "running";
  label: string;
  durationMs: number;
  leftPct: number;
  widthPct: number;
}

interface SwimlaneWaitSpan {
  key: string;
  durationMs: number;
  leftPct: number;
  widthPct: number;
}

export function RunExecutionSwimlane({
  events,
  steps: providedSteps,
  startedAt,
  finishedAt,
  createdAt,
  status,
  selectedStepKey,
  onSelectStep,
}: {
  events: readonly RunEvent[];
  steps?: readonly LogStep[];
  startedAt?: string | null;
  finishedAt?: string | null;
  createdAt?: string | null;
  status?: RunStatus;
  selectedStepKey?: string;
  onSelectStep?: (key: string) => void;
}) {
  const isLive = Boolean(status && isActiveRun(status) && !finishedAt);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!isLive) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, [isLive]);

  const assembledSteps = useMemo(() => (providedSteps ? null : assembleRunLog(events)), [providedSteps, events]);
  const steps = providedSteps ?? assembledSteps ?? [];

  // Precompute static step labels & timings once per step list so the 1s live tick never re-stringifies payloads.
  const staticEntries = useMemo(() => {
    const out: {
      key: string;
      track: "tool" | "model";
      tone: SwimlaneSpan["tone"];
      isError: boolean;
      label: string;
      startMs: number | undefined;
      endMs: number | undefined;
      durationMs: number | undefined;
      isRunningTool: boolean;
    }[] = [];
    for (const step of steps) {
      if (step.kind === "other") continue;
      const key = stepKey(step);
      const timing = computeStaticStepTiming(step);
      const summary = stepSummary(step);
      if (step.kind === "tool") {
        out.push({
          key,
          track: "tool",
          tone: step.isError ? "error" : (!step.end ? "running" : "tool"),
          isError: Boolean(step.isError),
          label: summary.subtitle ? `${summary.title} ${summary.subtitle}` : summary.title,
          ...timing,
        });
      } else {
        out.push({
          key,
          track: "model",
          tone: step.kind,
          isError: false,
          label: `${step.kind === "thinking" ? t("runThinking") : t("runLogReply")}: ${summary.title}`,
          ...timing,
        });
      }
    }
    return out;
  }, [steps]);

  const timeline = useMemo(() => {
    const firstStepStart = staticEntries.find(item => item.startMs !== undefined)?.startMs;
    const runStartMs = parseTimeMs(startedAt) ?? parseTimeMs(createdAt) ?? firstStepStart;
    if (runStartMs === undefined) return null;

    let maxEndMs = runStartMs;
    for (const item of staticEntries) {
      // Keep the run end anchored to observed timestamps rather than inflating a finished
      // run's boundary with synthetic startMs + durationMs values.
      const observedEnd = item.endMs ?? (item.isRunningTool && isLive ? now : item.startMs);
      if (item.startMs !== undefined && item.startMs > maxEndMs) maxEndMs = item.startMs;
      if (observedEnd !== undefined && observedEnd > maxEndMs) maxEndMs = observedEnd;
    }
    const explicitFinishMs = parseTimeMs(finishedAt);
    const runEndMs = explicitFinishMs !== undefined
      ? Math.max(explicitFinishMs, runStartMs)
      : isLive
        ? Math.max(now, maxEndMs, runStartMs)
        : Math.max(maxEndMs, runStartMs);

    const totalMs = Math.max(0, runEndMs - runStartMs);
    const divisor = Math.max(totalMs, 1);

    const modelSpans: SwimlaneSpan[] = [];
    const toolSpans: SwimlaneSpan[] = [];
    const activeIntervals: { startMs: number; endMs: number }[] = [];
    let modelDurationMs = 0;
    let toolDurationMs = 0;
    let hasErrorSpan = false;

    for (const item of staticEntries) {
      const { key, track, tone, isError, label, startMs, endMs, durationMs, isRunningTool } = item;
      const rawStart = startMs ?? runStartMs;
      const resolvedEnd = endMs ?? (isRunningTool && isLive ? now : startMs);
      const rawDuration = durationMs ?? (startMs !== undefined && resolvedEnd !== undefined ? Math.max(0, resolvedEnd - startMs) : 0);
      // Compute the raw [rawStart, rawEnd] interval first, then intersect with [runStartMs, runEndMs]
      // so clamping never shifts a pre-start span forward or stretches a finished run's boundary.
      const rawEnd = Math.max(
        resolvedEnd ?? rawStart,
        rawStart + Math.max(0, rawDuration),
      );
      const clampedStart = Math.min(Math.max(rawStart, runStartMs), runEndMs);
      const clampedEnd = Math.min(Math.max(rawEnd, clampedStart), runEndMs);
      const effectiveDuration = clampedEnd - clampedStart;
      activeIntervals.push({ startMs: clampedStart, endMs: clampedEnd });
      const rawLeftPct = ((clampedStart - runStartMs) / divisor) * 100;
      const rawWidthPct = (effectiveDuration / divisor) * 100;
      const widthPct = Math.min(100, Math.max(rawWidthPct, 1));
      const leftPct = Math.min(Math.max(0, rawLeftPct), Math.max(0, 100 - widthPct));

      if (track === "tool") {
        toolDurationMs += effectiveDuration;
        if (isError) hasErrorSpan = true;
        toolSpans.push({
          stepKey: key,
          track: "tool",
          tone,
          label,
          durationMs: effectiveDuration,
          leftPct,
          widthPct,
        });
      } else {
        modelDurationMs += effectiveDuration;
        modelSpans.push({
          stepKey: key,
          track: "model",
          tone,
          label,
          durationMs: effectiveDuration,
          leftPct,
          widthPct,
        });
      }
    }

    if (modelSpans.length === 0 && toolSpans.length === 0) return null;

    // Identify uncovered intervals (CLI startup, unstreamed thinking, or model wait) so gaps
    // on the timeline explain elapsed duration instead of appearing empty.
    activeIntervals.sort((a, b) => a.startMs - b.startMs);
    const merged: { startMs: number; endMs: number }[] = [];
    for (const interval of activeIntervals) {
      const last = merged.at(-1);
      if (last && interval.startMs <= last.endMs) {
        if (interval.endMs > last.endMs) last.endMs = interval.endMs;
      } else {
        merged.push({ ...interval });
      }
    }

    const waitSpans: SwimlaneWaitSpan[] = [];
    let waitDurationMs = 0;
    let cursor = runStartMs;
    const pushWaitGap = (gapStart: number, gapEnd: number) => {
      const gapMs = gapEnd - gapStart;
      if (gapMs < WAIT_GAP_MIN_MS) return;
      waitDurationMs += gapMs;
      const leftPct = Math.min(100, Math.max(0, ((gapStart - runStartMs) / divisor) * 100));
      const widthPct = Math.min(100 - leftPct, Math.max((gapMs / divisor) * 100, 0.75));
      waitSpans.push({
        key: `wait-${gapStart}-${gapEnd}`,
        durationMs: gapMs,
        leftPct,
        widthPct,
      });
    };
    for (const interval of merged) {
      pushWaitGap(cursor, interval.startMs);
      if (interval.endMs > cursor) cursor = interval.endMs;
    }
    pushWaitGap(cursor, runEndMs);

    return {
      totalMs,
      modelSpans,
      toolSpans,
      waitSpans: waitDurationMs >= WAIT_LEGEND_MIN_MS ? waitSpans : [],
      waitDurationMs: waitDurationMs >= WAIT_LEGEND_MIN_MS ? waitDurationMs : 0,
      modelDurationMs,
      toolDurationMs,
      hasErrorSpan,
    };
  }, [staticEntries, startedAt, finishedAt, createdAt, isLive, now]);

  if (!timeline) return null;

  const spanToneClass: Record<SwimlaneSpan["tone"], string> = {
    thinking: "bg-online/85 hover:bg-online",
    text: "bg-info-ink/85 hover:bg-info-ink",
    tool: "bg-chart/85 hover:bg-chart",
    running: "bg-chart/70 animate-pulse motion-reduce:animate-none",
    error: "bg-error/90 hover:bg-error",
  };

  const renderSpan = (span: SwimlaneSpan) => {
    const selected = selectedStepKey === span.stepKey;
    const tooltip = `${span.label} (${formatStepDuration(span.durationMs)})`;
    const baseClass = `absolute top-1 bottom-1 z-10 rounded-[3px] transition-opacity ${spanToneClass[span.tone]} ${
      selected ? "ring-2 ring-action ring-offset-1 ring-offset-surface" : ""
    }`;
    const style = { left: `${span.leftPct}%`, width: `${span.widthPct}%` };

    if (onSelectStep) {
      return (
        <button
          key={span.stepKey}
          type="button"
          style={style}
          title={tooltip}
          aria-label={tooltip}
          aria-pressed={selected}
          onClick={() => onSelectStep(span.stepKey)}
          className={`${baseClass} cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action`}
        />
      );
    }

    return <span key={span.stepKey} style={style} title={tooltip} className={baseClass} />;
  };

  const axisTicks = [
    { key: "0", label: "0s", hideSmall: false },
    { key: "25", label: formatCompactDuration(timeline.totalMs * 0.25), hideSmall: true },
    { key: "50", label: formatCompactDuration(timeline.totalMs * 0.5), hideSmall: false },
    { key: "75", label: formatCompactDuration(timeline.totalMs * 0.75), hideSmall: true },
    { key: "100", label: formatCompactDuration(timeline.totalMs), hideSmall: false },
  ];

  return (
    <section
      aria-label={t("runLogTimelineLabel")}
      className="grid shrink-0 gap-2.5 rounded-panel border border-divider bg-canvas/70 px-3.5 py-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-dense text-muted">
        <div className="flex flex-wrap items-center gap-3">
          <span className="font-medium text-ink">{t("runLogTimelineLabel")}</span>
          <span className="inline-flex items-center gap-1">
            <span aria-hidden="true" className="size-2 rounded-full bg-online" />
            {t("runLogLegendThinking")}
          </span>
          <span className="inline-flex items-center gap-1">
            <span aria-hidden="true" className="size-2 rounded-full bg-info-ink" />
            {t("runLogReply")}
          </span>
          <span className="inline-flex items-center gap-1">
            <span aria-hidden="true" className="size-2 rounded-full bg-chart" />
            {t("runLogTrackTool")}
          </span>
          {timeline.waitDurationMs > 0 && (
            <span className="inline-flex items-center gap-1">
              <span aria-hidden="true" className="size-2 rounded-full bg-border-strong/50" />
              <span>{t("runLogLegendWaiting")}</span>
              <span className="font-mono tabular-nums">{formatCompactDuration(timeline.waitDurationMs)}</span>
            </span>
          )}
          {timeline.hasErrorSpan && (
            <span className="inline-flex items-center gap-1">
              <span aria-hidden="true" className="size-2 rounded-full bg-error" />
              {t("runLogLegendError")}
            </span>
          )}
        </div>
        <span className="font-mono tabular-nums">
          {formatCompactDuration(timeline.totalMs)}
        </span>
      </div>

      <div className="grid gap-1.5">
        <div className="flex items-center gap-3">
          <div className="flex w-28 shrink-0 items-center justify-between gap-2 text-dense tabular-nums">
            <span className="font-medium text-ink">{t("runLogTrackModel")}</span>
            <span className="font-mono text-muted">{formatCompactDuration(timeline.modelDurationMs)}</span>
          </div>
          <div className="relative h-6 min-w-0 flex-1 overflow-hidden rounded-control border border-divider/70 bg-surface-subtle/90">
            <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-1/4 border-l border-dashed border-divider/70" />
            <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-1/2 border-l border-dashed border-divider/70" />
            <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-3/4 border-l border-dashed border-divider/70" />
            {timeline.waitSpans.map(span => (
              <span
                key={span.key}
                style={{ left: `${span.leftPct}%`, width: `${span.widthPct}%` }}
                title={`${t("runLogLegendWaiting")} (${formatStepDuration(span.durationMs)})`}
                className="absolute top-1.5 bottom-1.5 rounded-[3px] bg-border-strong/30"
              />
            ))}
            {timeline.modelSpans.map(renderSpan)}
          </div>
        </div>

        <div className="flex items-center gap-3">
          <div className="flex w-28 shrink-0 items-center justify-between gap-2 text-dense tabular-nums">
            <span className="font-medium text-ink">{t("runLogTrackTool")}</span>
            <span className="font-mono text-muted">{formatCompactDuration(timeline.toolDurationMs)}</span>
          </div>
          <div className="relative h-6 min-w-0 flex-1 overflow-hidden rounded-control border border-divider/70 bg-surface-subtle/90">
            <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-1/4 border-l border-dashed border-divider/70" />
            <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-1/2 border-l border-dashed border-divider/70" />
            <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-3/4 border-l border-dashed border-divider/70" />
            {timeline.toolSpans.map(renderSpan)}
          </div>
        </div>

        <div className="flex items-center gap-3">
          <span className="w-28 shrink-0" aria-hidden="true" />
          <div className="flex min-w-0 flex-1 items-center justify-between font-mono text-[11px] text-muted tabular-nums">
            {axisTicks.map(tick => (
              <span key={tick.key} className={tick.hideSmall ? "max-sm:hidden" : undefined}>
                {tick.label}
              </span>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}

function StepBadge({ step, category }: { step: LogStep; category: StepCategory }) {
  if (step.kind === "tool") {
    return (
      <span
        className={`inline-flex shrink-0 items-center gap-1 rounded-control px-1.5 py-0.5 font-mono text-dense font-medium ${
          step.isError
            ? "bg-danger-surface text-danger-ink"
            : "bg-info-surface text-info-ink"
        }`}
      >
        <span aria-hidden="true">&gt;_</span>
      </span>
    );
  }
  if (category === "thinking") {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-control bg-success-surface px-1.5 py-0.5 text-dense font-medium text-success-ink">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-online" />
        {t("runThinking")}
      </span>
    );
  }
  if (category === "text") {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-control bg-info-surface px-1.5 py-0.5 text-dense font-medium text-info-ink">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-info-ink" />
        {t("runLogReply")}
      </span>
    );
  }
  if (category === "error") {
    return <Badge tone="danger">{t("runLogError")}</Badge>;
  }
  return <Badge tone="neutral">{t(category === "status" ? "runEventStatus" : "runEventOther")}</Badge>;
}

function StepDetailPanel({ step }: { step: LogStep }) {
  if (step.kind === "tool") {
    const argsText = step.args !== undefined ? describeRunEventPayload(step.args) : undefined;
    const resultText = step.result !== undefined ? describeRunEventPayload(step.result) : undefined;
    return (
      <div className="grid gap-3 border-t border-divider bg-canvas/80 px-4 py-3">
        {step.redacted && <p className="text-caption text-muted">{t("runToolDetailsHidden")}</p>}
        {step.truncated && <p className="text-caption text-muted">{t("runToolTruncated")}</p>}
        {argsText !== undefined && (
          <div className="grid gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-dense font-medium text-muted">{t("runToolArguments")}</span>
              <CopyButton
                variant="ghost"
                size="sm"
                className="min-h-6 px-2 py-0.5 text-dense"
                value={argsText}
                copyLabel={t("copy")}
                copiedLabel={t("copied")}
                failedLabel={t("copyError")}
              />
            </div>
            <pre className="max-h-72 min-w-0 overflow-auto rounded-control border border-divider bg-surface p-2.5 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink">
              {argsText}
            </pre>
          </div>
        )}
        {resultText !== undefined && (
          <div className="grid gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-dense font-medium text-muted">{t("runToolResult")}</span>
              <CopyButton
                variant="ghost"
                size="sm"
                className="min-h-6 px-2 py-0.5 text-dense"
                value={resultText}
                copyLabel={t("copy")}
                copiedLabel={t("copied")}
                failedLabel={t("copyError")}
              />
            </div>
            <pre className="max-h-80 min-w-0 overflow-auto rounded-control border border-divider bg-surface p-2.5 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink">
              {resultText}
            </pre>
          </div>
        )}
        {argsText === undefined && resultText === undefined && !step.redacted && (
          <p className="text-caption text-muted">{t("runLogNoDetail")}</p>
        )}
      </div>
    );
  }

  if (step.kind === "other") {
    const { detail } = describeOtherStep(step);
    return (
      <div className="grid gap-1.5 border-t border-divider bg-canvas/80 px-4 py-3">
        <div className="flex items-center justify-between gap-2">
          <span className="text-dense font-medium text-muted">{step.event.kind}</span>
          <CopyButton
            variant="ghost"
            size="sm"
            className="min-h-6 px-2 py-0.5 text-dense"
            value={detail}
            copyLabel={t("copy")}
            copiedLabel={t("copied")}
            failedLabel={t("copyError")}
          />
        </div>
        <pre className="max-h-72 min-w-0 overflow-auto rounded-control border border-divider bg-surface p-2.5 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink">
          {detail}
        </pre>
      </div>
    );
  }

  return (
    <div className="grid gap-1.5 border-t border-divider bg-canvas/80 px-4 py-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-dense font-medium text-muted">
          {t(step.kind === "thinking" ? "runThinking" : "runStepReply")}
        </span>
        <CopyButton
          variant="ghost"
          size="sm"
          className="min-h-6 px-2 py-0.5 text-dense"
          value={step.text}
          copyLabel={t("copy")}
          copiedLabel={t("copied")}
          failedLabel={t("copyError")}
        />
      </div>
      <pre className="max-h-80 min-w-0 overflow-auto rounded-control border border-divider bg-surface p-2.5 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink">
        {step.text}
      </pre>
    </div>
  );
}

export interface RunLogModalProps {
  runId: string;
  chatId?: string;
  runSummary?: ChatRunSummary;
  initialRun?: Run;
  agentId?: string;
  onClose: () => void;
}

export function RunLogModal({
  runId,
  chatId,
  runSummary,
  initialRun,
  agentId,
  onClose,
}: RunLogModalProps) {
  const api = useApi();
  const { id: workspaceId, slug } = useWorkspace();

  const shouldFetchRunDetail = !chatId;
  const detailQuery = useQuery({
    ...runQueryOptions(api, workspaceId, runId),
    enabled: shouldFetchRunDetail,
    initialData: initialRun,
    ...(chatId ? { retry: false } : {}),
  });
  const usageQuery = useQuery({
    ...runUsageQueryOptions(api, workspaceId, runId),
    enabled: shouldFetchRunDetail,
    ...(chatId ? { retry: false } : {}),
  });
  const issueEventsQuery = useQuery({
    ...runEventsQueryOptions(api, workspaceId, runId),
    enabled: !chatId,
  });
  const chatEventsQuery = useQuery({
    ...chatRunEventsQueryOptions(api, workspaceId, chatId ?? "", runId),
    enabled: Boolean(chatId),
  });
  const eventsQuery = chatId ? chatEventsQuery : issueEventsQuery;
  const agentsQuery = useWorkspaceAgents();

  const events = useMemo(() => eventsQuery.data?.events ?? [], [eventsQuery.data?.events]);
  const steps = useMemo(() => assembleRunLog(events), [events]);

  const run = detailQuery.data ?? initialRun;
  const effectiveStatus: RunStatus = run?.status ?? runSummary?.status ?? "unknown";
  const effectiveAgentId = run?.agentId ?? agentId;
  const effectiveTriggerKind = run?.triggerKind ?? runSummary?.triggerKind ?? (chatId ? "chat" : "");
  const effectiveCreatedAt = run?.createdAt ?? runSummary?.createdAt ?? events[0]?.createdAt ?? null;
  const effectiveStartedAt = run?.startedAt ?? runSummary?.startedAt ?? events[0]?.createdAt ?? null;
  const effectiveFinishedAt = run?.finishedAt
    ?? runSummary?.finishedAt
    ?? (!isActiveRun(effectiveStatus) ? events.at(-1)?.createdAt ?? null : null);
  const isLive = isActiveRun(effectiveStatus) && !effectiveFinishedAt;

  const agent = findById(agentsQuery.data?.agents, effectiveAgentId);
  const resolvedAgentName = effectiveAgentId ? agentName(effectiveAgentId, agentsQuery.data?.agents) : "";
  const timeWindow = formatRunTimeWindow(effectiveStartedAt, effectiveFinishedAt, effectiveCreatedAt);
  const failureText = run ? (runFailureMessage(run.failureMessage) || runFailureKind(run.failureKind)) : "";
  const transcriptPurgedAt = run?.transcriptPurgedAt ?? runSummary?.transcriptPurgedAt ?? null;

  const usageSummary = useMemo(() => {
    const rows = usageQuery.data?.usage ?? [];
    if (rows.length > 0) {
      let inputTokens = 0;
      let outputTokens = 0;
      let cacheReadTokens = 0;
      let cacheWriteTokens = 0;
      let totalTokens = 0;
      let costUsd = 0;
      let hasCost = false;
      for (const row of rows) {
        inputTokens += row.inputTokens;
        outputTokens += row.outputTokens;
        cacheReadTokens += row.cacheReadTokens;
        cacheWriteTokens += row.cacheWriteTokens;
        totalTokens += row.totalTokens;
        if (row.costUsd !== null) {
          costUsd += row.costUsd;
          hasCost = true;
        }
      }
      return {
        inputTokens,
        outputTokens,
        cacheReadTokens,
        cacheWriteTokens,
        totalTokens,
        costUsd: hasCost ? costUsd : null,
        hasBreakdown: true,
      };
    }
    if (runSummary && (runSummary.totalTokens > 0 || runSummary.costUsd !== null)) {
      return {
        inputTokens: 0,
        outputTokens: 0,
        cacheReadTokens: 0,
        cacheWriteTokens: 0,
        totalTokens: runSummary.totalTokens,
        costUsd: runSummary.costUsd,
        hasBreakdown: false,
      };
    }
    return null;
  }, [usageQuery.data?.usage, runSummary]);
  const costUsd = usageSummary?.costUsd ?? 0;
  const cachedTokens = usageSummary ? usageSummary.cacheReadTokens + usageSummary.cacheWriteTokens : 0;
  const usageBreakdownTitle = usageSummary?.hasBreakdown
    ? t("runLogTokensBreakdown", {
        input: formatCount(usageSummary.inputTokens),
        output: formatCount(usageSummary.outputTokens),
        cacheRead: formatCount(usageSummary.cacheReadTokens),
        cacheWrite: formatCount(usageSummary.cacheWriteTokens),
      })
    : undefined;

  const toolCallCount = useMemo(() => {
    const counted = steps.filter(step => step.kind === "tool").length;
    return counted > 0 ? counted : (runSummary?.toolCount ?? 0);
  }, [steps, runSummary?.toolCount]);

  const thinkingCount = useMemo(
    () => steps.filter(step => step.kind === "thinking").length,
    [steps],
  );

  const runStartMs = useMemo(
    () => parseTimeMs(effectiveStartedAt) ?? parseTimeMs(effectiveCreatedAt) ?? parseTimeMs(events[0]?.createdAt) ?? 0,
    [effectiveStartedAt, effectiveCreatedAt, events],
  );

  const [searchQuery, setSearchQuery] = useState("");
  const [filter, setFilter] = useState<ModalFilter>("all");
  const [expandedKeys, setExpandedKeys] = useState<ReadonlySet<string>>(() => new Set());
  const [selectedStepKey, setSelectedStepKey] = useState<string>();
  const [scrollRequest, setScrollRequest] = useState<{ key: string; seq: number } | null>(null);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const rowRefs = useRef(new Map<string, HTMLLIElement>());
  const measuredHeightsRef = useRef(new Map<string, number>());
  const [heightVersion, setHeightVersion] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(0);
  const [scrollTop, setScrollTop] = useState(0);

  const indexedSteps = useMemo(() => steps.flatMap(step => {
    const category = stepCategory(step);
    if (category === "other") return [];

    const key = stepKey(step);
    const timing = computeStaticStepTiming(step);
    const offsetMs = timing.startMs !== undefined ? Math.max(0, timing.startMs - runStartMs) : 0;
    const summary = stepSummary(step);
    return [{
      step,
      key,
      category,
      timing,
      offsetMs,
      summary,
      searchable: stepSearchText(step, summary.title),
    }];
  }), [steps, runStartMs]);

  const normalizedQuery = searchQuery.trim().toLowerCase();
  const filteredSteps = useMemo(() => indexedSteps.filter(item => {
    if (!matchesFilter(item.category, filter)) return false;
    if (normalizedQuery && !item.searchable.includes(normalizedQuery)) return false;
    return true;
  }), [indexedSteps, filter, normalizedQuery]);

  useEffect(() => {
    const el = scrollContainerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const syncHeight = () => setViewportHeight(el.clientHeight);
    syncHeight();
    const observer = new ResizeObserver(syncHeight);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const handleListScroll = useCallback(() => {
    const el = scrollContainerRef.current;
    if (el) setScrollTop(el.scrollTop);
  }, []);

  const shouldVirtualize = filteredSteps.length > VIRTUAL_STEP_THRESHOLD && viewportHeight > 0;
  const virtualMetrics = useMemo(() => {
    void heightVersion;
    if (!shouldVirtualize) return null;
    const heights = measuredHeightsRef.current;
    const count = filteredSteps.length;
    const offsets = new Array<number>(count + 1);
    offsets[0] = 0;
    for (let i = 0; i < count; i += 1) {
      const h = heights.get(filteredSteps[i]!.key) ?? DEFAULT_STEP_ROW_HEIGHT;
      offsets[i + 1] = offsets[i]! + h;
    }
    const totalHeight = offsets[count]!;
    const findStart = (y: number) => {
      let lo = 0;
      let hi = count;
      while (lo < hi) {
        const mid = (lo + hi) >>> 1;
        if (offsets[mid + 1]! <= y) lo = mid + 1;
        else hi = mid;
      }
      return lo;
    };
    const startIdx = Math.max(0, findStart(scrollTop) - VIRTUAL_OVERSCAN);
    const endIdx = Math.min(count, findStart(scrollTop + viewportHeight) + 1 + VIRTUAL_OVERSCAN);
    return {
      offsets,
      startIdx,
      endIdx,
      topSpacer: offsets[startIdx]!,
      bottomSpacer: Math.max(0, totalHeight - offsets[endIdx]!),
    };
  }, [filteredSteps, heightVersion, scrollTop, shouldVirtualize, viewportHeight]);

  const visibleSteps = virtualMetrics
    ? filteredSteps.slice(virtualMetrics.startIdx, virtualMetrics.endIdx)
    : filteredSteps;

  useEffect(() => {
    if (!scrollRequest) return;
    if (virtualMetrics && scrollContainerRef.current) {
      const idx = filteredSteps.findIndex(item => item.key === scrollRequest.key);
      if (idx >= 0) {
        scrollContainerRef.current.scrollTop = Math.max(0, virtualMetrics.offsets[idx]! - 48);
      }
    }
    const node = rowRefs.current.get(scrollRequest.key);
    node?.scrollIntoView?.({ block: "nearest", behavior: prefersReducedMotion() ? "auto" : "smooth" });
  }, [filteredSteps, scrollRequest, virtualMetrics]);

  function toggleStep(key: string) {
    setSelectedStepKey(key);
    setExpandedKeys(prev => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  function handleSelectSwimlaneStep(key: string) {
    const currentlyVisible = filteredSteps.some(item => item.key === key);
    if (!currentlyVisible) {
      setFilter("all");
      setSearchQuery("");
    }
    setSelectedStepKey(key);
    setExpandedKeys(prev => {
      const next = new Set(prev);
      next.add(key);
      return next;
    });
    setScrollRequest(prev => ({ key, seq: (prev?.seq ?? 0) + 1 }));
  }

  const hasDurationTiming = Boolean(effectiveStartedAt && (effectiveFinishedAt || effectiveStatus === "running"));

  return (
    <PanelDialog label={t("runLogModalTitle")} onClose={onClose}>
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <header className="grid shrink-0 gap-2.5 border-b border-divider bg-surface px-5 py-3.5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
              <RunStatusBadge status={effectiveStatus} />
              {resolvedAgentName && (
                <span className="inline-flex min-w-0 items-center gap-1.5 text-control font-medium text-ink">
                  <Avatar
                    size="xs"
                    kind="agent"
                    name={resolvedAgentName}
                    avatar={agent?.avatar}
                    seed={agent?.id ?? effectiveAgentId}
                    isChiefOfStaff={agent?.isChiefOfStaff}
                  />
                  <span className="truncate">{resolvedAgentName}</span>
                </span>
              )}
              {effectiveTriggerKind && (
                <Badge tone="neutral">{runTriggerLabel(effectiveTriggerKind)}</Badge>
              )}
              <span className="inline-flex items-center gap-1 text-caption font-medium text-ink tabular-nums">
                <span className="text-muted">{t("runLogElapsedPrefix")}</span>
                {hasDurationTiming ? (
                  <RunDuration
                    startedAt={effectiveStartedAt}
                    finishedAt={effectiveFinishedAt}
                    status={effectiveStatus}
                  />
                ) : runSummary?.durationMs != null ? (
                  <span>{formatRunDuration(runSummary.durationMs)}</span>
                ) : (
                  <span>{t("runUnknown")}</span>
                )}
              </span>
              {timeWindow && (
                <span
                  aria-label={`${t("runLogTimeRangeLabel")} ${timeWindow.label}`}
                  title={timeWindow.title}
                  className="font-mono text-caption text-muted tabular-nums"
                >
                  {timeWindow.label}
                </span>
              )}
            </div>

            <div className="flex shrink-0 items-center gap-2">
              <RunPurgeTranscriptButton runId={runId} chatId={chatId} status={effectiveStatus} purgedAt={transcriptPurgedAt} />
              {!chatId && (
                <NavigationLink
                  href={paths.run(slug, runId)}
                  onClick={onClose}
                  className="rounded-control border border-divider bg-surface px-2.5 py-1 text-caption font-medium text-ink no-underline! transition-colors hover:bg-surface-subtle"
                >
                  {t("runLogOpenDetail")}
                </NavigationLink>
              )}
              <IconButton aria-label={t("close")} title={t("close")} onClick={onClose}>
                <CloseIcon />
              </IconButton>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-dense text-muted tabular-nums">
            <span className="inline-flex items-center gap-1 rounded-full bg-surface-subtle px-2.5 py-0.5 text-ink">
              <span aria-hidden="true" className="font-mono text-info-ink">&gt;_</span>
              <span>{t("runLogToolCallCount", { count: toolCallCount })}</span>
            </span>
            <span className="inline-flex items-center gap-1 rounded-full bg-surface-subtle px-2.5 py-0.5 text-ink">
              <span aria-hidden="true" className="size-1.5 rounded-full bg-online" />
              <span>{t("runLogThinkingCount", { count: thinkingCount })}</span>
            </span>
            {usageSummary && usageSummary.totalTokens > 0 && (
              <span
                title={usageBreakdownTitle}
                className="inline-flex items-center gap-1.5 rounded-full bg-surface-subtle px-2.5 py-0.5 text-ink"
              >
                <span>{t("runLogTokensCount", { tokens: formatCount(usageSummary.totalTokens) })}</span>
                {cachedTokens > 0 && (
                  <span className="text-muted">
                    {t("runLogTokensCached", { tokens: formatCount(cachedTokens) })}
                  </span>
                )}
              </span>
            )}
            {costUsd > 0 && (
              <span className="inline-flex items-center gap-1 rounded-full bg-surface-subtle px-2.5 py-0.5 font-mono text-ink">
                {formatRunCost(costUsd)}
              </span>
            )}
            {run?.branchName && (
              <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-dense text-ink">
                {run.branchName}
              </code>
            )}
            {run?.prUrl && <RunPrLink url={run.prUrl} />}
          </div>
        </header>

        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden px-5 py-4">
          <LoadFeedback queries={chatId ? [eventsQuery] : [detailQuery, eventsQuery]} />
          <RunTranscriptPurgedNotice purgedAt={transcriptPurgedAt} />

          {failureText && (
            <Callout tone="warning" role="alert">
              <p className="text-caption whitespace-pre-wrap wrap-anywhere">{failureText}</p>
            </Callout>
          )}

          <RunExecutionSwimlane
            events={events}
            steps={steps}
            startedAt={effectiveStartedAt}
            finishedAt={effectiveFinishedAt}
            createdAt={effectiveCreatedAt}
            status={effectiveStatus}
            selectedStepKey={selectedStepKey}
            onSelectStep={handleSelectSwimlaneStep}
          />

          <div className="flex shrink-0 flex-wrap items-center gap-2.5">
            <div className="relative min-w-48 flex-1">
              <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted">
                <SearchIcon />
              </span>
              <Input
                type="search"
                className="pl-8"
                value={searchQuery}
                onChange={event => setSearchQuery(event.target.value)}
                placeholder={t("runLogSearchPlaceholder")}
                aria-label={t("runLogSearchPlaceholder")}
              />
            </div>

            <span className="shrink-0 text-caption font-medium text-muted tabular-nums">
              {t("runLogStepCount", { count: filteredSteps.length })}
            </span>

            <div
              role="group"
              aria-label={t("runStepType")}
              className="flex flex-wrap items-center gap-1 rounded-control border border-divider bg-surface-subtle/70 p-0.5"
            >
              {FILTER_OPTIONS.map(option => {
                const active = filter === option.key;
                return (
                  <button
                    key={option.key}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setFilter(option.key)}
                    className={`cursor-pointer rounded-[5px] px-2.5 py-1 text-dense font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action ${
                      active
                        ? "bg-surface text-ink shadow-xs"
                        : "text-muted hover:text-ink"
                    }`}
                  >
                    {t(option.labelKey)}
                  </button>
                );
              })}
            </div>
          </div>

          <div
            ref={scrollContainerRef}
            onScroll={shouldVirtualize ? handleListScroll : undefined}
            className="min-h-0 flex-1 overflow-y-auto rounded-panel border border-divider bg-surface"
          >
            {filteredSteps.length > 0 ? (
              <ol role="list" aria-label={t("runSteps")} className="divide-y divide-divider">
                {virtualMetrics && virtualMetrics.topSpacer > 0 && (
                  <li aria-hidden="true" style={{ height: virtualMetrics.topSpacer }} className="border-none!" />
                )}
                {visibleSteps.map(({ step, key, category, timing, offsetMs, summary }) => {
                  const expanded = expandedKeys.has(key);
                  const selected = selectedStepKey === key;
                  return (
                    <li
                      key={key}
                      ref={node => {
                        if (node) {
                          rowRefs.current.set(key, node);
                          if (shouldVirtualize) {
                            const measured = node.offsetHeight;
                            if (measured > 0 && measuredHeightsRef.current.get(key) !== measured) {
                              measuredHeightsRef.current.set(key, measured);
                              setHeightVersion(v => v + 1);
                            }
                          }
                        } else {
                          rowRefs.current.delete(key);
                        }
                      }}
                      data-step-key={key}
                      className={selected ? "bg-info-surface/30" : undefined}
                    >
                      <button
                        type="button"
                        aria-expanded={expanded}
                        onClick={() => toggleStep(key)}
                        className="flex w-full cursor-pointer items-center gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-subtle/70 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action"
                      >
                        <span className="w-14 shrink-0 font-mono text-dense text-muted tabular-nums">
                          {formatRunOffset(offsetMs)}
                        </span>
                        <StepBadge step={step} category={category} />
                        <span className="flex min-w-0 flex-1 items-baseline gap-2 truncate text-control">
                          <span className={step.kind === "tool" ? "shrink-0 font-mono font-medium text-ink" : "truncate text-ink"}>
                            {summary.title}
                          </span>
                          {summary.subtitle && (
                            <span className="min-w-0 truncate font-mono text-caption text-muted">
                              {summary.subtitle}
                            </span>
                          )}
                        </span>
                        <span className="flex shrink-0 items-center gap-2">
                          {step.kind === "tool" && step.isError && (
                            <Badge tone="danger">{t("runToolError")}</Badge>
                          )}
                          {step.kind === "tool" && !step.end && !step.isError && (
                            <Badge tone="info">
                              <StatusDot tone="busy" pulse />
                              {t("runToolRunning")}
                            </Badge>
                          )}
                          <LiveStepDuration
                            startMs={timing.startMs}
                            durationMs={timing.durationMs}
                            running={timing.isRunningTool && isLive}
                          />
                        </span>
                      </button>
                      {expanded && <StepDetailPanel step={step} />}
                    </li>
                  );
                })}
                {virtualMetrics && virtualMetrics.bottomSpacer > 0 && (
                  <li aria-hidden="true" style={{ height: virtualMetrics.bottomSpacer }} className="border-none!" />
                )}
              </ol>
            ) : !eventsQuery.isPending ? (
              <p className="px-4 py-8 text-center text-caption text-muted">
                {steps.length === 0 ? t("runLogsEmpty") : t("runLogSearchEmpty")}
              </p>
            ) : null}
          </div>
        </div>
      </div>
    </PanelDialog>
  );
}
