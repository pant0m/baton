"use client";

import {
  cliKindLabel, useDeleteRuntimeProfile, useRuntimeProfiles, useUpdateRuntimeProfile,
  type Runtime, type RuntimeProfile,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useId, useMemo, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { CLILogo } from "../shared/cli-logo";
import { errorMessage } from "../shared/error-message";
import { cliKindTone } from "../shared/runtime-display";
import { collectMachineOptions, ProfileEnabledSwitch, RuntimeProfileDialog } from "./runtime-profile-dialog";

export function RuntimeProfilesPanel({
  runtimes,
  canManage,
}: {
  runtimes: readonly Runtime[];
  canManage: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const headingId = useId();

  const profilesQuery = useRuntimeProfiles(api, workspace.id);
  const updateProfile = useUpdateRuntimeProfile(api, workspace.id);
  const deleteProfile = useDeleteRuntimeProfile(api, workspace.id);

  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<RuntimeProfile>();
  const [deleting, setDeleting] = useState<RuntimeProfile>();
  const [togglingId, setTogglingId] = useState<string>();
  const [rowError, setRowError] = useState<{ id: string; message: string }>();

  const profiles = profilesQuery.data?.profiles ?? [];
  const machineNameById = useMemo(
    () => new Map(collectMachineOptions(runtimes).map(item => [item.machineId, item.machineName])),
    [runtimes],
  );

  // Regular members with zero configured profiles do not need an empty admin management card.
  if (!canManage && profiles.length === 0) return null;

  async function handleToggle(profile: RuntimeProfile, enabled: boolean) {
    if (!canManage || updateProfile.isPending) return;
    setRowError(undefined);
    setTogglingId(profile.id);
    try {
      await updateProfile.mutateAsync({ id: profile.id, input: { enabled } });
    } catch (cause) {
      setRowError({ id: profile.id, message: errorMessage(cause) });
    } finally {
      setTogglingId(undefined);
    }
  }

  return (
    <section
      aria-labelledby={headingId}
      className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h2 id={headingId} className="text-heading font-semibold tracking-tight text-ink">
            {t("runtimeProfilesTitle")}
          </h2>
          <p className="text-caption text-muted">{t("runtimeProfilesIntro")}</p>
        </div>
        {canManage && (
          <Button variant="secondary" size="sm" onClick={() => setCreating(true)}>
            {t("runtimeProfileCreate")}
          </Button>
        )}
      </div>

      {!canManage && (
        <p className="text-caption text-muted">{t("runtimeProfilesReadOnly")}</p>
      )}

      {profilesQuery.isSuccess && profiles.length === 0 && (
        <div className="grid gap-1 rounded-control border border-dashed border-divider bg-surface-subtle/30 px-4 py-3.5 text-caption">
          <p className="font-medium text-ink">{t("runtimeProfilesEmpty")}</p>
          <p className="text-muted">{t("runtimeProfilesEmptyHint")}</p>
        </div>
      )}

      {profiles.length > 0 && (
        <ul aria-label={t("runtimeProfilesTitle")} className="grid gap-3">
          {profiles.map(profile => {
            const resolvedMachine = profile.machineId
              ? (machineNameById.has(profile.machineId)
                ? `${machineNameById.get(profile.machineId)} (${profile.machineId})`
                : profile.machineId)
              : t("runtimeProfileMachineAny");

            return (
              <li
                key={profile.id}
                className="grid gap-2.5 rounded-control border border-divider bg-surface-subtle/30 p-3.5"
              >
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="grid min-w-0 flex-1 gap-1.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <strong className="text-control font-semibold text-ink wrap-anywhere">
                        {profile.name}
                      </strong>
                      <code className="rounded-control border border-divider bg-surface px-1.5 py-0.5 font-mono text-dense text-ink">
                        {profile.runtimeKey}
                      </code>
                      <Badge tone={cliKindTone(profile.protocolFamily)}>
                        <CLILogo cli={profile.protocolFamily} size="xs" />
                        {cliKindLabel(profile.protocolFamily)}
                      </Badge>
                      <Badge tone={profile.enabled ? "success" : "neutral"}>
                        {t(profile.enabled ? "runtimeProfileEnabledBadge" : "runtimeProfileDisabledBadge")}
                      </Badge>
                    </div>

                    {profile.description && (
                      <p className="text-caption text-muted wrap-anywhere">{profile.description}</p>
                    )}

                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-caption text-muted">
                      <span>{t("runtimeProfileMachineLabel", { machine: resolvedMachine })}</span>
                      <code className="rounded-control bg-surface px-1.5 py-0.5 font-mono text-dense text-ink wrap-anywhere">
                        {profile.commandPath}
                      </code>
                      <span
                        title={profile.fixedArgs.length > 0 ? profile.fixedArgs.join(" ") : undefined}
                        className="tabular-nums"
                      >
                        {t("runtimeProfileArgsCount", { count: profile.fixedArgs.length })}
                      </span>
                    </div>

                    {profile.envKeys.length > 0 && (
                      <div className="flex flex-wrap gap-1.5">
                        {profile.envKeys.map(key => (
                          <Badge key={key} tone="neutral">
                            <span className="font-mono text-dense">{t("runtimeProfileEnvMasked", { key })}</span>
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>

                  {canManage && (
                    <div className="flex shrink-0 flex-wrap items-center gap-2">
                      <ProfileEnabledSwitch
                        label={t("runtimeProfileToggleNamed", { name: profile.name })}
                        checked={profile.enabled}
                        disabled={togglingId === profile.id || updateProfile.isPending}
                        onChange={checked => { void handleToggle(profile, checked); }}
                      />
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-label={t("runtimeProfileEditNamed", { name: profile.name })}
                        onClick={() => setEditing(profile)}
                      >
                        {t("runtimeProfileEdit")}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-label={t("runtimeProfileDeleteNamed", { name: profile.name })}
                        className="text-danger-ink! hover:bg-danger-surface!"
                        onClick={() => {
                          deleteProfile.reset();
                          setDeleting(profile);
                        }}
                      >
                        {t("runtimeProfileDelete")}
                      </Button>
                    </div>
                  )}
                </div>

                {rowError?.id === profile.id && (
                  <Callout tone="warning" role="alert">{rowError.message}</Callout>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {canManage && creating && (
        <RuntimeProfileDialog
          runtimes={runtimes}
          onClose={() => setCreating(false)}
        />
      )}

      {canManage && editing && (
        <RuntimeProfileDialog
          profile={editing}
          runtimes={runtimes}
          onClose={() => setEditing(undefined)}
        />
      )}

      {canManage && deleting && (
        <ConfirmDialog
          title={t("runtimeProfileConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteProfile.isPending}
          error={deleteProfile.isError ? errorMessage(deleteProfile.error) : undefined}
          onClose={() => {
            deleteProfile.reset();
            setDeleting(undefined);
          }}
          onConfirm={() => {
            deleteProfile.mutate(deleting.id, {
              onSuccess: () => setDeleting(undefined),
            });
          }}
        >
          <p className="text-muted">
            {t("runtimeProfileDeleteWarning", { name: deleting.name, runtimeKey: deleting.runtimeKey })}
          </p>
        </ConfirmDialog>
      )}
    </section>
  );
}
