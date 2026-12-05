"use client";

import {
  guestProjectsQueryOptions,
  projectsQueryOptions,
  useSetGuestProjectsMutation,
  type Member,
  type ProjectListItem,
} from "@baton/core";
import { Button, Callout, Checkbox, Dialog, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { errorMessage } from "./error-message";
import { LoadFeedback } from "./load-feedback";

/** Picks the projects a guest may open. IDs the viewer cannot see stay selected and are counted, never dropped. */
export function GuestProjectPicker({ projects, selected, onChange, disabled, error }: {
  projects: readonly ProjectListItem[];
  selected: readonly string[];
  onChange: (next: readonly string[]) => void;
  disabled?: boolean;
  error?: string;
}) {
  const [filter, setFilter] = useState("");
  const legend = useId();
  const errorId = useId();
  const known = new Set(projects.map(project => project.id));
  const hiddenCount = selected.filter(id => !known.has(id)).length;
  const query = filter.trim().toLowerCase();
  const listed = projects
    .filter(project => !project.archivedAt || selected.includes(project.id))
    .filter(project => !query || project.name.toLowerCase().includes(query))
    .sort((a, b) => a.name.localeCompare(b.name));

  function toggle(id: string, checked: boolean) {
    onChange(checked ? [...selected, id] : selected.filter(item => item !== id));
  }

  return (
    <fieldset className="grid min-w-0 gap-2" aria-describedby={error ? errorId : undefined} aria-invalid={error ? true : undefined}>
      <legend id={legend} className="mb-1.5 font-medium">{t("guestProjectsLabel")}</legend>
      {projects.length > 8 && (
        <Input type="search" aria-label={t("guestProjectsFilter")} placeholder={t("guestProjectsFilter")}
          value={filter} disabled={disabled} onChange={event => setFilter(event.currentTarget.value)} />
      )}
      {projects.length === 0 ? (
        <p className="text-caption text-muted">{t("guestProjectsEmpty")}</p>
      ) : (
        <ul aria-labelledby={legend} className="grid max-h-64 gap-0.5 overflow-y-auto rounded-control border border-divider bg-surface p-1">
          {listed.map(project => (
            <li key={project.id}>
              <label className="flex min-w-0 cursor-pointer items-center gap-2.5 rounded-control px-2 py-1.5 text-control hover:bg-surface-subtle">
                <Checkbox checked={selected.includes(project.id)} disabled={disabled}
                  onChange={event => toggle(project.id, event.currentTarget.checked)} />
                {project.icon && <span aria-hidden="true" className="shrink-0">{project.icon}</span>}
                <span className="min-w-0 truncate">{project.name}</span>
              </label>
            </li>
          ))}
        </ul>
      )}
      <p className="text-caption text-muted tabular-nums" aria-live="polite">
        {t("guestProjectsSelected", { count: selected.length })}
        {hiddenCount > 0 && ` · ${t("guestProjectsHidden", { count: hiddenCount })}`}
      </p>
      {error && <p id={errorId} role="alert" className="text-caption text-error">{error}</p>}
    </fieldset>
  );
}

/** Edits which projects a guest may open; owners and admins only. */
export function GuestProjectsDialog({ workspaceId, member, onClose }: {
  workspaceId: string;
  member: Member;
  onClose: () => void;
}) {
  const api = useApi();
  const projects = useQuery(projectsQueryOptions(api, workspaceId));
  const granted = useQuery(guestProjectsQueryOptions(api, workspaceId, member.userId));
  const save = useSetGuestProjectsMutation(api, workspaceId);
  const [selected, setSelected] = useState<readonly string[]>();
  const current = selected ?? granted.data?.projectIds;

  async function submit() {
    if (!current || save.isPending) return;
    try {
      await save.mutateAsync({ userId: member.userId, projectIds: current });
      onClose();
    } catch {
      // The callout below shows the error.
    }
  }

  return (
    <Dialog title={t("guestProjectsDialogTitle", { name: member.name })} onClose={onClose} busy={save.isPending}>
      <div className="grid gap-4">
        <LoadFeedback queries={[projects, granted]} />
        {save.isError && <Callout tone="warning" role="alert">{errorMessage(save.error)}</Callout>}
        {projects.data && current && (
          <GuestProjectPicker projects={projects.data.projects} selected={current} onChange={setSelected} disabled={save.isPending} />
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" disabled={save.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button loading={save.isPending} disabled={!current} onClick={() => { void submit(); }}>{t("save")}</Button>
        </div>
      </div>
    </Dialog>
  );
}

/** The project list of a guest invite. */
export function GuestInviteProjectsField({ workspaceId, selected, onChange, disabled, error }: {
  workspaceId: string;
  selected: readonly string[];
  onChange: (next: readonly string[]) => void;
  disabled?: boolean;
  error?: string;
}) {
  const api = useApi();
  const projects = useQuery(projectsQueryOptions(api, workspaceId));
  return (
    <div className="grid gap-2">
      <LoadFeedback queries={[projects]} />
      {projects.data && (
        <GuestProjectPicker projects={projects.data.projects} selected={selected} onChange={onChange} disabled={disabled} error={error} />
      )}
      <p className="text-caption text-muted">{t("guestInviteHint")}</p>
    </div>
  );
}

/** A guest's project count, with the editor for owners and admins. */
export function GuestProjectsCell({ workspaceId, member, canManage }: {
  workspaceId: string;
  member: Member;
  canManage: boolean;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <span className="text-caption text-muted tabular-nums">{t("memberGuestProjectCount", { count: member.projectCount ?? 0 })}</span>
      {canManage && (
        <Button variant="ghost" size="sm" aria-label={t("memberEditGuestProjectsNamed", { name: member.name })} onClick={() => setOpen(true)}>
          {t("memberEditGuestProjects")}
        </Button>
      )}
      {open && <GuestProjectsDialog workspaceId={workspaceId} member={member} onClose={() => setOpen(false)} />}
    </>
  );
}
