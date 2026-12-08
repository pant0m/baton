"use client";

import {
  AGENT_ISSUE_COMPLETION_LEVELS, canAdministerWorkspace, paths, setCurrentWorkspace,
  useDeleteWorkspaceMutation, useUpdateWorkspaceMutation, type AgentIssueCompletion, type Workspace,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select } from "@baton/ui";
import { useState, type FormEvent, type ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useLastWorkspace } from "../platform/last-workspace";
import { useNavigation } from "../platform/navigation";
import { RoleBadge, SavedStatus, SettingsCard, settingsError, type SettingsError } from "./settings-controls";

export function GeneralSettingsPage() {
  const workspace = useWorkspace();
  const canEdit = canAdministerWorkspace(workspace.role);
  return (
    <section className="grid gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsGeneral")}</h1>
        <p className="text-muted">{t("settingsGeneralIntro")}</p>
      </header>
      <WorkspaceNameForm key={`name-${workspace.id}`} name={workspace.name} canEdit={canEdit} />
      <AgentIssueCompletionCard key={`completion-${workspace.id}`} value={workspace.agentIssueCompletion} canEdit={canEdit} />
      <SettingsCard title={t("generalIdentityTitle")} description={t("generalIdentityHint")}>
        <dl className="grid gap-x-6 gap-y-3 sm:grid-cols-[8rem_minmax(0,1fr)]">
          <IdentityRow term={t("generalSlug")}>
            <code className="rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-caption text-ink ring-1 ring-divider ring-inset">/{workspace.slug}</code>
          </IdentityRow>
          <IdentityRow term={t("generalIssuePrefix")}>
            <code className="rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-caption text-ink ring-1 ring-divider ring-inset">{workspace.issuePrefix}</code>
          </IdentityRow>
          <IdentityRow term={t("generalRole")}><RoleBadge role={workspace.role} /></IdentityRow>
        </dl>
      </SettingsCard>
      {workspace.role === "owner" && <DeleteWorkspaceCard key={`delete-${workspace.id}`} workspace={workspace} />}
    </section>
  );
}

function IdentityRow({ term, children }: { term: string; children: ReactNode }) {
  return <>
    <dt className="text-caption text-muted sm:pt-0.5">{term}</dt>
    <dd className="min-w-0 wrap-anywhere">{children}</dd>
  </>;
}

const COMPLETION_LEVEL_LABELS: Record<AgentIssueCompletion, MessageKey> = {
  allowed: "generalAgentCompletionAllowed",
  checked: "generalAgentCompletionChecked",
  reviewed: "generalAgentCompletionReviewed",
};

function AgentIssueCompletionCard({ value, canEdit }: { value: AgentIssueCompletion; canEdit: boolean }) {
  const update = useUpdateWorkspaceMutation(useApi());
  const [error, setError] = useState<SettingsError>();

  async function onSelectChange(next: string) {
    if (next !== "allowed" && next !== "checked" && next !== "reviewed") return;
    if (next === value || update.isPending) return;
    setError(undefined);
    try {
      await update.mutateAsync({ agentIssueCompletion: next });
    } catch (cause) {
      setError(settingsError(cause));
    }
  }

  return (
    <SettingsCard
      title={t("generalAgentCompletionTitle")}
      description={t("generalAgentCompletionHint")}
      footer={!canEdit ? <p className="text-caption text-muted">{t("generalAgentCompletionAdminOnly")}</p> : undefined}
    >
      <div className="max-w-md">
        <Field label={t("generalAgentCompletionTitle")} hideLabel error={error?.field === "agent_issue_completion" ? error.message : undefined}>
          {props => (
            <Select
              {...props}
              value={value}
              disabled={!canEdit || update.isPending}
              onChange={event => { void onSelectChange(event.currentTarget.value); }}
            >
              {AGENT_ISSUE_COMPLETION_LEVELS.map(level => (
                <option key={level} value={level}>{t(COMPLETION_LEVEL_LABELS[level])}</option>
              ))}
            </Select>
          )}
        </Field>
      </div>
      {error && error.field !== "agent_issue_completion" && <Callout tone="warning" role="alert">{error.message}</Callout>}
    </SettingsCard>
  );
}

function WorkspaceNameForm({ name: stored, canEdit }: { name: string; canEdit: boolean }) {
  const update = useUpdateWorkspaceMutation(useApi());
  const [draft, setDraft] = useState<string>();
  const [error, setError] = useState<SettingsError>();
  const [saved, setSaved] = useState(false);
  const value = draft ?? stored;
  const unchanged = value.trim() === stored;

  async function submit(event: FormEvent) {
    event.preventDefault();
    const name = value.trim();
    if (!name) {
      setError({ field: "name", message: t("generalNameRequired") });
      return;
    }
    setError(undefined);
    try {
      await update.mutateAsync({ name });
      setDraft(undefined);
      setSaved(true);
    } catch (cause) {
      setError(settingsError(cause));
    }
  }

  return (
    <form noValidate onSubmit={event => { void submit(event); }}>
      <SettingsCard title={t("generalNameTitle")} description={t("generalNameHint")} footer={<>
        {canEdit ? <SavedStatus visible={saved && draft === undefined} /> : <p className="text-caption text-muted">{t("generalAdminOnly")}</p>}
        <Button type="submit" variant="secondary" size="sm" loading={update.isPending} disabled={!canEdit || unchanged}>{t("save")}</Button>
      </>}>
        <div className="max-w-md">
          <Field label={t("workspaceName")} hideLabel error={error?.field === "name" ? error.message : undefined}>
            {props => <Input {...props} value={value} maxLength={80} disabled={!canEdit || update.isPending}
              onChange={event => {
                setDraft(event.currentTarget.value);
                setSaved(false);
                setError(undefined);
              }} />}
          </Field>
        </div>
        {error && error.field !== "name" && <Callout tone="warning" role="alert">{error.message}</Callout>}
      </SettingsCard>
    </form>
  );
}

function DeleteWorkspaceCard({ workspace }: { workspace: Workspace }) {
  const { me } = useAuth();
  const { replace } = useNavigation();
  const lastWorkspace = useLastWorkspace();
  const deletion = useDeleteWorkspaceMutation(useApi(), workspace.id);
  const [open, setOpen] = useState(false);
  const [confirmSlug, setConfirmSlug] = useState("");

  function close() {
    deletion.reset();
    setConfirmSlug("");
    setOpen(false);
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (confirmSlug !== workspace.slug || deletion.isPending) return;
    try {
      await deletion.mutateAsync(confirmSlug);
    } catch {
      return;
    }
    const next = me.workspaces.find(item => item.id !== workspace.id);
    setCurrentWorkspace(null, null);
    lastWorkspace.getState().setSlug(next?.slug ?? null);
    replace(next ? paths.workspace(next.slug) : paths.onboarding());
  }

  return (
    <SettingsCard title={t("generalDeleteTitle")} description={t("generalDeleteHint")}
      footer={<Button variant="danger" size="sm" onClick={() => setOpen(true)}>{t("generalDeleteTitle")}</Button>}>
      {open && (
        <Dialog title={t("generalDeleteTitle")} onClose={close} busy={deletion.isPending}>
          <DialogForm onSubmit={event => { void submit(event); }}>
            <DialogBody>
              <div className="grid gap-3">
                <p className="text-muted">{t("generalDeleteHint")}</p>
                <Field label={t("generalDeleteConfirmSlug", { slug: workspace.slug })}>
                  {props => <Input {...props} value={confirmSlug} autoComplete="off" spellCheck={false}
                    disabled={deletion.isPending} onChange={event => setConfirmSlug(event.currentTarget.value)} />}
                </Field>
                {deletion.isError && <Callout tone="warning" role="alert">{settingsError(deletion.error).message}</Callout>}
              </div>
            </DialogBody>
            <DialogFooter>
              <Button autoFocus variant="ghost" onClick={close} disabled={deletion.isPending}>{t("cancel")}</Button>
              <Button type="submit" variant="danger" loading={deletion.isPending}
                disabled={confirmSlug !== workspace.slug || deletion.isPending}>{t("generalDeleteConfirm")}</Button>
            </DialogFooter>
          </DialogForm>
        </Dialog>
      )}
    </SettingsCard>
  );
}
