import type { Status, StatusRemap, StatusUsage } from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Select } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { statusLabel } from "../shared/status-label";

export function StatusRemapDialog({ statuses, targetKeys, library, intro, error, pending, onSave, onClose }: {
  statuses: readonly StatusUsage[];
  targetKeys: readonly string[];
  library: ReadonlyMap<string, Status>;
  intro: string;
  error?: string;
  pending: boolean;
  onSave: (mapping: StatusRemap) => void;
  onClose: () => void;
}) {
  const [targets, setTargets] = useState<StatusRemap>({});
  const ready = statuses.every(({ statusKey }) => targetKeys.includes(targets[statusKey]!));
  return (
    <Dialog title={t("workflowRemap")} onClose={onClose} busy={pending}>
      <DialogForm onSubmit={event => {
        event.preventDefault();
        if (ready && !pending) onSave(Object.fromEntries(statuses.map(({ statusKey }) => [statusKey, targets[statusKey]!])));
      }}>
        <DialogBody>
          <div className="grid gap-4">
            <p className="text-muted">{intro}</p>
            {error && <Callout role="alert" tone="warning">{error}</Callout>}
            {statuses.map(({ statusKey, issueCount }, index) => (
              <Field key={statusKey} label={t("workflowRemapRow", {
                name: statusLabel(library.get(statusKey) ?? statusKey), count: issueCount,
              })}>
                {props => <Select {...props} autoFocus={index === 0} disabled={pending} value={targets[statusKey] ?? ""}
                  onChange={event => setTargets({ ...targets, [statusKey]: event.target.value })}>
                  <option value="">{t("workflowRemapPlaceholder")}</option>
                  {targetKeys.map(key => <option key={key} value={key}>
                    {statusLabel(library.get(key) ?? key)}
                  </option>)}
                </Select>}
              </Field>
            ))}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" disabled={!ready} loading={pending}>{t("workflowRemapSave")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
