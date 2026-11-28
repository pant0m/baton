import { describe, expect, it } from "vitest";
import { catalogSlices, t, zh } from "./index";

describe("zh-CN catalog", () => {
  it("keeps every key in exactly one catalog slice", () => {
    const owners = new Map<string, string[]>();
    for (const [slice, messages] of Object.entries(catalogSlices)) {
      for (const key of Object.keys(messages)) owners.set(key, [...(owners.get(key) ?? []), slice]);
    }
    const duplicates = [...owners].filter(([, slices]) => slices.length > 1);
    expect(duplicates).toEqual([]);
    expect(Object.keys(zh)).toHaveLength(owners.size);
  });

  it("keeps the strings that previously shared a key apart", () => {
    expect(t("runFailed")).toBe("失败");
    expect(t("runEventFailed")).toBe("运行失败");
    expect(t("runTriggerRetry")).toBe("重试");
  });

  it("interpolates placeholders", () => {
    expect(t("squadMemberBreakdown", { agents: 2, members: 3 })).toBe("2 智能体 · 3 成员");
    expect(t("viewMenuActive", { name: "本周" })).toBe("视图：本周");
  });

  it("keeps placeholders that have no value", () => {
    expect(t("squadMemberBreakdown", { agents: 2 })).toBe("2 智能体 · {members} 成员");
    expect(t("viewMenuActive")).toBe("视图：{name}");
  });
});
