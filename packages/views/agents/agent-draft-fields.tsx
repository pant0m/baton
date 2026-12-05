import type { AgentConversationStarter, SkillSummary } from "@baton/core";
import { Badge, Button, Checkbox, Field, Input, Textarea } from "@baton/ui";
import { t } from "../i18n";
import { LoadFeedback, type LoadQuery } from "../shared/load-feedback";

/** The builder drafts up to three starters; a saved agent may have six. */
export const maxDraftConversationStarters = 3;
export const maxAgentConversationStarters = 6;

/**
 * Splits starter rows into the complete ones, trimmed and ready to send, and the rows still being written.
 * A row with only its title or only its prompt is invalid for saving.
 */
export function splitConversationStarters(rows: readonly AgentConversationStarter[]) {
  const complete: AgentConversationStarter[] = [];
  const incomplete: AgentConversationStarter[] = [];
  let invalid = false;
  for (const row of rows) {
    const label = row.label.trim();
    const prompt = row.prompt.trim();
    if (label && prompt) {
      complete.push({ label, prompt });
    } else {
      incomplete.push(row);
      invalid ||= Boolean(label || prompt);
    }
  }
  return { complete, incomplete, invalid };
}

export function AgentConversationStarterFields({ starters, onChange, max }: {
  starters: readonly AgentConversationStarter[];
  onChange: (starters: AgentConversationStarter[]) => void;
  max: number;
}) {
  const update = (index: number, patch: Partial<AgentConversationStarter>) =>
    onChange(starters.map((starter, position) => position === index ? { ...starter, ...patch } : starter));
  return (
    <fieldset className="grid gap-3 border-t border-divider pt-3">
      <legend className="pr-2 font-medium">{t("agentConversationStarters")}</legend>
      {starters.map((starter, index) => (
        <fieldset key={index} aria-label={t("agentConversationStarterNumber", { number: index + 1 })}
          className="grid min-w-0 gap-2 rounded-control bg-surface-subtle p-2.5">
          <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
            <Field label={t("agentConversationStarterLabel")}>
              {control => <Input {...control} value={starter.label} placeholder={t("agentConversationStarterLabelPlaceholder")}
                onChange={event => update(index, { label: event.target.value })} />}
            </Field>
            <Button variant="ghost" aria-label={t("agentConversationStarterRemoveNumber", { number: index + 1 })}
              onClick={() => onChange(starters.filter((_, position) => position !== index))}>
              {t("agentConversationStarterRemove")}
            </Button>
          </div>
          <Field label={t("agentConversationStarterPrompt")}>
            {control => <Textarea {...control} rows={2} value={starter.prompt} placeholder={t("agentConversationStarterPromptPlaceholder")}
              onChange={event => update(index, { prompt: event.target.value })} />}
          </Field>
        </fieldset>
      ))}
      <Button variant="ghost" className="justify-self-start" disabled={starters.length >= max}
        onClick={() => onChange([...starters, { label: "", prompt: "" }])}>
        {t("agentConversationStarterAdd")}
      </Button>
    </fieldset>
  );
}

/** Workspace skills to bind to a new agent, with the suggested ones marked. */
export function AgentSkillChecklist({ legend, skills, query, suggestedIds, selectedIds, onChange }: {
  legend: string;
  skills: readonly SkillSummary[] | undefined;
  query: LoadQuery;
  suggestedIds: readonly string[];
  selectedIds: readonly string[];
  onChange: (selectedIds: string[]) => void;
}) {
  const suggested = new Set(suggestedIds);
  const unlisted = suggestedIds.filter(id => !skills?.some(skill => skill.id === id));
  const toggle = (id: string, checked: boolean) =>
    onChange(checked ? [...new Set([...selectedIds, id])] : selectedIds.filter(item => item !== id));
  return (
    <fieldset className="grid gap-2 border-t border-divider pt-3">
      <legend className="pr-2 font-medium">{legend}</legend>
      <LoadFeedback queries={[query]} />
      {skills?.map(skill => (
        <label key={skill.id} className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-2.5">
          <span className="mt-0.5 flex">
            <Checkbox checked={selectedIds.includes(skill.id)} onChange={event => toggle(skill.id, event.target.checked)} />
          </span>
          <span className="grid min-w-0 gap-0.5 wrap-anywhere">
            <span className="flex flex-wrap items-center gap-1.5">
              <span className="font-medium text-ink">{skill.name}</span>
              {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
              {suggested.has(skill.id) && <Badge tone="accent">{t("agentSkillSuggestedBadge")}</Badge>}
            </span>
            {skill.description && <span className="text-caption text-muted">{skill.description}</span>}
          </span>
        </label>
      ))}
      {unlisted.map(id => (
        <label key={id} className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-2.5">
          <span className="mt-0.5 flex">
            <Checkbox checked={selectedIds.includes(id)} onChange={event => toggle(id, event.target.checked)} />
          </span>
          <span className="flex flex-wrap items-center gap-1.5 wrap-anywhere">
            <span className="font-medium text-ink">{id}</span>
            <Badge tone="accent">{t("agentSkillSuggestedBadge")}</Badge>
          </span>
        </label>
      ))}
    </fieldset>
  );
}
