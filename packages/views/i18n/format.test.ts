import { describe, expect, it } from "vitest";
import {
  formatByteSize, formatCount, formatDateTime, formatDateTimeShort, formatUsd, formatUtcMonthDay, formatUtcShortDate,
} from "./format";

describe("locale formatters", () => {
  const instant = "2026-11-29T08:05:09Z";

  it("formats date-times with the zh-CN medium date style", () => {
    const options = { dateStyle: "medium", timeStyle: "medium" } as const;
    expect(formatDateTime(instant)).toBe(new Intl.DateTimeFormat("zh-CN", options).format(new Date(instant)));
    expect(formatDateTime(new Date(instant))).toBe(formatDateTime(Date.parse(instant)));
    expect(formatDateTimeShort(instant))
      .toBe(new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short" }).format(new Date(instant)));
  });

  it("formats usage days in UTC regardless of the local time zone", () => {
    const midnight = new Date("2026-11-29T00:00:00Z");
    expect(formatUtcMonthDay(midnight)).toBe("11月29日");
    expect(formatUtcShortDate(midnight)).toBe("11/29");
  });

  it("groups integer counts and keeps USD costs to four decimals", () => {
    expect(formatCount(1_234_567)).toBe("1,234,567");
    expect(formatUsd(1.5)).toBe("$1.50");
    expect(formatUsd(0.123456)).toBe("$0.1235");
  });

  it("scales byte sizes to binary units", () => {
    expect(formatByteSize(512)).toBe("512 B");
    expect(formatByteSize(1536)).toBe("1.5 KiB");
    expect(formatByteSize(5 * 1024 ** 2)).toBe("5 MiB");
  });
});
