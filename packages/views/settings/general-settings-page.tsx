"use client";

import { useUpdateWorkspaceMutation } from "@baton/core";
import { Button, Callout, Field, Input } from "@baton/ui";
import { useState, type FormEvent, type ReactNode } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { RoleBadge, SavedStatus, SettingsCard, settingsError, type SettingsError } from "./settings-controls";

export function GeneralSettingsPage() {
  const workspace = useWorkspace();
  const canEdit = workspace.role !== "member";
  return (
    <section className="grid gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsGeneral")}</h1>
        <p className="text-muted">{t("settingsGeneralIntro")}</p>
      </header>
      <WorkspaceNameForm key={workspace.id} name={workspace.name} canEdit={canEdit} />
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
    </section>
  );
}

function IdentityRow({ term, children }: { term: string; children: ReactNode }) {
  return <>
    <dt className="text-caption text-muted sm:pt-0.5">{term}</dt>
    <dd className="min-w-0 wrap-anywhere">{children}</dd>
  </>;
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
