import type { Status, StatusRemap, StatusUsage, UpdateWorkflowInput } from "@baton/core";
import { Button, Callout, Dialog, Field, Select } from "@baton/ui";
import { useState } from "react";
import { format, t } from "../i18n";
import { statusLabel } from "../status-label";

export type WorkflowRemap = {
  statuses: StatusUsage[];
  input: UpdateWorkflowInput;
  error?: string;
};

export function WorkflowRemapDialog({ remap, library, pending, onSave, onClose }: {
  remap: WorkflowRemap;
  library: ReadonlyMap<string, Status>;
  pending: boolean;
  onSave: (mapping: StatusRemap) => void;
  onClose: () => void;
}) {
  const [targets, setTargets] = useState<StatusRemap>({});
  const removed = new Set(remap.statuses.map(status => status.statusKey));
  const options = remap.input.steps.filter(step => !removed.has(step.statusKey));
  const ready = remap.statuses.every(({ statusKey }) => options.some(step => step.statusKey === targets[statusKey]));
  return (
    <Dialog title={t("workflowRemap")} onClose={onClose} busy={pending}>
      <form className="grid gap-4" onSubmit={event => {
        event.preventDefault();
        if (ready && !pending) onSave(Object.fromEntries(remap.statuses.map(({ statusKey }) => [statusKey, targets[statusKey]!])));
      }}>
        <p className="text-muted">{t("workflowRemapIntro")}</p>
        {remap.error && <Callout role="alert" tone="warning">{remap.error}</Callout>}
        {remap.statuses.map(({ statusKey, issueCount }, index) => (
          <Field key={statusKey} label={format(t("workflowRemapRow"), {
            name: statusLabel(library.get(statusKey) ?? statusKey), count: issueCount,
          })}>
            {props => <Select {...props} autoFocus={index === 0} disabled={pending} value={targets[statusKey] ?? ""}
              onChange={event => setTargets({ ...targets, [statusKey]: event.target.value })}>
              <option value="">{t("workflowRemapPlaceholder")}</option>
              {options.map(step => <option key={step.statusKey} value={step.statusKey}>
                {statusLabel(library.get(step.statusKey) ?? step.statusKey)}
              </option>)}
            </Select>}
          </Field>
        ))}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={!ready} loading={pending}>{t("workflowRemapSave")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </div>
      </form>
    </Dialog>
  );
}
