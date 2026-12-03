import type { Status, WorkflowStep } from "@baton/core";
import { Badge } from "@baton/ui";
import { t } from "../i18n";
import { statusLabel } from "../shared/status-label";
import { StatusIcon } from "../shared/status-icon";

export function WorkflowOverview({ steps, library }: { steps: readonly WorkflowStep[]; library: ReadonlyMap<string, Status> }) {
  if (!steps.length) return <p className="text-muted">{t("workflowStepsEmpty")}</p>;
  const ordered = [...steps].sort((a, b) => a.position - b.position);
  return (
    <ol aria-label={t("workflowSteps")} className="flex flex-wrap items-center gap-y-2">
      {ordered.map((step, index) => {
        const status = library.get(step.statusKey);
        return (
          <li key={step.statusKey} className="inline-flex max-w-full items-center">
            <span className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-divider bg-surface-subtle/70 px-2.5 py-0.5 text-caption font-medium text-ink">
              <StatusIcon
                statusKey={step.statusKey}
                category={status?.category}
                color={status?.color}
                isBuiltin={status?.isBuiltin}
                className="size-3.5 shrink-0"
              />
              <span className="wrap-anywhere">{statusLabel(status ?? step.statusKey)}</span>
              {step.handler.type !== "none" && <Badge tone="info">{t("workflowHandoffMarker")}</Badge>}
            </span>
            {index < ordered.length - 1 && (
              <span aria-hidden="true" className="px-1.5 text-caption text-muted/70 select-none">→</span>
            )}
          </li>
        );
      })}
    </ol>
  );
}
