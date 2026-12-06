import type { IssueDetail, IssueDoneCheck, IssueDoneCheckInput } from "@baton/core";
import { Badge, Button, Field, Input, PlusIcon } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { SidebarSection } from "./issue-section";
import { useFieldSave, type IssueSave } from "./issue-property-field";

const maxDoneChecks = 3;

type Draft = { key: number; name: string; command: string; timeout: string };

const blankDraft = (key: number): Draft => ({ key, name: "", command: "", timeout: "120" });

function toDraft(checks: readonly IssueDoneCheck[]): Draft[] {
  if (!checks.length) return [blankDraft(0)];
  return checks.map((check, key) => ({ key, name: check.name, command: check.command, timeout: String(check.timeoutSeconds) }));
}

function toInput(drafts: readonly Draft[]): IssueDoneCheckInput[] {
  return drafts.map(draft => {
    const timeout = Number.parseInt(draft.timeout, 10);
    return {
      name: draft.name.trim(),
      command: draft.command.trim(),
      ...(Number.isFinite(timeout) && timeout > 0 ? { timeoutSeconds: timeout } : {}),
    };
  });
}

function DoneCheckResult({ check }: { check: IssueDoneCheck }) {
  if (!check.latest) return <Badge tone="neutral">{t("issueDoneCheckNotRun")}</Badge>;
  return check.latest.passed
    ? <Badge tone="success">{t("issueDoneCheckPassed")}</Badge>
    : <Badge tone="danger">{t("issueDoneCheckFailed", { code: check.latest.exitCode })}</Badge>;
}

function DoneChecksEditor({ checks, save, onDone }: {
  checks: readonly IssueDoneCheck[]; save: IssueSave; onDone: () => void;
}) {
  const [drafts, setDrafts] = useState(() => toDraft(checks));
  const [nextKey, setNextKey] = useState(Math.max(checks.length, 1));
  const field = useFieldSave();
  const incomplete = drafts.some(draft => !draft.name.trim() || !draft.command.trim());
  const update = (key: number, patch: Partial<Draft>) =>
    setDrafts(current => current.map(draft => draft.key === key ? { ...draft, ...patch } : draft));
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (incomplete) return;
    if (await field.run(() => save({ doneChecks: toInput(drafts) }))) onDone();
  }
  return <form onSubmit={submit} className="grid gap-2">
    <fieldset aria-label={t("issueDoneChecks")} disabled={field.pending} className="grid min-w-0 gap-2">
      <p className="text-caption text-muted">{t("issueDoneChecksHint")}</p>
      {drafts.map(draft => <div key={draft.key} className="grid gap-2 border-t border-divider pt-2 first-of-type:border-t-0 first-of-type:pt-0">
        <div className="grid grid-cols-[minmax(0,1fr)_5.5rem] gap-2">
          <Field label={t("issueDoneCheckName")}>
            {control => <Input {...control} value={draft.name} maxLength={64} onChange={event => update(draft.key, { name: event.target.value })} />}
          </Field>
          <Field label={t("issueDoneCheckTimeout")}>
            {control => <Input {...control} type="number" min={5} max={600} value={draft.timeout}
              onChange={event => update(draft.key, { timeout: event.target.value })} />}
          </Field>
        </div>
        <Field label={t("issueDoneCheckCommand")}>
          {control => <Input {...control} className="font-mono" spellCheck={false} value={draft.command}
            onChange={event => update(draft.key, { command: event.target.value })} />}
        </Field>
        <div className="flex justify-end">
          <Button variant="ghost" size="sm" onClick={() => setDrafts(current => current.filter(item => item.key !== draft.key))}>
            {t("issueDoneCheckRemove")}
          </Button>
        </div>
      </div>)}
      {drafts.length < maxDoneChecks && <Button variant="secondary" size="sm" className="justify-self-start" onClick={() => {
        setDrafts(current => [...current, blankDraft(nextKey)]);
        setNextKey(key => key + 1);
      }}>
        <PlusIcon />{t("issueDoneCheckAdd")}
      </Button>}
      {field.error && <p role="alert" className="text-caption text-error">{field.error}</p>}
      <div className="flex justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={onDone}>{t("cancel")}</Button>
        <Button type="submit" variant="primary" size="sm" disabled={incomplete}>{t("save")}</Button>
      </div>
    </fieldset>
  </form>;
}

export function IssueDoneChecksSection({ issue, save, editable }: { issue: IssueDetail; save: IssueSave; editable: boolean }) {
  const [editing, setEditing] = useState(false);
  const checks = issue.doneChecks;
  if (!checks.length && !editable) return null;
  const action = editable && !editing && <Button variant="ghost" size="sm" onClick={() => setEditing(true)}>
    {checks.length ? t("issueDoneChecksEdit") : t("issueDoneChecksAdd")}
  </Button>;
  return <SidebarSection title={t("issueDoneChecks")} count={checks.length} actions={action}>
    {editing
      ? <DoneChecksEditor checks={checks} save={save} onDone={() => setEditing(false)} />
      : checks.length > 0 && <ul className="grid gap-2">
        {checks.map(check => <li key={check.name} className="grid min-w-0 gap-1 px-1">
          <div className="flex min-w-0 items-center justify-between gap-2">
            <span className="min-w-0 truncate text-control font-medium text-ink">{check.name}</span>
            <DoneCheckResult check={check} />
          </div>
          <code className="truncate font-mono text-caption text-muted" title={check.command}>{check.command}</code>
          {check.passedAtBaseline && <p className="text-caption text-muted">{t("issueDoneCheckPassedAtBaseline")}</p>}
        </li>)}
      </ul>}
  </SidebarSection>;
}

export default IssueDoneChecksSection;
