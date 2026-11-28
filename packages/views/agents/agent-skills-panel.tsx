import { agentSkillsQueryOptions, paths, skillsQueryOptions, useBindAgentSkillMutation, useUnbindAgentSkillMutation } from "@baton/core";
import { Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import { SkillSource } from "../skills/skills-page";
import { BindingControls, BindingPicker } from "../shared/binding-controls";

export function AgentSkillsPanel({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const bindings = useQuery(agentSkillsQueryOptions(api, workspace.id, agentId));
  const catalogue = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: canManage });
  const bind = useBindAgentSkillMutation(api, workspace.id);
  const unbind = useUnbindAgentSkillMutation(api, workspace.id);
  const pending = bind.isPending || unbind.isPending;
  const rows = bindings.data?.skills;
  const available = catalogue.data?.skills.filter(skill => !rows?.some(binding => binding.skillId === skill.id));
  const error = bind.error ?? unbind.error;

  return (
    <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <h2 className="text-heading font-semibold">{t("skills")}</h2>
      <LoadFeedback queries={canManage ? [bindings, catalogue] : [bindings]} />
      {error && <Callout tone="warning" role="alert">{errorMessage(error)}</Callout>}
      {rows && (rows.length ? <ul className="divide-y divide-divider">
        {rows.map(skill => (
          <li key={skill.skillId} className="flex flex-wrap items-start justify-between gap-2 py-2">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <NavigationLink variant="title" href={paths.skill(workspace.slug, skill.skillId)} className="wrap-anywhere">{skill.name}</NavigationLink>
                <SkillSource kind={skill.sourceKind} />
              </div>
              {skill.description && <p className="whitespace-pre-wrap text-caption text-muted wrap-anywhere">{skill.description}</p>}
            </div>
            <BindingControls name={skill.name} enabled={skill.enabled} pending={pending}
              onToggle={canManage ? enabled => {
                unbind.reset();
                bind.mutate({ agentId, skillId: skill.skillId, enabled });
              } : undefined}
              onRemove={canManage ? () => {
                bind.reset();
                unbind.mutate({ agentId, skillId: skill.skillId });
              } : undefined} />
          </li>
        ))}
      </ul> : <p className="text-muted">{t("agentSkillsEmpty")}</p>)}
      {canManage && rows && available && <BindingPicker options={available} label={t("agentBindSkill")}
        emptyLabel={t("agentSkillsUnavailable")} pending={pending} onBind={(skillId, onSuccess) => {
          unbind.reset();
          bind.mutate({ agentId, skillId, enabled: true }, { onSuccess });
        }} />}
    </section>
  );
}
