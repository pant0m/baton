"use client";

import {
  ApiError, pluginQueryOptions, pluginText, usePreviewPluginUIMutation, useReplacePluginUIMutation,
  type Plugin, type PluginPage, type PluginPageWarning, type PluginTemplate, type PluginUIPreview,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState, type ChangeEvent, type FormEvent, type ReactNode } from "react";
import { t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage, validationField } from "../shared/error-message";

const sourceLabels = {
  issue_stats: "pluginSourceStats", issues: "pluginSourceIssues", usage: "pluginSourceUsage", plugin_data: "pluginSourceData",
} as const;

const warningMessages = {
  unsupported_block: "pluginWarningUnsupportedBlock",
  unknown_property: "pluginWarningUnknownProperty",
  unknown_status: "pluginWarningUnknownStatus",
} as const satisfies Record<PluginPageWarning["code"], MessageKey>;

const reasonMessages: Readonly<Record<string, MessageKey>> = {
  invalid_json: "pluginReasonInvalidJson",
  too_large: "pluginReasonTooLarge",
  expected_object: "pluginReasonExpectedObject",
  unexpected_field: "pluginReasonUnexpectedField",
  invalid_text: "pluginReasonInvalidText",
  invalid_link: "pluginReasonInvalidLink",
  unsafe_url: "pluginReasonUnsafeUrl",
  too_deep: "pluginReasonTooDeep",
  invalid_count: "pluginReasonInvalidCount",
  invalid_value: "pluginReasonInvalidValue",
};

/** Shows where a page description is invalid and why; a reason this version does not know keeps the server's text. */
export function pluginErrorMessage(cause: unknown): string {
  const field = validationField(cause);
  if (!field?.startsWith("baton-ui.json") || !(cause instanceof ApiError)) return errorMessage(cause);
  const details = cause.details && "reason" in cause.details ? cause.details : undefined;
  const key = details && Object.hasOwn(reasonMessages, details.reason) ? reasonMessages[details.reason] : undefined;
  return t("pluginManifestFieldError", { field, reason: key && details ? t(key, details.params) : cause.message });
}

/**
 * A preview or its error, placed next to the actions. It takes focus when it changes so the warnings are on
 * screen, and read, before the confirm button that follows it.
 */
export function PreviewResult({ revision, children }: { revision: number; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const node = ref.current;
    if (!revision || !node) return;
    node.scrollIntoView?.({ block: "nearest" });
    node.focus({ preventScroll: true });
  }, [revision]);
  return <div ref={ref} tabIndex={-1} role="group" aria-label={t("pluginPagesPreviewResult")} className="grid gap-2 outline-none">
    {children}
  </div>;
}

/** A built-in template's name and description in the UI language. */
export function templateText(template: Pick<PluginTemplate, "name" | "description" | "localized">, language: string) {
  const localized = template.localized[language];
  return { name: localized?.name || template.name, description: localized?.description || template.description };
}

export function PagePreview({ pages, removedBy }: { pages?: readonly PluginPage[]; removedBy?: "sync" | "replace" }) {
  const language = useLanguage();
  if (!pages?.length) return null;
  const title = t(removedBy === "sync" ? "pluginPagesRemoved" : removedBy === "replace" ? "pluginPagesRemovedByReplace" : "pluginPreviewPages");
  return <section aria-label={title} className="grid gap-1 border-t border-divider pt-2">
    <h3 className="text-caption font-medium">{title}</h3>
    <ul className="grid gap-1 text-caption">
      {pages.map(page => {
        const sources = [...new Set(page.rows.flatMap(row => row.flatMap(block =>
          "source" in block ? [t(sourceLabels[block.source.kind])] : [])))];
        return <li key={page.id}><strong>{pluginText(page.title, language)}</strong>
          <span className="ms-2 text-muted">{[t(page.mount === "project" ? "pluginPageProject" : "pluginPageWorkspace"), ...sources].join(" · ")}</span>
        </li>;
      })}
    </ul>
  </section>;
}

export function PageWarnings({ warnings }: { warnings?: readonly PluginPageWarning[] }) {
  if (!warnings?.length) return null;
  return <Callout tone="warning">
    <div className="grid gap-1.5">
      <p className="font-semibold">{t("pluginPageWarningsTitle")}</p>
      <ul className="grid gap-1 text-caption">
        {warnings.map(warning => <li key={`${warning.field}:${warning.code}:${warning.value}`} className="wrap-anywhere">
          {t(warningMessages[warning.code], { field: warning.field, value: warning.value })}
        </li>)}
      </ul>
    </div>
  </Callout>;
}

/** The pages a preview adds or keeps, the pages it removes, and what to check before confirming. */
export function PagesPreviewSummary({ preview, current }: { preview: PluginUIPreview; current?: readonly PluginPage[] }) {
  return <div className="grid gap-2">
    {current && !preview.pagesChanged && <p className="text-caption text-muted">{t("pluginPagesUnchanged")}</p>}
    {current && preview.pagesChanged && !preview.ui.pages.length && <p className="text-caption text-muted">{t("pluginPagesNone")}</p>}
    <PagePreview pages={preview.ui.pages} />
    <PagePreview removedBy="replace" pages={current?.filter(old => !preview.ui.pages.some(page => page.id === old.id))} />
    <PageWarnings warnings={preview.warnings} />
  </div>;
}

/** A baton-ui.json typed or pasted in, or loaded from a file whose name stays visible. */
export function PagesManifestInput({ label, hint, value, fileName, disabled, onChange }: {
  label: string; hint?: string; value: string; fileName?: string; disabled?: boolean;
  onChange: (value: string, fileName?: string) => void;
}) {
  async function load(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const file = input.files?.[0];
    if (file) onChange(await file.text(), file.name);
    input.value = "";
  }
  return <div className="grid gap-2">
    <Field label={label} hint={hint}>
      {props => <Textarea {...props} rows={8} spellCheck={false} disabled={disabled} value={value}
        placeholder={'{"version": 1, "pages": []}'}
        onChange={event => onChange(event.currentTarget.value)} />}
    </Field>
    <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
      <Field label={t("pluginPagesFileLabel")}>
        {props => <input {...props} type="file" accept=".json,application/json" disabled={disabled}
          onChange={event => { void load(event); }}
          className="block text-caption text-muted file:mr-3 file:rounded-control file:border file:border-divider file:bg-surface-subtle file:px-3 file:py-1.5 file:text-caption file:font-medium file:text-ink hover:file:bg-surface" />}
      </Field>
      {fileName && <span role="status">{t("pluginPagesLoadedFile", { name: fileName })}</span>}
    </div>
  </div>;
}

/** Replaces baton-ui.json of an installed plugin after the same preview and confirmation as an install. */
export function EditPagesDialog({ plugin, name, onClose }: { plugin: Plugin; name: string; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const previewUI = usePreviewPluginUIMutation(api, workspace.id);
  const replaceUI = useReplacePluginUIMutation(api, workspace.id);
  // The current file is the starting point, so a small change does not need the original file at hand.
  const detail = useQuery(pluginQueryOptions(api, workspace.id, plugin.id));
  const [edited, setEdited] = useState<string>();
  const content = edited ?? detail.data?.files?.find(file => file.relPath === "baton-ui.json")?.content ?? "";
  const [fileName, setFileName] = useState<string>();
  const [preview, setPreview] = useState<PluginUIPreview & { content: string }>();
  const [error, setError] = useState<string>();
  const [revision, setRevision] = useState(0);
  const busy = previewUI.isPending || replaceUI.isPending;
  const current = preview?.content === content ? preview : undefined;

  async function runPreview() {
    setError(undefined);
    try {
      setPreview({ ...await previewUI.mutateAsync({ pluginId: plugin.id, content }), content });
    } catch (cause) {
      setPreview(undefined);
      setError(pluginErrorMessage(cause));
    }
    setRevision(value => value + 1);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    if (!current) {
      await runPreview();
      return;
    }
    setError(undefined);
    try {
      await replaceUI.mutateAsync({ id: plugin.id, content, confirmPages: true });
      onClose();
    } catch (cause) {
      setError(pluginErrorMessage(cause));
      setRevision(value => value + 1);
    }
  }

  return <Dialog title={t("pluginPagesEditTitle", { name })} busy={busy} size="lg" onClose={onClose}>
    <DialogForm noValidate onSubmit={event => { void submit(event); }}>
      <DialogBody>
        <div className="grid min-w-0 gap-4">
          <PagesManifestInput label={t("pluginPagesManifestLabel")} hint={t("pluginPagesManifestHint")} value={content} fileName={fileName}
            disabled={busy || detail.isPending}
            onChange={(next, file) => { setEdited(next); setFileName(file); setError(undefined); }} />
          {preview && !current && <p className="text-caption text-muted">{t("pluginPagesChangedSincePreview")}</p>}
          {(error || current) && <PreviewResult revision={revision}>
            {error && <Callout tone="warning" role="alert">{error}</Callout>}
            {current && <PagesPreviewSummary preview={current} current={plugin.ui?.pages ?? []} />}
          </PreviewResult>}
        </div>
      </DialogBody>
      <DialogFooter>
        {current
          ? <Button type="submit" loading={replaceUI.isPending} disabled={!current.pagesChanged}>{t("pluginPagesReplaceAction")}</Button>
          : <Button type="submit" loading={previewUI.isPending} disabled={!content.trim()}>{t("pluginPagesPreviewAction")}</Button>}
        <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
      </DialogFooter>
    </DialogForm>
  </Dialog>;
}
