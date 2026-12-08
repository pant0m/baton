import {
  agentSkillsQueryOptions,
  cliKindLabel,
  localSkillsQueryOptions,
  paths,
  skillsQueryOptions,
  useBindAgentSkillMutation,
  useImportSkillRuntimeMutation,
  useUnbindAgentSkillMutation,
  type LocalSkillCandidate,
  type Runtime,
} from "@baton/core";
import { Badge, BadgeRibbonIcon, Button, Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { BindingPicker } from "../shared/binding-controls";
import { CLILogo } from "../shared/cli-logo";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { isLocalSkillMatchingCli, LocalSkillSourceBadge } from "../skills/local-skill-source";
import { PillSwitch } from "./agent-settings-sections";

function normalizeSkillName(name: string): string {
  return name.trim().toLocaleLowerCase();
}

export function SkillsSettingsSection({
  agentId,
  canManage,
  runtime,
}: {
  agentId: string;
  canManage: boolean;
  runtime?: Runtime;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const bindings = useQuery(agentSkillsQueryOptions(api, workspace.id, agentId));
  const catalogue = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: canManage });
  const runtimeOnline = Boolean(runtime?.online);
  const localSkills = useQuery({
    ...localSkillsQueryOptions(api, workspace.id, runtime?.id ?? ""),
    enabled: canManage && runtimeOnline && Boolean(runtime?.id),
    retry: false,
  });

  const bind = useBindAgentSkillMutation(api, workspace.id);
  const unbind = useUnbindAgentSkillMutation(api, workspace.id);
  const importRuntime = useImportSkillRuntimeMutation(api, workspace.id);

  const [adding, setAdding] = useState(false);
  const [showAllLocal, setShowAllLocal] = useState(false);
  const [busyCandidateId, setBusyCandidateId] = useState<string>();
  const [localError, setLocalError] = useState<string>();

  const pending = bind.isPending || unbind.isPending || importRuntime.isPending || Boolean(busyCandidateId);
  const rows = bindings.data?.skills;
  const available = catalogue.data?.skills.filter(skill => !rows?.some(binding => binding.skillId === skill.id));
  const mutationError = bind.error ?? unbind.error;

  const allLocalCandidates = localSkills.data?.skills ?? [];
  const matchingLocalCandidates = runtime
    ? allLocalCandidates.filter(candidate => isLocalSkillMatchingCli(candidate.source, runtime.cliKind))
    : allLocalCandidates;
  const otherLocalCount = allLocalCandidates.length - matchingLocalCandidates.length;
  const visibleLocalCandidates = showAllLocal ? allLocalCandidates : matchingLocalCandidates;

  const boundByName = new Map((rows ?? []).map(row => [normalizeSkillName(row.name), row]));
  const catalogueByName = new Map((catalogue.data?.skills ?? []).map(skill => [normalizeSkillName(skill.name), skill]));

  async function toggleInheritedSkill(candidate: LocalSkillCandidate) {
    if (!canManage || !runtime || pending) return;
    setLocalError(undefined);
    bind.reset();
    unbind.reset();
    const nameKey = normalizeSkillName(candidate.name);
    const existingBinding = boundByName.get(nameKey);
    if (existingBinding) {
      bind.mutate({ agentId, skillId: existingBinding.skillId, enabled: !existingBinding.enabled });
      return;
    }
    const existingSkill = catalogueByName.get(nameKey);
    if (existingSkill) {
      bind.mutate({ agentId, skillId: existingSkill.id, enabled: true });
      return;
    }
    setBusyCandidateId(candidate.candidateId);
    try {
      const imported = await importRuntime.mutateAsync({
        runtimeId: runtime.id,
        candidateId: candidate.candidateId,
        onConflict: "skip",
      });
      const skillId = imported.action === "skipped" ? imported.existingId : imported.skill?.id;
      if (skillId) {
        await bind.mutateAsync({ agentId, skillId, enabled: true });
      }
    } catch (cause) {
      setLocalError(errorMessage(cause));
    } finally {
      setBusyCandidateId(undefined);
    }
  }

  return (
    <div className="grid max-w-3xl gap-6">
      <section className="grid gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="flex items-center gap-2 text-body font-semibold text-ink">
            <span>{t("agentSettingsSkillsAssigned")}</span>
            {rows !== undefined && (
              <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-caption font-medium text-muted tabular-nums">
                {rows.length}
              </span>
            )}
          </h3>
          {canManage && (
            <Button
              variant="secondary"
              size="sm"
              aria-expanded={adding}
              onClick={() => setAdding(open => !open)}
            >
              {t("agentSettingsSkillsAdd")}
            </Button>
          )}
        </div>

        <LoadFeedback queries={canManage ? [bindings, catalogue] : [bindings]} />
        {mutationError && <Callout tone="warning" role="alert">{errorMessage(mutationError)}</Callout>}

        {canManage && adding && available && (
          <div className="rounded-control border border-divider bg-surface-subtle/40 p-3">
            <BindingPicker
              options={available}
              label={t("agentBindSkill")}
              emptyLabel={t("agentSkillsUnavailable")}
              pending={pending}
              onBind={(skillId, onSuccess) => {
                unbind.reset();
                void bind.mutateAsync({ agentId, skillId, enabled: true }).then(() => {
                  onSuccess();
                  setAdding(false);
                }).catch(() => undefined);
              }}
            />
          </div>
        )}

        {rows && (rows.length ? (
          <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
            {rows.map(skill => (
              <li key={skill.skillId} className="flex items-center justify-between gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="shrink-0 text-muted [&_svg]:size-3.5" aria-hidden="true">
                      <BadgeRibbonIcon />
                    </span>
                    <NavigationLink
                      variant="title"
                      href={paths.skill(workspace.slug, skill.skillId)}
                      className="text-control font-medium wrap-anywhere"
                    >
                      {skill.name}
                    </NavigationLink>
                    {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
                    {!skill.enabled && <Badge tone="neutral">{t("bindingDisabled")}</Badge>}
                  </div>
                  {skill.description && (
                    <p className="mt-0.5 text-caption text-muted wrap-anywhere">{skill.description}</p>
                  )}
                </div>
                {canManage && (
                  <div className="flex shrink-0 items-center gap-2.5">
                    <PillSwitch
                      checked={skill.enabled}
                      disabled={pending}
                      label={t("bindingToggleNamed", { name: skill.name })}
                      onToggle={() => {
                        unbind.reset();
                        bind.mutate({ agentId, skillId: skill.skillId, enabled: !skill.enabled });
                      }}
                    />
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={pending}
                      className="text-danger-ink! hover:bg-danger-surface!"
                      aria-label={t("bindingRemoveNamed", { name: skill.name })}
                      onClick={() => {
                        bind.reset();
                        unbind.mutate({ agentId, skillId: skill.skillId });
                      }}
                    >
                      {t("bindingRemove")}
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        ) : (
          <p className="rounded-panel border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
            {t("agentSkillsEmpty")}
          </p>
        ))}
      </section>

      {canManage && (
        <section className="grid gap-3 border-t border-divider pt-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="flex items-center gap-2 text-body font-semibold text-ink">
              <span>{t("agentSettingsSkillsInherited")}</span>
              {runtimeOnline && localSkills.data !== undefined && (
                <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-caption font-medium text-muted tabular-nums">
                  {visibleLocalCandidates.length}
                </span>
              )}
            </h3>
            {runtimeOnline && (
              <div className="flex flex-wrap items-center gap-1.5">
                {otherLocalCount > 0 && (
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-pressed={showAllLocal}
                    onClick={() => setShowAllLocal(value => !value)}
                  >
                    {t("agentLocalSkillsShowAll")}
                  </Button>
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  loading={localSkills.isFetching}
                  onClick={() => { void localSkills.refetch(); }}
                >
                  {t("refresh")}
                </Button>
              </div>
            )}
          </div>

          {runtimeOnline && runtime ? (
            <>
              <p className="flex flex-wrap items-center gap-1.5 text-caption text-muted">
                <CLILogo cli={runtime.cliKind} size="xs" />
                <span>
                  {t("agentSettingsSkillsInheritedHint", {
                    cli: cliKindLabel(runtime.cliKind),
                    host: runtime.machineName,
                  })}
                </span>
              </p>
              {localError && <Callout tone="warning" role="alert">{localError}</Callout>}
              {localSkills.isPending && <p className="text-caption text-muted">{t("agentLocalSkillsLoading")}</p>}
              {localSkills.isError && <p className="text-caption text-muted">{t("agentLocalSkillsUnavailable")}</p>}
              {localSkills.data && (visibleLocalCandidates.length ? (
                <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
                  {visibleLocalCandidates.map(candidate => {
                    const nameKey = normalizeSkillName(candidate.name);
                    const boundRow = boundByName.get(nameKey);
                    const isChecked = Boolean(boundRow?.enabled);
                    const isBusy = busyCandidateId === candidate.candidateId;
                    return (
                      <li
                        key={candidate.candidateId}
                        className="flex items-center justify-between gap-3 px-4 py-3"
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-control font-medium text-ink wrap-anywhere">{candidate.name}</span>
                            <LocalSkillSourceBadge source={candidate.source} />
                            {boundRow && <Badge tone="success">{t("agentLocalSkillBound")}</Badge>}
                          </div>
                          {candidate.description && (
                            <p className="mt-0.5 text-caption text-muted wrap-anywhere">{candidate.description}</p>
                          )}
                        </div>
                        <PillSwitch
                          checked={isChecked}
                          disabled={pending || isBusy}
                          label={t("agentSettingsSkillsInheritedToggleNamed", { name: candidate.name })}
                          onToggle={() => { void toggleInheritedSkill(candidate); }}
                        />
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p className="rounded-panel border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
                  {t("agentLocalSkillsEmpty")}
                </p>
              ))}
            </>
          ) : (
            <p className="rounded-panel border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
              {t("agentSettingsSkillsInheritedOffline")}
            </p>
          )}
        </section>
      )}
    </div>
  );
}
