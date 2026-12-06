"use client";

import { ApiError, issueQueryOptions } from "@baton/core";
import { Button, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueLookupInput } from "./issue-lookup-input";

type Submit<T> = (value: T) => Promise<string | undefined>;

export function BatchDateDialog({ field, onSubmit, onClose }: {
  field: "start" | "due";
  onSubmit: Submit<string>;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const label = t(field === "start" ? "cardPropStartDate" : "cardPropDueDate");

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!draft || pending) return;
    setPending(true);
    const failure = await onSubmit(draft);
    setPending(false);
    if (failure) setError(failure);
    else onClose();
  }

  return (
    <Dialog title={label} onClose={onClose} busy={pending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <Field label={label} error={error}>
            {props => <Input {...props} type="date" autoFocus required disabled={pending} value={draft}
              onChange={event => {
                setDraft(event.currentTarget.value);
                setError(undefined);
              }} />}
          </Field>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" disabled={!draft} loading={pending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

export function BatchParentDialog({ onSubmit, onClose }: { onSubmit: Submit<string>; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const cache = useQueryClient();
  const [draft, setDraft] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    const ref = draft.trim().replace(/^#+/u, "").trim();
    if (!ref || pending) return;
    setPending(true);
    setError(undefined);
    let failure: string | undefined;
    try {
      const parent = await cache.fetchQuery(issueQueryOptions(api, wsId, ref));
      failure = await onSubmit(parent.id);
    } catch (cause) {
      failure = cause instanceof ApiError && cause.status === 404 ? t("issueParentMissing") : errorMessage(cause);
    }
    setPending(false);
    if (failure) setError(failure);
    else onClose();
  }

  return (
    <Dialog title={t("issueSetParent")} onClose={onClose} busy={pending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <Field label={t("issueParent")} error={error}>
            {props => <IssueLookupInput {...props} autoFocus disabled={pending} value={draft}
              onValueChange={next => {
                setDraft(next);
                setError(undefined);
              }} />}
          </Field>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" disabled={!draft.trim()} loading={pending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
