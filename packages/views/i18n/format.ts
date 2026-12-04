import type { InterfaceLanguage } from "@baton/core";
import { getLanguage } from "./language";

function createFormatters(locale: InterfaceLanguage) {
  return {
    dateTimeMedium: new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "medium" }),
    dateTimeShort: new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" }),
    timeShort: new Intl.DateTimeFormat(locale, locale === "zh-CN"
      ? { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }
      : { timeStyle: "short" }),
    day: new Intl.DateTimeFormat(locale, { month: "numeric", day: "numeric" }),
    fullDay: new Intl.DateTimeFormat(locale, { year: "numeric", month: "numeric", day: "numeric" }),
    // Usage rows are keyed by UTC calendar day, independent of the viewer's time zone.
    utcMonthDay: new Intl.DateTimeFormat(locale, { month: "long", day: "numeric", timeZone: "UTC" }),
    utcShortDate: new Intl.DateTimeFormat(locale, { month: "numeric", day: "numeric", timeZone: "UTC" }),
    calendarDate: new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeZone: "UTC" }),
    utcMonth: new Intl.DateTimeFormat(locale, { month: "short", timeZone: "UTC" }),
    number: new Intl.NumberFormat(locale),
    oneDecimal: new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }),
    usd: new Intl.NumberFormat(locale, {
      style: "currency", currency: "USD", currencyDisplay: "narrowSymbol", minimumFractionDigits: 2, maximumFractionDigits: 4,
    }),
  };
}

const localized = new Map<InterfaceLanguage, ReturnType<typeof createFormatters>>();

function formatters() {
  const language = getLanguage();
  const cached = localized.get(language);
  if (cached) return cached;
  const created = createFormatters(language);
  localized.set(language, created);
  return created;
}

type DateInput = Date | string | number;
const toDate = (value: DateInput) => (value instanceof Date ? value : new Date(value));

/** Medium date with seconds, e.g. `2026年11月29日 08:05:09`. */
export function formatDateTime(value: DateInput): string {
  return formatters().dateTimeMedium.format(toDate(value));
}

/** Medium date with hours and minutes, e.g. `2026年11月29日 08:05`. */
export function formatDateTimeShort(value: DateInput): string {
  return formatters().dateTimeShort.format(toDate(value));
}

export function formatTimeShort(value: DateInput): string {
  return formatters().timeShort.format(toDate(value));
}

export function formatChatListDate(value: DateInput, today = new Date()): string {
  const date = toDate(value);
  const year = date.getFullYear();
  const month = date.getMonth();
  const day = date.getDate();
  if (year !== today.getFullYear()) return formatters().fullDay.format(date);
  if (month === today.getMonth() && day === today.getDate()) return formatTimeShort(date);
  return formatters().day.format(date);
}

/** UTC calendar day with a spelled-out month, e.g. `11月29日`. */
export function formatUtcMonthDay(value: DateInput): string {
  return formatters().utcMonthDay.format(toDate(value));
}

/** UTC calendar day in numeric form, e.g. `11/29`. */
export function formatUtcShortDate(value: DateInput): string {
  return formatters().utcShortDate.format(toDate(value));
}

export function formatUtcMonth(value: DateInput): string {
  return formatters().utcMonth.format(toDate(value));
}

/** Formats a calendar date stored without a time zone. */
export function formatCalendarDate(value: string): string {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? formatters().calendarDate.format(parsed) : value;
}

/** Integer counts such as runs and tokens, with locale digit grouping. */
export function formatCount(value: number): string {
  return formatters().number.format(value);
}

export function formatUsd(value: number): string {
  return formatters().usd.format(value);
}

const byteUnits = ["B", "KiB", "MiB"] as const;

/** Binary byte size up to MiB with at most one decimal, e.g. `1.5 KiB`. */
export function formatByteSize(bytes: number): string {
  const unit = bytes >= 1024 ** 2 ? 2 : Number(bytes >= 1024);
  return `${formatters().oneDecimal.format(bytes / (1024 ** unit))} ${byteUnits[unit]}`;
}
