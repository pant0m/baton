"use client";

import {
  statusesQueryOptions, useArchiveStatusMutation, useCreateStatusMutation, useReorderStatusesMutation,
  useUpdateStatusMutation, type CreateStatusInput, type Status, type StatusCategory,
} from "@baton/core";
import { Badge, Button, Callout, ColorSwatch, ColorSwatchPicker, ConfirmDialog, Dialog, Field, Input,
  SortableList, swatchColors } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback, settingsError, sortLabels, type SettingsError } from "./settings-controls";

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
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("statuses")}</h1>
        <p className="text-muted">{t("statusesIntro")}</p>
      </header>
      <LoadFeedback query={query} />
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
  const editable = category !== "unknown" && onOpen;
  return (
    <section aria-labelledby={heading} className="rounded-panel border border-divider bg-surface px-4 py-3 md:px-6">
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-divider pb-2">
        <h2 id={heading} className="text-heading font-semibold">{t(category === "unknown" ? "unknownStatusCategory" : category)}</h2>
        {editable && <Button variant="ghost" onClick={() => editable({ type: "create", category })}>{t("newStatus")}</Button>}
      </header>
      {!statuses.length && <p className="py-3 text-muted">{t("categoryEmpty")}</p>}
      <SortableList items={statuses.map(status => ({ id: status.key, label: status.name, status }))}
        labels={sortLabels} pending={reorder.isPending}
        onReorder={editable ? keys => reorder.mutate({ category, keys }) : undefined}
        renderItem={({ status }) => (
          <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1">
            <ColorSwatch color={status.color} />
            <strong className="wrap-anywhere font-medium">{status.name}</strong>
            {status.isBuiltin && <Badge>{t("builtinStatus")}</Badge>}
            {editable && !status.isBuiltin && <div className="flex flex-wrap gap-1">
              {(["rename", "recolor", "archive"] as const).map((type) => (
                <Button key={type} variant="ghost" onClick={() => editable({ type, status })}>
                  {format(t(type === "rename" ? "renameStatus" : type === "recolor" ? "recolorStatus" : "archiveStatus"),
                    { name: status.name })}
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
    format(t(dialog.type === "rename" ? "renameStatus" : "recolorStatus"), { name: dialog.status.name });
  const showName = dialog.type !== "recolor";
  const showColor = dialog.type !== "rename";
  const nameError = showName && error?.field === "name" ? error.message : undefined;
  const colorError = showColor && error?.field === "color" ? error.message : undefined;

  async function save(event: FormEvent) {
    event.preventDefault();
    setError(undefined);
    try {
      if (dialog.type === "create") await create.mutateAsync({ name: name.trim(), category: dialog.category, color });
      else await update.mutateAsync({
        key: dialog.status.key, input: dialog.type === "rename" ? { name: name.trim() } : { color: color.toUpperCase() },
      });
      onClose();
    } catch (cause) {
      setError(settingsError(cause));
    }
  }

  return (
    <Dialog title={title} onClose={onClose} busy={pending}>
      <form className="grid gap-4" onSubmit={event => { void save(event); }}>
        {showName && <Field label={t("statusName")} error={nameError}>
          {props => <Input {...props} required autoFocus value={name} disabled={pending}
            onChange={event => { setName(event.target.value); setError(undefined); }} />}
        </Field>}
        {showColor && <ColorSwatchPicker label={t("statusColor")} value={color} disabled={pending}
          colorName={value => colorNames.get(value) ?? format(t("swatchCustom"), { color: value })}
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
    <p className="font-medium wrap-anywhere">{status.name}</p>
    <p className="text-muted">{t("archiveStatusWarning")}</p>
  </ConfirmDialog>;
}
