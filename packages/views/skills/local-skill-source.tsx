import { Badge, type BadgeTone } from "@baton/ui";
import { t } from "../i18n";

export const LOCAL_SKILL_SOURCE_ORDER = [
  "claude", "antigravity", "codex", "pi", "cursor", "opencode", "agents", "local",
] as const;

const sourceTones: Readonly<Record<string, BadgeTone>> = {
  claude: "warning",
  antigravity: "info",
  codex: "success",
  pi: "info",
  cursor: "accent",
  opencode: "accent",
  agents: "neutral",
  local: "neutral",
};

const cliKindMatchingSources: Readonly<Record<string, readonly string[]>> = {
  claude: ["claude", "agents"],
  antigravity: ["antigravity", "agents"],
  codex: ["codex", "agents"],
  pi: ["pi", "agents"],
  cursor_cli: ["cursor", "agents"],
  opencode: ["opencode", "agents"],
};

export function localSkillSourceLabel(source: string): string {
  switch (source) {
    case "claude": return "Claude Code";
    case "antigravity": return "Antigravity";
    case "codex": return "Codex";
    case "pi": return "Pi";
    case "cursor": return "Cursor";
    case "opencode": return "OpenCode";
    case "agents": return t("skillLocalSourceAgents");
    case "local": return t("skillLocalSourceLocal");
    default: return source;
  }
}

export function localSkillSourceTone(source: string): BadgeTone {
  return sourceTones[source] ?? "neutral";
}

export function LocalSkillSourceBadge({ source }: { source: string }) {
  if (!source) return null;
  return <Badge tone={localSkillSourceTone(source)}>{localSkillSourceLabel(source)}</Badge>;
}

/**
 * Returns the local skill sources auto-loaded by a runtime's CLI kind, or `null` when
 * the CLI kind is unknown/other (meaning all discovered local skills should be shown).
 */
export function matchingLocalSkillSources(cliKind: string): readonly string[] | null {
  return cliKindMatchingSources[cliKind] ?? null;
}

export function isLocalSkillMatchingCli(source: string, cliKind: string): boolean {
  const allowed = matchingLocalSkillSources(cliKind);
  if (allowed === null || source === "") return true;
  return allowed.includes(source);
}

/** Distinct non-empty candidate sources in a stable, human-friendly order. */
export function orderedLocalSkillSources(sources: readonly string[]): string[] {
  const present = new Set(sources.filter(Boolean));
  const known = LOCAL_SKILL_SOURCE_ORDER.filter(source => present.has(source));
  const extras = [...present].filter(source => !(LOCAL_SKILL_SOURCE_ORDER as readonly string[]).includes(source)).sort();
  return [...known, ...extras];
}
