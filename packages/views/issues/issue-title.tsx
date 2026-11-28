import type { IssueDetail, UpdateIssueInput } from "@baton/core";
import { Button, Field, Input } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useRevisionSave } from "./conflict-dialog";

export function IssueTitle({ issue, save, discard }: {
  issue: IssueDetail;
  save: (input: UpdateIssueInput) => Promise<unknown>;
  discard: (current: { title: string; description: string; revision: number }) => void;
}) {
  const [edit, setEdit] = useState<{ text: string; revision: number }>();
  const [invalid, setInvalid] = useState<string>();
  const revisionSave = useRevisionSave("title", current => {
    if ("title" in current) discard(current);
    setEdit(undefined);
  });

  function submit() {
    if (!edit || revisionSave.pending) return;
    const title = edit.text.trim();
    if (!title || [...title].length > 200) {
      setInvalid(t(!title ? "issueTitleRequired" : "issueTitleTooLong"));
      return;
    }
    if (title === issue.title) {
      setEdit(undefined);
      return;
    }
    void revisionSave.submit(title, edit.revision, async revision => {
      await save({ title, revision });
      setEdit(undefined);
    });
  }

  return <div className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-2">
    <h1 className={edit ? "sr-only" : "min-w-0 wrap-anywhere text-title font-semibold"}>{issue.title}</h1>
    {edit ? <div className="w-full"><Field label={t("issueTitle")} error={invalid ?? revisionSave.error}>
      {props => <Input {...props} autoFocus value={edit.text} disabled={revisionSave.pending}
        onChange={event => {
          setInvalid(undefined);
          setEdit({ ...edit, text: event.target.value });
        }}
        onBlur={submit} onKeyDown={event => {
          if (event.nativeEvent.isComposing) return;
          if (event.key === "Enter") {
            event.preventDefault();
            submit();
          } else if (event.key === "Escape") {
            event.preventDefault();
            setEdit(undefined);
          }
        }} />}
    </Field></div> : <Button variant="ghost" size="sm" onClick={() => {
      setInvalid(undefined);
      revisionSave.clearError();
      setEdit({ text: issue.title, revision: issue.revision });
    }}>{t("issueEditTitle")}</Button>}
    {revisionSave.dialog}
  </div>;
}
