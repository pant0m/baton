"use client";

import { paths, useUpdateNameMutation } from "@baton/core";
import { Avatar, Badge, Button, Callout, Field, Input } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { format, t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { monogramOf } from "../layout/monogram";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RoleBadge, SavedStatus, SettingsCard, settingsError, type SettingsError } from "./settings-controls";

export function ProfileSettingsPage() {
  const { me } = useAuth();
  const current = useWorkspace();
  return (
    <section className="grid gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsProfile")}</h1>
        <p className="text-muted">{t("settingsProfileIntro")}</p>
      </header>
      <DisplayNameForm key={me.user.id} name={me.user.name} email={me.user.email} />
      <SettingsCard title={t("profileWorkspaces")} description={t("profileWorkspacesHint")}>
        <ul aria-label={t("profileWorkspaces")} className="-mx-5 -mb-4 divide-y divide-divider border-t border-divider">
          {me.workspaces.map(workspace => (
            <li key={workspace.id} className="flex min-w-0 items-center gap-3 px-5 py-2.5">
              <span aria-hidden="true" className="flex size-7 shrink-0 items-center justify-center rounded-md bg-action text-xs font-semibold text-on-action select-none">
                {monogramOf(workspace.name)}
              </span>
              <div className="grid min-w-0 flex-1">
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate text-[13.5px] font-medium text-ink">{workspace.name}</span>
                  {workspace.id === current.id && <Badge tone="neutral">{t("profileCurrentWorkspace")}</Badge>}
                </span>
                <span className="truncate font-mono text-[11.5px] text-muted">/{workspace.slug}</span>
              </div>
              <RoleBadge role={workspace.role} />
              {workspace.id !== current.id && <NavigationLink href={paths.issues(workspace.slug)}
                className="shrink-0 text-caption">{format(t("profileOpenWorkspace"), { name: workspace.name })}</NavigationLink>}
            </li>
          ))}
        </ul>
      </SettingsCard>
    </section>
  );
}

function DisplayNameForm({ name: stored, email }: { name: string; email: string }) {
  const update = useUpdateNameMutation(useApi());
  const [draft, setDraft] = useState<string>();
  const [error, setError] = useState<SettingsError>();
  const [saved, setSaved] = useState(false);
  const value = draft ?? stored;

  async function submit(event: FormEvent) {
    event.preventDefault();
    const name = value.trim();
    if (!name) {
      setError({ field: "name", message: t("profileNameRequired") });
      return;
    }
    setError(undefined);
    try {
      await update.mutateAsync(name);
      setDraft(undefined);
      setSaved(true);
    } catch (cause) {
      setError(settingsError(cause));
    }
  }

  return (
    <form noValidate onSubmit={event => { void submit(event); }}>
      <SettingsCard title={t("profileDisplayName")} description={t("profileDisplayNameHint")} footer={<>
        <SavedStatus visible={saved && draft === undefined} />
        <Button type="submit" variant="secondary" size="sm" loading={update.isPending} disabled={value.trim() === stored}>{t("save")}</Button>
      </>}>
        <div className="flex min-w-0 items-center gap-3">
          <Avatar kind="member" size="lg" name={draft?.trim() || stored} />
          <div className="grid min-w-0">
            <span className="truncate font-medium text-ink">{stored}</span>
            <span className="truncate text-caption text-muted" title={t("profileEmail")}>{email}</span>
          </div>
        </div>
        <div className="grid max-w-md gap-3">
          <Field label={t("profileDisplayName")} error={error?.field === "name" ? error.message : undefined}>
            {props => <Input {...props} value={value} maxLength={80} autoComplete="name" disabled={update.isPending}
              onChange={event => {
                setDraft(event.currentTarget.value);
                setSaved(false);
                setError(undefined);
              }} />}
          </Field>
          <Field label={t("profileEmail")}>
            {props => <Input {...props} value={email} readOnly disabled />}
          </Field>
        </div>
        {error && error.field !== "name" && <Callout tone="warning" role="alert">{error.message}</Callout>}
      </SettingsCard>
    </form>
  );
}
