import type { IssueDetail } from "@baton/core";
import { Button, ChevronsUpDownIcon, Field, Input, PropertyRow } from "@baton/ui";
import { useId, useRef, useState } from "react";
import { formatCalendarDate, t } from "../i18n";
import { errorMessage } from "../shared/error-message";
import type { IssueSave } from "./issue-property-field";

type DateName = "start" | "due";

class DateOrderError extends Error {}

function DateField({ name, issue, save, autoFocus }: {
  name: DateName; issue: IssueDetail; save: IssueSave; autoFocus?: boolean;
}) {
  const stored = (name === "start" ? issue.startDate : issue.dueDate) ?? "";
  const [draft, setDraft] = useState<string>();
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<string>();
  const edited = useRef(false);
  const latest = useRef(0);
  const value = draft ?? pending ?? stored;

  async function commit() {
    if (!edited.current) return;
    edited.current = false;
    if (value === (pending ?? stored)) return;
    const sequence = ++latest.current;
    setError(undefined);
    setPending(value);
    let rollback = stored;
    try {
      await save(current => {
        rollback = (name === "start" ? current.startDate : current.dueDate) ?? "";
        const next = value || null;
        const start = name === "start" ? next : current.startDate;
        const due = name === "due" ? next : current.dueDate;
        if (start && due && due < start) throw new DateOrderError();
        return name === "start" ? { startDate: next } : { dueDate: next };
      });
    } catch (cause) {
      if (sequence === latest.current) {
        if (!edited.current) setDraft(previous => previous === value ? rollback : previous);
        setError(cause instanceof DateOrderError ? t("issueDateOrder") : errorMessage(cause));
      }
    } finally {
      if (sequence === latest.current) setPending(undefined);
    }
  }

  return <Field label={t(name === "start" ? "projectStartDate" : "issueDueDate")} error={error}
    hint={pending !== undefined ? t("saving") : undefined}>
    {props => <Input {...props} type="date" autoFocus={autoFocus} value={value} aria-busy={pending !== undefined || undefined}
      onFocus={() => setDraft(value)} onChange={event => {
        setDraft(event.target.value);
        setError(undefined);
        edited.current = true;
      }} onBlur={() => {
        void commit();
        setDraft(undefined);
      }} onKeyDown={event => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === "Enter") {
          event.preventDefault();
          void commit();
        } else if (event.key === "Escape") {
          event.preventDefault();
          edited.current = false;
          setDraft(pending ?? stored);
          setError(undefined);
        }
      }} />}
  </Field>;
}


export function IssueDateProperty({ issue, save, open, onOpenChange }: {
  issue: IssueDetail; save: IssueSave; open: boolean; onOpenChange: (open: boolean) => void;
}) {
  const fields = useId();
  const label = t("issueDates");
  const value = [issue.startDate, issue.dueDate].flatMap(date => date ? [formatCalendarDate(date)] : []).join(" – ") || t("issueDatesUnset");
  return <PropertyRow label={label} details={open && <div id={fields} className="grid gap-2 ps-1">
    <DateField name="start" issue={issue} save={save} autoFocus />
    <DateField name="due" issue={issue} save={save} />
  </div>}>
    <Button variant="ghost" size="sm" aria-label={label} aria-description={value} aria-expanded={open}
      aria-controls={open ? fields : undefined} className="max-w-full shrink px-1.5 text-ink"
      onClick={() => onOpenChange(!open)}>
      <span className="truncate" title={value}>{value}</span><ChevronsUpDownIcon />
    </Button>
  </PropertyRow>;
}
