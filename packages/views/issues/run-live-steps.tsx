import type { LogStep } from "@baton/core";
import { StatusDot } from "@baton/ui";
import { t } from "../i18n";
import { formatStepDuration } from "../runs/run-display";
import { describeVisibleStep, formatActionLine, StepKindChip, stepKey, type VisibleStepCategory } from "./run-live-step";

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

export default function RunLiveSteps({ panelId, steps, onOpenFullLog }: {
  panelId: string; steps: readonly LogStep[]; onOpenFullLog: () => void;
}) {
  return (
    <div id={panelId} className="grid min-w-0 gap-2 border-t border-divider/70 pt-2">
      <ol aria-label={t("runLiveRecentSteps")} className="grid min-w-0 list-none gap-1">
        {steps.slice(-6).map(step => {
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
          {t("runLiveViewAllSteps", { count: steps.length })}
        </button>
      </div>
    </div>
  );
}
