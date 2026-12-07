/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { catalogSlices, t, zh } from "./index";
import { englishCatalogSlices } from "./catalog/en";

const repoRoot = join(import.meta.dirname, "../../..");
const skippedDirs = new Set(["node_modules", ".next", ".turbo", "dist", "coverage", "catalog"]);

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return skippedDirs.has(entry.name) ? [] : sources(path);
    return /\.(?:ts|tsx|mjs)$/u.test(entry.name) ? [readFileSync(path, "utf8")] : [];
  });
}

describe("English catalog", () => {
  const placeholders = (message: string) => Array.from(message.matchAll(/\{(\w+)\}/gu), ([, name]) => name).sort();

  it("translates every slice without changing its keys or placeholders", () => {
    expect(Object.keys(englishCatalogSlices).sort()).toEqual(Object.keys(catalogSlices).sort());
    for (const [slice, messages] of Object.entries(catalogSlices)) {
      const english: Record<string, string> = englishCatalogSlices[slice as keyof typeof catalogSlices];
      expect(Object.keys(english).sort(), slice).toEqual(Object.keys(messages).sort());
      for (const [key, chinese] of Object.entries(messages)) {
        const translation = english[key]!;
        expect(translation.trim(), key).not.toBe("");
        expect(translation, key).not.toMatch(/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\u3000-\u303f\uff01-\uff60]/u);
        expect(placeholders(translation), key).toEqual(placeholders(chinese));
        for (const [, parameter] of translation.matchAll(/\[(\w+)\|/gu)) {
          expect(placeholders(translation), key).toContain(parameter);
        }
      }
    }
  });
});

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

  it("names every pull request state in Chinese", () => {
    for (const key of ["issuePrStateOpen", "issuePrStateDraft", "issuePrStateMerged", "issuePrStateClosed", "issuePrStateUnknown"] as const) {
      expect(t(key), key).toMatch(/\p{Script=Han}/u);
    }
  });

  it("interpolates placeholders", () => {
    expect(t("squadMemberBreakdown", { agents: 2, members: 3 })).toBe("2 智能体 · 3 成员");
    expect(t("viewMenuActive", { name: "本周" })).toBe("视图：本周");
  });

  it("keeps placeholders that have no value", () => {
    expect(t("squadMemberBreakdown", { agents: 2 })).toBe("2 智能体 · {members} 成员");
    expect(t("viewMenuActive")).toBe("视图：{name}");
  });

  it("has no dead keys: every key is referenced by name in packages/views, apps/web, apps/desktop/src or e2e", () => {
    // Keys are always written out in full (no `t(\`prefix${kind}\`)`), so a key that no source names is unused.
    const code = ["packages/views", "apps/web", "apps/desktop/src", "e2e"].flatMap(dir => sources(join(repoRoot, dir))).join("\n");
    const referenced = new Set(code.match(/\b[a-z][A-Za-z0-9]*\b/gu));
    expect(Object.keys(zh).filter(key => !referenced.has(key))).toEqual([]);
  });
});
