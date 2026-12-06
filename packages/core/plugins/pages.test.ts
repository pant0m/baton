import { expect, test } from "vitest";
import { PluginDataSchema, PluginUIPreviewSchema, PluginUISchema, pluginText } from "./pages";

const page = (blocks: readonly unknown[]) => ({ id: "report", title: "Summary", mount: "workspace", rows: [blocks] });
test("parses every supported block and isolates malformed or future blocks", () => {
  const blocks = [
    { type: "number", title: "Total", source: { kind: "issue_stats" } },
    { type: "table", title: "Rows", source: { kind: "issues" } },
    { type: "bar", title: "Status", source: { kind: "issue_stats", group_by: "status" } },
    { type: "trend", title: "Daily", source: { kind: "usage" } },
    { type: "text", markdown: "Notes" },
    { type: "link", title: "Issues", href: "/issues" },
    { type: "newer", title: "Next" }, { type: "number" },
    { type: "link", title: "Invalid", href: "data:text/plain,invalid" },
  ];
  const result = PluginUISchema.parse({ version: 1, pages: [{ ...page([]), rows: [blocks.slice(0, 3), blocks.slice(3, 6), blocks.slice(6)] }] });
  expect(result.pages[0]?.rows.flat().map(block => block.type)).toEqual(["number", "table", "bar", "trend", "text", "link", "unknown", "unknown", "unknown"]);
});
test("isolates invalid pages and limits the page count", () => {
  expect(PluginUISchema.parse({ version: 1, pages: [page([{}, {}, {}, {}]), page([{ type: "text", markdown: "Good" }])] }).pages).toHaveLength(1);
  expect(PluginUISchema.parse({ version: 1, pages: Array(9).fill(page([])) }).pages).toEqual([]);
  expect(PluginUISchema.parse({ version: 2, pages: [] }).pages).toEqual([]);
});

test("page titles use Unicode code points for the same limits as installation", () => {
  const descriptor = { ...page([{ type: "text", markdown: "Ready" }]), title: "🌱".repeat(80) };
  expect(PluginUISchema.parse({ version: 1, pages: [descriptor] }).pages).toHaveLength(1);
  expect(PluginUISchema.parse({ version: 1, pages: [{ ...descriptor, title: descriptor.title + "!" }] }).pages).toHaveLength(0);
});

test("localized text resolves to the UI language, then English, then Chinese", () => {
  const ui = PluginUISchema.parse({ version: 1, pages: [{
    id: "report", mount: "workspace", title: { "zh-CN": "报告", en: "Report" },
    rows: [[{ type: "text", markdown: { "zh-CN": "只有中文" } }, { type: "link", title: { en: "Open" }, href: "/issues" }]],
  }] });
  const [page] = ui.pages;
  expect(pluginText(page?.title, "en")).toBe("Report");
  expect(pluginText(page?.title, "zh-CN")).toBe("报告");
  const [text, link] = page?.rows[0] ?? [];
  expect(text?.type === "text" && pluginText(text.markdown, "en")).toBe("只有中文");
  expect(link?.type === "link" && pluginText(link.title, "zh-CN")).toBe("Open");
  expect(pluginText("Plain", "zh-CN")).toBe("Plain");
  expect(PluginUISchema.parse({ version: 1, pages: [{ ...page, title: { fr: "Rapport" } }] }).pages).toEqual([]);
});

test("tables keep declared columns and future blocks keep their type name", () => {
  const ui = PluginUISchema.parse({ version: 1, pages: [{
    id: "report", mount: "workspace", title: "Report", rows: [[
      { type: "table", title: "Rows", source: { kind: "plugin_data", key: "rows" }, columns: [{ key: "zeta", label: { en: "Last" } }, { key: "alpha" }] },
      { type: "gauge", needle: 3 },
      { type: "gauge", title: { en: "Load" }, needle: 3 },
    ], [{ type: "gauge", title: 7 }]],
  }] });
  const [table, future, titled] = ui.pages[0]?.rows[0] ?? [];
  expect(table?.type === "table" && table.columns?.map(column => column.key)).toEqual(["zeta", "alpha"]);
  expect(future).toEqual({ type: "unknown", name: "gauge" });
  expect(titled).toEqual({ type: "unknown", name: "gauge", title: { en: "Load" } });
  expect(ui.pages[0]?.rows[1]?.[0]).toEqual({ type: "unknown", name: "gauge" });
});

test("plugin data accepts an unwritten key and rejects other shapes", () => {
  expect(PluginDataSchema.parse({ value: null }).value).toBeNull();
  expect(PluginDataSchema.safeParse({ value: 7 }).success).toBe(false);
  expect(PluginDataSchema.safeParse({}).success).toBe(false);
});

test("page previews parse warnings and drop unknown warning codes", () => {
  const preview = PluginUIPreviewSchema.parse({
    ui: { version: 1, pages: [] }, pages_changed: true,
    warnings: [{ field: "a", code: "unsupported_block", value: "gauge" }, { field: "b", code: "from_the_future", value: "x" }],
  });
  expect(preview).toEqual({ ui: { pages: [] }, pagesChanged: true, warnings: [{ field: "a", code: "unsupported_block", value: "gauge" }] });
  expect(PluginUIPreviewSchema.parse({ ui: { version: 1, pages: [] } }).warnings).toEqual([]);
});
