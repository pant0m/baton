import { createApiClient, PluginPageSchema } from "@baton/core";
import { screen, fireEvent, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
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
      [{ type: "number", title: "Missing", source: { kind: "plugin_data", key: "missing" } }, { type: "future" }],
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
      if (url.pathname.endsWith("/missing")) return Response.json({ error: "not found", code: "not_found" }, { status: 404 });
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
  expect(screen.getByText(t("pluginBlockUnsupported"))).toBeTruthy();
  const table = await screen.findByRole("table", { name: "Results" });
  fireEvent.change(screen.getByRole("searchbox"), { target: { value: "green" } });
  expect(within(table).queryByText("Blue")).toBeNull();
  expect(within(table).getByText("Green")).toBeTruthy();
  expect(scopes.length).toBeGreaterThanOrEqual(6);
  expect(new Set(scopes)).toEqual(new Set(["project"]));
});
