import {
  agentSkillsQueryOptions, localSkillsQueryOptions, paths, skillsQueryOptions,
  useBindAgentSkillMutation, useImportSkillRuntimeMutation, useUnbindAgentSkillMutation,
  type LocalSkillCandidate, type Runtime,
} from "@baton/core";
import { Badge, BadgeRibbonIcon, Button, Callout, Checkbox } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import { BindingPicker } from "../shared/binding-controls";
import { isLocalSkillMatchingCli, LocalSkillSourceBadge } from "../skills/local-skill-source";

function normalizeSkillName(name: string): string {
  return name.trim().toLocaleLowerCase();
}

export function AgentSkillsPanel({ agentId, canManage, runtime }: {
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
  const [managing, setManaging] = useState(false);
  const [adding, setAdding] = useState(false);
  const [showAllLocal, setShowAllLocal] = useState(false);
  const [busyCandidateId, setBusyCandidateId] = useState<string>();
  const [localError, setLocalError] = useState<string>();
  const pending = bind.isPending || unbind.isPending || importRuntime.isPending || Boolean(busyCandidateId);
  const rows = bindings.data?.skills;
  const available = catalogue.data?.skills.filter(skill => !rows?.some(binding => binding.skillId === skill.id));
  const error = bind.error ?? unbind.error;
  const showPicker = Boolean(canManage && rows && available && (adding || rows.length === 0));

  const allLocalCandidates = localSkills.data?.skills ?? [];
  const matchingLocalCandidates = runtime
    ? allLocalCandidates.filter(candidate => isLocalSkillMatchingCli(candidate.source, runtime.cliKind))
    : allLocalCandidates;
  const otherLocalCount = allLocalCandidates.length - matchingLocalCandidates.length;
  const visibleLocalCandidates = showAllLocal ? allLocalCandidates : matchingLocalCandidates;
  const boundNameSet = new Set((rows ?? []).map(row => normalizeSkillName(row.name)));
  const catalogueByName = new Map((catalogue.data?.skills ?? []).map(skill => [normalizeSkillName(skill.name), skill]));

  async function handleImportAndBind(candidate: LocalSkillCandidate) {
    if (!runtime || pending) return;
    setLocalError(undefined);
    bind.reset();
    unbind.reset();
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
    <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="grid gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-heading font-semibold">
            <span>{t("agentWorkspaceSkillsTitle")}</span>
            {rows !== undefined && (
              <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-caption font-medium text-muted tabular-nums">
                {rows.length}
              </span>
            )}
          </h2>
          {canManage && (
            <div className="flex flex-wrap items-center gap-1.5">
              {!!rows?.length && (
                <Button
                  variant="ghost"
                  size="sm"
                  aria-pressed={managing}
                  onClick={() => setManaging(value => !value)}
                >
                  {t(managing ? "agentSkillsManageDone" : "agentSkillsManage")}
                </Button>
              )}
              <Button
                variant="secondary"
                size="sm"
                aria-expanded={showPicker}
                onClick={() => setAdding(value => !value)}
              >
                {t("agentSkillsAdd")}
              </Button>
            </div>
          )}
        </div>
        <LoadFeedback queries={canManage ? [bindings, catalogue] : [bindings]} />
        {error && <Callout tone="warning" role="alert">{errorMessage(error)}</Callout>}
        {rows && (rows.length ? (
          <ul className="flex flex-wrap gap-2">
            {rows.map(skill => (
              <li
                key={skill.skillId}
                className={`inline-flex max-w-full items-center gap-2 rounded-control border px-2.5 py-1.5 transition-colors ${
                  skill.enabled
                    ? "border-divider bg-surface-subtle/40 hover:border-border-strong"
                    : "border-divider/70 bg-surface-subtle/20 opacity-75"
                }`}
              >
                <span className="shrink-0 text-muted [&_svg]:size-3.5" aria-hidden="true">
                  <BadgeRibbonIcon />
                </span>
                <NavigationLink
                  variant="title"
                  href={paths.skill(workspace.slug, skill.skillId)}
                  className="min-w-0 text-control wrap-anywhere"
                  title={skill.description || undefined}
                >
                  {skill.name}
                </NavigationLink>
                {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
                {!skill.enabled && <Badge tone="neutral">{t("bindingDisabled")}</Badge>}
                {canManage && managing && (
                  <span className="ml-0.5 inline-flex items-center gap-1.5 border-l border-divider pl-2">
                    <Checkbox
                      role="switch"
                      aria-label={t("bindingToggleNamed", { name: skill.name })}
                      checked={skill.enabled}
                      disabled={pending}
                      onChange={event => {
                        unbind.reset();
                        bind.mutate({ agentId, skillId: skill.skillId, enabled: event.target.checked });
                      }}
                    />
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-6 px-1.5 text-caption text-danger-ink! hover:bg-danger-surface!"
                      disabled={pending}
                      aria-label={t("bindingRemoveNamed", { name: skill.name })}
                      onClick={() => {
                        bind.reset();
                        unbind.mutate({ agentId, skillId: skill.skillId });
                      }}
                    >
                      {t("bindingRemove")}
                    </Button>
                  </span>
                )}
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-muted">{t("agentSkillsEmpty")}</p>
        ))}
        {showPicker && available && (
          <div className="border-t border-divider pt-3">
            <BindingPicker
              options={available}
              label={t("agentBindSkill")}
              emptyLabel={t("agentSkillsUnavailable")}
              pending={pending}
              onBind={(skillId, onSuccess) => {
                unbind.reset();
                bind.mutate({ agentId, skillId, enabled: true }, {
                  onSuccess: () => {
                    onSuccess();
                    setManaging(true);
                    setAdding(false);
                  },
                });
              }}
            />
          </div>
        )}
      </div>
      {canManage && runtimeOnline && runtime && (
        <div className="grid gap-2.5 border-t border-divider pt-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="flex items-center gap-2 text-control font-semibold text-ink">
              <span>{t("agentLocalSkillsTitle")}</span>
              {localSkills.data !== undefined && (
                <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-caption font-medium text-muted tabular-nums">
                  {visibleLocalCandidates.length}
                </span>
              )}
            </h3>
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
          </div>
          <p className="text-caption text-muted">{t("agentLocalSkillsNote")}</p>
          {localError && <Callout tone="warning" role="alert">{localError}</Callout>}
          {localSkills.isPending && <p className="text-caption text-muted">{t("agentLocalSkillsLoading")}</p>}
          {localSkills.isError && <p className="text-caption text-muted">{t("agentLocalSkillsUnavailable")}</p>}
          {localSkills.data && (visibleLocalCandidates.length ? (
            <ul className="grid gap-2">
              {visibleLocalCandidates.map(candidate => {
                const nameKey = normalizeSkillName(candidate.name);
                const isBound = boundNameSet.has(nameKey);
                const existingSkill = catalogueByName.get(nameKey);
                const isImporting = busyCandidateId === candidate.candidateId;
                return (
                  <li
                    key={candidate.candidateId}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface-subtle/30 px-3 py-2"
                    title={candidate.description || undefined}
                  >
                    <div className="grid min-w-0 gap-0.5 wrap-anywhere">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-control font-medium text-ink">{candidate.name}</span>
                        <LocalSkillSourceBadge source={candidate.source} />
                      </div>
                      {candidate.description && (
                        <p className="text-caption text-muted">{candidate.description}</p>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {isBound ? (
                        <Badge tone="success">{t("agentLocalSkillBound")}</Badge>
                      ) : canManage ? (
                        existingSkill ? (
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={pending}
                            aria-label={t("agentLocalSkillBindNamed", { name: candidate.name })}
                            onClick={() => {
                              setLocalError(undefined);
                              unbind.reset();
                              bind.mutate({ agentId, skillId: existingSkill.id, enabled: true });
                            }}
                          >
                            {t("agentLocalSkillBind")}
                          </Button>
                        ) : (
                          <Button
                            variant="secondary"
                            size="sm"
                            loading={isImporting}
                            disabled={pending}
                            aria-label={t("agentLocalSkillImportAndBindNamed", { name: candidate.name })}
                            onClick={() => { void handleImportAndBind(candidate); }}
                          >
                            {t("agentLocalSkillImportAndBind")}
                          </Button>
                        )
                      ) : null}
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="text-caption text-muted">{t("agentLocalSkillsEmpty")}</p>
          ))}
        </div>
      )}
    </section>
  );
}
