"use client";

import { wakeupEditorCopy } from "../i18n/catalog/issue-wakeup-editor";
import { paths, useDeleteWakeupMutation, useUpdateWakeupMutation, type UpdateWakeupInput, type Wakeup } from "@baton/core";
import { Button, Callout, Field, Input, Textarea } from "@baton/ui";
import { useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { plusThirtyMinutesIso } from "../shared/wakeup-item-card";

export function IssueWakeupDetails({ wakeup, issueId, creator, agent, onDelete }: {
  wakeup: Wakeup;
  issueId: string;
  creator: string;
  agent: string;
  onDelete: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const update = useUpdateWakeupMutation(api, id);
  const remove = useDeleteWakeupMutation(api, id);
  const [editing, setEditing] = useState<"prompt" | "time">();
  const pending = wakeup.status === "pending";
  const failed = wakeup.status === "failed";
  const busy = update.isPending || remove.isPending;

  async function apply(input: UpdateWakeupInput) {
    try {
      await update.mutateAsync({ id: wakeup.id, issueId, input });
      setEditing(undefined);
    } catch {
      // The mutation error is shown below the action that failed.
    }
  }

  async function deleteRule() {
    try {
      await remove.mutateAsync({ id: wakeup.id, issueId });
      onDelete();
    } catch {
      // Preserve the open rule so the member can see the error.
    }
  }

  return <div className="grid gap-3 border-t border-divider p-3 text-caption">
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 wrap-anywhere">
      <dt className="text-muted">{wakeupEditorCopy.issueWakeupScope}</dt>
      <dd>{wakeup.condition?.issueIdentifier || t("wakeupThisIssue")}</dd>
      <dt className="text-muted">{wakeupEditorCopy.issueWakeupAgent}</dt><dd>{agent}</dd>
      <dt className="text-muted">{wakeupEditorCopy.issueWakeupCreator}</dt><dd>{creator}</dd>
      {wakeup.createdRunId && <>
        <dt className="text-muted">{wakeupEditorCopy.issueWakeupSourceRun}</dt>
        <dd><NavigationLink href={paths.run(slug, wakeup.createdRunId)}>{t("wakeupOpenFiredRun")}</NavigationLink></dd>
      </>}
      <dt className="text-muted">{wakeupEditorCopy.issueWakeupCreatedAt}</dt>
      <dd><time dateTime={wakeup.createdAt}>{formatDateTimeShort(wakeup.createdAt)}</time></dd>
      <dt className="text-muted">{wakeup.kind === "time" ? t("wakeupCustomTimeLabel") : wakeupEditorCopy.issueWakeupValidity}</dt>
      <dd><time dateTime={wakeup.fireAt}>{formatDateTimeShort(wakeup.fireAt)}</time></dd>
      {wakeup.kind === "condition" && <>
        <dt className="text-muted">{wakeupEditorCopy.issueWakeupDeadlineAction}</dt>
        <dd>{wakeup.deadlineAction === "end" ? wakeupEditorCopy.issueWakeupDeadlineEnd : wakeupEditorCopy.issueWakeupDeadlineWake}</dd>
      </>}
      {pending && wakeup.nextFireAt && Date.parse(wakeup.nextFireAt) < Date.parse(wakeup.fireAt) && <>
        <dt className="text-muted">{wakeupEditorCopy.issueWakeupNext}</dt>
        <dd><time dateTime={wakeup.nextFireAt}>{formatDateTimeShort(wakeup.nextFireAt)}</time></dd>
      </>}
    </dl>

    {editing === "prompt" && pending ? <form className="grid gap-2" onSubmit={event => {
      event.preventDefault();
      const prompt = String(new FormData(event.currentTarget).get("prompt") ?? "").trim();
      if (prompt) void apply({ prompt });
    }}>
      <Field label={wakeupEditorCopy.issueWakeupInstruction}>
        {props => <Textarea {...props} name="prompt" defaultValue={wakeup.prompt} maxLength={10000} rows={3} required autoFocus />}
      </Field>
      <div className="flex flex-wrap gap-1.5">
        <Button type="submit" size="sm" loading={update.isPending}>{t("save")}</Button>
        <Button variant="ghost" size="sm" disabled={busy} onClick={() => setEditing(undefined)}>{t("cancel")}</Button>
      </div>
    </form> : <div className="grid gap-1">
      <p className="font-medium text-ink">{wakeupEditorCopy.issueWakeupInstruction}</p>
      <p className="whitespace-pre-wrap wrap-anywhere">{wakeup.prompt}</p>
      {pending && <Button variant="ghost" size="sm" className="justify-self-start" disabled={busy} onClick={() => setEditing("prompt")}>
        {wakeupEditorCopy.issueWakeupEditInstruction}
      </Button>}
    </div>}

    {editing === "time" && (pending || failed) && <form className="grid gap-2" onSubmit={event => {
      event.preventDefault();
      const value = String(new FormData(event.currentTarget).get("time") ?? "");
      const time = Date.parse(value);
      if (Number.isFinite(time)) void apply({ fireAt: new Date(time).toISOString(), status: failed ? "pending" : undefined });
    }}>
      <Field label={t("wakeupCustomTimeLabel")}>
        {props => <Input {...props} name="time" type="datetime-local" required autoFocus />}
      </Field>
      <div className="flex flex-wrap gap-1.5">
        <Button type="submit" size="sm" loading={update.isPending}>{t("wakeupRescheduleSave")}</Button>
        <Button variant="ghost" size="sm" disabled={busy} onClick={() => setEditing(undefined)}>{t("cancel")}</Button>
      </div>
    </form>}

    {wakeup.failureReason && <Callout tone="warning">{wakeup.failureReason}</Callout>}
    {(update.isError || remove.isError) && <Callout tone="warning" role="alert">{errorMessage(update.error ?? remove.error)}</Callout>}
    {wakeup.firedRunId && <NavigationLink href={paths.run(slug, wakeup.firedRunId)}>{t("wakeupOpenFiredRun")}</NavigationLink>}
    <div className="flex flex-wrap gap-1.5">
      {pending && <Button size="sm" disabled={busy} onClick={() => void apply({ wakeNow: true })}>{wakeupEditorCopy.issueWakeupNow}</Button>}
      {failed && <Button size="sm" disabled={busy} onClick={() => void apply({ status: "pending" })}>{t("wakeupRetry")}</Button>}
      {pending && wakeup.kind === "time" && <Button variant="ghost" size="sm" disabled={busy}
        onClick={() => void apply({ fireAt: plusThirtyMinutesIso(wakeup.fireAt) })}>{t("wakeupReschedule30m")}</Button>}
      {(pending || failed) && <Button variant="ghost" size="sm" disabled={busy} onClick={() => setEditing("time")}>{t("wakeupRescheduleCustom")}</Button>}
      {pending && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void apply({ status: "cancelled" })}>{t("wakeupCancel")}</Button>}
      <Button variant="ghost" className="text-danger-ink" size="sm" disabled={busy} onClick={() => void deleteRule()}>{wakeupEditorCopy.issueWakeupDelete}</Button>
    </div>
  </div>;
}
