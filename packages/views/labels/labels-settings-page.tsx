"use client";

import {
  ApiError, useCreateLabelMutation, useDeleteLabelMutation, useUpdateLabelMutation, type Label,
} from "@baton/core";
import {
  Button, Callout, ConfirmDialog, Dialog, DialogBody, DialogFooter, DialogForm, EmptyState, Field, Input, PlusIcon, TagIcon, Textarea,
} from "@baton/ui";
import { useId, useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { LabelChip, labelColor } from "./label-chip";
import { useWorkspaceLabels } from "./use-labels";

export const labelPalette = [
  { color: "#ef4444", name: "labelSwatchRed" },
  { color: "#f97316", name: "labelSwatchOrange" },
  { color: "#f59e0b", name: "labelSwatchAmber" },
  { color: "#10b981", name: "labelSwatchEmerald" },
  { color: "#14b8a6", name: "labelSwatchTeal" },
  { color: "#0ea5e9", name: "labelSwatchSky" },
  { color: "#3b82f6", name: "labelSwatchBlue" },
  { color: "#6366f1", name: "labelSwatchIndigo" },
  { color: "#a855f7", name: "labelSwatchPurple" },
  { color: "#ec4899", name: "labelSwatchPink" },
] as const;

const hexPattern = /^#[0-9a-f]{6}$/iu;

type LabelDialog = { type: "create" } | { type: "edit"; label: Label } | { type: "delete"; label: Label };

export function LabelsSettingsPage() {
  const workspace = useWorkspace();
  const query = useWorkspaceLabels();
  const [dialog, setDialog] = useState<LabelDialog>();
  const canWrite = workspace.role !== "member";
  const labels = query.data?.labels;
  const close = () => setDialog(undefined);

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid max-w-2xl gap-2">
          <h1 className="text-title font-semibold tracking-tight">{t("labels")}</h1>
          <p className="text-muted">{t("labelsIntro")}</p>
        </div>
        {canWrite && <Button onClick={() => setDialog({ type: "create" })}><PlusIcon />{t("labelNew")}</Button>}
      </header>
      {!canWrite && <Callout tone="info">{t("labelsReadOnly")}</Callout>}
      <LoadFeedback queries={[query]} />
      {labels?.length === 0 && <EmptyState icon={<TagIcon />} title={t("labelsEmpty")} description={t("labelsEmptyHint")}
        action={canWrite ? <Button variant="secondary" size="sm" onClick={() => setDialog({ type: "create" })}>{t("labelNew")}</Button> : undefined} />}
      {!!labels?.length && (
        <ul aria-label={t("labels")} className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {[...labels].sort((a, b) => a.name.localeCompare(b.name)).map(label => (
            <li key={label.id} className="flex min-h-12 flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-2.5 transition-colors hover:bg-surface-subtle/50">
              <LabelChip label={label} />
              <p className={`min-w-0 flex-1 basis-48 text-caption wrap-anywhere ${label.description ? "text-muted" : "text-muted/60"}`}>
                {label.description || "—"}
              </p>
              <span className="font-mono text-[11.5px] tabular-nums text-muted uppercase">{labelColor(label.color)}</span>
              {canWrite && <div className="flex shrink-0 gap-1">
                <Button variant="ghost" size="sm" aria-label={format(t("labelEditNamed"), { name: label.name })}
                  onClick={() => setDialog({ type: "edit", label })}>{t("labelEdit")}</Button>
                <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!"
                  aria-label={format(t("labelDeleteNamed"), { name: label.name })}
                  onClick={() => setDialog({ type: "delete", label })}>{t("labelDelete")}</Button>
              </div>}
            </li>
          ))}
        </ul>
      )}
      {canWrite && dialog && (dialog.type === "delete"
        ? <DeleteLabel label={dialog.label} onClose={close} />
        : <LabelForm label={dialog.type === "edit" ? dialog.label : undefined} onClose={close} />)}
    </section>
  );
}

type FormErrors = { name?: string; color?: string; submit?: string };

function formErrors(cause: unknown): FormErrors {
  if (cause instanceof ApiError && cause.code === "label_name_taken") return { name: errorMessage(cause) };
  if (cause instanceof ApiError && cause.code === "validation" && cause.field === "name") return { name: t("errorNameUnavailable") };
  if (cause instanceof ApiError && cause.code === "validation" && cause.field === "color") return { color: t("labelColorInvalid") };
  return { submit: errorMessage(cause) };
}

function LabelForm({ label, onClose }: { label?: Label; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const create = useCreateLabelMutation(api, id);
  const update = useUpdateLabelMutation(api, id);
  const [name, setName] = useState(label?.name ?? "");
  const [color, setColor] = useState(label?.color.toLowerCase() ?? labelPalette[0].color);
  const [description, setDescription] = useState(label?.description ?? "");
  const [errors, setErrors] = useState<FormErrors>({});
  const swatchGroup = useId();
  const pending = create.isPending || update.isPending;
  const validColor = hexPattern.test(color);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    const next: FormErrors = {};
    if (!trimmed) next.name = t("labelNameRequired");
    if (!validColor) next.color = t("labelColorInvalid");
    if (next.name || next.color) {
      setErrors(next);
      return;
    }
    setErrors({});
    const input = { name: trimmed, color: color.toLowerCase(), description: description.trim() };
    try {
      if (label) await update.mutateAsync({ id: label.id, input });
      else await create.mutateAsync(input);
      onClose();
    } catch (cause) {
      setErrors(formErrors(cause));
    }
  }

  return (
    <Dialog title={label ? t("labelEdit") : t("labelNew")} onClose={onClose} busy={pending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody><fieldset disabled={pending} className="grid min-w-0 gap-4">
          <Field label={t("labelName")} error={errors.name}>
            {props => <Input {...props} autoFocus required maxLength={60} value={name} onChange={event => {
              setName(event.currentTarget.value);
              setErrors(previous => ({ ...previous, name: undefined, submit: undefined }));
            }} />}
          </Field>
          <fieldset className="grid gap-2">
            <legend className="mb-1.5 font-medium">{t("labelColor")}</legend>
            <div className="flex flex-wrap gap-2">
              {labelPalette.map(swatch => (
                <label key={swatch.color} className="relative block">
                  <input type="radio" className="peer sr-only" name={swatchGroup} value={swatch.color} aria-label={t(swatch.name)}
                    checked={color.toLowerCase() === swatch.color} onChange={() => {
                      setColor(swatch.color);
                      setErrors(previous => ({ ...previous, color: undefined }));
                    }} />
                  <span aria-hidden="true" style={{ backgroundColor: swatch.color }}
                    className="block size-7 cursor-pointer rounded-full ring-1 ring-black/5 ring-inset transition-transform peer-checked:ring-2 peer-checked:ring-action
                      peer-checked:ring-offset-2 peer-checked:ring-offset-surface peer-focus-visible:outline-2 peer-focus-visible:outline-offset-4 peer-focus-visible:outline-action
                      hover:scale-105 motion-reduce:transition-none peer-disabled:cursor-not-allowed peer-disabled:opacity-60 dark:ring-white/10" />
                </label>
              ))}
            </div>
            <div className="grid gap-3 sm:grid-cols-[10rem_minmax(0,1fr)] sm:items-end">
              <Field label={t("labelColorHex")} error={errors.color}>
                {props => <Input {...props} value={color} spellCheck={false} maxLength={7} className="font-mono tabular-nums"
                  onChange={event => {
                    const value = event.currentTarget.value.trim();
                    setColor(value && !value.startsWith("#") ? `#${value}` : value);
                    setErrors(previous => ({ ...previous, color: undefined }));
                  }} />}
              </Field>
              <div className="grid gap-1.5">
                <span className="text-caption text-muted">{t("labelPreview")}</span>
                <div className="flex h-8 items-center rounded-control border border-dashed border-divider bg-surface-subtle/50 px-2.5">
                  <LabelChip label={{ id: "preview", name: name.trim() || t("labelPreviewFallback"), color: validColor ? color : labelPalette[0].color }} />
                </div>
              </div>
            </div>
          </fieldset>
          <Field label={t("labelDescription")} hint={t("labelDescriptionHint")}>
            {props => <Textarea {...props} rows={2} maxLength={200} value={description}
              onChange={event => setDescription(event.currentTarget.value)} />}
          </Field>
        </fieldset></DialogBody>
        {errors.submit && <Callout tone="warning" role="alert">{errors.submit}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={pending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function DeleteLabel({ label, onClose }: { label: Label; onClose: () => void }) {
  const remove = useDeleteLabelMutation(useApi(), useWorkspace().id);
  return (
    <ConfirmDialog title={t("labelDelete")} cancelLabel={t("cancel")} onClose={onClose} pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onConfirm={() => remove.mutate(label.id, { onSuccess: onClose })}>
      <div><LabelChip label={label} /></div>
      <p className="text-muted">{t("labelDeleteWarning")}</p>
    </ConfirmDialog>
  );
}
