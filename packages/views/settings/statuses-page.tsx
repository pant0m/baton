"use client";

import {
  statusesQueryOptions, useArchiveStatusMutation, useCreateStatusMutation, useReorderStatusesMutation,
  useUpdateStatusMutation, type CreateStatusInput, type Status, type StatusCategory,
} from "@baton/core";
import { Badge, Button, Callout, ColorSwatch, ColorSwatchPicker, ConfirmDialog, Dialog, Field, Input,
  SortableList, swatchColors } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { statusLabel } from "../shared/status-label";
import { settingsError, sortLabels, type SettingsError } from "./settings-controls";
import { LoadFeedback } from "../shared/load-feedback";

const categories = ["unstarted", "started", "done", "closed", "unknown"] as const;

const swatchNames = [
  "swatchSlate", "swatchClay", "swatchRose", "swatchOrange", "swatchGold", "swatchOlive",
  "swatchGreen", "swatchTeal", "swatchBlue", "swatchIndigo", "swatchViolet", "swatchMagenta",
] as const;
const colorNames = new Map(swatchColors.map((color, i) => [String(color), t(swatchNames[i]!)]));

type StatusDialog = { type: "create"; category: CreateStatusInput["category"] }
  | { type: "rename" | "recolor"; status: Status } | { type: "archive"; status: Status };

export function StatusesPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const query = useQuery(statusesQueryOptions(api, workspace.id));
  const [dialog, setDialog] = useState<StatusDialog>();
  const close = () => setDialog(undefined);
  const canWrite = workspace.role !== "member";
  const statuses = query.data?.statuses;

  return (
    <section className="grid gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("statuses")}</h1>
        <p className="text-muted">{t("statusesIntro")}</p>
      </header>
      <LoadFeedback queries={[query]} />
      {statuses?.length === 0 && <p className="text-muted">{t("statusesEmpty")}</p>}
      {statuses && categories.map(category => {
        const rows = statuses.filter(status => status.category === category).sort((a, b) => a.position - b.position);
        if (category === "unknown" && !rows.length) return null;
        return <StatusGroup key={category} category={category} statuses={rows} onOpen={canWrite ? setDialog : undefined} />;
      })}
      {canWrite && dialog && (dialog.type === "archive" ?
        <ArchiveStatus status={dialog.status} onClose={close} /> : <StatusForm dialog={dialog} onClose={close} />)}
    </section>
  );
}

function StatusGroup({ category, statuses, onOpen }: {
  category: StatusCategory;
  statuses: Status[];
  onOpen?: (dialog: StatusDialog) => void;
}) {
  const heading = useId();
  const reorder = useReorderStatusesMutation(useApi(), useWorkspace().id);
  const pendingOrder = reorder.isPending ? reorder.variables.keys : undefined;
  const rank = new Map(pendingOrder?.map((key, index) => [key, index]));
  const ordered = pendingOrder ? [...statuses].sort((a, b) =>
    (rank.get(a.key) ?? pendingOrder.length) - (rank.get(b.key) ?? pendingOrder.length)) : statuses;
  const editable = category !== "unknown" && onOpen;
  return (
    <section aria-labelledby={heading}
      className="rounded-panel border border-divider bg-surface px-4 py-3 shadow-(--shadow-card) md:px-6 [&_[data-sortable-id]]:-mx-2 [&_[data-sortable-id]]:rounded-control [&_[data-sortable-id]]:px-2 [&_[data-sortable-id]]:transition-colors [&_[data-sortable-id]:hover]:bg-surface-subtle/60">
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-divider pb-3">
        <h2 id={heading} className="text-heading font-semibold">{t(category === "unknown" ? "unknownStatusCategory" : category)}</h2>
        {editable && <Button variant="secondary" size="sm" onClick={() => editable({ type: "create", category })}>{t("newStatus")}</Button>}
      </header>
      {!statuses.length && <p className="py-3 text-muted">{t("categoryEmpty")}</p>}
      <SortableList items={ordered.map(status => ({ id: status.key, label: statusLabel(status), status }))}
        labels={sortLabels} pending={reorder.isPending}
        onReorder={editable ? keys => reorder.mutate({ category, keys }) : undefined}
        renderItem={({ status, label }) => (
          <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1">
            <ColorSwatch color={status.color} />
            <strong className="wrap-anywhere font-medium">{label}</strong>
            {status.isBuiltin && <Badge tone="neutral">{t("builtinStatus")}</Badge>}
            {editable && !status.isBuiltin && <div className="flex flex-wrap gap-1">
              {(["rename", "recolor", "archive"] as const).map((type) => (
                <Button key={type} variant="ghost" size="sm"
                  className={type === "archive" ? "text-danger-ink! hover:bg-danger-surface!" : ""}
                  onClick={() => editable({ type, status })}>
                  {t(type === "rename" ? "renameStatus" : type === "recolor" ? "recolorStatus" : "archiveStatus", { name: label })}
                </Button>
              ))}
            </div>}
          </div>
        )} />
      {reorder.isPending && <p className="text-muted" role="status">{t("saving")}</p>}
      {reorder.isError && <Callout tone="warning" role="alert">{errorMessage(reorder.error)}</Callout>}
    </section>
  );
}

function StatusForm({ dialog, onClose }: { dialog: Exclude<StatusDialog, { type: "archive" }>; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const create = useCreateStatusMutation(api, id);
  const update = useUpdateStatusMutation(api, id);
  const status = dialog.type === "create" ? undefined : dialog.status;
  const [name, setName] = useState(status?.name ?? "");
  const [color, setColor] = useState(status?.color.toUpperCase() ?? swatchColors[0]);
  const [error, setError] = useState<SettingsError>();
  const colorErrorId = useId();
  const pending = create.isPending || update.isPending;
  const title = dialog.type === "create" ? t("newStatus") :
    t(dialog.type === "rename" ? "renameStatus" : "recolorStatus", { name: statusLabel(dialog.status) });
  const showName = dialog.type !== "recolor";
  const showColor = dialog.type !== "rename";
  const nameError = showName && error?.field === "name" ? error.message : undefined;
  const colorError = showColor && error?.field === "color" ? error.message : undefined;

  async function save(event: FormEvent) {
    event.preventDefault();
    const trimmedName = name.trim();
    if (showName && !trimmedName) {
      setError({ field: "name", message: t("statusNameRequired") });
      return;
    }
    setError(undefined);
    try {
      if (dialog.type === "create") await create.mutateAsync({ name: trimmedName, category: dialog.category, color });
      else await update.mutateAsync({
        key: dialog.status.key, input: dialog.type === "rename" ? { name: trimmedName } : { color: color.toUpperCase() },
      });
      onClose();
    } catch (cause) {
      setError(settingsError(cause));
    }
  }

  return (
    <Dialog title={title} onClose={onClose} busy={pending}>
      <form className="grid gap-4" noValidate onSubmit={event => { void save(event); }}>
        {showName && <Field label={t("statusName")} error={nameError}>
          {props => <Input {...props} required autoFocus value={name} disabled={pending}
            onChange={event => { setName(event.target.value); setError(undefined); }} />}
        </Field>}
        {showColor && <ColorSwatchPicker label={t("statusColor")} value={color} disabled={pending}
          colorName={value => colorNames.get(value) ?? t("swatchCustom", { color: value })}
          aria-invalid={colorError ? true : undefined} aria-describedby={colorError ? colorErrorId : undefined}
          onChange={value => { setColor(value); setError(undefined); }} />}
        {colorError && <p id={colorErrorId} role="alert" className="text-caption text-error">{colorError}</p>}
        {error && !nameError && !colorError && <Callout tone="warning" role="alert">{error.message}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={pending} disabled={showColor && !swatchColors.some(value => value === color)}>{t("save")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </div>
      </form>
    </Dialog>
  );
}

function ArchiveStatus({ status, onClose }: { status: Status; onClose: () => void }) {
  const archive = useArchiveStatusMutation(useApi(), useWorkspace().id);
  return <ConfirmDialog title={t("confirmArchiveStatus")} cancelLabel={t("cancel")} onClose={onClose}
    pending={archive.isPending} error={archive.isError ? errorMessage(archive.error) : undefined}
    onConfirm={() => archive.mutate(status.key, { onSuccess: onClose })}>
    <p className="font-medium wrap-anywhere">{statusLabel(status)}</p>
    <p className="text-muted">{t("archiveStatusWarning")}</p>
  </ConfirmDialog>;
}
