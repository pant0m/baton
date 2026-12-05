"use client";

import {
  canAdministerWorkspace,
  ApiError, paths, projectsQueryOptions, refreshProjectResources, refreshWorkspaceRepositories,
  statusesQueryOptions, useUpdateWorkspaceCodeSettingsMutation, workspaceCodeSettingsQueryOptions,
  workspaceRepositoriesQueryOptions, type AddProjectResourceInput, type Status,
  type UpdateWorkspaceCodeSettingsInput, type WorkspaceRepository,
} from "@baton/core";
import {
  Badge, Button, Callout, CopyButton, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, PlusIcon,
  SegmentedControl, Select,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState, type FormEvent } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { useRuntimes } from "../shared/runtime-display";
import { statusLabel } from "../shared/status-label";
import { SavedStatus, SettingsCard, ToggleSwitch } from "./settings-controls";

const statusCategoryOrder: Record<string, number> = {
  unstarted: 0,
  started: 1,
  done: 2,
  closed: 3,
  unknown: 4,
};

function GitHubMark() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="currentColor" className="size-5 shrink-0 text-ink">
      <path
        fillRule="evenodd"
        clipRule="evenodd"
        d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2Z"
      />
    </svg>
  );
}

function repositoryRefText(repo: WorkspaceRepository): string {
  const ref = repo.ref;
  if (repo.kind === "repository" && typeof ref.url === "string" && ref.url) {
    return ref.url;
  }
  if (repo.kind === "local_directory" && typeof ref.path === "string" && ref.path) {
    return ref.path;
  }
  if (typeof ref.url === "string" && ref.url) return ref.url;
  if (typeof ref.path === "string" && ref.path) return ref.path;
  return "";
}

function repositoryMetaText(repo: WorkspaceRepository): string | undefined {
  const ref = repo.ref;
  if (repo.kind === "repository" && typeof ref.git_ref === "string" && ref.git_ref) {
    return ref.git_ref;
  }
  if (repo.kind === "local_directory" && typeof ref.machine_id === "string" && ref.machine_id) {
    return ref.machine_id;
  }
  return undefined;
}

function deriveRepoLabel(raw: string): string | undefined {
  const cleaned = raw.trim().replace(/[\\/]+$/u, "").replace(/\.git$/iu, "");
  const segment = cleaned.split(/[/:\\]/u).filter(Boolean).at(-1);
  return segment && segment.length <= 80 ? segment : undefined;
}

function isValidRepoUrl(value: string): boolean {
  return !/\s/u.test(value) && /^(https?:\/\/|ssh:\/\/|[^@:\s]+@[^@:\s]+:.+)/u.test(value);
}

function isAbsolutePath(value: string): boolean {
  return /^(?:\/|[a-z]:[\\/]|\\\\)/iu.test(value);
}

function sortStatuses(list: readonly Status[] | undefined): Status[] {
  if (!list) return [];
  return [...list].sort((a, b) => {
    const catDiff = (statusCategoryOrder[a.category] ?? 99) - (statusCategoryOrder[b.category] ?? 99);
    return catDiff !== 0 ? catDiff : a.position - b.position;
  });
}

export function CodeSettingsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canEdit = canAdministerWorkspace(workspace.role);
  const settingsQuery = useQuery(workspaceCodeSettingsQueryOptions(api, workspace.id));
  const reposQuery = useQuery(workspaceRepositoriesQueryOptions(api, workspace.id));
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const update = useUpdateWorkspaceCodeSettingsMutation(api, workspace.id);

  const [addOpen, setAddOpen] = useState(false);
  const [saved, setSaved] = useState(false);
  const [saveError, setSaveError] = useState<string>();
  const [webhookSecretDraft, setWebhookSecretDraft] = useState("");
  const [webhookSecretError, setWebhookSecretError] = useState<string>();
  const [webhookSecretSaved, setWebhookSecretSaved] = useState(false);

  const settings = settingsQuery.data;
  const repositories = reposQuery.data?.repositories;
  const orderedStatuses = useMemo(() => sortStatuses(statusesQuery.data?.statuses), [statusesQuery.data?.statuses]);
  const serverUrl = usePublicServerUrl();
  const vcsWebhookUrl = serverUrl ? `${serverUrl}/api/vcs/webhooks/${workspace.slug}` : "";

  async function saveWebhookSecret(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!canEdit || update.isPending) return;
    const trimmed = webhookSecretDraft.trim();
    if (!trimmed) {
      setWebhookSecretError(t("codeVcsWebhookSecretRequired"));
      return;
    }
    setWebhookSecretError(undefined);
    setWebhookSecretSaved(false);
    try {
      await update.mutateAsync({ vcsWebhookSecret: trimmed });
      setWebhookSecretDraft("");
      setWebhookSecretSaved(true);
    } catch (cause) {
      setWebhookSecretError(errorMessage(cause));
    }
  }

  async function patchSettings(input: UpdateWorkspaceCodeSettingsInput) {
    if (!canEdit || update.isPending) return;
    setSaved(false);
    setSaveError(undefined);
    try {
      await update.mutateAsync(input);
      setSaved(true);
    } catch (cause) {
      setSaveError(errorMessage(cause));
    }
  }

  const prSyncToggles: readonly {
    key: "prSidebarEnabled" | "autoLinkPr" | "addCoAuthoredBy";
    labelKey: MessageKey;
    desc: string;
  }[] = [
    {
      key: "prSidebarEnabled",
      labelKey: "codePrSidebarLabel",
      desc: t("codePrSidebarDesc"),
    },
    {
      key: "autoLinkPr",
      labelKey: "codeAutoLinkPrLabel",
      desc: t("codeAutoLinkPrDesc", { prefix: workspace.issuePrefix || "BAT" }),
    },
    {
      key: "addCoAuthoredBy",
      labelKey: "codeCoAuthoredByLabel",
      desc: t("codeCoAuthoredByDesc"),
    },
  ];

  const onMergedKey = settings?.onPrMergedStatusKey ?? "";
  const hasMatchingStatus = !onMergedKey || orderedStatuses.some(status => status.key === onMergedKey);

  return (
    <section className="grid gap-6">
      <header className="grid gap-1.5">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsCode")}</h1>
        <p className="text-[13.5px] text-muted">{t("codeSettingsIntro")}</p>
      </header>

      {!canEdit && <Callout tone="info">{t("codeSettingsReadOnly")}</Callout>}
      <LoadFeedback queries={[settingsQuery, reposQuery]} />

      {/* Section 1: Code Hosting */}
      <SettingsCard title={t("codeHostingTitle")}>
        <div className="grid gap-4">
          <div className="grid gap-3">
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-control border border-divider bg-canvas px-4 py-3">
              <div className="flex items-center gap-3">
                <GitHubMark />
                <span className="text-body font-medium text-ink">{t("codeGithubLoginLabel")}</span>
              </div>
              {settings && (
                <Badge tone={settings.githubOauthConfigured ? "success" : "neutral"}>
                  {t(settings.githubOauthConfigured ? "codeGithubLoginEnabled" : "codeGithubLoginDisabled")}
                </Badge>
              )}
            </div>
            <p className="text-caption text-muted">{t("codeHostingHint")}</p>
          </div>

          <div className="grid gap-3 rounded-control border border-divider bg-canvas p-4">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="grid gap-0.5">
                <h3 className="text-control font-semibold text-ink">{t("codeVcsWebhookTitle")}</h3>
                <p className="text-caption text-muted">{t("codeVcsWebhookIntro")}</p>
              </div>
              {settings && (
                <Badge tone={settings.vcsWebhookSecretConfigured ? "success" : "neutral"}>
                  {t(settings.vcsWebhookSecretConfigured ? "codeVcsWebhookSecretActive" : "codeVcsWebhookSecretUnset")}
                </Badge>
              )}
            </div>
            <div className="grid gap-1.5">
              <span className="text-caption font-medium text-muted">{t("codeVcsWebhookUrlLabel")}</span>
              <div className="flex flex-wrap items-center gap-2">
                <code className="min-w-0 flex-1 rounded-control border border-divider bg-surface px-3 py-2 font-mono text-caption text-ink wrap-anywhere select-all">
                  {vcsWebhookUrl}
                </code>
                <CopyButton
                  variant="secondary"
                  size="sm"
                  disabled={!vcsWebhookUrl}
                  value={vcsWebhookUrl}
                  copyLabel={t("codeVcsWebhookCopyUrl")}
                  copiedLabel={t("codeVcsWebhookUrlCopied")}
                  failedLabel={t("codeVcsWebhookUrlCopyFailed")}
                />
              </div>
            </div>
            {canEdit && (
              <form className="grid gap-2.5 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end" noValidate onSubmit={event => { void saveWebhookSecret(event); }}>
                <Field label={t("codeVcsWebhookSecretLabel")} error={webhookSecretError}>
                  {props => (
                    <Input
                      {...props}
                      type="password"
                      autoComplete="new-password"
                      spellCheck={false}
                      disabled={update.isPending}
                      placeholder={t("codeVcsWebhookSecretPlaceholder")}
                      value={webhookSecretDraft}
                      onChange={event => {
                        setWebhookSecretDraft(event.currentTarget.value);
                        setWebhookSecretError(undefined);
                        setWebhookSecretSaved(false);
                      }}
                    />
                  )}
                </Field>
                <Button type="submit" variant="secondary" loading={update.isPending}>
                  {t(settings?.vcsWebhookSecretConfigured ? "codeVcsWebhookSecretRotate" : "codeVcsWebhookSecretSave")}
                </Button>
              </form>
            )}
            {webhookSecretSaved && <SavedStatus visible />}
          </div>
        </div>
      </SettingsCard>

      {/* Section 2: Code Repositories */}
      <section className="overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
        <div className="flex flex-wrap items-start justify-between gap-3 border-b border-divider px-5 py-4">
          <header className="grid gap-0.5">
            <h2 className="text-heading font-semibold tracking-tight">{t("codeReposTitle")}</h2>
            <p className="text-caption text-muted">{t("codeReposIntro")}</p>
          </header>
          {canEdit && (
            <Button variant="secondary" size="sm" onClick={() => setAddOpen(true)}>
              <PlusIcon />
              {t("codeReposAdd")}
            </Button>
          )}
        </div>
        <div className="px-5 py-3">
          {repositories?.length === 0 && (
            <p className="py-4 text-center text-control text-muted">{t("codeReposEmpty")}</p>
          )}
          {!!repositories?.length && (
            <ul aria-label={t("codeReposTitle")} className="divide-y divide-divider">
              {repositories.map(repo => {
                const refText = repositoryRefText(repo);
                const meta = repositoryMetaText(repo);
                const kindLabel = repo.kind === "repository"
                  ? t("codeRepoKindGit")
                  : repo.kind === "local_directory"
                    ? t("codeRepoKindLocal")
                    : t("codeRepoKindUnknown");
                const kindTone = repo.kind === "local_directory" ? "info" : "neutral";
                return (
                  <li key={repo.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                    <div className="grid min-w-0 flex-1 gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge tone={kindTone}>{kindLabel}</Badge>
                        <span className="font-medium text-ink wrap-anywhere">{repo.label || refText}</span>
                        {meta && (
                          <code className="rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
                            {meta}
                          </code>
                        )}
                      </div>
                      {refText && (
                        <code className="font-mono text-caption text-muted wrap-anywhere">{refText}</code>
                      )}
                    </div>
                    <NavigationLink
                      variant="title"
                      href={paths.project(workspace.slug, repo.projectId)}
                      className="inline-flex max-w-full shrink-0 items-center gap-1 rounded-full! bg-surface-subtle px-2.5 py-0.5 text-caption font-medium ring-1 ring-divider transition-colors hover:bg-info-surface hover:text-info-ink! hover:ring-info-ink/30"
                    >
                      {repo.projectIcon && <span aria-hidden="true" className="shrink-0">{repo.projectIcon}</span>}
                      <span className="truncate">{repo.projectName}</span>
                    </NavigationLink>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </section>

      {/* Section 3: PR & Issue Synchronization */}
      {settings && (
        <SettingsCard
          title={t("codePrSyncTitle")}
          description={t("codePrSyncIntro")}
          footer={canEdit ? <SavedStatus visible={saved} /> : undefined}
        >
          {saveError && <Callout tone="warning" role="alert">{saveError}</Callout>}
          <div className="divide-y divide-divider">
            {prSyncToggles.map(({ key, labelKey, desc }) => (
              <div key={key} className="flex items-start justify-between gap-4 py-3.5 first:pt-0">
                <div className="grid min-w-0 gap-0.5">
                  <span className="text-body font-medium text-ink">{t(labelKey)}</span>
                  <span className="text-caption text-muted">{desc}</span>
                </div>
                <ToggleSwitch
                  label={t(labelKey)}
                  checked={settings[key]}
                  disabled={!canEdit || update.isPending}
                  onChange={checked => { void patchSettings({ [key]: checked }); }}
                />
              </div>
            ))}
            <div className="flex flex-wrap items-center justify-between gap-4 pt-3.5">
              <div className="grid min-w-0 flex-1 gap-0.5">
                <label htmlFor="code-on-pr-merged-status" className="text-body font-medium text-ink">
                  {t("codeOnPrMergedLabel")}
                </label>
                <span className="text-caption text-muted">{t("codeOnPrMergedDesc")}</span>
              </div>
              <div className="w-full sm:w-52">
                <Select
                  id="code-on-pr-merged-status"
                  aria-label={t("codeOnPrMergedLabel")}
                  value={onMergedKey}
                  disabled={!canEdit || update.isPending}
                  onChange={event => { void patchSettings({ onPrMergedStatusKey: event.currentTarget.value }); }}
                >
                  <option value="">{t("codeOnPrMergedNone")}</option>
                  {orderedStatuses.map(status => (
                    <option key={status.key} value={status.key}>{statusLabel(status)}</option>
                  ))}
                  {!hasMatchingStatus && (
                    <option value={onMergedKey}>{onMergedKey}</option>
                  )}
                </Select>
              </div>
            </div>
          </div>
        </SettingsCard>
      )}

      {canEdit && addOpen && (
        <AddWorkspaceRepositoryDialog
          projects={projectsQuery.data?.projects ?? []}
          onClose={() => setAddOpen(false)}
        />
      )}
    </section>
  );
}

function AddWorkspaceRepositoryDialog({
  projects,
  onClose,
}: {
  projects: readonly { id: string; name: string }[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();
  const runtimes = useRuntimes();

  const [projectId, setProjectId] = useState(projects[0]?.id ?? "");
  const [kind, setKind] = useState<"repository" | "local_directory">("repository");
  const [label, setLabel] = useState("");
  const [urlOrPath, setUrlOrPath] = useState("");
  const [machineIdDraft, setMachineIdDraft] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [errors, setErrors] = useState<{ project?: string; target?: string; label?: string; general?: string }>({});

  const machines = useMemo(() => {
    const byMachine = new Map<string, { machineId: string; machineName: string; online: boolean }>();
    for (const runtime of runtimes.data?.runtimes ?? []) {
      const existing = byMachine.get(runtime.machineId);
      if (!existing || (runtime.online && !existing.online)) {
        byMachine.set(runtime.machineId, {
          machineId: runtime.machineId,
          machineName: runtime.machineName || runtime.machineId,
          online: runtime.online,
        });
      }
    }
    return [...byMachine.values()].sort((a, b) => Number(b.online) - Number(a.online));
  }, [runtimes.data?.runtimes]);

  const resolvedProjectId = projectId || projects[0]?.id || "";
  const resolvedMachineId = machineIdDraft || machines[0]?.machineId || "local";

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting) return;
    const trimmedTarget = urlOrPath.trim();
    const nextErrors: typeof errors = {};
    if (!resolvedProjectId) nextErrors.project = t("codeRepoProjectRequired");
    if (kind === "repository") {
      if (!trimmedTarget || !isValidRepoUrl(trimmedTarget)) {
        nextErrors.target = t("projectRepositoryUrlInvalid");
      }
    } else if (!trimmedTarget || !isAbsolutePath(trimmedTarget)) {
      nextErrors.target = t("codeRepoPathRequired");
    }
    if (nextErrors.project || nextErrors.target) {
      setErrors(nextErrors);
      return;
    }

    setErrors({});
    setSubmitting(true);
    try {
      const resolvedLabel = label.trim() || deriveRepoLabel(trimmedTarget);
      const input: AddProjectResourceInput = kind === "repository"
        ? { kind: "repository", label: resolvedLabel, ref: { url: trimmedTarget } }
        : { kind: "local_directory", label: resolvedLabel, ref: { machineId: resolvedMachineId, path: trimmedTarget } };
      await api.addProjectResource(resolvedProjectId, input);
      await Promise.all([
        refreshWorkspaceRepositories(queryClient, workspace.id),
        refreshProjectResources(queryClient, workspace.id, resolvedProjectId),
      ]);
      onClose();
    } catch (cause) {
      const field = validationField(cause);
      const duplicate = cause instanceof ApiError && cause.code === "duplicate_resource";
      if (duplicate || field === "url" || field === "path" || field === "ref.url" || field === "ref.path") {
        setErrors({ target: errorMessage(cause) });
      } else if (field === "label") {
        setErrors({ label: errorMessage(cause) });
      } else {
        setErrors({ general: errorMessage(cause) });
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog title={t("codeReposAdd")} busy={submitting} onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {projects.length === 0 ? (
              <Callout tone="info">{t("codeRepoNoProjects")}</Callout>
            ) : (
              <>
                {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
                <Field label={t("codeRepoProjectLabel")} error={errors.project}>
                  {props => (
                    <Select
                      {...props}
                      disabled={submitting}
                      value={resolvedProjectId}
                      onChange={event => {
                        setProjectId(event.currentTarget.value);
                        setErrors(prev => ({ ...prev, project: undefined, general: undefined }));
                      }}
                    >
                      {projects.map(project => (
                        <option key={project.id} value={project.id}>{project.name}</option>
                      ))}
                    </Select>
                  )}
                </Field>
                <div className="grid gap-1.5">
                  <span className="text-control font-medium text-ink">{t("codeRepoKindLabel")}</span>
                  <SegmentedControl
                    label={t("codeRepoKindLabel")}
                    size="sm"
                    value={kind}
                    onChange={next => {
                      setKind(next);
                      setErrors({});
                    }}
                    options={[
                      { value: "repository", label: t("codeRepoKindGitFull") },
                      { value: "local_directory", label: t("projectLocalDirectory") },
                    ]}
                  />
                </div>
                {kind === "local_directory" && machines.length > 0 && (
                  <Field label={t("projectMachine")}>
                    {props => (
                      <Select
                        {...props}
                        disabled={submitting}
                        value={resolvedMachineId}
                        onChange={event => setMachineIdDraft(event.currentTarget.value)}
                      >
                        {machines.map(machine => (
                          <option key={machine.machineId} value={machine.machineId}>
                            {machine.machineName}
                          </option>
                        ))}
                      </Select>
                    )}
                  </Field>
                )}
                <Field
                  label={t(kind === "repository" ? "projectRepositoryUrl" : "projectDirectoryPath")}
                  error={errors.target}
                >
                  {props => (
                    <Input
                      {...props}
                      autoFocus
                      required
                      spellCheck={false}
                      disabled={submitting}
                      placeholder={t(kind === "repository" ? "projectInitialResourceUrlPlaceholder" : "projectInitialResourcePathPlaceholder")}
                      value={urlOrPath}
                      onChange={event => {
                        setUrlOrPath(event.currentTarget.value);
                        setErrors(prev => ({ ...prev, target: undefined, general: undefined }));
                      }}
                    />
                  )}
                </Field>
                <Field label={t("projectResourceLabel")} error={errors.label}>
                  {props => (
                    <Input
                      {...props}
                      disabled={submitting}
                      value={label}
                      onChange={event => {
                        setLabel(event.currentTarget.value);
                        setErrors(prev => ({ ...prev, label: undefined, general: undefined }));
                      }}
                    />
                  )}
                </Field>
              </>
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          {projects.length > 0 && (
            <Button type="submit" loading={submitting}>{t("projectAdd")}</Button>
          )}
          <Button variant="ghost" disabled={submitting} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
