import type { Status, WorkflowStep } from "@baton/core";
import { Badge, ColorSwatch } from "@baton/ui";
import { t } from "../i18n";
import { statusLabel } from "../shared/status-label";

export function WorkflowOverview({ steps, library }: { steps: readonly WorkflowStep[]; library: ReadonlyMap<string, Status> }) {
  if (!steps.length) return <p className="text-muted">{t("workflowStepsEmpty")}</p>;
  return (
    <ol aria-label={t("workflowSteps")} className="flex flex-wrap gap-2">
      {[...steps].sort((a, b) => a.position - b.position).map(step => {
        const status = library.get(step.statusKey);
        return (
          <li key={step.statusKey} className="inline-flex max-w-full flex-wrap items-center gap-2 rounded-control border border-divider px-2 py-1 text-caption">
            {status && <ColorSwatch color={status.color} className="size-2.5" />}
            <span className="wrap-anywhere">{statusLabel(status ?? step.statusKey)}</span>
            {step.handler.type !== "none" && <Badge>{t("workflowHandoffMarker")}</Badge>}
          </li>
        );
      })}
    </ol>
  );
}
