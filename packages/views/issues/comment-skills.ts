import type { AgentSkill } from "@baton/core";
import type { SkillSlashOption } from "../shared/unified-composer-popover";

/**
 * Skills a comment can point its routed agents at. A bare slash offers nothing,
 * so typing a path or a stray slash does not open a menu.
 */
export function commentSkillOptions(
  term: string,
  lists: readonly (readonly Pick<AgentSkill, "skillId" | "name" | "description" | "enabled">[])[],
): SkillSlashOption[] {
  const needle = term.trim().toLowerCase();
  if (!needle) return [];
  const seen = new Set<string>();
  const options: SkillSlashOption[] = [];
  for (const skill of lists.flat()) {
    if (!skill.enabled || seen.has(skill.skillId)) continue;
    if (!skill.name.toLowerCase().includes(needle) && !skill.description.toLowerCase().includes(needle)) continue;
    seen.add(skill.skillId);
    options.push({ id: skill.skillId, name: skill.name, description: skill.description });
  }
  return options;
}
