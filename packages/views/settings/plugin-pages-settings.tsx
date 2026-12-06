"use client";

import {
  ApiError, pluginText, usePreviewPluginUIMutation, useReplacePluginUIMutation,
  type Plugin, type PluginPage, type PluginPageWarning, type PluginTemplate, type PluginUIPreview,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Textarea } from "@baton/ui";
import { useState, type ChangeEvent, type FormEvent } from "react";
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

/** Shows where a page description is invalid and the server's reason, including JSON line and column. */
export function pluginErrorMessage(cause: unknown): string {
  const field = validationField(cause);
  return field?.startsWith("baton-ui.json") && cause instanceof ApiError
    ? t("pluginManifestFieldError", { field, reason: cause.message })
    : errorMessage(cause);
}

/** A built-in template's name and description in the UI language. */
export function templateText(template: Pick<PluginTemplate, "name" | "description" | "localized">, language: string) {
  const localized = template.localized[language];
  return { name: localized?.name || template.name, description: localized?.description || template.description };
}

export function PagePreview({ pages, removed = false }: { pages?: readonly PluginPage[]; removed?: boolean }) {
  const language = useLanguage();
  if (!pages?.length) return null;
  const title = t(removed ? "pluginPagesRemoved" : "pluginPreviewPages");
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
    <PagePreview removed pages={current?.filter(old => !preview.ui.pages.some(page => page.id === old.id))} />
    <PageWarnings warnings={preview.warnings} />
  </div>;
}

/** A baton-ui.json typed or pasted in, or loaded from a file whose name stays visible. */
export function PagesManifestInput({ label, value, fileName, disabled, onChange }: {
  label: string; value: string; fileName?: string; disabled?: boolean;
  onChange: (value: string, fileName?: string) => void;
}) {
  async function load(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const file = input.files?.[0];
    if (file) onChange(await file.text(), file.name);
    input.value = "";
  }
  return <div className="grid gap-2">
    <Field label={label} hint={t("pluginPagesManifestHint")}>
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
export function EditPagesDialog({ plugin, onClose }: { plugin: Plugin; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const previewUI = usePreviewPluginUIMutation(api, workspace.id);
  const replaceUI = useReplacePluginUIMutation(api, workspace.id);
  const [content, setContent] = useState("");
  const [fileName, setFileName] = useState<string>();
  const [preview, setPreview] = useState<PluginUIPreview & { content: string }>();
  const [error, setError] = useState<string>();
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
    }
  }

  return <Dialog title={t("pluginPagesEditTitle", { name: plugin.name })} busy={busy} size="lg" onClose={onClose}>
    <DialogForm noValidate onSubmit={event => { void submit(event); }}>
      <DialogBody>
        <div className="grid min-w-0 gap-4">
          {error && <Callout tone="warning" role="alert">{error}</Callout>}
          <PagesManifestInput label={t("pluginPagesManifestLabel")} value={content} fileName={fileName} disabled={busy}
            onChange={(next, name) => { setContent(next); setFileName(name); setError(undefined); }} />
          {preview && !current && <p className="text-caption text-muted">{t("pluginPagesChangedSincePreview")}</p>}
          {current && <PagesPreviewSummary preview={current} current={plugin.ui?.pages ?? []} />}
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
