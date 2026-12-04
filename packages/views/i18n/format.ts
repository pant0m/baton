// Locale formatters for the zh-CN interface. Intl formatters are costly to build, so each one is created once here.
const locale = "zh-CN";

const dateTimeMedium = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "medium" });
const dateTimeShort = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" });
const timeShort = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
// Usage rows are keyed by UTC calendar day, so their labels must not shift with the viewer's time zone.
const utcMonthDay = new Intl.DateTimeFormat(locale, { month: "long", day: "numeric", timeZone: "UTC" });
const utcShortDate = new Intl.DateTimeFormat(locale, { month: "numeric", day: "numeric", timeZone: "UTC" });
const integer = new Intl.NumberFormat(locale);
const oneDecimal = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 });
// Costs are reported in USD, so they use the dollar convention rather than the interface locale.
const usd = new Intl.NumberFormat("en-US", {
  style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4,
});

type DateInput = Date | string | number;
const toDate = (value: DateInput) => (value instanceof Date ? value : new Date(value));

/** Medium date with seconds, e.g. `2026年11月29日 08:05:09`. */
export function formatDateTime(value: DateInput): string {
  return dateTimeMedium.format(toDate(value));
}

/** Medium date with hours and minutes, e.g. `2026年11月29日 08:05`. */
export function formatDateTimeShort(value: DateInput): string {
  return dateTimeShort.format(toDate(value));
}

export function formatTimeShort(value: DateInput): string {
  return timeShort.format(toDate(value));
}

export function formatChatListDate(value: DateInput, today = new Date()): string {
  const date = toDate(value);
  const year = date.getFullYear();
  const month = date.getMonth();
  const day = date.getDate();
  if (year !== today.getFullYear()) return `${year}/${month + 1}/${day}`;
  if (month === today.getMonth() && day === today.getDate()) return formatTimeShort(date);
  return `${month + 1}/${day}`;
}

/** UTC calendar day with a spelled-out month, e.g. `11月29日`. */
export function formatUtcMonthDay(value: DateInput): string {
  return utcMonthDay.format(toDate(value));
}

/** UTC calendar day in numeric form, e.g. `11/29`. */
export function formatUtcShortDate(value: DateInput): string {
  return utcShortDate.format(toDate(value));
}

/** Integer counts such as runs and tokens, with locale digit grouping. */
export function formatCount(value: number): string {
  return integer.format(value);
}

export function formatUsd(value: number): string {
  return usd.format(value);
}

const byteUnits = ["B", "KiB", "MiB"] as const;

/** Binary byte size up to MiB with at most one decimal, e.g. `1.5 KiB`. */
export function formatByteSize(bytes: number): string {
  const unit = bytes >= 1024 ** 2 ? 2 : Number(bytes >= 1024);
  return `${oneDecimal.format(bytes / (1024 ** unit))} ${byteUnits[unit]}`;
}
