import type { IssueDetail, IssueType, IssueTypeField } from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { SavedIssueProperty, useFieldSave, type IssueSave } from "./issue-property-field";
import { CustomFieldControl } from "./use-issue-types";

function issueFieldValue(field: IssueTypeField, value: string | undefined) {
  if (field.kind === "select" && value && !field.options.includes(value)) return "";
  return value ?? "";
}

function CustomIssueField({ field, fields, value, save }: {
  field: IssueTypeField;
  fields: readonly IssueTypeField[];
  value: string;
  save: IssueSave;
}) {
  const state = useFieldSave();
  const [draft, setDraft] = useState<string>();
  const commit = (next: string) => {
    if (field.required && !next.trim()) {
      state.setError(t("issueTypeCfgRequiredField", { name: field.name }));
      return;
    }
    if (next === value) {
      setDraft(undefined);
      return;
    }
    const allowedKeys = new Set(fields.map(item => item.key));
    void state.run(() => save(current => {
      const retained = Object.fromEntries(
        Object.entries(current.customFields ?? {}).filter(([key]) => allowedKeys.has(key)),
      );
      return { customFields: { ...retained, [field.key]: next } };
    })).then(saved => { if (saved || field.kind === "select") setDraft(undefined); });
  };
  return <CustomFieldControl field={field} required={field.required} value={draft ?? value} saving={state.pending} error={state.error}
    onChange={next => {
      state.setError(undefined);
      setDraft(next);
      if (field.kind === "select") commit(next);
    }} onBlur={() => { if (draft !== undefined && !state.pending) commit(draft); }} />;
}

export function IssueTypeFields({ issue, issueTypes, save, initialOpen, onDismiss }: {
  issue: IssueDetail; issueTypes: readonly IssueType[]; save: IssueSave; initialOpen?: boolean;
  onDismiss?: (restoreFocus: boolean) => void;
}) {
  const key = issue.issueTypeKey ?? "task";
  const type = issueTypes.find(item => item.key === key);
  const [transition, setTransition] = useState<IssueType>();
  const [requiredValues, setRequiredValues] = useState<Record<string, string>>({});
  const transitionSave = useFieldSave();
  const requiredFields = transition?.fields.filter(field => field.required) ?? [];
  function cancelTransition() {
    setTransition(undefined);
    onDismiss?.(false);
  }
  async function changeType(nextKey: string) {
    const next = issueTypes.find(item => item.key === nextKey);
    if (!next) return;
    const required = next.fields.filter(field => field.required);
    if (required.some(field => !issueFieldValue(field, issue.customFields?.[field.key]).trim())) {
      transitionSave.setError(undefined);
      setRequiredValues(Object.fromEntries(required.map(field => [field.key, issueFieldValue(field, issue.customFields?.[field.key])])));
      setTransition(next);
      return;
    }
    await save(current => {
      const nextKeys = new Set(next.fields.map(field => field.key));
      const hasRetiredKey = Object.keys(current.customFields ?? {}).some(existingKey => !nextKeys.has(existingKey));
      const hasInvalidValue = next.fields.some(field => (current.customFields?.[field.key] ?? "") !== issueFieldValue(field, current.customFields?.[field.key]));
      if (!hasRetiredKey && !hasInvalidValue) return { issueTypeKey: nextKey };
      const entries = next.fields
        .filter(field => Object.hasOwn(current.customFields ?? {}, field.key))
        .map(field => [field.key, issueFieldValue(field, current.customFields?.[field.key])]);
      return { issueTypeKey: nextKey, customFields: Object.fromEntries(entries) };
    });
  }
  return <>
    <SavedIssueProperty label={t("issueTypeFieldLabel")} value={key} display={type?.name ?? key}
      options={issueTypes.map(item => ({ id: item.key, label: item.name }))} onSave={changeType} initialOpen={initialOpen} onDismiss={onDismiss} />
    {type && type.fields.length > 0 && <div className="grid gap-2 border-t border-divider pt-3">
      <h3 className="text-control font-medium">{t("issueCustomFieldsHeading")}</h3>
      {type.fields.map(field => <CustomIssueField key={`${key}:${field.key}`} field={field} fields={type.fields} value={issue.customFields?.[field.key] ?? ""} save={save} />)}
    </div>}
    {transition && <Dialog title={t("issueTypeFieldChangeHeading", { name: transition.name })}
      onClose={cancelTransition} busy={transitionSave.pending}>
      <DialogForm onSubmit={event => {
        event.preventDefault();
        if (requiredFields.some(field => !requiredValues[field.key]?.trim())) return;
        void transitionSave.run(() => save(current => ({
          issueTypeKey: transition.key,
          customFields: Object.fromEntries(transition.fields.map(field =>
            [field.key, requiredValues[field.key] ?? issueFieldValue(field, current.customFields?.[field.key])])),
        }))).then(saved => { if (saved) setTransition(undefined); });
      }}>
        <DialogBody>
          <div className="grid gap-3">
            {requiredFields.map(field => <CustomFieldControl key={field.key} field={field} required
              value={requiredValues[field.key] ?? ""} saving={transitionSave.pending}
              onChange={value => setRequiredValues(current => ({ ...current, [field.key]: value }))} />)}
            {transitionSave.error && <Callout tone="warning" role="alert">{transitionSave.error}</Callout>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={transitionSave.pending}
            disabled={requiredFields.some(field => !requiredValues[field.key]?.trim())}>{t("save")}</Button>
          <Button variant="secondary" disabled={transitionSave.pending} onClick={cancelTransition}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>}
  </>;
}
