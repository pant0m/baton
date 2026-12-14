import {
  ApiError, projectResourcesQueryOptions, useAddProjectResourceMutation, useRemoveProjectResourceMutation,
  useUpdateProjectResourceMutation, type LocalDirectoryMode, type ProjectResource, type UpdateProjectResourceInput,
  type VerificationPolicy, type VerificationPolicyInput,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, ConfirmDialog, Dialog, DialogBody, DialogFooter, DialogForm, EmptyState, Field, Input, PlusIcon, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { errorMessage, validationField } from "../shared/error-message";
import { t, type MessageKey } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { useRuntimes } from "../shared/runtime-display";
import type { SettingsError } from "../settings/settings-controls";
import { LoadFeedback } from "../shared/load-feedback";
import { LocalDirPickerDialog } from "./local-dir-picker-dialog";

type Repository = Extract<ProjectResource, { kind: "repository" }>;
type LocalDirectory = Extract<ProjectResource, { kind: "local_directory" }>;
type ResourceDialog =
  | { type: "add" | "add-directory" }
  | { type: "edit"; resource: Repository }
  | { type: "edit-directory"; resource: LocalDirectory }
  | { type: "remove"; resource: Repository | LocalDirectory };

type EditableDirectoryMode = "in_place" | "worktree" | "docker_worktree";
const isWorktreeMode = (mode: LocalDirectoryMode) => mode === "worktree" || mode === "docker_worktree";

const modes = {
  in_place: "projectInPlace",
  worktree: "projectWorktree",
  docker_worktree: "projectDockerWorktree",
  unknown: "projectUnknownMode",
} as const satisfies Record<LocalDirectoryMode, MessageKey>;

export function ResourcesPanel({ projectId, deleting = false }: { projectId: string; deleting?: boolean }) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const query = useQuery({ ...projectResourcesQueryOptions(api, workspaceId, projectId), enabled: !deleting });
  const runtimes = useRuntimes();
  const [dialog, setDialog] = useState<ResourceDialog>();
  const heading = useId();
  const close = () => setDialog(undefined);
  const resources = query.data && [...query.data.resources].sort((a, b) => a.position - b.position);

  const machineNames = new Map(runtimes.data?.runtimes.filter(runtime => runtime.machineName)
    .map(runtime => [runtime.machineId, runtime.machineName]));
  const latestMachineRuntimes = new Map<string, (NonNullable<typeof runtimes.data>["runtimes"])[number]>();
  for (const runtime of runtimes.data?.runtimes ?? []) {
    const prev = latestMachineRuntimes.get(runtime.machineId);
    if (!prev || runtime.generation > prev.generation ||
      (runtime.generation === prev.generation && runtime.updatedAt > prev.updatedAt)) {
      latestMachineRuntimes.set(runtime.machineId, runtime);
    }
  }
  const updateMode = useUpdateProjectResourceMutation(api, workspaceId);
  const [modeError, setModeError] = useState<{ id: string; message: string }>();

  async function changeDirectoryMode(resource: LocalDirectory, nextMode: EditableDirectoryMode) {
    if (resource.ref.mode === nextMode || updateMode.isPending) return;
    setModeError(undefined);
    try {
      await updateMode.mutateAsync({ projectId, resourceId: resource.id, input: { ref: { mode: nextMode } } });
    } catch (cause) {
      setModeError({ id: resource.id, message: errorMessage(cause) });
    }
  }

  return (
    <section aria-labelledby={heading} className="grid gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={heading} className="text-heading font-semibold">{t("projectResources")}</h2>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" size="sm" onClick={() => setDialog({ type: "add" })}>{t("projectAddRepository")}</Button>
          <Button variant="secondary" size="sm" onClick={() => setDialog({ type: "add-directory" })}>{t("projectAddLocalDirectory")}</Button>
        </div>
      </div>
      <LoadFeedback queries={[query]} />
      {query.data?.truncated && <p className="text-caption text-muted">{t("projectResourcesTruncated")}</p>}
      {resources?.length === 0 && <EmptyState title={t("projectResourcesEmpty")} className="py-6" />}
      {!!resources?.length && (
        <ul className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {resources.map(resource => (
            <li key={resource.id} className="grid gap-1 px-4 py-3 text-[13.5px] transition-colors wrap-anywhere hover:bg-surface-subtle/50">
              {resource.kind === "repository" ? (
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <dl className="grid min-w-0 gap-1">
                    <div>
                      <dt className="flex flex-wrap items-center gap-1.5">
                        <Badge tone="neutral">{t("projectRepository")}</Badge>
                        {resource.ref.autoPr && <Badge tone="success">{t("projectBatonShipBadge")}</Badge>}
                        {!!resource.verificationPolicy?.checks.length && (
                          <Badge tone="info">
                            {t("projectVerificationChecksBadge", { count: resource.verificationPolicy.checks.length })}
                          </Badge>
                        )}
                      </dt>
                      <dd className="font-medium wrap-anywhere">{resource.label || resource.ref.url}</dd>
                    </div>
                    {resource.label && <div>
                      <dt className="sr-only">{t("projectRepositoryUrl")}</dt>
                      <dd className="wrap-anywhere">{resource.ref.url}</dd>
                    </div>}
                    {resource.ref.gitRef && <div className="flex flex-wrap gap-x-2 text-caption">
                      <dt className="text-muted">{t("projectGitRef")}</dt><dd className="min-w-0 font-mono wrap-anywhere">{resource.ref.gitRef}</dd>
                    </div>}
                    {resource.ref.baseBranch && <div className="flex flex-wrap gap-x-2 text-caption">
                      <dt className="text-muted">{t("projectBaseBranch")}</dt><dd className="min-w-0 font-mono wrap-anywhere">{resource.ref.baseBranch}</dd>
                    </div>}
                  </dl>
                  <div className="flex flex-wrap items-center gap-1">
                    <Button variant="secondary" size="sm" aria-label={t("projectEditResource", { name: resource.label || resource.ref.url })}
                      onClick={() => setDialog({ type: "edit", resource })}>
                      {t("edit")}
                    </Button>
                    <Button variant="ghost" size="sm" className="ms-auto text-danger-ink! hover:bg-danger-surface!"
                      aria-label={t("projectRemoveResource", { name: resource.label || resource.ref.url })}
                      onClick={() => setDialog({ type: "remove", resource })}>
                      {t("remove")}
                    </Button>
                  </div>
                </div>
              ) : resource.kind === "local_directory" ? (
                <div className="grid gap-2">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="grid min-w-0 gap-1">
                      <p className="flex flex-wrap items-center gap-1.5">
                        <Badge tone="info">{t("projectLocalDirectory")}</Badge>
                        {isWorktreeMode(resource.ref.mode) && resource.ref.autoPr && (
                          <Badge tone="success">{t("projectBatonShipBadge")}</Badge>
                        )}
                        {!!resource.verificationPolicy?.checks.length && (
                          <Badge tone="info">
                            {t("projectVerificationChecksBadge", { count: resource.verificationPolicy.checks.length })}
                          </Badge>
                        )}
                      </p>
                      {resource.label && <p className="font-medium wrap-anywhere">{resource.label}</p>}
                      <dl className="grid gap-1">
                        <div className="flex flex-wrap gap-x-2"><dt className="text-muted">{t("projectMachine")}</dt><dd className="min-w-0 wrap-anywhere">{machineNames.get(resource.ref.machineId) ?? resource.ref.machineId}</dd></div>
                        <div className="flex flex-wrap gap-x-2"><dt className="text-muted">{t("projectDirectoryPath")}</dt><dd className="min-w-0 font-mono wrap-anywhere">{resource.ref.path}</dd></div>
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                          <dt className="text-muted">{t("projectDirectoryMode")}</dt>
                          <dd>
                            {resource.ref.mode === "unknown" ? t(modes[resource.ref.mode]) : (
                              <Select aria-label={`${t("projectDirectoryMode")} ${resource.label || resource.ref.path}`}
                                className="w-auto! py-1 text-caption"
                                value={resource.ref.mode}
                                disabled={updateMode.isPending}
                                onChange={event => {
                                  const next = event.target.value;
                                  if (next === "in_place" || next === "worktree" || next === "docker_worktree") {
                                    void changeDirectoryMode(resource, next);
                                  }
                                }}>
                                <option value="in_place">{t("projectInPlace")}</option>
                                <option value="worktree" disabled={!latestMachineRuntimes.get(resource.ref.machineId)?.capabilities.localWorktree && resource.ref.mode !== "worktree"}>
                                  {t("projectWorktree")}
                                </option>
                                <option value="docker_worktree">{t("projectDockerWorktree")}</option>
                              </Select>
                            )}
                          </dd>
                        </div>
                        {resource.ref.mode === "docker_worktree" &&
                          latestMachineRuntimes.has(resource.ref.machineId) &&
                          !latestMachineRuntimes.get(resource.ref.machineId)?.capabilities.dockerSandbox && (
                          <p className="text-caption text-warning-ink">{t("projectDockerSandboxUnsupportedHint")}</p>
                        )}
                        {resource.ref.mode === "docker_worktree" && resource.ref.dockerImage && (
                          <div className="flex flex-wrap gap-x-2 text-caption">
                            <dt className="text-muted">{t("projectDockerImage")}</dt>
                            <dd className="min-w-0 font-mono wrap-anywhere">{resource.ref.dockerImage}</dd>
                          </div>
                        )}
                        {isWorktreeMode(resource.ref.mode) && resource.ref.baseBranch && (
                          <div className="flex flex-wrap gap-x-2 text-caption">
                            <dt className="text-muted">{t("projectBaseBranch")}</dt>
                            <dd className="min-w-0 font-mono wrap-anywhere">{resource.ref.baseBranch}</dd>
                          </div>
                        )}
                      </dl>
                    </div>
                    {resource.ref.mode !== "unknown" && (
                      <div className="flex flex-wrap gap-1">
                        <Button variant="secondary" size="sm"
                          aria-label={t("projectEditResource", { name: resource.label || resource.ref.path })}
                          onClick={() => setDialog({ type: "edit-directory", resource })}>
                          {t("edit")}
                        </Button>
                        <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!"
                          aria-label={t("projectRemoveResource", { name: resource.label || resource.ref.path })}
                          onClick={() => setDialog({ type: "remove", resource })}>
                          {t("remove")}
                        </Button>
                      </div>
                    )}
                  </div>
                  {modeError?.id === resource.id && <Callout tone="warning" role="alert">{modeError.message}</Callout>}
                </div>
              ) : resource.label || t("projectUnknownResource")}
            </li>
          ))}
        </ul>
      )}
      {runtimes.data && !runtimes.data.runtimes.some(runtime => runtime.online) &&
        <p className="text-caption text-muted">{t("projectLocalDirectoryHint")}</p>}
      {dialog?.type === "remove" ? <RemoveRepository projectId={projectId} resource={dialog.resource} onClose={close} /> :
        dialog?.type === "add-directory" ? <LocalDirPickerDialog key={`${workspaceId}:${projectId}`} projectId={projectId} onClose={close} /> :
        dialog?.type === "edit-directory" ? <LocalDirectoryEditForm projectId={projectId} resource={dialog.resource}
          supportsWorktree={Boolean(latestMachineRuntimes.get(dialog.resource.ref.machineId)?.capabilities.localWorktree)}
          supportsDockerSandbox={Boolean(latestMachineRuntimes.get(dialog.resource.ref.machineId)?.capabilities.dockerSandbox)}
          onClose={close} /> :
        dialog && <RepositoryForm projectId={projectId} resource={dialog.type === "edit" ? dialog.resource : undefined} onClose={close} />}
    </section>
  );
}

function BatonShipFields({ autoPr, baseBranch, disabled, baseBranchError, onChange }: {
  autoPr: boolean;
  baseBranch: string;
  disabled: boolean;
  baseBranchError?: string;
  onChange: (patch: { autoPr?: boolean; baseBranch?: string }) => void;
}) {
  return (
    <div className="grid gap-3 border-t border-divider pt-3">
      <label className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-3">
        <span className="mt-0.5 flex">
          <Checkbox checked={autoPr} disabled={disabled}
            onChange={event => onChange({ autoPr: event.target.checked })} />
        </span>
        <span className="grid gap-0.5">
          <span className="font-medium text-ink">{t("projectBatonShip")}</span>
          <span className="text-caption text-muted">{t("projectBatonShipHint")}</span>
        </span>
      </label>
      <Field label={t("projectBaseBranch")} error={baseBranchError}>
        {control => <Input {...control} disabled={disabled} placeholder={t("projectBaseBranchPlaceholder")}
          value={baseBranch} onChange={event => onChange({ baseBranch: event.target.value })} />}
      </Field>
    </div>
  );
}

type VerificationCheckDraft = {
  key: string;
  name: string;
  command: string;
  timeoutSeconds: string;
};

type VerificationPolicyDraft = {
  checks: VerificationCheckDraft[];
  maxRepairAttempts: string;
  blockOnFailure: boolean;
};

function initialVerificationDraft(policy?: VerificationPolicy): VerificationPolicyDraft {
  return {
    checks: (policy?.checks ?? []).map((check, index) => ({
      key: `init-${index}`,
      name: check.name,
      command: check.command,
      timeoutSeconds: check.timeoutSeconds > 0 ? String(check.timeoutSeconds) : "",
    })),
    maxRepairAttempts: policy && policy.maxRepairAttempts > 0 ? String(policy.maxRepairAttempts) : "0",
    blockOnFailure: policy?.blockOnFailure ?? false,
  };
}

function normalizeVerificationPolicy(draft: VerificationPolicyDraft): VerificationPolicyInput | null {
  if (draft.checks.length === 0) return null;
  const parsedRepair = Number.parseInt(draft.maxRepairAttempts, 10);
  return {
    checks: draft.checks.map(check => {
      const parsedTimeout = Number.parseInt(check.timeoutSeconds, 10);
      return {
        name: check.name.trim(),
        command: check.command.trim(),
        ...(Number.isFinite(parsedTimeout) && parsedTimeout > 0 ? { timeoutSeconds: parsedTimeout } : {}),
      };
    }),
    maxRepairAttempts: Number.isFinite(parsedRepair) && parsedRepair >= 0 ? parsedRepair : 0,
    blockOnFailure: draft.blockOnFailure,
  };
}

function sameVerificationPolicy(existing: VerificationPolicy | undefined, next: VerificationPolicyInput | null): boolean {
  const existingNormalized = existing && existing.checks.length > 0 ? {
    checks: existing.checks.map(check => ({
      name: check.name,
      command: check.command,
      ...(check.timeoutSeconds > 0 ? { timeoutSeconds: check.timeoutSeconds } : {}),
    })),
    maxRepairAttempts: existing.maxRepairAttempts,
    blockOnFailure: existing.blockOnFailure,
  } : null;
  return JSON.stringify(existingNormalized) === JSON.stringify(next);
}

function hasIncompleteVerificationChecks(draft: VerificationPolicyDraft): boolean {
  return draft.checks.some(check => !check.name.trim() || !check.command.trim());
}

function VerificationPolicyEditor({ draft, disabled, error, onChange }: {
  draft: VerificationPolicyDraft;
  disabled: boolean;
  error?: string;
  onChange: (next: VerificationPolicyDraft) => void;
}) {
  const [nextKey, setNextKey] = useState(1);

  function addCheck() {
    onChange({
      ...draft,
      checks: [
        ...draft.checks,
        { key: `new-${nextKey}`, name: "", command: "", timeoutSeconds: "120" },
      ],
    });
    setNextKey(value => value + 1);
  }

  function updateCheck(index: number, patch: Partial<VerificationCheckDraft>) {
    onChange({
      ...draft,
      checks: draft.checks.map((item, i) => (i === index ? { ...item, ...patch } : item)),
    });
  }

  function removeCheck(index: number) {
    onChange({
      ...draft,
      checks: draft.checks.filter((_, i) => i !== index),
    });
  }

  return (
    <details
      open={draft.checks.length > 0 || Boolean(error)}
      className="rounded-control border border-divider bg-canvas/60 p-3"
    >
      <summary className="flex cursor-pointer list-none items-center justify-between gap-2 text-control font-medium text-ink">
        <span>{t("projectVerificationHeading")}</span>
        {draft.checks.length > 0 && (
          <Badge tone="info">{t("projectVerificationChecksBadge", { count: draft.checks.length })}</Badge>
        )}
      </summary>
      <div className="mt-3 grid gap-3">
        <p className="text-caption text-muted">{t("projectVerificationHint")}</p>
        {draft.checks.length > 0 && (
          <ul className="grid gap-2.5">
            {draft.checks.map((check, index) => (
              <li key={check.key} className="grid gap-2 rounded-control border border-divider bg-surface p-2.5">
                <div className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_6.5rem]">
                  <Field label={t("projectVerificationCheckName")}>
                    {control => (
                      <Input
                        {...control}
                        disabled={disabled}
                        placeholder={t("projectVerificationCheckNamePlaceholder")}
                        value={check.name}
                        onChange={event => updateCheck(index, { name: event.target.value })}
                      />
                    )}
                  </Field>
                  <Field label={t("projectVerificationTimeout")}>
                    {control => (
                      <Input
                        {...control}
                        type="number"
                        min={0}
                        disabled={disabled}
                        value={check.timeoutSeconds}
                        onChange={event => updateCheck(index, { timeoutSeconds: event.target.value })}
                      />
                    )}
                  </Field>
                </div>
                <Field label={t("projectVerificationCheckCommand")}>
                  {control => (
                    <Input
                      {...control}
                      disabled={disabled}
                      spellCheck={false}
                      placeholder={t("projectVerificationCheckCommandPlaceholder")}
                      value={check.command}
                      onChange={event => updateCheck(index, { command: event.target.value })}
                    />
                  )}
                </Field>
                <div className="flex justify-end">
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={disabled}
                    className="text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => removeCheck(index)}
                  >
                    {t("projectVerificationRemoveCheck")}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Button variant="secondary" size="sm" disabled={disabled} onClick={addCheck}>
            <PlusIcon />
            <span>{t("projectVerificationAddCheck")}</span>
          </Button>
        </div>
        {draft.checks.length > 0 && (
          <div className="grid gap-3 border-t border-divider pt-3 sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)] sm:items-end">
            <Field label={t("projectVerificationMaxRepair")}>
              {control => (
                <Input
                  {...control}
                  type="number"
                  min={0}
                  max={10}
                  disabled={disabled}
                  value={draft.maxRepairAttempts}
                  onChange={event => onChange({ ...draft, maxRepairAttempts: event.target.value })}
                />
              )}
            </Field>
            <label className="flex min-h-9 cursor-pointer items-center gap-2 text-caption text-ink">
              <Checkbox
                checked={draft.blockOnFailure}
                disabled={disabled}
                onChange={event => onChange({ ...draft, blockOnFailure: event.target.checked })}
              />
              <span>{t("projectVerificationBlockOnFailure")}</span>
            </label>
          </div>
        )}
        {error && <p role="alert" className="text-caption text-error">{error}</p>}
      </div>
    </details>
  );
}

function RepositoryForm({ projectId, resource, onClose }: { projectId: string; resource?: Repository; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const add = useAddProjectResourceMutation(api, id);
  const update = useUpdateProjectResourceMutation(api, id);
  const pending = add.isPending || update.isPending;
  const [url, setUrl] = useState(resource?.ref.url ?? "");
  const [gitRef, setGitRef] = useState(resource?.ref.gitRef ?? "");
  const [label, setLabel] = useState(resource?.label ?? "");
  const [autoPr, setAutoPr] = useState(resource?.ref.autoPr ?? false);
  const [baseBranch, setBaseBranch] = useState(resource?.ref.baseBranch ?? "");
  const [verification, setVerification] = useState<VerificationPolicyDraft>(() =>
    initialVerificationDraft(resource?.verificationPolicy));
  const [error, setError] = useState<SettingsError>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    setError(undefined);
    if (!resource && (/\s/u.test(url) || !/^(https?:\/\/|ssh:\/\/|[^@:\s]+@[^@:\s]+:.+)/u.test(url))) {
      setError({ field: "url", message: t("projectRepositoryUrlInvalid") });
      return;
    }
    if (hasIncompleteVerificationChecks(verification)) {
      setError({ field: "verification_policy", message: t("projectVerificationCheckIncomplete") });
      return;
    }
    const nextPolicy = normalizeVerificationPolicy(verification);
    const trimmedBaseBranch = baseBranch.trim();
    try {
      if (resource) {
        const input: UpdateProjectResourceInput = {};
        if (label.trim() !== resource.label) input.label = label.trim();
        const refPatch: { gitRef?: string; autoPr?: boolean; baseBranch?: string } = {};
        if (gitRef !== (resource.ref.gitRef ?? "")) refPatch.gitRef = gitRef;
        if (autoPr !== resource.ref.autoPr) refPatch.autoPr = autoPr;
        if (trimmedBaseBranch !== (resource.ref.baseBranch ?? "")) refPatch.baseBranch = trimmedBaseBranch;
        if (Object.keys(refPatch).length > 0) input.ref = refPatch;
        if (!sameVerificationPolicy(resource.verificationPolicy, nextPolicy)) {
          input.verificationPolicy = nextPolicy;
        }
        if (Object.keys(input).length) await update.mutateAsync({ projectId, resourceId: resource.id, input });
      } else {
        await add.mutateAsync({ projectId, input: {
          kind: "repository",
          label: label.trim() || undefined,
          ...(nextPolicy ? { verificationPolicy: nextPolicy } : {}),
          ref: {
            url,
            gitRef: gitRef || undefined,
            ...(autoPr && { autoPr: true }),
            ...(trimmedBaseBranch && { baseBranch: trimmedBaseBranch }),
          },
        } });
      }
      onClose();
    } catch (cause) {
      const field = validationField(cause);
      const duplicate = cause instanceof ApiError && cause.code === "duplicate_resource" && !resource;
      setError({ field: duplicate ? "url" : field, message: errorMessage(cause) });
    }
  }

  const fieldError = (key: string) => error?.field === key || error?.field === `ref.${key}` ? error.message : undefined;
  const general = error && !fieldError("label") && !fieldError("git_ref") && !fieldError("base_branch") &&
    !fieldError("verification_policy") && (resource || !fieldError("url"));
  return (
    <Dialog title={t(resource ? "projectEditRepository" : "projectAddRepository")} busy={pending} onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid gap-4">
            {resource ? <p className="text-muted wrap-anywhere">{resource.ref.url}</p> : (
              <Field label={t("projectRepositoryUrl")} error={fieldError("url")}>
                {control => <Input {...control} required autoFocus disabled={pending} value={url}
                  onChange={event => { setUrl(event.target.value); setError(undefined); }} />}
              </Field>
            )}
            <Field label={t("projectGitRef")} error={fieldError("git_ref")}>
              {control => <Input {...control} disabled={pending} value={gitRef}
                onChange={event => { setGitRef(event.target.value); setError(undefined); }} />}
            </Field>
            <Field label={t("projectResourceLabel")} error={fieldError("label")}>
              {control => <Input {...control} disabled={pending} value={label}
                onChange={event => { setLabel(event.target.value); setError(undefined); }} />}
            </Field>
            <BatonShipFields
              autoPr={autoPr}
              baseBranch={baseBranch}
              disabled={pending}
              baseBranchError={fieldError("base_branch")}
              onChange={patch => {
                if (patch.autoPr !== undefined) setAutoPr(patch.autoPr);
                if (patch.baseBranch !== undefined) setBaseBranch(patch.baseBranch);
                setError(undefined);
              }}
            />
            <VerificationPolicyEditor
              draft={verification}
              disabled={pending}
              error={fieldError("verification_policy")}
              onChange={next => {
                setVerification(next);
                setError(undefined);
              }}
            />
          </div>
        </DialogBody>
        {general && <Callout tone="warning" role="alert">{error.message}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={pending}>{t(resource ? "save" : "projectAdd")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function LocalDirectoryEditForm({ projectId, resource, supportsWorktree, supportsDockerSandbox, onClose }: {
  projectId: string;
  resource: LocalDirectory;
  supportsWorktree: boolean;
  supportsDockerSandbox: boolean;
  onClose: () => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const update = useUpdateProjectResourceMutation(api, id);
  const pending = update.isPending;
  const initialMode: EditableDirectoryMode = resource.ref.mode === "worktree" || resource.ref.mode === "docker_worktree"
    ? resource.ref.mode
    : "in_place";
  const [label, setLabel] = useState(resource.label);
  const [mode, setMode] = useState<EditableDirectoryMode>(initialMode);
  const [dockerImage, setDockerImage] = useState(resource.ref.dockerImage ?? "");
  const [autoPr, setAutoPr] = useState(resource.ref.autoPr);
  const [baseBranch, setBaseBranch] = useState(resource.ref.baseBranch ?? "");
  const [verification, setVerification] = useState<VerificationPolicyDraft>(() =>
    initialVerificationDraft(resource.verificationPolicy));
  const [error, setError] = useState<SettingsError>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    setError(undefined);
    if (hasIncompleteVerificationChecks(verification)) {
      setError({ field: "verification_policy", message: t("projectVerificationCheckIncomplete") });
      return;
    }
    const nextPolicy = normalizeVerificationPolicy(verification);
    const trimmedBaseBranch = baseBranch.trim();
    const trimmedDockerImage = dockerImage.trim();
    const input: UpdateProjectResourceInput = {};
    if (label.trim() !== resource.label) input.label = label.trim();
    const refPatch: { mode?: EditableDirectoryMode; dockerImage?: string; autoPr?: boolean; baseBranch?: string } = {};
    if (mode !== initialMode) refPatch.mode = mode;
    if (mode === "docker_worktree") {
      if (trimmedDockerImage !== (resource.ref.dockerImage ?? "")) refPatch.dockerImage = trimmedDockerImage;
    } else if (initialMode === "docker_worktree" && resource.ref.dockerImage) {
      refPatch.dockerImage = "";
    }
    if (isWorktreeMode(mode)) {
      if (autoPr !== resource.ref.autoPr) refPatch.autoPr = autoPr;
      if (trimmedBaseBranch !== (resource.ref.baseBranch ?? "")) refPatch.baseBranch = trimmedBaseBranch;
    } else if (isWorktreeMode(initialMode)) {
      if (resource.ref.autoPr) refPatch.autoPr = false;
      if (resource.ref.baseBranch) refPatch.baseBranch = "";
    }
    if (Object.keys(refPatch).length > 0) input.ref = refPatch;
    if (!sameVerificationPolicy(resource.verificationPolicy, nextPolicy)) {
      input.verificationPolicy = nextPolicy;
    }
    try {
      if (Object.keys(input).length > 0) await update.mutateAsync({ projectId, resourceId: resource.id, input });
      onClose();
    } catch (cause) {
      setError({ field: validationField(cause), message: errorMessage(cause) });
    }
  }

  const fieldError = (key: string) => error?.field === key || error?.field === `ref.${key}` ? error.message : undefined;
  const general = error && !fieldError("label") && !fieldError("base_branch") && !fieldError("docker_image") &&
    !fieldError("verification_policy");
  return (
    <Dialog title={t("projectEditLocalDirectory")} busy={pending} onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid gap-4">
            <p className="font-mono text-caption text-muted wrap-anywhere">{resource.ref.path}</p>
            <Field label={t("projectResourceLabel")} error={fieldError("label")}>
              {control => <Input {...control} disabled={pending} value={label}
                onChange={event => { setLabel(event.target.value); setError(undefined); }} />}
            </Field>
            <Field label={t("projectDirectoryMode")}>
              {control => (
                <Select {...control} disabled={pending} value={mode}
                  onChange={event => {
                    const next = event.target.value;
                    if (next === "in_place" || next === "worktree" || next === "docker_worktree") {
                      setMode(next);
                      setError(undefined);
                    }
                  }}>
                  <option value="in_place">{t("projectInPlace")}</option>
                  <option value="worktree" disabled={!supportsWorktree && initialMode !== "worktree"}>
                    {t("projectWorktree")}
                  </option>
                  <option value="docker_worktree">{t("projectDockerWorktree")}</option>
                </Select>
              )}
            </Field>
            {mode === "docker_worktree" && !supportsDockerSandbox && (
              <p className="text-caption text-warning-ink">{t("projectDockerSandboxUnsupportedHint")}</p>
            )}
            {mode === "docker_worktree" && (
              <Field label={t("projectDockerImage")} hint={t("projectDockerImageHint")} error={fieldError("docker_image")}>
                {control => <Input {...control} disabled={pending} placeholder="ubuntu:24.04" spellCheck={false}
                  value={dockerImage} onChange={event => { setDockerImage(event.target.value); setError(undefined); }} />}
              </Field>
            )}
            {isWorktreeMode(mode) && (
              <BatonShipFields
                autoPr={autoPr}
                baseBranch={baseBranch}
                disabled={pending}
                baseBranchError={fieldError("base_branch")}
                onChange={patch => {
                  if (patch.autoPr !== undefined) setAutoPr(patch.autoPr);
                  if (patch.baseBranch !== undefined) setBaseBranch(patch.baseBranch);
                  setError(undefined);
                }}
              />
            )}
            <VerificationPolicyEditor
              draft={verification}
              disabled={pending}
              error={fieldError("verification_policy")}
              onChange={next => {
                setVerification(next);
                setError(undefined);
              }}
            />
          </div>
        </DialogBody>
        {general && <Callout tone="warning" role="alert">{error.message}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={pending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function RemoveRepository({ projectId, resource, onClose }: { projectId: string; resource: Repository | LocalDirectory; onClose: () => void }) {
  const remove = useRemoveProjectResourceMutation(useApi(), useWorkspace().id);
  const isLocal = resource.kind === "local_directory";
  return <ConfirmDialog title={t(isLocal ? "projectConfirmRemoveLocalDirectory" : "projectConfirmRemoveResource")} cancelLabel={t("cancel")} danger pending={remove.isPending}
    error={remove.isError ? errorMessage(remove.error) : undefined} onClose={onClose}
    onConfirm={() => { void remove.mutateAsync({ projectId, resourceId: resource.id }).then(onClose, () => {}); }}>
    <p className="text-muted">{t(isLocal ? "projectRemoveLocalDirectoryWarning" : "projectRemoveResourceWarning")}</p>
  </ConfirmDialog>;
}
