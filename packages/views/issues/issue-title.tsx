import type { IssueDetail, UpdateIssueInput } from "@baton/core";
import { Field, Input } from "@baton/ui";
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { useRevisionSave } from "./conflict-dialog";

export function IssueTitle({
  issue,
  save,
  discard,
  editTrigger = 0,
  compact = false,
}: {
  issue: IssueDetail;
  save: (input: UpdateIssueInput) => Promise<unknown>;
  discard: (current: { title: string; description: string; revision: number }) => void;
  editTrigger?: number;
  compact?: boolean;
}) {
  const [edit, setEdit] = useState<{ text: string; revision: number }>();
  const [invalid, setInvalid] = useState<string>();
  const lastTrigger = useRef(editTrigger);
  const revisionSave = useRevisionSave("title", current => {
    if ("title" in current) discard(current);
    setEdit(undefined);
  });

  function startEdit() {
    setInvalid(undefined);
    revisionSave.clearError();
    setEdit({ text: issue.title, revision: issue.titleRevision });
  }

  useEffect(() => {
    if (editTrigger !== lastTrigger.current) {
      lastTrigger.current = editTrigger;
      startEdit();
    }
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
      await save({ title, titleRevision: revision });
      setEdit(undefined);
    });
  }

  return (
    <div className="min-w-0">
      {edit ? (
        <div className="w-full">
          <h1 className="sr-only">{issue.title}</h1>
          <Field label={t("issueTitle")} hideLabel error={invalid ?? revisionSave.error}>
            {props => (
              <Input
                {...props}
                autoFocus
                value={edit.text}
                disabled={revisionSave.pending}
                className={compact ? "text-heading font-semibold" : "text-title font-semibold"}
                onChange={event => {
                  setInvalid(undefined);
                  setEdit({ ...edit, text: event.target.value });
                }}
                onBlur={submit}
                onKeyDown={event => {
                  if (event.nativeEvent.isComposing) return;
                  if (event.key === "Enter") {
                    event.preventDefault();
                    submit();
                  } else if (event.key === "Escape") {
                    event.preventDefault();
                    setEdit(undefined);
                  }
                }}
              />
            )}
          </Field>
        </div>
      ) : (
        <h1
          tabIndex={0}
          onClick={() => {
            const selection = window.getSelection?.();
            if (selection && !selection.isCollapsed) return;
            startEdit();
          }}
          onKeyDown={event => {
            if (event.key === "Enter" || event.key === " ") {
              event.preventDefault();
              startEdit();
            }
          }}
          className={`min-w-0 cursor-text rounded-control wrap-anywhere font-semibold tracking-tight transition-colors hover:bg-surface-subtle/70 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
            compact ? "text-heading" : "text-title"
          }`}
        >
          {issue.title}
        </h1>
      )}
      {revisionSave.dialog}
    </div>
  );
}
