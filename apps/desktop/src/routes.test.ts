import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import { describe, it } from "node:test";
import { workspaceRouteOf } from "./routes.ts";

const webWorkspaceRoutes = join(import.meta.dirname, "../../web/app/[slug]");

/** Every workspace page of the web app, as path segments with a sample value for each parameter. */
function webWorkspacePages(): string[][] {
  const pages: string[][] = [];
  const walk = (dir: string, segments: string[]) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      if (entry.isFile() && entry.name === "page.tsx") pages.push(segments);
      if (!entry.isDirectory()) continue;
      const optionalCatchAll = entry.name.startsWith("[[");
      const segment = entry.name.startsWith("[") ? "sample" : entry.name;
      walk(join(dir, entry.name), optionalCatchAll ? segments : [...segments, segment]);
    }
  };
  walk(webWorkspaceRoutes, []);
  return pages;
}

describe("workspaceRouteOf", () => {
  it("opens a declarative workspace page", () => {
    assert.deepEqual(workspaceRouteOf(["x", "plugin", "report"]), { page: "pluginPage", pluginId: "plugin", pageId: "report" });
    assert.deepEqual(workspaceRouteOf(["x", "plugin", "report", "extra"]), { page: "unknown" });
  });
  it("has a page for every workspace page of the web app", () => {
    const pages = webWorkspacePages();
    assert.ok(pages.length > 20, "the web workspace pages were not found");
    const missing = pages
      .filter(segments => segments.length > 0)
      .filter(segments => ["home", "unknown"].includes(workspaceRouteOf(segments).page))
      .map(segments => `/${segments.join("/")}`);
    assert.deepEqual(missing, []);
  });

  it("opens personal messaging links", () => {
    assert.deepEqual(workspaceRouteOf(["messaging", "bind"]), { page: "messagingBind" });
    assert.deepEqual(workspaceRouteOf(["message-drafts", "draft-1"]), { page: "messageDraft", id: "draft-1" });
  });

  it("opens the documents library, a single document and the dashboard", () => {
    assert.deepEqual(workspaceRouteOf(["docs"]), { page: "docs" });
    assert.deepEqual(workspaceRouteOf(["docs", "doc%2F1"]), { page: "docs", docId: "doc/1" });
    assert.deepEqual(workspaceRouteOf(["docs", "doc%2F1", "history"]), { page: "docHistory", docId: "doc/1" });
    assert.deepEqual(workspaceRouteOf(["dashboard"]), { page: "dashboard" });
  });

  it("keeps the existing pages and their parameters", () => {
    assert.deepEqual(workspaceRouteOf([]), { page: "home" });
    assert.deepEqual(workspaceRouteOf(["issues"]), { page: "issues" });
    assert.deepEqual(workspaceRouteOf(["issues", "CES-7"]), { page: "issue", issue: "CES-7" });
    assert.deepEqual(workspaceRouteOf(["my-issues"]), { page: "myIssues" });
    assert.deepEqual(workspaceRouteOf(["projects", "p%201"]), { page: "project", id: "p 1" });
    assert.deepEqual(workspaceRouteOf(["chats"]), { page: "chats" });
    assert.deepEqual(workspaceRouteOf(["chats", "c1"]), { page: "chats", id: "c1" });
    assert.deepEqual(workspaceRouteOf(["runs", "compare"]), { page: "runCompare" });
    assert.deepEqual(workspaceRouteOf(["runs", "r1"]), { page: "run", id: "r1" });
    assert.deepEqual(workspaceRouteOf(["settings", "workflows", "new"]), { page: "settings" });
  });

  it("reports paths no page claims as unknown", () => {
    for (const segments of [["nope"], ["inbox", "x"], ["issues", "CES-7", "x"], ["runs"], ["dashboard", "x"], ["toString"]]) {
      assert.deepEqual(workspaceRouteOf(segments), { page: "unknown" }, segments.join("/"));
    }
  });
});
