import { expect, test } from "vitest";
import { RankedCell, cellText, pluginTableColumns, sortPluginRows } from "./plugin-table";

test("columns follow the declaration, then the first row's key order", () => {
  const rows = [{ zeta: 1, alpha: 2 }, { mid: 3, alpha: 4 }];
  expect(pluginTableColumns(rows, undefined, "en")).toEqual([
    { key: "zeta", label: "zeta" }, { key: "alpha", label: "alpha" }, { key: "mid", label: "mid" },
  ]);
  expect(pluginTableColumns(rows, [{ key: "mid", label: { en: "Middle", "zh-CN": "中" } }, { key: "zeta" }], "zh-CN")).toEqual([
    { key: "mid", label: "中" }, { key: "zeta", label: "zeta" },
  ]);
});

test("ranked cells sort by their rank, other cells by natural text order", () => {
  const priority = (text: string, rank: number) => ({ priority: new RankedCell(text, rank) });
  const rows = [priority("Low", 3), priority("High", 1), priority("Urgent", 0), priority("Medium", 2)];
  expect(sortPluginRows(rows, "priority", "ascending", "en").map(row => cellText(row.priority))).toEqual(["Urgent", "High", "Medium", "Low"]);
  expect(sortPluginRows(rows, "priority", "descending", "en").map(row => cellText(row.priority))).toEqual(["Low", "Medium", "High", "Urgent"]);
  const numbers = [{ n: "item 10" }, { n: "item 9" }, { n: null }];
  expect(sortPluginRows(numbers, "n", "ascending", "en").map(row => cellText(row.n))).toEqual(["", "item 9", "item 10"]);
  expect(cellText({ nested: true })).toBe('{"nested":true}');
});
