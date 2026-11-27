import {
  ApiError, projectResourcesQueryOptions, useAddProjectResourceMutation, useRemoveProjectResourceMutation,
  useUpdateProjectResourceMutation, type LocalDirectoryMode, type ProjectResource, type UpdateProjectResourceInput,
} from "@baton/core";
import { Button, Callout, ConfirmDialog, Dialog, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback, type SettingsError } from "../settings/settings-controls";
import { LocalDirPickerDialog } from "./local-dir-picker-dialog";

type Repository = Extract<ProjectResource, { kind: "repository" }>;
type ResourceDialog = { type: "add" | "add-directory" } | { type: "edit" | "remove"; resource: Repository };

const modes = {
  in_place: "projectInPlace", worktree: "projectWorktree", unknown: "projectUnknownMode",
} as const satisfies Record<LocalDirectoryMode, Parameters<typeof t>[0]>;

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

  return (
    <section aria-labelledby={heading} className="grid gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={heading} className="text-heading font-semibold">{t("projectResources")}</h2>
        <div className="flex flex-wrap gap-2">
          <Button variant="ghost" onClick={() => setDialog({ type: "add" })}>{t("projectAddRepository")}</Button>
          <Button variant="ghost" onClick={() => setDialog({ type: "add-directory" })}>{t("projectAddLocalDirectory")}</Button>
        </div>
      </div>
      <LoadFeedback queries={[query]} />
      {query.data?.truncated && <p className="text-caption text-muted">{t("projectResourcesTruncated")}</p>}
      {resources?.length === 0 && <p className="text-muted">{t("projectResourcesEmpty")}</p>}
      {!!resources?.length && (
        <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface px-4">
          {resources.map(resource => (
            <li key={resource.id} className="grid gap-1 py-3 wrap-anywhere">
              {resource.kind === "repository" ? (
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <dl className="grid min-w-0 gap-1">
                    <div>
                      <dt className="text-caption text-muted">{t("projectRepository")}</dt>
                      <dd className="font-medium">{resource.label || resource.ref.url}</dd>
                    </div>
                    {resource.label && <div>
                      <dt className="sr-only">{t("projectRepositoryUrl")}</dt>
                      <dd>{resource.ref.url}</dd>
                    </div>}
                    {resource.ref.gitRef && <div className="flex flex-wrap gap-x-2 text-caption">
                      <dt className="text-muted">{t("projectGitRef")}</dt><dd>{resource.ref.gitRef}</dd>
                    </div>}
                  </dl>
                  <div className="flex flex-wrap gap-1">
                    <Button variant="ghost" onClick={() => setDialog({ type: "edit", resource })}>
                      {format(t("projectEditResource"), { name: resource.label || resource.ref.url })}
                    </Button>
                    <Button variant="ghost" onClick={() => setDialog({ type: "remove", resource })}>
                      {format(t("projectRemoveResource"), { name: resource.label || resource.ref.url })}
                    </Button>
                  </div>
                </div>
              ) : resource.kind === "local_directory" ? (
                <>
                  <p className="text-caption text-muted">{t("projectLocalDirectory")}</p>
                  {resource.label && <p className="font-medium">{resource.label}</p>}
                  <dl className="grid gap-1">
                    <div className="flex flex-wrap gap-x-2"><dt className="text-muted">{t("projectMachine")}</dt><dd>{machineNames.get(resource.ref.machineId) ?? resource.ref.machineId}</dd></div>
                    <div className="flex flex-wrap gap-x-2"><dt className="text-muted">{t("projectDirectoryPath")}</dt><dd>{resource.ref.path}</dd></div>
                    <div className="flex flex-wrap gap-x-2"><dt className="text-muted">{t("projectDirectoryMode")}</dt><dd>{t(modes[resource.ref.mode])}</dd></div>
                  </dl>
                </>
              ) : resource.label || t("projectUnknownResource")}
            </li>
          ))}
        </ul>
      )}
      {runtimes.data && !runtimes.data.runtimes.some(runtime => runtime.online) &&
        <p className="text-caption text-muted">{t("projectLocalDirectoryHint")}</p>}
      {dialog?.type === "remove" ? <RemoveRepository projectId={projectId} resource={dialog.resource} onClose={close} /> :
        dialog?.type === "add-directory" ? <LocalDirPickerDialog key={`${workspaceId}:${projectId}`} projectId={projectId} onClose={close} /> :
        dialog && <RepositoryForm projectId={projectId} resource={dialog.type === "edit" ? dialog.resource : undefined} onClose={close} />}
    </section>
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
  const [error, setError] = useState<SettingsError>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    setError(undefined);
    if (!resource && (/\s/u.test(url) || !/^(https?:\/\/|ssh:\/\/|[^@:\s]+@[^@:\s]+:.+)/u.test(url))) {
      setError({ field: "url", message: t("projectRepositoryUrlInvalid") });
      return;
    }
    try {
      if (resource) {
        const input: UpdateProjectResourceInput = {};
        if (label.trim() !== resource.label) input.label = label.trim();
        if (gitRef !== (resource.ref.gitRef ?? "")) input.ref = { gitRef };
        if (Object.keys(input).length) await update.mutateAsync({ projectId, resourceId: resource.id, input });
      } else {
        await add.mutateAsync({ projectId, input: {
          kind: "repository", label: label.trim() || undefined, ref: { url, gitRef: gitRef || undefined },
        } });
      }
      onClose();
    } catch (cause) {
      const field = cause instanceof ApiError && cause.code === "validation" ? cause.field : undefined;
      const duplicate = cause instanceof ApiError && cause.code === "duplicate_resource" && !resource;
      setError({ field: duplicate ? "url" : field, message: errorMessage(cause) });
    }
  }

  const fieldError = (key: string) => error?.field === key || error?.field === `ref.${key}` ? error.message : undefined;
  const general = error && !fieldError("label") && !fieldError("git_ref") && (resource || !fieldError("url"));
  return (
    <Dialog title={t(resource ? "projectEditRepository" : "projectAddRepository")} busy={pending} onClose={onClose}>
      <form className="grid gap-4" noValidate onSubmit={event => { void submit(event); }}>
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
        {general && <Callout tone="warning" role="alert">{error.message}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={pending}>{t(resource ? "save" : "projectAdd")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </div>
      </form>
    </Dialog>
  );
}

function RemoveRepository({ projectId, resource, onClose }: { projectId: string; resource: Repository; onClose: () => void }) {
  const remove = useRemoveProjectResourceMutation(useApi(), useWorkspace().id);
  return <ConfirmDialog title={t("projectConfirmRemoveResource")} cancelLabel={t("cancel")} pending={remove.isPending}
    error={remove.isError ? errorMessage(remove.error) : undefined} onClose={onClose}
    onConfirm={() => remove.mutate({ projectId, resourceId: resource.id }, { onSuccess: onClose })}>
    <p className="text-muted">{t("projectRemoveResourceWarning")}</p>
  </ConfirmDialog>;
}
