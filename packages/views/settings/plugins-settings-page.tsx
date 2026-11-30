"use client";

import {
  pluginCatalogQueryOptions,
  pluginsQueryOptions,
  useCreatePluginMutation,
  useDeletePluginMutation,
  useInstallPluginTemplateMutation,
  useUpdatePluginMutation,
  type Plugin,
  type PluginFileInput,
  type PluginTemplate,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  ConfirmDialog,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  Field,
  Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ChangeEvent, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { SettingsCard, ToggleSwitch } from "./settings-controls";

function countHooks(hooksJson: Record<string, unknown>): number {
  const root = typeof hooksJson.hooks === "object" && hooksJson.hooks !== null && !Array.isArray(hooksJson.hooks)
    ? (hooksJson.hooks as Record<string, unknown>)
    : hooksJson;
  let total = 0;
  for (const value of Object.values(root)) {
    if (Array.isArray(value)) {
      total += value.length;
    } else if (value && typeof value === "object") {
      total += 1;
    }
  }
  return total;
}

function countMcps(mcpJson: Record<string, unknown>): number {
  const servers = typeof mcpJson.mcpServers === "object" && mcpJson.mcpServers !== null && !Array.isArray(mcpJson.mcpServers)
    ? (mcpJson.mcpServers as Record<string, unknown>)
    : mcpJson;
  return Object.keys(servers).length;
}

function parseJsonObject(raw: string): Record<string, unknown> | null {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) return null;
    return parsed as Record<string, unknown>;
  } catch {
    return null;
  }
}

export function PluginsSettingsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = workspace.role !== "member";

  const pluginsQuery = useQuery(pluginsQueryOptions(api, workspace.id));
  const catalogQuery = useQuery(pluginCatalogQueryOptions(api, workspace.id));
  const installTemplate = useInstallPluginTemplateMutation(api, workspace.id);
  const updatePlugin = useUpdatePluginMutation(api, workspace.id);
  const deletePlugin = useDeletePluginMutation(api, workspace.id);

  const [importOpen, setImportOpen] = useState(false);
  const [uninstalling, setUninstalling] = useState<Plugin>();
  const [installingKey, setInstallingKey] = useState<string>();
  const [togglingKey, setTogglingKey] = useState<string>();
  const [actionError, setActionError] = useState<string>();

  const plugins = pluginsQuery.data?.plugins ?? [];
  const templates = catalogQuery.data?.templates ?? [];

  const installedTemplateKeys = new Set(plugins.map(plugin => plugin.templateKey).filter(Boolean));
  const installedNames = new Set(plugins.map(plugin => plugin.name.toLocaleLowerCase()));

  async function handleToggle(plugin: Plugin, patch: { enabled?: boolean; autoBind?: boolean }) {
    if (!canManage || updatePlugin.isPending) return;
    setActionError(undefined);
    const key = `${plugin.id}:${patch.enabled !== undefined ? "enabled" : "autoBind"}`;
    setTogglingKey(key);
    try {
      await updatePlugin.mutateAsync({ id: plugin.id, input: patch });
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setTogglingKey(undefined);
    }
  }

  async function handleInstallTemplate(template: PluginTemplate) {
    if (!canManage || installTemplate.isPending) return;
    setActionError(undefined);
    setInstallingKey(template.key);
    try {
      await installTemplate.mutateAsync({ templateKey: template.key });
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setInstallingKey(undefined);
    }
  }

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsPlugins")}</h1>
          <p className="text-[13.5px] text-muted">{t("pluginsIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setImportOpen(true)}>
            {t("pluginsImportButton")}
          </Button>
        )}
      </header>

      {!canManage && <Callout tone="info">{t("pluginsReadOnly")}</Callout>}
      <LoadFeedback queries={[pluginsQuery, catalogQuery]} />
      {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}

      {/* Section 1: Installed Plugins */}
      <SettingsCard title={t("pluginsInstalledTitle")}>
        {pluginsQuery.data && plugins.length === 0 && (
          <p className="py-3 text-center text-control text-muted">{t("pluginsInstalledEmpty")}</p>
        )}
        {plugins.length > 0 && (
          <ul aria-label={t("pluginsInstalledTitle")} className="divide-y divide-divider">
            {plugins.map(plugin => {
              const isTemplate = plugin.sourceKind === "template" || Boolean(plugin.templateKey);
              const fileCount = plugin.fileCount || plugin.files?.length || 0;
              const hookCount = countHooks(plugin.hooksJson);
              const mcpCount = countMcps(plugin.mcpJson);
              const busyEnabled = togglingKey === `${plugin.id}:enabled`;
              const busyAutoBind = togglingKey === `${plugin.id}:autoBind`;
              return (
                <li key={plugin.id} className="grid gap-3 py-3.5 first:pt-0 last:pb-0">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="grid min-w-0 flex-1 gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <strong className="text-body font-semibold text-ink wrap-anywhere">{plugin.name}</strong>
                        {plugin.version && (
                          <Badge tone="neutral">v{plugin.version}</Badge>
                        )}
                        <Badge tone={isTemplate ? "info" : "neutral"}>
                          {t(isTemplate ? "pluginSourceTemplate" : "pluginSourceCustom")}
                        </Badge>
                      </div>
                      {plugin.description && (
                        <p className="text-caption text-muted wrap-anywhere">{plugin.description}</p>
                      )}
                      <p className="text-caption tabular-nums text-muted">
                        {t("pluginCapabilitySummary", { files: fileCount, hooks: hookCount, mcp: mcpCount })}
                      </p>
                    </div>
                    <div className="flex shrink-0 flex-wrap items-center gap-4">
                      <div className="flex items-center gap-2">
                        <span className="text-caption text-muted">{t("pluginEnabledLabel")}</span>
                        <ToggleSwitch
                          label={t("pluginToggleEnabledNamed", { name: plugin.name })}
                          checked={plugin.enabled}
                          disabled={!canManage || busyEnabled || updatePlugin.isPending}
                          onChange={checked => { void handleToggle(plugin, { enabled: checked }); }}
                        />
                      </div>
                      <div className="flex items-center gap-2">
                        <span className="text-caption text-muted">{t("pluginAutoBindLabel")}</span>
                        <ToggleSwitch
                          label={t("pluginToggleAutoBindNamed", { name: plugin.name })}
                          checked={plugin.autoBind}
                          disabled={!canManage || busyAutoBind || updatePlugin.isPending}
                          onChange={checked => { void handleToggle(plugin, { autoBind: checked }); }}
                        />
                      </div>
                      {canManage && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={t("pluginUninstallNamed", { name: plugin.name })}
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => {
                            deletePlugin.reset();
                            setUninstalling(plugin);
                          }}
                        >
                          {t("pluginUninstall")}
                        </Button>
                      )}
                    </div>
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </SettingsCard>

      {/* Section 2: Official Harness Plugin Template Catalog */}
      <SettingsCard title={t("pluginsCatalogTitle")} description={t("pluginsCatalogIntro")}>
        {catalogQuery.data && templates.length === 0 && (
          <p className="py-3 text-center text-control text-muted">{t("pluginsCatalogEmpty")}</p>
        )}
        {templates.length > 0 && (
          <ul aria-label={t("pluginsCatalogTitle")} className="grid gap-3 sm:grid-cols-2">
            {templates.map(template => {
              const isInstalled = installedTemplateKeys.has(template.key) || installedNames.has(template.name.toLocaleLowerCase());
              const isInstalling = installingKey === template.key && installTemplate.isPending;
              return (
                <li
                  key={template.key}
                  className="flex flex-col justify-between gap-3 rounded-control border border-divider bg-canvas p-4"
                >
                  <div className="grid gap-1.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <strong className="text-body font-semibold text-ink wrap-anywhere">{template.name}</strong>
                        {template.version && <Badge tone="neutral">v{template.version}</Badge>}
                      </div>
                      {isInstalled && <Badge tone="success">{t("pluginInstalledBadge")}</Badge>}
                    </div>
                    {template.description && (
                      <p className="text-caption leading-relaxed text-muted wrap-anywhere">{template.description}</p>
                    )}
                    <p className="text-caption tabular-nums text-muted">
                      {t("pluginTemplateCapabilities", {
                        skills: template.skillCount,
                        hooks: template.hookCount,
                        mcp: template.mcpCount,
                      })}
                    </p>
                  </div>
                  {canManage && (
                    <div className="flex items-center justify-end pt-1">
                      <Button
                        variant={isInstalled ? "secondary" : "primary"}
                        size="sm"
                        disabled={isInstalled || installTemplate.isPending}
                        loading={isInstalling}
                        onClick={() => { void handleInstallTemplate(template); }}
                      >
                        {t(isInstalled ? "pluginInstalledBadge" : "pluginInstallOneClick")}
                      </Button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </SettingsCard>

      {canManage && importOpen && (
        <ImportPluginDialog onClose={() => setImportOpen(false)} />
      )}

      {canManage && uninstalling && (
        <ConfirmDialog
          title={t("pluginConfirmUninstall")}
          cancelLabel={t("cancel")}
          pending={deletePlugin.isPending}
          error={deletePlugin.isError ? errorMessage(deletePlugin.error) : undefined}
          onClose={() => {
            deletePlugin.reset();
            setUninstalling(undefined);
          }}
          onConfirm={() => {
            deletePlugin.mutate(uninstalling.id, {
              onSuccess: () => setUninstalling(undefined),
            });
          }}
        >
          <p className="text-muted">{t("pluginUninstallWarning", { name: uninstalling.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function ImportPluginDialog({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const createPlugin = useCreatePluginMutation(api, workspace.id);

  const [manifestText, setManifestText] = useState("");
  const [skillText, setSkillText] = useState("");
  const [hooksText, setHooksText] = useState("");
  const [mcpText, setMcpText] = useState("");
  const [autoBind, setAutoBind] = useState(false);
  const [errors, setErrors] = useState<{ manifest?: string; hooks?: string; mcp?: string; general?: string }>({});

  async function handleFileUpload(event: ChangeEvent<HTMLInputElement>) {
    const fileList = event.currentTarget.files;
    if (!fileList || fileList.length === 0) return;
    setErrors({});
    for (const file of Array.from(fileList)) {
      const text = await file.text();
      const lower = file.name.toLocaleLowerCase();
      if (lower === "plugin.json" || lower.endsWith("plugin.json")) {
        setManifestText(text);
      } else if (lower === "skill.md" || lower.endsWith(".md")) {
        setSkillText(text);
      } else if (lower === "hooks.json") {
        setHooksText(text);
      } else if (lower === ".mcp.json" || lower === "mcp.json") {
        setMcpText(text);
      }
    }
    event.currentTarget.value = "";
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (createPlugin.isPending) return;

    const nextErrors: typeof errors = {};
    const manifestObj = parseJsonObject(manifestText.trim());
    const name = typeof manifestObj?.name === "string" ? manifestObj.name.trim() : "";
    if (!manifestObj || !name) {
      nextErrors.manifest = t("pluginsImportManifestInvalid");
    }

    let hooksJson: Record<string, unknown> | undefined;
    if (hooksText.trim()) {
      const parsedHooks = parseJsonObject(hooksText.trim());
      if (!parsedHooks) nextErrors.hooks = t("pluginsImportHooksInvalid");
      else hooksJson = parsedHooks;
    }

    let mcpJson: Record<string, unknown> | undefined;
    if (mcpText.trim()) {
      const parsedMcp = parseJsonObject(mcpText.trim());
      if (!parsedMcp) nextErrors.mcp = t("pluginsImportMcpInvalid");
      else mcpJson = parsedMcp;
    }

    if (nextErrors.manifest || nextErrors.hooks || nextErrors.mcp) {
      setErrors(nextErrors);
      return;
    }

    const version = typeof manifestObj?.version === "string" ? manifestObj.version.trim() : undefined;
    const description = typeof manifestObj?.description === "string" ? manifestObj.description.trim() : undefined;

    const files: PluginFileInput[] = [
      { relPath: ".claude-plugin/plugin.json", content: manifestText.trim() },
    ];
    if (skillText.trim()) {
      files.push({ relPath: `skills/${name}/SKILL.md`, content: skillText });
    }

    setErrors({});
    try {
      await createPlugin.mutateAsync({
        name,
        ...(version ? { version } : {}),
        ...(description ? { description } : {}),
        enabled: true,
        autoBind,
        manifestJson: manifestObj!,
        ...(hooksJson ? { hooksJson } : {}),
        ...(mcpJson ? { mcpJson } : {}),
        files,
      });
      onClose();
    } catch (cause) {
      setErrors({ general: errorMessage(cause) });
    }
  }

  return (
    <Dialog title={t("pluginsImportDialogTitle")} busy={createPlugin.isPending} size="lg" onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
            <Field label={t("pluginsImportUploadLabel")} hint={t("pluginsImportUploadHint")}>
              {props => (
                <input
                  {...props}
                  type="file"
                  accept=".json,.md,.txt"
                  multiple
                  disabled={createPlugin.isPending}
                  onChange={event => { void handleFileUpload(event); }}
                  className="block w-full text-caption text-muted file:mr-3 file:rounded-control file:border file:border-divider file:bg-surface-subtle file:px-3 file:py-1.5 file:text-caption file:font-medium file:text-ink hover:file:bg-surface"
                />
              )}
            </Field>
            <Field label={t("pluginsImportManifestLabel")} error={errors.manifest}>
              {props => (
                <Textarea
                  {...props}
                  autoFocus
                  required
                  rows={5}
                  spellCheck={false}
                  disabled={createPlugin.isPending}
                  placeholder={t("pluginsImportManifestPlaceholder")}
                  value={manifestText}
                  onChange={event => {
                    setManifestText(event.currentTarget.value);
                    setErrors(prev => ({ ...prev, manifest: undefined, general: undefined }));
                  }}
                />
              )}
            </Field>
            <Field label={t("pluginsImportSkillLabel")}>
              {props => (
                <Textarea
                  {...props}
                  rows={4}
                  spellCheck={false}
                  disabled={createPlugin.isPending}
                  placeholder={t("pluginsImportSkillPlaceholder")}
                  value={skillText}
                  onChange={event => setSkillText(event.currentTarget.value)}
                />
              )}
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("pluginsImportHooksLabel")} error={errors.hooks}>
                {props => (
                  <Textarea
                    {...props}
                    rows={4}
                    spellCheck={false}
                    disabled={createPlugin.isPending}
                    placeholder="{}"
                    value={hooksText}
                    onChange={event => {
                      setHooksText(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, hooks: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
              <Field label={t("pluginsImportMcpLabel")} error={errors.mcp}>
                {props => (
                  <Textarea
                    {...props}
                    rows={4}
                    spellCheck={false}
                    disabled={createPlugin.isPending}
                    placeholder="{}"
                    value={mcpText}
                    onChange={event => {
                      setMcpText(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, mcp: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
            </div>
            <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
              <Checkbox
                checked={autoBind}
                disabled={createPlugin.isPending}
                onChange={event => setAutoBind(event.currentTarget.checked)}
              />
              <span>{t("pluginAutoBindLabel")}</span>
            </label>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={createPlugin.isPending}>{t("pluginsImportSubmit")}</Button>
          <Button variant="ghost" disabled={createPlugin.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
