import { createApiClient, PluginPageSchema } from "@baton/core";
import { screen, fireEvent, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { activateLanguage, t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { setup, me, workspace } from "../test-support";
import { AuthGuard } from "./auth-guard";
import { PluginPageContent } from "./plugin-page";

test("renders the six blocks and keeps working blocks visible when a source fails", async () => {
  const page = PluginPageSchema.parse({
    id: "report", title: "Report", mount: "project", rows: [
      [{ type: "number", title: "Issues", source: { kind: "issue_stats" } }, { type: "bar", title: "Status", source: { kind: "issue_stats", group_by: "status" } }],
      [{ type: "table", title: "Results", source: { kind: "plugin_data", key: "results" } }, { type: "trend", title: "Daily", source: { kind: "plugin_data", key: "daily" } }],
      [{ type: "text", markdown: "**Complete** ![remote](https://media.example.test/assets)" }, { type: "link", title: "Read", href: "https://example.test/report" }],
      [{ type: "number", title: "Missing", source: { kind: "plugin_data", key: "missing" } }, { type: "future" }, { type: "gauge", title: "Load" }],
      [{ type: "number", title: "Broken", source: { kind: "plugin_data", key: "broken" } }],
    ]
  });
  const scopes: (string | null)[] = [];
  const api = createApiClient({
    baseUrl: "https://baton.test", fetch: async input => {
      const url = new URL(String(input));
      if (url.pathname.endsWith("/aggregate") || url.pathname.includes("/data/")) {
        scopes.push(url.searchParams.get("project_id"));
      }
      if (url.pathname.endsWith("/aggregate")) return Response.json({ total: 7, groups: [{ key: "todo", count: 7 }] });
      if (url.pathname.endsWith("/results")) return Response.json({ value: [{ name: "Blue" }, { name: "Green" }] });
      if (url.pathname.endsWith("/daily")) return Response.json({ value: [{ date: "2026-01-01", value: 4 }] });
      if (url.pathname.endsWith("/missing")) return Response.json({ value: null });
      return Response.json({ error: "unavailable", code: "internal" }, { status: 500 });
    }
  });
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><PluginPageContent page={page} pluginId="plugin" projectId="project" /></WorkspaceGuard></AuthGuard>, { api, cachedMe: me });
  expect(await screen.findByText("7", { selector: "p" })).toBeTruthy();
  expect(await screen.findByRole("group", { name: "Status" })).toBeTruthy();
  expect(await screen.findByRole("img", { name: "Daily" })).toBeTruthy();
  expect(screen.getByText("Complete").tagName).toBe("STRONG");
  expect(screen.queryByRole("img", { name: "remote" })).toBeNull();
  expect(screen.getByRole("link", { name: "Read" }).getAttribute("target")).toBe("_blank");
  const broken = screen.getByRole("heading", { name: "Broken" }).parentElement;
  expect(await within(broken!).findByRole("alert")).toBeTruthy();
  const missing = screen.getByRole("heading", { name: "Missing" }).parentElement;
  expect(await within(missing!).findByText(t("pluginPageNoData"))).toBeTruthy();
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(screen.getAllByText(t("pluginBlockUnsupported"))).toHaveLength(2);
  const future = screen.getByRole("heading", { name: "Load" }).parentElement;
  expect(within(future!).getByText(t("pluginBlockUnsupported"))).toBeTruthy();
  const table = await screen.findByRole("table", { name: "Results" });
  fireEvent.change(screen.getByRole("searchbox"), { target: { value: "green" } });
  expect(within(table).queryByText("Blue")).toBeNull();
  expect(within(table).getByText("Green")).toBeTruthy();
  expect(scopes.length).toBeGreaterThanOrEqual(6);
  expect(new Set(scopes)).toEqual(new Set(["project"]));
});

test("renders localized text, author column order, bar values and shape hints, and drops script text", async () => {
  await activateLanguage("en");
  try {
    const page = PluginPageSchema.parse({
      id: "report", title: { "zh-CN": "报告", en: "Report" }, mount: "workspace", rows: [
        [{ type: "text", markdown: { "zh-CN": "中文说明", en: "Read <script>alert('x')</script>this <style>p { color: red }</style>note" } }],
        [{ type: "table", title: { "zh-CN": "结果", en: "Results" }, source: { kind: "plugin_data", key: "rows" } },
          { type: "table", title: "Declared", source: { kind: "plugin_data", key: "rows" },
            columns: [{ key: "alpha", label: { "zh-CN": "甲", en: "First" } }, { key: "zeta" }] }],
        [{ type: "bar", title: "Bars", source: { kind: "plugin_data", key: "bars" } },
          { type: "number", title: "Shape", source: { kind: "plugin_data", key: "shape" } }],
      ]
    });
    const api = createApiClient({
      baseUrl: "https://baton.test", fetch: async input => {
        const url = new URL(String(input));
        if (url.pathname.endsWith("/rows")) return new Response('{"value":[{"zeta":"z1","alpha":"a1","mid":"m1"}]}', { headers: { "content-type": "application/json" } });
        if (url.pathname.endsWith("/bars")) return Response.json({ value: [{ label: "Open", value: 12 }, { label: "Closed", value: 30 }] });
        return Response.json({ value: { count: 7 } });
      }
    });
    setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><PluginPageContent page={page} pluginId="plugin" /></WorkspaceGuard></AuthGuard>, { api, cachedMe: me });
    expect(await screen.findByText(/Read/)).toBeTruthy();
    expect(screen.queryByText(/alert/)).toBeNull();
    expect(screen.queryByText(/color: red/)).toBeNull();
    expect(screen.queryByText("中文说明")).toBeNull();
    const results = await screen.findByRole("table", { name: "Results" });
    expect(within(results).getAllByRole("columnheader").map(cell => cell.textContent)).toEqual(["zeta", "alpha", "mid"]);
    const declared = await screen.findByRole("table", { name: "Declared" });
    expect(within(declared).getAllByRole("columnheader").map(cell => cell.textContent)).toEqual(["First", "zeta"]);
    expect(results.closest("[data-plugin-table-scroll]")).toBeTruthy();
    const bars = await screen.findByRole("group", { name: "Bars" });
    expect(within(bars).getByText("12", { selector: "[data-bar-value]" })).toBeTruthy();
    expect(within(bars).getByText("30", { selector: "[data-bar-value]" })).toBeTruthy();
    // Axis labels may be cut short; the full label stays available on hover.
    expect(within(bars).getByText("Closed", { selector: "[data-bar-label]" }).getAttribute("title")).toBe("Closed");
    const shape = screen.getByRole("heading", { name: "Shape" }).parentElement;
    expect((await within(shape!).findByRole("alert")).textContent).toBe(t("pluginBlockShapeNumber"));
  } finally {
    await activateLanguage("zh-CN");
  }
});
