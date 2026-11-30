import { agentSkillsQueryOptions, paths, skillsQueryOptions, useBindAgentSkillMutation, useUnbindAgentSkillMutation } from "@baton/core";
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

export function AgentSkillsPanel({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const bindings = useQuery(agentSkillsQueryOptions(api, workspace.id, agentId));
  const catalogue = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: canManage });
  const bind = useBindAgentSkillMutation(api, workspace.id);
  const unbind = useUnbindAgentSkillMutation(api, workspace.id);
  const [managing, setManaging] = useState(false);
  const [adding, setAdding] = useState(false);
  const pending = bind.isPending || unbind.isPending;
  const rows = bindings.data?.skills;
  const available = catalogue.data?.skills.filter(skill => !rows?.some(binding => binding.skillId === skill.id));
  const error = bind.error ?? unbind.error;
  const showPicker = Boolean(canManage && rows && available && (adding || rows.length === 0));

  return (
    <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="flex items-center gap-2 text-heading font-semibold">
          <span>{t("skills")}</span>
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
    </section>
  );
}
