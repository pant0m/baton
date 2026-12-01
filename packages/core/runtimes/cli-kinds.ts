/** Every agent CLI Baton has an adapter for. A runtime may still report a kind newer than this list. */
export const KNOWN_CLI_KINDS = [
  "pi", "claude", "codex", "grok", "praisonai",
  "opencode", "gemini", "cursor_cli", "qwen", "copilot", "cline", "amp", "kiro", "antigravity",
  "kimi", "traecli", "qoder", "qoderclicn", "codebuddy", "codearts", "deveco", "zcode", "mcode", "dsh",
  "qwenpaw", "omp", "hermes", "openclaw", "zeroclaw", "droid", "devin", "reasonix", "dim", "muse",
] as const;
export type KnownCliKind = (typeof KNOWN_CLI_KINDS)[number];

/** Prefix used by dynamic custom runtime wrapper profiles (`prof_<slug>`). */
export const PROFILE_CLI_KIND_PREFIX = "prof_";

/** Semantic badge tint. Shared across engines in the runtime picker. */
export type CliKindTone = "info" | "warning" | "success" | "accent" | "danger";
/** Tint for a kind Baton does not know. */
export const UNKNOWN_CLI_KIND_TONE = "neutral";

export interface CliKindDescriptor<K extends KnownCliKind = KnownCliKind> {
  readonly kind: K;
  /** Human-facing product name. */
  readonly label: string;
  readonly tone: CliKindTone;
}

export interface CliKindProfileInfo {
  readonly slug?: string;
  readonly runtimeKey?: string;
  readonly runtime_key?: string;
  readonly name: string;
  readonly protocolFamily?: string;
  readonly protocol_family?: string;
}

export const CLI_KINDS = {
  pi: { kind: "pi", label: "Pi", tone: "info" },
  claude: { kind: "claude", label: "Claude Code", tone: "warning" },
  codex: { kind: "codex", label: "Codex", tone: "success" },
  grok: { kind: "grok", label: "Grok", tone: "accent" },
  praisonai: { kind: "praisonai", label: "PraisonAI", tone: "danger" },
  opencode: { kind: "opencode", label: "OpenCode", tone: "accent" },
  gemini: { kind: "gemini", label: "Gemini CLI", tone: "info" },
  cursor_cli: { kind: "cursor_cli", label: "Cursor CLI", tone: "accent" },
  qwen: { kind: "qwen", label: "Qwen Code", tone: "success" },
  copilot: { kind: "copilot", label: "GitHub Copilot", tone: "info" },
  cline: { kind: "cline", label: "Cline", tone: "warning" },
  amp: { kind: "amp", label: "Amp", tone: "danger" },
  kiro: { kind: "kiro", label: "Kiro CLI", tone: "accent" },
  antigravity: { kind: "antigravity", label: "Antigravity", tone: "info" },
  kimi: { kind: "kimi", label: "Kimi Code", tone: "info" },
  traecli: { kind: "traecli", label: "Trae CLI", tone: "accent" },
  qoder: { kind: "qoder", label: "Qoder CLI", tone: "success" },
  qoderclicn: { kind: "qoderclicn", label: "Qoder CLI CN", tone: "success" },
  codebuddy: { kind: "codebuddy", label: "CodeBuddy", tone: "info" },
  codearts: { kind: "codearts", label: "CodeArts", tone: "warning" },
  deveco: { kind: "deveco", label: "DevEco Code", tone: "warning" },
  zcode: { kind: "zcode", label: "ZCode", tone: "accent" },
  mcode: { kind: "mcode", label: "MiniMax Code", tone: "danger" },
  dsh: { kind: "dsh", label: "DeepSeek CLI", tone: "info" },
  qwenpaw: { kind: "qwenpaw", label: "QwenPaw", tone: "success" },
  omp: { kind: "omp", label: "Oh-My-Pi", tone: "info" },
  hermes: { kind: "hermes", label: "Hermes", tone: "accent" },
  openclaw: { kind: "openclaw", label: "OpenClaw", tone: "warning" },
  zeroclaw: { kind: "zeroclaw", label: "ZeroClaw", tone: "warning" },
  droid: { kind: "droid", label: "Factory Droid", tone: "danger" },
  devin: { kind: "devin", label: "Devin CLI", tone: "accent" },
  reasonix: { kind: "reasonix", label: "Reasonix", tone: "info" },
  dim: { kind: "dim", label: "Dim CLI", tone: "success" },
  muse: { kind: "muse", label: "Muse Code", tone: "accent" },
} as const satisfies { readonly [K in KnownCliKind]: CliKindDescriptor<K> };

const known: ReadonlySet<string> = new Set(KNOWN_CLI_KINDS);

export function isKnownCliKind(cliKind: string): cliKind is KnownCliKind {
  return known.has(cliKind);
}

/** Whether a runtime CLI kind identifies a custom runtime wrapper profile (`prof_<slug>`). */
export function isProfileCliKind(kind: string): boolean {
  return kind.startsWith(PROFILE_CLI_KIND_PREFIX);
}

export function profileCliKind(slug: string): string {
  return `${PROFILE_CLI_KIND_PREFIX}${slug}`;
}

export function profileSlugFromCliKind(cliKind: string): string | null {
  if (!isProfileCliKind(cliKind)) return null;
  const slug = cliKind.slice(PROFILE_CLI_KIND_PREFIX.length);
  return slug || null;
}

function findProfileInfo(
  cliKind: string,
  profiles: unknown,
): CliKindProfileInfo | undefined {
  if (!Array.isArray(profiles) || !isProfileCliKind(cliKind)) return undefined;
  const slug = cliKind.slice(PROFILE_CLI_KIND_PREFIX.length);
  return (profiles as readonly CliKindProfileInfo[]).find((profile) => {
    const key = profile.runtimeKey ?? profile.runtime_key;
    return key === cliKind || (slug !== "" && profile.slug === slug);
  });
}

/** Product name for a runtime's CLI kind; resolves custom `prof_<slug>` profiles gracefully. */
export function cliKindLabel(cliKind: string, profiles?: readonly CliKindProfileInfo[]): string;
export function cliKindLabel(cliKind: string, index: number, array: readonly string[]): string;
export function cliKindLabel(cliKind: string, profiles?: readonly CliKindProfileInfo[] | number): string {
  if (isKnownCliKind(cliKind)) return CLI_KINDS[cliKind].label;
  const matched = findProfileInfo(cliKind, profiles);
  if (matched?.name) return matched.name;
  const slug = profileSlugFromCliKind(cliKind);
  return slug ?? cliKind;
}

export function cliKindTone(
  cliKind: string,
  profiles?: readonly CliKindProfileInfo[],
): CliKindTone | typeof UNKNOWN_CLI_KIND_TONE;
export function cliKindTone(
  cliKind: string,
  index: number,
  array: readonly string[],
): CliKindTone | typeof UNKNOWN_CLI_KIND_TONE;
export function cliKindTone(
  cliKind: string,
  profiles?: readonly CliKindProfileInfo[] | number,
): CliKindTone | typeof UNKNOWN_CLI_KIND_TONE {
  if (isKnownCliKind(cliKind)) return CLI_KINDS[cliKind].tone;
  if (isProfileCliKind(cliKind)) {
    const matched = findProfileInfo(cliKind, profiles);
    const family = matched?.protocolFamily ?? matched?.protocol_family;
    if (family && isKnownCliKind(family)) return CLI_KINDS[family].tone;
    return "accent";
  }
  return UNKNOWN_CLI_KIND_TONE;
}
