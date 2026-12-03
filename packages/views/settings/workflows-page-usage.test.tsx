import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { workspace } from "../test-support";
import { library, mountSettings, step, workflow } from "./settings-test-support";
import { WorkflowsPage } from "./workflows-page";

const timestamp = "2026-11-27T00:00:00Z";

function makeProject(id: string, name: string, options: { icon?: string; workflow_id?: string; uses_default?: boolean } = {}) {
  return {
    id, name, icon: options.icon ?? "", description: "", status: "in_progress", priority: "none", lead: null,
    start_date: null, target_date: null,
    workflow_id: options.workflow_id ?? "", uses_default: options.uses_default ?? true,
    creator: { type: "member", id: "alice" }, created_at: timestamp, updated_at: timestamp,
    progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
  };
}

test("WorkflowsPage shows default badge, clickable bound project chips with +N overflow, and empty binding hint", async () => {
  const defaultFlow = { ...workflow([step("todo", 0), step("done", 1)], true), id: "wf-default" };
  const busyFlow = { ...workflow([step("todo", 0), step("done", 1)], false), id: "wf-busy", name: "高频发布" };
  const unusedFlow = { ...workflow([step("todo", 0), step("done", 1)], false), id: "wf-unused", name: "待启用流程" };

  const defaultProjects = [
    makeProject("p-def-1", "Alpha", { icon: "🚀", uses_default: true }),
    makeProject("p-def-2", "Beta", { uses_default: true }),
  ];
  const busyProjects = Array.from({ length: 8 }, (_, index) =>
    makeProject(`p-busy-${index + 1}`, `Service ${index + 1}`, {
      icon: index === 0 ? "⚡" : "",
      workflow_id: busyFlow.id,
      uses_default: false,
    }),
  );

  mountSettings(<WorkflowsPage />, path => Response.json(
    path === "/api/statuses" ? { statuses: library } :
      path === "/api/projects" ? { projects: [...defaultProjects, ...busyProjects] } :
        { workflows: [defaultFlow, busyFlow, unusedFlow] },
  ));

  const defaultRow = within((await screen.findByRole("link", { name: defaultFlow.name })).closest("li")!);
  expect(defaultRow.getByText(t("workflowDefault"))).toBeTruthy();
  expect(defaultRow.getByText(t("workflowProjectCount", { count: 2 }))).toBeTruthy();
  const alphaLink = defaultRow.getByRole("link", { name: "Alpha" });
  expect(alphaLink.getAttribute("href")).toBe(paths.project(workspace.slug, "p-def-1"));
  expect(alphaLink.textContent).toContain("🚀");
  expect(defaultRow.getByRole("link", { name: "Beta" }).getAttribute("href")).toBe(paths.project(workspace.slug, "p-def-2"));
  expect(defaultRow.queryByText(t("workflowNoBoundProjectsHint"))).toBeNull();

  const busyRow = within(screen.getByRole("link", { name: "高频发布" }).closest("li")!);
  expect(busyRow.queryByText(t("workflowDefault"))).toBeNull();
  expect(busyRow.getByText(t("workflowProjectCount", { count: 8 }))).toBeTruthy();
  const boundList = busyRow.getByRole("list", { name: t("workflowBoundProjectsLabel") });
  expect(within(boundList).getAllByRole("link")).toHaveLength(6);
  expect(within(boundList).getByRole("link", { name: "Service 1" }).getAttribute("href"))
    .toBe(paths.project(workspace.slug, "p-busy-1"));
  expect(within(boundList).queryByRole("link", { name: "Service 7" })).toBeNull();
  expect(within(boundList).getByText(t("workflowProjectsOverflow", { count: 2 }))).toBeTruthy();

  const unusedRow = within(screen.getByRole("link", { name: "待启用流程" }).closest("li")!);
  expect(unusedRow.queryByText(t("workflowDefault"))).toBeNull();
  expect(unusedRow.getByText(t("workflowProjectCount", { count: 0 }))).toBeTruthy();
  expect(unusedRow.getByText(t("workflowNoBoundProjectsHint"))).toBeTruthy();
});

test("WorkflowsPage embeds the Status Library with keys, builtin descriptions, and PR-merged badge", async () => {
  const defaultFlow = { ...workflow([step("backlog", 0), step("todo", 1), step("done", 2)], true), id: "wf-default" };
  mountSettings(<WorkflowsPage />, path => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [] });
    if (path === "/api/workspace/code-settings") {
      return Response.json({
        code_settings: {
          pr_sidebar_enabled: true,
          auto_link_pr: true,
          add_co_authored_by: false,
          on_pr_merged_status_key: "done",
          github_oauth_configured: false,
        },
      });
    }
    return Response.json({ workflows: [defaultFlow] });
  });

  const defaultRow = within((await screen.findByRole("link", { name: defaultFlow.name })).closest("li")!);
  expect(defaultRow.getByText(t("workflowDefaultUnassignedSuffix"))).toBeTruthy();

  expect(await screen.findByRole("heading", { level: 2, name: t("statuses") })).toBeTruthy();
  expect(screen.getByText(t("statusDescBacklog"))).toBeTruthy();
  expect(screen.getByText(t("statusDescTodo"))).toBeTruthy();
  expect(screen.getByText("backlog")).toBeTruthy();
  expect(await screen.findByText(t("statusPrMergedBadge"))).toBeTruthy();
});

test("WorkflowsPage lets admins promote a custom workflow to default", async () => {
  let flows = [
    { ...workflow([step("todo", 0), step("done", 1)], true), id: "wf-default" },
    { ...workflow([step("todo", 0), step("done", 1)], false), id: "wf-custom", name: "精简发布" },
  ];

  const { writes } = mountSettings(<WorkflowsPage />, (path, method) => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [] });
    if (path === "/api/workflows" && method === "GET") return Response.json({ workflows: flows });
    if (path === "/api/workflows/wf-custom/default" && method === "POST") {
      flows = flows.map(flow => ({ ...flow, is_default: flow.id === "wf-custom" }));
      return Response.json(flows[1]);
    }
    return Response.json({ workflows: flows });
  });

  const customRow = within((await screen.findByRole("link", { name: "精简发布" })).closest("li")!);
  const defaultRow = within(screen.getByRole("link", { name: "Default" }).closest("li")!);
  expect(defaultRow.queryByRole("button", { name: t("workflowSetDefaultNamed", { name: "Default" }) })).toBeNull();

  const promoteButton = customRow.getByRole("button", { name: t("workflowSetDefaultNamed", { name: "精简发布" }) });
  fireEvent.click(promoteButton);

  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/workflows/wf-custom/default",
    method: "POST",
    body: undefined,
  }));
  expect(await customRow.findByText(t("workflowDefault"))).toBeTruthy();
  expect(defaultRow.queryByText(t("workflowDefault"))).toBeNull();
});
