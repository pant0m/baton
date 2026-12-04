import { zh, type MessageKey } from "./catalog/zh";
import { formatCount, formatDateTimeShort } from "./format";
import { englishMessage, getLanguage } from "./language";

export { catalogSlices, zh, type CatalogDuplicateKeys, type MessageKey } from "./catalog/zh";
export * from "./format";
export { activateLanguage, detectLanguage, getLanguage, loadLanguage } from "./language";
export { useLanguage } from "./use-language";

export type MessageValues = Readonly<Record<string, string | number>>;

/** Replaces `{name}` placeholders; placeholders without a value stay in the output. */
function interpolate(template: string, values: MessageValues): string {
  return template.replace(/\{(\w+)\}/gu, (placeholder: string, name: string) => {
    if (!Object.hasOwn(values, name)) return placeholder;
    const value = values[name]!;
    return typeof value === "number" ? formatCount(value) : value;
  });
}

const englishPlural = new Intl.PluralRules("en");

export function t(key: MessageKey, values?: MessageValues): string {
  const english = getLanguage() === "en" ? englishMessage(key) : undefined;
  // English templates can inflect a word or phrase with [parameter|one|other].
  const template = english?.replace(/\[(\w+)\|([^|\]]+)\|([^\]]+)\]/gu,
    (_match: string, name: string, one: string, other: string) => englishPlural.select(Number(values?.[name])) === "one" ? one : other) ?? zh[key];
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
