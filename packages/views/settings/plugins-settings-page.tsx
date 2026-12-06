"use client";

import {
  canAdministerWorkspace,
  pluginCatalogQueryOptions,
  pluginsQueryOptions,
  useCreatePluginMutation,
  useDeletePluginMutation,
  useInstallGitPluginMutation,
  useInstallPluginTemplateMutation,
  usePreviewGitPluginMutation,
  useSyncGitPluginMutation,
  useUpdatePluginMutation,
  usePreviewPluginUIMutation,
  type GitPluginPreview,
  type Plugin,
  type PluginFileInput,
  type PluginTemplate,
  type PluginUIPreview,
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
  Input,
  Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { t, useLanguage } from "../i18n";
import { PluginHookSummary } from "../shared/plugin-hook-summary";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import {
  EditPagesDialog, PagePreview, PagesManifestInput, PagesPreviewSummary, PageWarnings, PreviewResult, pluginErrorMessage, templateText,
} from "./plugin-pages-settings";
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

function isValidHttpsUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "https:";
  } catch {
    return false;
  }
}

export function PluginsSettingsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = canAdministerWorkspace(workspace.role);

  const pluginsQuery = useQuery(pluginsQueryOptions(api, workspace.id));
  const catalogQuery = useQuery(pluginCatalogQueryOptions(api, workspace.id));
  const installTemplate = useInstallPluginTemplateMutation(api, workspace.id);
  const previewGitPlugin = usePreviewGitPluginMutation(api, workspace.id);
  const syncGitPlugin = useSyncGitPluginMutation(api, workspace.id);
  const updatePlugin = useUpdatePluginMutation(api, workspace.id);
  const deletePlugin = useDeletePluginMutation(api, workspace.id);

  const [gitInstallOpen, setGitInstallOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [syncApproval, setSyncApproval] = useState<{ plugin: Plugin; incoming: GitPluginPreview }>();
  const [syncingId, setSyncingId] = useState<string>();
  const [uninstalling, setUninstalling] = useState<Plugin>();
  const [editingPages, setEditingPages] = useState<Plugin>();
  const language = useLanguage();
  const [installingKey, setInstallingKey] = useState<string>();
  const [togglingKey, setTogglingKey] = useState<string>();
  const [actionError, setActionError] = useState<string>();

  const plugins = pluginsQuery.data?.plugins ?? [];
  const templates = catalogQuery.data?.templates ?? [];
  // Built-in templates show their localized name until an administrator renames them.
  const displayName = (plugin: Plugin) => {
    const template = templates.find(item => item.key === plugin.templateKey);
    return template && template.name === plugin.name ? templateText(template, language).name : plugin.name;
  };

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
      setActionError(pluginErrorMessage(cause));
    } finally {
      setTogglingKey(undefined);
    }
  }

  async function handleInstallTemplate(template: PluginTemplate) {
    if (!canManage || installTemplate.isPending) return;
    setActionError(undefined);
    setInstallingKey(template.key);
    try {
      // The card lists the template's pages; installing it is the confirmation.
      await installTemplate.mutateAsync({ templateKey: template.key, ...(template.ui?.pages.length ? { confirmPages: true } : {}) });
    } catch (cause) {
      setActionError(pluginErrorMessage(cause));
    } finally {
      setInstallingKey(undefined);
    }
  }

  const syncBusy = previewGitPlugin.isPending || syncGitPlugin.isPending;

  async function handleSyncGit(plugin: Plugin) {
    if (!canManage || syncBusy) return;
    setActionError(undefined);
    syncGitPlugin.reset();
    setSyncingId(plugin.id);
    try {
      const incoming = await previewGitPlugin.mutateAsync({
        pluginId: plugin.id,
        url: plugin.sourceUrl,
        ...(plugin.sourceRef ? { ref: plugin.sourceRef } : {}),
      });
      if (incoming.requiresMcpTrust || incoming.pagesChanged) {
        setSyncApproval({ plugin, incoming });
        return;
      }
      await syncGitPlugin.mutateAsync({
        id: plugin.id,
        ...(incoming.sourceCommitSha ? { expectedCommitSha: incoming.sourceCommitSha } : {}),
      });
    } catch (cause) {
      setActionError(pluginErrorMessage(cause));
    } finally {
      setSyncingId(undefined);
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
          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={() => setGitInstallOpen(true)}>
              {t("pluginsGitInstallButton")}
            </Button>
            <Button variant="secondary" onClick={() => setImportOpen(true)}>
              {t("pluginsImportButton")}
            </Button>
          </div>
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
              const isGit = plugin.sourceKind === "git";
              const isTemplate = !isGit && (plugin.sourceKind === "template" || Boolean(plugin.templateKey));
              const hookCount = countHooks(plugin.hooksJson);
              const mcpCount = countMcps(plugin.mcpJson);
              const busyEnabled = togglingKey === `${plugin.id}:enabled`;
              const busyAutoBind = togglingKey === `${plugin.id}:autoBind`;
              const busySync = syncingId === plugin.id && syncBusy;
              const shortSha = plugin.sourceCommitSha ? plugin.sourceCommitSha.slice(0, 7) : "";
              const template = templates.find(item => item.key === plugin.templateKey);
              const name = displayName(plugin);
              // Built-in templates show their localized description until an administrator changes it.
              const description = template && template.name === plugin.name && template.description === plugin.description
                ? templateText(template, language).description : plugin.description;
              return (
                <li key={plugin.id} className="grid gap-3 py-3.5 first:pt-0 last:pb-0">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="grid min-w-0 flex-1 gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <strong className="text-body font-semibold text-ink wrap-anywhere">{name}</strong>
                        {plugin.version && (
                          <Badge tone="neutral">v{plugin.version}</Badge>
                        )}
                        <Badge tone={isGit || isTemplate ? "info" : "neutral"}>
                          {t(isGit ? "pluginSourceGit" : isTemplate ? "pluginSourceTemplate" : "pluginSourceCustom")}
                        </Badge>
                        {isGit && shortSha && (
                          <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-dense text-muted">
                            {shortSha}
                          </code>
                        )}
                      </div>
                      {description && (
                        <p className="text-caption text-muted wrap-anywhere">{description}</p>
                      )}
                      <p className="text-caption tabular-nums text-muted">
                        {t("pluginTemplateCapabilities", { skills: plugin.skillCount, hooks: hookCount, mcp: mcpCount, pages: plugin.ui?.pages.length ?? 0 })}
                      </p>
                    </div>
                    <div className="flex shrink-0 flex-wrap items-center gap-4">
                      <div className="flex items-center gap-2">
                        <span className="text-caption text-muted">{t("pluginEnabledLabel")}</span>
                        <ToggleSwitch
                          label={t("pluginToggleEnabledNamed", { name })}
                          checked={plugin.enabled}
                          disabled={!canManage || busyEnabled || updatePlugin.isPending}
                          onChange={checked => { void handleToggle(plugin, { enabled: checked }); }}
                        />
                      </div>
                      <div className="flex items-center gap-2">
                        <span className="text-caption text-muted">{t("pluginAutoBindLabel")}</span>
                        <ToggleSwitch
                          label={t("pluginToggleAutoBindNamed", { name })}
                          checked={plugin.autoBind}
                          disabled={!canManage || busyAutoBind || updatePlugin.isPending}
                          onChange={checked => { void handleToggle(plugin, { autoBind: checked }); }}
                        />
                      </div>
                      {canManage && isGit && (
                        <Button
                          variant="secondary"
                          size="sm"
                          loading={busySync}
                          disabled={syncBusy}
                          onClick={() => { void handleSyncGit(plugin); }}
                        >
                          {t("pluginGitSync")}
                        </Button>
                      )}
                      {canManage && !isGit && (
                        <Button
                          variant="secondary"
                          size="sm"
                          aria-label={t("pluginPagesEditNamed", { name })}
                          onClick={() => setEditingPages(plugin)}
                        >
                          {t("pluginPagesEdit")}
                        </Button>
                      )}
                      {canManage && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={t("pluginUninstallNamed", { name })}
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
              const text = templateText(template, language);
              return (
                <li
                  key={template.key}
                  className="flex flex-col justify-between gap-3 rounded-control border border-divider bg-canvas p-4"
                >
                  <div className="grid gap-1.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <strong className="text-body font-semibold text-ink wrap-anywhere">{text.name}</strong>
                        {template.version && <Badge tone="neutral">v{template.version}</Badge>}
                      </div>
                      {isInstalled && <Badge tone="success">{t("pluginInstalledBadge")}</Badge>}
                    </div>
                    {text.description && (
                      <p className="text-caption leading-relaxed text-muted wrap-anywhere">{text.description}</p>
                    )}
                    <PagePreview pages={template.ui?.pages} />
                    <PluginHookSummary hooksJson={template.hooksJson} />
                    <p className="text-caption tabular-nums text-muted">
                      {t("pluginTemplateCapabilities", {
                        skills: template.skillCount,
                        hooks: template.hookCount,
                        mcp: template.mcpCount,
                        pages: template.ui?.pages.length ?? 0,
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

      {canManage && gitInstallOpen && (
        <GitInstallPluginDialog onClose={() => setGitInstallOpen(false)} />
      )}

      {canManage && importOpen && (
        <ImportPluginDialog onClose={() => setImportOpen(false)} />
      )}

      {canManage && editingPages && (
        <EditPagesDialog plugin={editingPages} name={displayName(editingPages)} onClose={() => setEditingPages(undefined)} />
      )}

      {canManage && syncApproval && (
        <ConfirmDialog
          title={t(syncApproval.incoming.requiresMcpTrust ? "pluginGitSyncConfirmTitle" : "pluginPageSyncTitle")}
          confirmLabel={t("pluginGitSyncConfirmAction")}
          cancelLabel={t("cancel")}
          pending={syncGitPlugin.isPending}
          error={syncGitPlugin.isError ? pluginErrorMessage(syncGitPlugin.error) : undefined}
          onClose={() => {
            syncGitPlugin.reset();
            setSyncApproval(undefined);
          }}
          onConfirm={() => {
            setSyncingId(syncApproval.plugin.id);
            void syncGitPlugin.mutateAsync({
              id: syncApproval.plugin.id,
              trustMcp: syncApproval.incoming.requiresMcpTrust,
              ...(syncApproval.incoming.pagesChanged ? { confirmPages: true } : {}),
              expectedCommitSha: syncApproval.incoming.sourceCommitSha,
            }).then(() => setSyncApproval(undefined), () => {}).finally(() => setSyncingId(undefined));
          }}
        >
          <div className="grid gap-3">
            <PagePreview pages={syncApproval.incoming.ui?.pages} />
            <PagePreview removedBy="sync" pages={syncApproval.plugin.ui?.pages.filter(old =>
              !syncApproval.incoming.ui?.pages.some(page => page.id === old.id))} />
            <PageWarnings warnings={syncApproval.incoming.pageWarnings} />
            {syncApproval.incoming.requiresMcpTrust && <p className="text-muted">
              {t("pluginGitSyncConfirmBody", {
                name: syncApproval.plugin.name,
                count: syncApproval.incoming.mcpServers.length || syncApproval.incoming.mcpCount,
              })}
            </p>}
            {syncApproval.incoming.sourceCommitSha && (
              <div className="flex flex-wrap items-center gap-2 text-caption">
                <span className="text-muted">{t("pluginGitSyncConfirmCommitLabel")}</span>
                <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-dense text-ink">
                  {syncApproval.incoming.sourceCommitSha.slice(0, 8)}
                </code>
              </div>
            )}
            {syncApproval.incoming.mcpServers.length > 0 && (
              <ul className="grid gap-1.5 text-caption">
                {syncApproval.incoming.mcpServers.map(server => (
                  <li
                    key={server.name}
                    className="flex flex-wrap items-center gap-2 rounded-control border border-warning-ink/20 bg-surface/80 px-2.5 py-1.5"
                  >
                    <strong className="font-medium text-ink">{server.name}</strong>
                    {server.transport && <Badge tone="neutral">{server.transport}</Badge>}
                    {server.commandOrUrl && (
                      <code className="font-mono text-dense text-ink wrap-anywhere">{server.commandOrUrl}</code>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </ConfirmDialog>
      )}

      {canManage && uninstalling && (
        <ConfirmDialog
          title={t("pluginConfirmUninstall")}
          confirmLabel={t("pluginUninstall")}
          cancelLabel={t("cancel")}
          pending={deletePlugin.isPending}
          error={deletePlugin.isError ? pluginErrorMessage(deletePlugin.error) : undefined}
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
          <p className="text-muted">{t("pluginUninstallWarning", { name: displayName(uninstalling) })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function ImportPluginDialog({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const createPlugin = useCreatePluginMutation(api, workspace.id);
  const previewUI = usePreviewPluginUIMutation(api, workspace.id);

  const [manifestText, setManifestText] = useState("");
  const [skillText, setSkillText] = useState("");
  const [uiText, setUiText] = useState("");
  const [uiFileName, setUiFileName] = useState<string>();
  const [uiPreview, setUiPreview] = useState<PluginUIPreview & { content: string }>();
  const [loadedFiles, setLoadedFiles] = useState<string[]>([]);
  const [hooksText, setHooksText] = useState("");
  const [mcpText, setMcpText] = useState("");
  const [autoBind, setAutoBind] = useState(false);
  const [errors, setErrors] = useState<{ manifest?: string; hooks?: string; mcp?: string; general?: string }>({});
  const [revision, setRevision] = useState(0);
  const formRef = useRef<HTMLFormElement>(null);

  async function handleFileUpload(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const fileList = input.files;
    if (!fileList || fileList.length === 0) return;
    setErrors({});
    setLoadedFiles(Array.from(fileList, file => file.name));
    for (const file of Array.from(fileList)) {
      const text = await file.text();
      const lower = file.name.toLocaleLowerCase();
      if (lower === "baton-ui.json") {
        setUiText(text);
        setUiFileName(file.name);
      } else if (lower === "plugin.json" || lower.endsWith("plugin.json")) {
        setManifestText(text);
      } else if (lower === "skill.md" || lower.endsWith(".md")) {
        setSkillText(text);
      } else if (lower === "hooks.json") {
        setHooksText(text);
      } else if (lower === ".mcp.json" || lower === "mcp.json") {
        setMcpText(text);
      }
    }
    input.value = "";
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
      // The invalid field may be scrolled out of view above the actions.
      requestAnimationFrame(() => formRef.current?.querySelector<HTMLElement>("[aria-invalid='true']")?.focus());
      return;
    }

    const version = typeof manifestObj?.version === "string" ? manifestObj.version.trim() : undefined;
    const description = typeof manifestObj?.description === "string" ? manifestObj.description.trim() : undefined;

    const hasPages = uiText.trim() !== "";
    if (hasPages && uiPreview?.content !== uiText) {
      // Pages are previewed, with the server's warnings, before the import is confirmed.
      setErrors({});
      try {
        setUiPreview({ ...await previewUI.mutateAsync({ content: uiText }), content: uiText });
      } catch (cause) {
        setUiPreview(undefined);
        setErrors({ general: pluginErrorMessage(cause) });
      }
      setRevision(value => value + 1);
      return;
    }
    const files: PluginFileInput[] = [
      { relPath: ".claude-plugin/plugin.json", content: manifestText.trim() },
    ];
    if (hasPages) files.push({ relPath: "baton-ui.json", content: uiText });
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
        ...(hasPages ? { confirmPages: true } : {}),
      });
      onClose();
    } catch (cause) {
      setErrors({ general: pluginErrorMessage(cause) });
      setRevision(value => value + 1);
    }
  }

  const currentPreview = uiPreview?.content === uiText ? uiPreview : undefined;
  return (
    <Dialog title={t("pluginsImportDialogTitle")} busy={createPlugin.isPending || previewUI.isPending} size="lg" onClose={onClose}>
      <DialogForm ref={formRef} noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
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
            {loadedFiles.length > 0 && (
              <p role="status" className="text-caption text-muted wrap-anywhere">{t("pluginImportLoadedFiles", { names: loadedFiles.join(", ") })}</p>
            )}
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
            <PagesManifestInput label={t("pluginImportPagesLabel")} value={uiText} fileName={uiFileName}
              disabled={createPlugin.isPending || previewUI.isPending}
              onChange={(next, name) => { setUiText(next); setUiFileName(name); setErrors(prev => ({ ...prev, general: undefined })); }} />
            {uiPreview && !currentPreview && <p className="text-caption text-muted">{t("pluginPagesChangedSincePreview")}</p>}
            <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
              <Checkbox
                checked={autoBind}
                disabled={createPlugin.isPending}
                onChange={event => setAutoBind(event.currentTarget.checked)}
              />
              <span>{t("pluginAutoBindLabel")}</span>
            </label>
            {(errors.general || currentPreview) && <PreviewResult revision={revision}>
              {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
              {currentPreview && <PagesPreviewSummary preview={currentPreview} />}
            </PreviewResult>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={createPlugin.isPending || previewUI.isPending}>
            {t(!uiText.trim() ? "pluginsImportSubmit" : currentPreview ? "pluginImportConfirmPages" : "pluginPagesPreviewAction")}
          </Button>
          <Button variant="ghost" disabled={createPlugin.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function GitInstallPluginDialog({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const previewGit = usePreviewGitPluginMutation(api, workspace.id);
  const installGit = useInstallGitPluginMutation(api, workspace.id);

  const [url, setUrl] = useState("");
  const [ref, setRef] = useState("");
  const [preview, setPreview] = useState<GitPluginPreview | null>(null);
  const [trustMcp, setTrustMcp] = useState(false);
  const [autoBind, setAutoBind] = useState(false);
  const [urlError, setUrlError] = useState<string>();
  const [actionError, setActionError] = useState<string>();

  const busy = previewGit.isPending || installGit.isPending;

  async function handlePreview() {
    if (busy) return;
    const trimmedUrl = url.trim();
    if (!isValidHttpsUrl(trimmedUrl)) {
      setUrlError(t("pluginsGitUrlInvalid"));
      return;
    }
    setUrlError(undefined);
    setActionError(undefined);
    setTrustMcp(false);
    try {
      const trimmedRef = ref.trim();
      const next = await previewGit.mutateAsync({
        url: trimmedUrl,
        ...(trimmedRef ? { ref: trimmedRef } : {}),
      });
      setPreview(next);
    } catch (cause) {
      setPreview(null);
      setActionError(pluginErrorMessage(cause));
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    if (!preview) {
      await handlePreview();
      return;
    }
    if (preview.requiresMcpTrust && !trustMcp) return;
    setActionError(undefined);
    try {
      const trimmedRef = ref.trim();
      await installGit.mutateAsync({
        url: url.trim(),
        ...(trimmedRef ? { ref: trimmedRef } : {}),
        trustMcp: preview.requiresMcpTrust ? trustMcp : false,
        ...(preview.ui?.pages.length ? { confirmPages: true } : {}),
        ...(preview.sourceCommitSha ? { expectedCommitSha: preview.sourceCommitSha } : {}),
        autoBind,
        enabled: true,
      });
      onClose();
    } catch (cause) {
      setActionError(pluginErrorMessage(cause));
    }
  }

  const shortSha = preview?.sourceCommitSha ? preview.sourceCommitSha.slice(0, 7) : "";
  const installBlocked = !preview || busy || (preview.requiresMcpTrust && !trustMcp);

  return (
    <Dialog title={t("pluginsGitDialogTitle")} busy={busy} size="lg" onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}

            <div className="grid gap-3">
              <p className="text-caption font-semibold text-muted">{t("pluginsGitStep1Label")}</p>
              <Field label={t("pluginsGitUrlLabel")} error={urlError}>
                {props => (
                  <Input
                    {...props}
                    autoFocus
                    required
                    type="url"
                    spellCheck={false}
                    disabled={busy}
                    placeholder={t("pluginsGitUrlPlaceholder")}
                    value={url}
                    onChange={event => {
                      setUrl(event.currentTarget.value);
                      setUrlError(undefined);
                      setActionError(undefined);
                      setPreview(null);
                      setTrustMcp(false);
                    }}
                  />
                )}
              </Field>
              <div className="flex flex-wrap items-end gap-3">
                <div className="min-w-0 flex-1">
                  <Field label={t("pluginsGitRefLabel")}>
                    {props => (
                      <Input
                        {...props}
                        spellCheck={false}
                        disabled={busy}
                        placeholder={t("pluginsGitRefPlaceholder")}
                        value={ref}
                        onChange={event => {
                          setRef(event.currentTarget.value);
                          setActionError(undefined);
                          setPreview(null);
                          setTrustMcp(false);
                        }}
                      />
                    )}
                  </Field>
                </div>
                <Button
                  variant={preview ? "secondary" : "primary"}
                  loading={previewGit.isPending}
                  disabled={installGit.isPending}
                  onClick={() => { void handlePreview(); }}
                >
                  {t("pluginsGitPreviewAction")}
                </Button>
              </div>
            </div>

            {preview && (
              <div className="grid gap-3 border-t border-divider pt-4">
                <p className="text-caption font-semibold text-muted">{t("pluginsGitStep2Label")}</p>
                <div className="grid gap-2.5 rounded-panel border border-divider bg-canvas p-4">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-body font-semibold text-ink wrap-anywhere">{preview.name}</strong>
                    {preview.version && <Badge tone="neutral">v{preview.version}</Badge>}
                    {shortSha && (
                      <code className="rounded-control border border-divider bg-surface px-1.5 py-0.5 font-mono text-dense text-muted">
                        {shortSha}
                      </code>
                    )}
                  </div>
                  {preview.description && (
                    <p className="text-caption leading-relaxed text-muted wrap-anywhere">{preview.description}</p>
                  )}
                  <p className="text-caption tabular-nums text-muted">
                    {t("pluginTemplateCapabilities", {
                      skills: preview.skillCount,
                      hooks: preview.hookCount,
                      mcp: preview.mcpCount,
                      pages: preview.ui?.pages.length ?? 0,
                    })}
                  </p>
                  <PluginHookSummary hooksJson={preview.hooksJson} />
                  <PagePreview pages={preview.ui?.pages} />
                  <PageWarnings warnings={preview.pageWarnings} />
                  <div className="grid gap-1.5 border-t border-divider pt-2.5">
                    <span className="text-caption font-medium text-ink">
                      {t("pluginsGitFilesTitle", { count: preview.files.length })}
                    </span>
                    {preview.files.length === 0 ? (
                      <p className="text-caption text-muted">{t("pluginsGitFilesEmpty")}</p>
                    ) : (
                      <ul className="grid max-h-36 gap-1 overflow-y-auto text-caption text-muted">
                        {preview.files.map(file => (
                          <li key={file.relPath} className="flex items-center justify-between gap-2">
                            <code className="truncate font-mono text-ink">{file.relPath}</code>
                            {file.sizeBytes > 0 && (
                              <span className="shrink-0 tabular-nums text-dense text-muted">{file.sizeBytes} B</span>
                            )}
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                </div>

                {preview.requiresMcpTrust && (
                  <div className="grid gap-3">
                    <Callout tone="warning" role="alert">
                      <div className="grid gap-2">
                        <p className="font-semibold">{t("pluginsGitMcpWarningTitle")}</p>
                        <p className="text-caption">{t("pluginsGitMcpWarningBody")}</p>
                        {preview.mcpServers.length > 0 && (
                          <ul className="grid gap-1.5 text-caption">
                            {preview.mcpServers.map(server => (
                              <li
                                key={server.name}
                                className="flex flex-wrap items-center gap-2 rounded-control border border-warning-ink/20 bg-surface/80 px-2.5 py-1.5"
                              >
                                <strong className="font-medium text-ink">{server.name}</strong>
                                {server.transport && <Badge tone="neutral">{server.transport}</Badge>}
                                {server.commandOrUrl && (
                                  <code className="font-mono text-dense text-ink wrap-anywhere">{server.commandOrUrl}</code>
                                )}
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>
                    </Callout>
                    <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                      <Checkbox
                        checked={trustMcp}
                        disabled={busy}
                        onChange={event => setTrustMcp(event.currentTarget.checked)}
                      />
                      <span>{t("pluginsGitMcpTrustCheckbox")}</span>
                    </label>
                  </div>
                )}

                <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                  <Checkbox
                    checked={autoBind}
                    disabled={busy}
                    onChange={event => setAutoBind(event.currentTarget.checked)}
                  />
                  <span>{t("pluginAutoBindLabel")}</span>
                </label>
              </div>
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          {preview && (
            <Button type="submit" loading={installGit.isPending} disabled={installBlocked}>
              {t("pluginsGitInstallSubmit")}
            </Button>
          )}
          <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
