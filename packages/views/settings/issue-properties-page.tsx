"use client";

import {
  ApiError, canAdministerWorkspace, ISSUE_PROPERTY_ACTIVE_LIMIT, ISSUE_PROPERTY_DESCRIPTION_MAX, ISSUE_PROPERTY_KINDS, ISSUE_PROPERTY_NAME_MAX,
  issuePropertyHasOptions, useArchiveIssuePropertyMutation, useCreateIssuePropertyMutation,
  useReorderIssuePropertiesMutation, useRestoreIssuePropertyMutation, useUpdateIssuePropertyMutation,
  type IssueProperty, type IssuePropertyKind,
} from "@baton/core";
import {
  Badge, Button, Callout, ConfirmDialog, Dialog, DialogBody, DialogFooter, DialogForm, EmptyState, Field, Input, PlusIcon,
  Select, SlidersIcon, SortableList, Textarea,
} from "@baton/ui";
import { useId, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { describeError, validationField, type ErrorCodeMessages } from "../shared/error-message";
import { issuePropertyKindLabel, useWorkspaceIssueProperties } from "../shared/issue-properties";
import { LoadFeedback } from "../shared/load-feedback";
import { sortLabels } from "./settings-controls";

const propertyErrors: ErrorCodeMessages = {
  issue_property_limit: "issuePropertyLimit",
  issue_property_name_taken: "issuePropertyNameTaken",
};

type PropertyDialog = { type: "create" } | { type: "edit" | "archive"; property: IssueProperty };

export function IssuePropertiesPage() {
  const workspace = useWorkspace();
  const query = useWorkspaceIssueProperties();
  const [dialog, setDialog] = useState<PropertyDialog>();
  const canWrite = canAdministerWorkspace(workspace.role);
  const properties = query.data?.issueProperties;
  const active = (properties ?? []).filter(property => !property.archivedAt).sort((a, b) => a.position - b.position);
  const archived = (properties ?? []).filter(property => property.archivedAt);
  const atLimit = active.length >= ISSUE_PROPERTY_ACTIVE_LIMIT;
  const close = () => setDialog(undefined);
  const create = () => setDialog({ type: "create" });

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid max-w-2xl min-w-0 gap-2">
          <h1 className="text-title font-semibold tracking-tight">{t("issuePropertiesNav")}</h1>
          <p className="text-muted">{t("issuePropertiesIntro")}</p>
        </div>
        {canWrite && <Button disabled={atLimit} onClick={create}><PlusIcon />{t("issuePropertyNew")}</Button>}
      </header>
      {!canWrite && <Callout tone="info">{t("issuePropertiesReadOnly")}</Callout>}
      {canWrite && atLimit && <Callout tone="info">{t("issuePropertiesLimitReached")}</Callout>}
      <LoadFeedback queries={[query]} />
      {properties?.length === 0 && <EmptyState icon={<SlidersIcon />} title={t("issuePropertiesEmpty")}
        action={canWrite ? <Button variant="secondary" size="sm" onClick={create}>{t("issuePropertyNew")}</Button> : undefined} />}
      {active.length > 0 && <ActiveProperties properties={active} canWrite={canWrite} onOpen={setDialog} />}
      {archived.length > 0 && <ArchivedProperties properties={archived} canWrite={canWrite && !atLimit} />}
      {canWrite && dialog && (dialog.type === "archive"
        ? <ArchiveProperty property={dialog.property} onClose={close} />
        : <PropertyForm property={dialog.type === "edit" ? dialog.property : undefined} onClose={close} />)}
    </section>
  );
}

function PropertySummary({ property }: { property: IssueProperty }) {
  return (
    <div className="grid min-w-0 gap-0.5">
      <div className="flex min-h-7 flex-wrap items-center gap-x-2.5 gap-y-1">
        <strong className="text-body font-medium text-ink wrap-anywhere">{property.name}</strong>
        <Badge tone="neutral">{issuePropertyKindLabel(property.kind)}</Badge>
        {issuePropertyHasOptions(property.kind) && (
          <span className="text-caption tabular-nums text-muted" title={property.options.join(", ")}>
            {t("issuePropertyOptionCount", { count: property.options.length })}
          </span>
        )}
      </div>
      {property.description && <p className="text-caption text-muted wrap-anywhere">{property.description}</p>}
    </div>
  );
}

function ActiveProperties({ properties, canWrite, onOpen }: {
  properties: readonly IssueProperty[];
  canWrite: boolean;
  onOpen: (dialog: PropertyDialog) => void;
}) {
  const reorder = useReorderIssuePropertiesMutation(useApi(), useWorkspace().id);
  const [error, setError] = useState<string>();
  return (
    <div className="rounded-panel border border-divider bg-surface px-4 py-1 shadow-(--shadow-card) md:px-5 [&_[data-sortable-id]+[data-sortable-id]]:border-t [&_[data-sortable-id]+[data-sortable-id]]:border-divider">
      <SortableList
        items={properties.map(property => ({ id: property.id, label: property.name, property }))}
        labels={sortLabels}
        pending={reorder.isPending}
        onReorder={canWrite ? ids => {
          setError(undefined);
          reorder.mutateAsync(ids).catch((cause: unknown) => setError(describeError(cause, propertyErrors)));
        } : undefined}
        renderItem={({ property }) => (
          <div className="flex flex-wrap items-start justify-between gap-2">
            <PropertySummary property={property} />
            {canWrite && <div className="flex shrink-0 gap-1">
              <Button variant="ghost" size="sm" aria-label={t("issuePropertyEditNamed", { name: property.name })}
                onClick={() => onOpen({ type: "edit", property })}>{t("issuePropertyEditAction")}</Button>
              <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!"
                aria-label={t("issuePropertyArchiveNamed", { name: property.name })}
                onClick={() => onOpen({ type: "archive", property })}>{t("issuePropertyArchiveAction")}</Button>
            </div>}
          </div>
        )}
      />
      {reorder.isPending && <p className="pb-2 text-caption text-muted" role="status">{t("saving")}</p>}
      {error && <Callout tone="warning" role="alert">{error}</Callout>}
    </div>
  );
}

function ArchivedProperties({ properties, canWrite }: { properties: readonly IssueProperty[]; canWrite: boolean }) {
  const heading = useId();
  const restore = useRestoreIssuePropertyMutation(useApi(), useWorkspace().id);
  const [error, setError] = useState<string>();
  return (
    <section aria-labelledby={heading} className="grid gap-2">
      <h2 id={heading} className="text-heading font-semibold tracking-tight">{t("issuePropertiesArchived")}</h2>
      <ul aria-labelledby={heading} className="divide-y divide-divider rounded-panel border border-divider bg-surface px-4 md:px-5">
        {properties.map(property => (
          <li key={property.id} className="flex flex-wrap items-start justify-between gap-2 py-3">
            <PropertySummary property={property} />
            {canWrite && <Button variant="secondary" size="sm" loading={restore.isPending && restore.variables === property.id}
              disabled={restore.isPending} aria-label={t("issuePropertyRestoreNamed", { name: property.name })}
              onClick={() => {
                setError(undefined);
                restore.mutateAsync(property.id).catch((cause: unknown) => setError(describeError(cause, propertyErrors)));
              }}>{t("issuePropertyRestoreAction")}</Button>}
          </li>
        ))}
      </ul>
      {error && <Callout tone="warning" role="alert">{error}</Callout>}
    </section>
  );
}

type FormErrors = { name?: string; options?: string; description?: string; submit?: string };

function parseOptions(text: string) {
  return text.split("\n").map(option => option.trim()).filter(Boolean);
}

function PropertyForm({ property, onClose }: { property?: IssueProperty; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const create = useCreateIssuePropertyMutation(api, id);
  const update = useUpdateIssuePropertyMutation(api, id);
  const [name, setName] = useState(property?.name ?? "");
  const [kind, setKind] = useState<IssuePropertyKind>(property && property.kind !== "unknown" ? property.kind : "text");
  const [description, setDescription] = useState(property?.description ?? "");
  const [optionsText, setOptionsText] = useState(property?.options.join("\n") ?? "");
  const [errors, setErrors] = useState<FormErrors>({});
  const pending = create.isPending || update.isPending;
  const hasOptions = issuePropertyHasOptions(kind);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    const options = hasOptions ? parseOptions(optionsText) : undefined;
    const next: FormErrors = {};
    if (!trimmed) next.name = t("issuePropertyNameRequired");
    if (options && options.length === 0) next.options = t("issuePropertyOptionsRequired");
    if (next.name || next.options) {
      setErrors(next);
      return;
    }
    setErrors({});
    try {
      if (property) await update.mutateAsync({ id: property.id, input: { name: trimmed, description: description.trim(), options } });
      else await create.mutateAsync({ name: trimmed, kind, description: description.trim(), options });
      onClose();
    } catch (cause) {
      const field = cause instanceof ApiError && cause.code === "issue_property_name_taken" ? "name" : validationField(cause);
      const message = describeError(cause, propertyErrors);
      if (field === "name" || field === "options" || field === "description") setErrors({ [field]: message });
      else setErrors({ submit: message });
    }
  }

  return (
    <Dialog title={property ? t("issuePropertyEdit") : t("issuePropertyNew")} onClose={onClose} busy={pending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody><fieldset disabled={pending} className="grid min-w-0 gap-4">
          <Field label={t("issuePropertyName")} error={errors.name}>
            {props => <Input {...props} autoFocus required maxLength={ISSUE_PROPERTY_NAME_MAX} value={name} onChange={event => {
              setName(event.currentTarget.value);
              setErrors(previous => ({ ...previous, name: undefined, submit: undefined }));
            }} />}
          </Field>
          <Field label={t("issuePropertyKind")} hint={property ? t("issuePropertyKindFixed") : undefined}>
            {props => <Select {...props} value={kind} disabled={Boolean(property)}
              onChange={event => {
                const value = ISSUE_PROPERTY_KINDS.find(item => item === event.currentTarget.value);
                if (value) setKind(value);
              }}>
              {ISSUE_PROPERTY_KINDS.map(item => <option key={item} value={item}>{issuePropertyKindLabel(item)}</option>)}
            </Select>}
          </Field>
          {hasOptions && <Field label={t("issuePropertyOptions")} hint={t("issuePropertyOptionsHint")} error={errors.options}>
            {props => <Textarea {...props} rows={5} value={optionsText} onChange={event => {
              setOptionsText(event.currentTarget.value);
              setErrors(previous => ({ ...previous, options: undefined, submit: undefined }));
            }} />}
          </Field>}
          <Field label={t("issuePropertyDescription")} error={errors.description}>
            {props => <Textarea {...props} rows={2} maxLength={ISSUE_PROPERTY_DESCRIPTION_MAX} value={description}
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

function ArchiveProperty({ property, onClose }: { property: IssueProperty; onClose: () => void }) {
  const archive = useArchiveIssuePropertyMutation(useApi(), useWorkspace().id);
  const [error, setError] = useState<string>();
  return (
    <ConfirmDialog title={t("issuePropertyArchive")} confirmLabel={t("issuePropertyArchiveAction")} cancelLabel={t("cancel")}
      onClose={onClose} pending={archive.isPending} error={error}
      onConfirm={() => {
        setError(undefined);
        archive.mutateAsync(property.id).then(onClose, (cause: unknown) => setError(describeError(cause, propertyErrors)));
      }}>
      <PropertySummary property={property} />
      <p className="text-muted">{t("issuePropertyArchiveWarning")}</p>
    </ConfirmDialog>
  );
}
