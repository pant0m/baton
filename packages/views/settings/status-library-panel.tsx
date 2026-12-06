"use client";

import {
  ApiError, paths, useArchiveStatusMutation, useCreateStatusMutation, useReorderStatusesMutation, useUpdateStatusMutation,
  type CreateStatusInput, type Status, type StatusCategory,
} from "@baton/core";
import {
  Badge, Button, Callout, ColorSwatchPicker, ConfirmDialog, Dialog, Field, Input, PlusIcon, SortableList, swatchColors,
} from "@baton/ui";
import { useId, useState, type FormEvent } from "react";
import { t, type MessageKey } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { statusLabel } from "../shared/status-label";
import { settingsError, sortLabels, type SettingsError } from "./settings-controls";
import { StatusIcon } from "../shared/status-icon";

const categories = ["unstarted", "started", "done", "closed", "unknown"] as const;

const swatchNames = [
  "swatchSlate", "swatchClay", "swatchRose", "swatchOrange", "swatchGold", "swatchOlive",
  "swatchGreen", "swatchTeal", "swatchBlue", "swatchIndigo", "swatchViolet", "swatchMagenta",
] as const;
const colorNames = new Map(swatchColors.map((color, i) => [String(color), swatchNames[i]!]));

const builtinDescriptions: Partial<Record<string, MessageKey>> = {
  backlog: "statusDescBacklog",
  todo: "statusDescTodo",
  in_progress: "statusDescInProgress",
  in_review: "statusDescInReview",
  blocked: "statusDescBlocked",
  done: "statusDescDone",
  cancelled: "statusDescCancelled",
};

type StatusDialog =
  | { type: "create"; category: CreateStatusInput["category"] }
  | { type: "rename" | "recolor"; status: Status }
  | { type: "archive"; status: Status };

export function StatusLibraryPanel({
  statuses,
  canWrite,
  onPrMergedStatusKey,
  headingLevel = "h2",
}: {
  statuses: readonly Status[] | undefined;
  canWrite: boolean;
  onPrMergedStatusKey?: string;
  headingLevel?: "h2" | "h3";
}) {
  const [dialog, setDialog] = useState<StatusDialog>();
  const close = () => setDialog(undefined);

  if (!statuses) return null;
  if (statuses.length === 0) return <p className="text-muted">{t("statusesEmpty")}</p>;

  return (
    <div className="grid gap-4">
      {categories.map(category => {
        const rows = statuses.filter(status => status.category === category).sort((a, b) => a.position - b.position);
        if (category === "unknown" && !rows.length) return null;
        return (
          <StatusGroup
            key={category}
            category={category}
            statuses={rows}
            headingLevel={headingLevel}
            onPrMergedStatusKey={onPrMergedStatusKey}
            onOpen={canWrite ? setDialog : undefined}
          />
        );
      })}
      {canWrite && dialog && (dialog.type === "archive"
        ? <ArchiveStatus status={dialog.status} onClose={close} />
        : <StatusForm dialog={dialog} onClose={close} />)}
    </div>
  );
}

function StatusGroup({
  category,
  statuses,
  headingLevel,
  onPrMergedStatusKey,
  onOpen,
}: {
  category: StatusCategory;
  statuses: Status[];
  headingLevel: "h2" | "h3";
  onPrMergedStatusKey?: string;
  onOpen?: (dialog: StatusDialog) => void;
}) {
  const heading = useId();
  const reorder = useReorderStatusesMutation(useApi(), useWorkspace().id);
  const pendingOrder = reorder.isPending ? reorder.variables.keys : undefined;
  const rank = new Map(pendingOrder?.map((key, index) => [key, index]));
  const ordered = pendingOrder ? [...statuses].sort((a, b) =>
    (rank.get(a.key) ?? pendingOrder.length) - (rank.get(b.key) ?? pendingOrder.length)) : statuses;
  const editable = category !== "unknown" && onOpen;
  const Heading = headingLevel;

  return (
    <section
      aria-labelledby={heading}
      className="rounded-panel border border-divider bg-surface px-4 py-3 shadow-(--shadow-card) md:px-5 [&_[data-sortable-id]]:-mx-2 [&_[data-sortable-id]]:rounded-control [&_[data-sortable-id]]:px-2 [&_[data-sortable-id]]:transition-colors [&_[data-sortable-id]:hover]:bg-surface-subtle/60"
    >
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-divider pb-2.5">
        <div className="flex items-center gap-2">
          <Heading id={heading} className="text-[14px] font-semibold text-ink">
            {t(category === "unknown" ? "unknownStatusCategory" : category)}
          </Heading>
          <span className="text-caption tabular-nums text-muted">{statuses.length}</span>
        </div>
        {editable && (
          <Button
            variant="ghost"
            size="sm"
            aria-label={t("newStatus")}
            title={t("newStatus")}
            className="size-7! min-h-7! px-0!"
            onClick={() => editable({ type: "create", category })}
          >
            <PlusIcon />
          </Button>
        )}
      </header>
      {!statuses.length && <p className="py-3 text-caption text-muted">{t("categoryEmpty")}</p>}
      <SortableList
        items={ordered.map(status => ({ id: status.key, label: statusLabel(status), status }))}
        labels={sortLabels}
        pending={reorder.isPending}
        onReorder={editable ? keys => reorder.mutate({ category, keys }) : undefined}
        renderItem={({ status, label }) => {
          const descKey = status.isBuiltin ? builtinDescriptions[status.key] : undefined;
          const isPrMergedTarget = Boolean(onPrMergedStatusKey && status.key === onPrMergedStatusKey);
          return (
            <div className="grid gap-0.5 py-0.5">
              <div className="flex min-h-7 flex-wrap items-center gap-x-2.5 gap-y-1">
                <StatusIcon
                  statusKey={status.key}
                  category={status.category}
                  color={status.color}
                  isBuiltin={status.isBuiltin}
                />
                <strong className="text-body font-medium text-ink wrap-anywhere">{label}</strong>
                {status.isBuiltin && <Badge tone="neutral">{t("builtinStatus")}</Badge>}
                <code className="rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
                  {status.key}
                </code>
                {isPrMergedTarget && <Badge tone="info">{t("statusPrMergedBadge")}</Badge>}
                {editable && !status.isBuiltin && (
                  <div className="flex flex-wrap gap-1">
                    {(["rename", "recolor", "archive"] as const).map(type => (
                      <Button
                        key={type}
                        variant="ghost"
                        size="sm"
                        className={type === "archive" ? "text-danger-ink! hover:bg-danger-surface!" : ""}
                        onClick={() => editable({ type, status })}
                      >
                        {t(type === "rename" ? "renameStatus" : type === "recolor" ? "recolorStatus" : "archiveStatus", { name: label })}
                      </Button>
                    ))}
                  </div>
                )}
              </div>
              {descKey && (
                <p className="pl-6.5 text-caption text-muted">{t(descKey)}</p>
              )}
            </div>
          );
        }}
      />
      {reorder.isPending && <p className="text-caption text-muted" role="status">{t("saving")}</p>}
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
        {showName && (
          <Field label={t("statusName")} error={nameError}>
            {props => (
              <Input
                {...props}
                required
                autoFocus
                value={name}
                disabled={pending}
                onChange={event => { setName(event.target.value); setError(undefined); }}
              />
            )}
          </Field>
        )}
        {showColor && (
          <ColorSwatchPicker
            label={t("statusColor")}
            value={color}
            disabled={pending}
            colorName={value => t(colorNames.get(value) ?? "swatchCustom", { color: value })}
            aria-invalid={colorError ? true : undefined}
            aria-describedby={colorError ? colorErrorId : undefined}
            onChange={value => { setColor(value); setError(undefined); }}
          />
        )}
        {colorError && <p id={colorErrorId} role="alert" className="text-caption text-error">{colorError}</p>}
        {error && !nameError && !colorError && <Callout tone="warning" role="alert">{error.message}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={pending} disabled={showColor && !swatchColors.some(value => value === color)}>
            {t("save")}
          </Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </div>
      </form>
    </Dialog>
  );
}

function ArchiveStatus({ status, onClose }: { status: Status; onClose: () => void }) {
  const ws = useWorkspace();
  const archive = useArchiveStatusMutation(useApi(), ws.id);
  const details = archive.error instanceof ApiError ? archive.error.details : undefined;
  const usage = details && "issue_count" in details ? details : undefined;
  return (
    <ConfirmDialog
      title={t("confirmArchiveStatus")}
      cancelLabel={t("cancel")}
      onClose={onClose}
      pending={archive.isPending}
      error={archive.isError ? errorMessage(archive.error) : undefined}
      onConfirm={() => { void archive.mutateAsync(status.key).then(onClose).catch(() => undefined); }}
    >
      <p className="font-medium wrap-anywhere">{statusLabel(status)}</p>
      <p className="text-muted">{t("archiveStatusWarning")}</p>
      {usage && <div className="grid gap-1 text-caption">
        <p>{t("statusUsageIssueCount", { count: usage.issue_count })}</p>
        {usage.workflows.length > 0 && <>
          <ul>{usage.workflows.map(flow => <li key={flow.id}>
            <span>{flow.name}</span> {flow.is_default && <Badge tone="neutral">{t("workflowDefault")}</Badge>}
          </li>)}</ul>
          <NavigationLink href={paths.settingsWorkflows(ws.slug)}>{t("statusUsageWorkflows")}</NavigationLink>
        </>}
      </div>}
    </ConfirmDialog>
  );
}
