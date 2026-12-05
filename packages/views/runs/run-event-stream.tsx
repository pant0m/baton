import {
  assembleRunLog, describeRunEventPayload, normalizeRunEvent, payloadObject, type LogStep, type RunEvent,
} from "@baton/core";
import { Badge, Button, Select, StatusDot } from "@baton/ui";
import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent } from "react";
import { t } from "../i18n";
import { RuntimeTimestamp } from "../shared/runtime-display";
import { formatRunDuration } from "./run-display";

const kinds = ["text", "thinking", "tool", "status", "error", "other"] as const;
type StepKind = typeof kinds[number];
type Filter = "all" | StepKind;

function stepKind(step: LogStep): StepKind {
  if (step.kind !== "other") return step.kind;
  switch (step.event.kind) {
    case "message": return "text";
    case "thinking": return "thinking";
    case "tool_start":
    case "tool_update":
    case "tool_end": return "tool";
    case "status": return "status";
    case "error": return "error";
    default: return "other";
  }
}

function stepLabel(kind: StepKind) {
  switch (kind) {
    case "text": return t("runStepReply");
    case "thinking": return t("runThinking");
    case "tool": return t("runTool");
    case "status": return t("runEventStatus");
    case "error": return t("runLogError");
    case "other": return t("runEventOther");
  }
}

function StepKindLabel({ kind }: { kind: StepKind }) {
  const label = stepLabel(kind);
  if (kind === "text" || kind === "tool") return <span>{label}</span>;
  return <Badge tone={kind === "error" ? "danger" : "neutral"}>{label}</Badge>;
}

function ToolStatusBadge({ step }: { step: Extract<LogStep, { kind: "tool" }> }) {
  if (step.isError) return <Badge tone="danger">{t("runToolError")}</Badge>;
  if (step.end) return <Badge tone="success">{t("runToolCompleted")}</Badge>;
  return <Badge tone="info"><StatusDot tone="busy" pulse />{t("runToolRunning")}</Badge>;
}

function stepKey(step: LogStep) {
  if (step.kind === "other") return `event-${step.event.kind}-${step.event.seq}`;
  return step.kind === "tool" ? `tool-${step.seq}` : step.key;
}

function stepStart(step: LogStep) {
  if (step.kind === "other") return step.event.createdAt;
  if (step.kind !== "tool") return step.start;
  if (step.start) return step.start;
  if (step.end && step.durationMs !== undefined) {
    const start = new Date(Date.parse(step.end) - step.durationMs);
    if (Number.isFinite(start.getTime())) return start.toISOString();
  }
  return step.observedAt;
}

function stepDuration(step: LogStep) {
  if (step.kind === "other") return 0;
  if (step.kind !== "tool") return Date.parse(step.end) - Date.parse(step.start);
  if (step.durationMs !== undefined) return step.durationMs;
  if (step.start && step.end) return Date.parse(step.end) - Date.parse(step.start);
  return undefined;
}

function LogText({ value }: { value: string }) {
  return <pre className="min-w-0 whitespace-pre-wrap wrap-anywhere rounded-control border border-divider bg-canvas p-3 font-mono text-caption">{value}</pre>;
}

function StepContent({ step }: { step: LogStep }) {
  if (step.kind === "tool") {
    return <div className="grid gap-3">
      {step.redacted && <p className="text-caption text-muted">{t("runToolDetailsHidden")}</p>}
      {step.truncated && <p className="text-caption text-muted">{t("runToolTruncated")}</p>}
      {step.args !== undefined && <div className="grid gap-1">
        <h3 className="text-caption font-medium text-muted">{t("runToolArguments")}</h3>
        <LogText value={describeRunEventPayload(step.args)} />
      </div>}
      {step.result !== undefined && <div className="grid gap-1">
        <h3 className="text-caption font-medium text-muted">{t("runToolResult")}</h3>
        <LogText value={describeRunEventPayload(step.result)} />
      </div>}
    </div>;
  }
  if (step.kind !== "other") return <LogText value={step.text} />;
  const { event } = step;
  const normalized = normalizeRunEvent(event);
  if (normalized.kind === "status") {
    if (normalized.phase === "turn_end") return <p>{t(normalized.willRetry ? "runStatusRetrying" : "runStatusAgentEnded")}</p>;
    if (normalized.phase === "settled") return <p>{t(normalized.aborted ? "runStatusAborted" : "runStatusSettled")}</p>;
  }
  const message = event.kind === "error" ? payloadObject(event.payload)?.message : undefined;
  if (typeof message === "string") return <p className="whitespace-pre-wrap wrap-anywhere">{message}</p>;
  return <LogText value={describeRunEventPayload(event.payload)} />;
}

// Match the layout breakpoint so the selected content only appears once in the DOM.
const wideQuery = "(min-width: 64rem)";
function subscribeWide(onChange: () => void) {
  const media = window.matchMedia?.(wideQuery);
  media?.addEventListener("change", onChange);
  return () => media?.removeEventListener("change", onChange);
}
const isWide = () => window.matchMedia?.(wideQuery).matches ?? false;
const narrowOnServer = () => false;

export function RunEventStream({ events }: { events: readonly RunEvent[] }) {
  const wide = useSyncExternalStore(subscribeWide, isWide, narrowOnServer);
  const detailId = useId();
  const steps = useMemo(() => assembleRunLog(events), [events]);
  const [filter, setFilter] = useState<Filter>("all");
  const [pinned, setPinned] = useState<string>();
  const [collapsed, setCollapsed] = useState(false);
  const visible = filter === "all" ? steps : steps.filter(step => stepKind(step) === filter);
  const defaultSelected = [...visible].reverse().find(step => stepKind(step) !== "status") ?? visible.at(-1);
  const selected = visible.find(step => stepKey(step) === pinned) ?? defaultSelected;
  const selectedKey = selected && stepKey(selected);
  const selectedButton = useRef<HTMLButtonElement>(null);
  const detail = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!wide) return;
    const button = selectedButton.current;
    const list = button?.closest("ol");
    if (button && list) {
      const row = button.getBoundingClientRect();
      const viewport = list.getBoundingClientRect();
      if (row.bottom > viewport.bottom) list.scrollTop += row.bottom - viewport.bottom;
      if (row.top < viewport.top) list.scrollTop -= viewport.top - row.top;
    }
    if (detail.current) detail.current.scrollTop = 0;
  }, [selectedKey, wide]);

  function select(step: LogStep) {
    // Selecting the default tail step unpins so future non-status steps continue to follow.
    setPinned(step === defaultSelected ? undefined : stepKey(step));
    setCollapsed(false);
  }

  function move(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
    event.preventDefault();
    const direction = event.key === "ArrowUp" ? -1 : 1;
    const next = visible[index + direction];
    if (!next) return;
    const sibling = direction === -1 ? event.currentTarget.closest("li")?.previousElementSibling
      : event.currentTarget.closest("li")?.nextElementSibling;
    select(next);
    sibling?.querySelector("button")?.focus();
  }

  if (!steps.length) return <p className="text-muted">{t("runLogsEmpty")}</p>;
  return <div className="grid min-h-0 min-w-0 flex-1 gap-2 lg:grid-rows-[auto_minmax(0,1fr)]">
    <label className="flex flex-wrap items-center gap-2 text-caption text-muted">
      {t("runStepType")}
      <Select className="w-auto! max-w-full" value={filter} onChange={event => {
        setFilter(event.target.value as Filter);
        setPinned(undefined);
        setCollapsed(false);
      }}>
        <option value="all">{t("runStepAll")}</option>
        {kinds.map(kind => <option key={kind} value={kind}>{stepLabel(kind)}</option>)}
      </Select>
    </label>
    {selected ? <div className="grid min-h-0 min-w-0 overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card) lg:grid-cols-[minmax(16rem,1fr)_minmax(0,2fr)]">
      {/* `relative` keeps the visually hidden labels inside this scroll area; unpositioned, they add its full length to the page. */}
      <ol role="list" aria-label={t("runSteps")} className="relative min-w-0 list-none divide-y divide-divider lg:overflow-y-auto lg:border-r lg:border-divider">
        {visible.map((step, index) => {
          const key = stepKey(step);
          const active = key === selectedKey;
          const expanded = active && !collapsed;
          const duration = stepDuration(step);
          return <li key={key} className="min-w-0">
            <Button ref={active ? selectedButton : undefined} id={`${detailId}-${key}`} variant="ghost"
              tabIndex={active ? 0 : -1}
              aria-current={active && (wide || expanded) ? "step" : undefined}
              aria-expanded={wide ? undefined : expanded}
              aria-controls={wide || expanded ? detailId : undefined}
              className="grid! w-full justify-start! gap-1! rounded-none! border-l-2 border-l-transparent px-3! text-left text-ink! hover:bg-surface-subtle/60! focus-visible:outline-offset-[-2px] aria-[current=step]:border-l-action aria-[current=step]:bg-info-surface/70!"
              onClick={() => {
                if (!wide && expanded) setCollapsed(true);
                else select(step);
              }}
              onKeyDown={event => move(event, index)}>
              <span className="flex flex-wrap items-center gap-x-2 gap-y-1 wrap-anywhere">
                <StepKindLabel kind={stepKind(step)} />
                {step.kind === "tool" && <>
                  {step.name && <span className="font-mono text-caption">{step.name}</span>}
                  <ToolStatusBadge step={step} />
                </>}
              </span>
              <span className="flex flex-wrap gap-x-3 text-caption font-normal text-muted tabular-nums">
                <span><span className="sr-only">{t("runStartedAt")} </span><RuntimeTimestamp value={stepStart(step)} /></span>
                <span><span className="sr-only">{t("runDuration")} </span>
                  {duration !== undefined && duration >= 0 ? formatRunDuration(duration) : t("runUnknown")}
                </span>
              </span>
            </Button>
            {!wide && expanded && <div id={detailId} className="border-t border-divider bg-surface p-3">
              <StepContent step={step} />
            </div>}
          </li>;
        })}
      </ol>
      {wide && <div ref={detail} id={detailId} role="region" aria-labelledby={`${detailId}-${selectedKey}`}
        tabIndex={0} className="min-w-0 overflow-y-auto p-4 focus-visible:outline-offset-[-2px]">
        <StepContent step={selected} />
      </div>}
    </div> : <p className="text-muted">{t("runStepFilterEmpty")}</p>}
  </div>;
}
