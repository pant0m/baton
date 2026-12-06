import { expect, test } from "vitest";
import { PluginUISchema } from "./pages";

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
