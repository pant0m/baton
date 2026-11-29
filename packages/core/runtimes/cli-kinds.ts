/** Every agent CLI Baton has an adapter for. A runtime may still report a kind newer than this list. */
export const KNOWN_CLI_KINDS = ["pi", "claude", "codex", "grok", "praisonai"] as const;
export type KnownCliKind = (typeof KNOWN_CLI_KINDS)[number];

/** Semantic badge tint. Each known engine has its own so mixed teams read at a glance. */
export type CliKindTone = "info" | "warning" | "success" | "accent" | "danger";
/** Tint for a kind Baton does not know. */
export const UNKNOWN_CLI_KIND_TONE = "neutral";

export interface CliKindDescriptor<K extends KnownCliKind = KnownCliKind> {
  readonly kind: K;
  /** Human-facing product name. */
  readonly label: string;
  readonly tone: CliKindTone;
}

export const CLI_KINDS = {
  pi: { kind: "pi", label: "Pi", tone: "info" },
  claude: { kind: "claude", label: "Claude Code", tone: "warning" },
  codex: { kind: "codex", label: "Codex", tone: "success" },
  grok: { kind: "grok", label: "Grok", tone: "accent" },
  praisonai: { kind: "praisonai", label: "PraisonAI", tone: "danger" },
} as const satisfies { readonly [K in KnownCliKind]: CliKindDescriptor<K> };

const known: ReadonlySet<string> = new Set(KNOWN_CLI_KINDS);

export function isKnownCliKind(cliKind: string): cliKind is KnownCliKind {
  return known.has(cliKind);
}

/** Product name for a runtime's CLI kind; unknown kinds show exactly as reported. */
export function cliKindLabel(cliKind: string): string {
  return isKnownCliKind(cliKind) ? CLI_KINDS[cliKind].label : cliKind;
}

export function cliKindTone(cliKind: string): CliKindTone | typeof UNKNOWN_CLI_KIND_TONE {
  return isKnownCliKind(cliKind) ? CLI_KINDS[cliKind].tone : UNKNOWN_CLI_KIND_TONE;
}
