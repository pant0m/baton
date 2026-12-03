import { formatDateTimeShort } from "./format";
import { agentMessages } from "./catalog/agents";
import { chatMessages } from "./catalog/chats";
import { collabMessages } from "./catalog/collab";
import { commonMessages } from "./catalog/common";
import { docMessages, englishDocMessages } from "./catalog/docs";
import { englishIssueMessages, issueMessages } from "./catalog/issues";
import { englishProjectMessages, projectMessages } from "./catalog/projects";
import { richMediaMessages } from "./catalog/rich-media";
import { runMessages } from "./catalog/runs";
import { englishSettingsMessages, settingsMessages } from "./catalog/settings-and-runtimes";
import { squadMessages } from "./catalog/squads";
import { usageMessages } from "./catalog/usage";
import { viewMessages } from "./catalog/views";
import { voiceAndSuggestionMessages } from "./catalog/voice-and-suggestions";

export * from "./format";

/** Domain slices of the zh-CN catalog. Each key must live in exactly one slice. */
export const catalogSlices = {
  common: commonMessages,
  docs: docMessages,
  issues: issueMessages,
  projects: projectMessages,
  richMedia: richMediaMessages,
  agents: agentMessages,
  runs: runMessages,
  settings: settingsMessages,
  collab: collabMessages,
  chats: chatMessages,
  squads: squadMessages,
  usage: usageMessages,
  views: viewMessages,
  voiceAndSuggestions: voiceAndSuggestionMessages,
} as const;

type Slices = typeof catalogSlices;
type SliceName = keyof Slices;

/** Keys that appear in more than one slice; a non-empty result fails the assertion below at compile time. */
type DuplicateKeys = {
  [A in SliceName]: { [B in Exclude<SliceName, A>]: Extract<keyof Slices[A], keyof Slices[B]> }[Exclude<SliceName, A>]
}[SliceName];

type AssertNoDuplicateKeys<Duplicates extends never> = Duplicates;
export type CatalogDuplicateKeys = AssertNoDuplicateKeys<DuplicateKeys>;

export const zh: Readonly<typeof commonMessages & typeof docMessages & typeof issueMessages & typeof projectMessages
  & typeof richMediaMessages & typeof agentMessages & typeof runMessages & typeof settingsMessages & typeof collabMessages
  & typeof chatMessages & typeof squadMessages & typeof usageMessages & typeof viewMessages
  & typeof voiceAndSuggestionMessages> = Object.freeze({
  ...commonMessages, ...docMessages, ...issueMessages, ...projectMessages, ...richMediaMessages, ...agentMessages, ...runMessages,
  ...settingsMessages, ...collabMessages, ...chatMessages, ...squadMessages, ...usageMessages, ...viewMessages,
  ...voiceAndSuggestionMessages,
});

export type MessageKey = keyof typeof zh;
export type MessageValues = Readonly<Record<string, string | number>>;

/** Replaces `{name}` placeholders; placeholders without a value stay in the output. */
function interpolate(template: string, values: MessageValues): string {
  return template.replace(/\{(\w+)\}/gu, (placeholder: string, name: string) =>
    Object.hasOwn(values, name) ? String(values[name]) : placeholder);
}

const english: Partial<Record<MessageKey, string>> = { ...englishDocMessages, ...englishIssueMessages, ...englishProjectMessages, ...englishSettingsMessages };

export function t(key: MessageKey, values?: MessageValues): string {
  const template = globalThis.document?.documentElement.lang.startsWith("en") ? english[key] ?? zh[key] : zh[key];
  return values ? interpolate(template, values) : template;
}

export function formatRelativeTime(iso: string, now = Date.now()): string {
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return iso;
  const diffSec = Math.max(0, Math.floor((now - ts) / 1000));
  if (diffSec < 60) return t("inboxRelativeJustNow");
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return t("inboxRelativeMinutes", { count: diffMin });
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) return t("inboxRelativeHours", { count: diffHour });
  const diffDay = Math.floor(diffHour / 24);
  if (diffDay < 30) return t("inboxRelativeDays", { count: diffDay });
  return formatDateTimeShort(iso);
}
