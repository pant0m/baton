import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { switchIssueLayout, workspace, write } from "./support/work";

test("work area alignment: built-in views, display popover, table & matrix swimlanes, searchable/advanced filters, views directory, and project tabs", async ({
  page,
}) => {
  test.setTimeout(60_000);
  const ws = await workspace(page);

  // Create a project, two issues (one parent, one subtask), and a doc in the project.
  const projRes = await write(page, "POST", "/api/projects", ws.id, {
    name: "Apollo",
    description: "Core mission control project",
    status: "in_progress",
  });
  expect(projRes.status()).toBe(201);
  const proj = (await projRes.json()) as { id: string };

  const parentRes = await write(page, "POST", "/api/issues", ws.id, {
    title: "Parent mission task",
    description: "Mission specification details",
    priority: "urgent",
    project_id: proj.id,
  });
  expect(parentRes.status()).toBe(201);
  const parentIssue = (await parentRes.json()) as { id: string; identifier: string };

  const childRes = await write(page, "POST", "/api/issues", ws.id, {
    title: "Child telemetry subtask",
    priority: "high",
    project_id: proj.id,
    parent_id: parentIssue.id,
  });
  expect(childRes.status()).toBe(201);

  const looseRes = await write(page, "POST", "/api/issues", ws.id, {
    title: "Standalone unattached task",
    priority: "low",
  });
  expect(looseRes.status()).toBe(201);

  // 1. Navigate to Issues and test Display popover + Table view + Hierarchy + Search.
  await page.goto(`/${ws.slug}/issues`);
  await expect(page.getByRole("link", { name: "Parent mission task" })).toBeVisible();

  await page.getByRole("button", { name: t("issueDisplayButton"), exact: true }).click();
  const displayDialog = page.getByRole("dialog", { name: t("issueDisplayButton") });
  await expect(displayDialog).toBeVisible();
  await displayDialog.getByRole("button", { name: t("cardPropDescription"), exact: true }).click();
  await expect(page.getByText("Mission specification details")).toBeVisible();

  // Switch to Table view via Display popover.
  await displayDialog.getByRole("button", { name: t("issueTableView"), exact: true }).click();
  await page.keyboard.press("Escape");
  const tableSearch = page.getByPlaceholder(t("issueTableSearchPlaceholder"));
  await expect(tableSearch).toBeVisible();
  await page.getByRole("button", { name: t("issueTableHierarchyToggle"), exact: true }).click();
  await tableSearch.fill("Child telemetry");
  await expect(page.getByRole("link", { name: "Child telemetry subtask" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Standalone unattached task" })).toBeHidden();
  await tableSearch.fill("");

  // 2. Switch to Swimlane matrix view and group rows by Priority.
  await switchIssueLayout(page, "issueSwimlaneView");
  await page.getByRole("button", { name: t("issueGroupByPriority"), exact: true }).click();
  await expect(page.locator('[data-swimlane-id="priority:urgent"]')).toBeVisible();
  await expect(page.locator('[data-swimlane-id="priority:low"]')).toBeVisible();

  // Switch back to Board view and verify right-click context menu on a board card.
  await switchIssueLayout(page, "issueBoardView");
  await page.getByRole("link", { name: "Standalone unattached task" }).click({ button: "right" });
  const cardMenu = page.getByRole("menu");
  await expect(cardMenu.getByRole("menuitem", { name: t("issueActionRename"), exact: true })).toBeVisible();
  await expect(cardMenu.getByRole("menuitem", { name: t("issueStatus"), exact: true })).toBeVisible();
  await page.keyboard.press("Escape");

  // 3. Test searchable Filter menu & Advanced AND/OR filter builder.
  await page.getByRole("button", { name: t("issueFilterButton"), exact: true }).click();
  const filterDialog = page.getByRole("dialog", { name: t("issueFilterButton") });
  await filterDialog.getByRole("button", { name: t("issueFilterSwitchAdvanced"), exact: true }).click();
  await expect(page.getByText(t("issueAdvancedFilterTitle"))).toBeVisible();
  await page.getByRole("button", { name: t("issueAdvancedFilterApply"), exact: true }).click();
  await expect(page.getByRole("link", { name: "Parent mission task" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Standalone unattached task" })).toBeHidden();
  await page.getByRole("button", { name: t("issueClearFilters"), exact: true }).click();
  await expect(page.getByRole("link", { name: "Standalone unattached task" })).toBeVisible();

  // 4. Test built-in task navigation tabs (`运行中`, `已订阅`, `全部视图`) & sidebar `无项目`.
  const nav = page.getByRole("navigation", { name: t("workspaceNav") });
  const tasksNav = page.getByRole("navigation", { name: t("tasksNav"), exact: true });
  await tasksNav.getByRole("link", { name: t("navRunningIssues"), exact: true }).click();
  await expect(page.getByRole("heading", { name: t("issuePresetRunning"), level: 1 })).toBeVisible();

  await tasksNav.getByRole("link", { name: t("navSubscribedIssues"), exact: true }).click();
  await expect(page.getByRole("heading", { name: t("issuePresetSubscribed"), level: 1 })).toBeVisible();
  await expect(page.getByRole("link", { name: "Parent mission task" })).toBeVisible();

  await nav.getByRole("button", { name: t("navToggleProjects"), exact: true }).click();
  await nav.getByRole("link", { name: t("navNoProjectIssues"), exact: true }).click();
  await expect(page.getByRole("heading", { name: t("issuePresetUnassignedProject"), level: 1 })).toBeVisible();
  await expect(page.getByRole("link", { name: "Standalone unattached task" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Parent mission task" })).toBeHidden();

  // Open `全部视图` directory and create a new pinned view.
  await tasksNav.getByRole("link", { name: t("navAllViews"), exact: true }).click();
  await expect(page.getByRole("heading", { name: t("viewsDirectoryTitle"), level: 1 })).toBeVisible();
  await page.getByRole("button", { name: t("viewsNewButton"), exact: true }).click();
  const newViewDialog = page.getByRole("dialog", { name: t("viewsNewDialogTitle") });
  await newViewDialog.getByLabel(t("viewName")).fill("高优视图");
  await newViewDialog.getByLabel(t("issueDisplayLayout")).selectOption("table");
  await newViewDialog.getByLabel(t("issuePriority")).selectOption("urgent");
  await newViewDialog.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/${ws.slug}/issues`));
  await expect(tasksNav.getByRole("link", { name: "高优视图" })).toBeVisible();

  // Go back to Views directory and verify count = 1 for 高优视图.
  await tasksNav.getByRole("link", { name: t("navAllViews"), exact: true }).click();
  const row = page.getByRole("row").filter({ hasText: "高优视图" });
  await expect(row.getByText(t("viewsIssueCount", { count: 1 }), { exact: true })).toBeVisible();

  // 5. Project list search/filter + Project Detail Tabs (Tasks / Overview / Docs / Activity).
  await nav.getByRole("link", { name: t("projects"), exact: true }).click();
  await page.getByPlaceholder(t("projectSearchPlaceholder")).fill("Apollo");
  await page.getByRole("link", { name: "Apollo", exact: true }).first().click();

  await expect(page.getByRole("tab", { name: t("projectTabTasks") })).toHaveAttribute("aria-selected", "true");
  await page.getByRole("tab", { name: t("projectTabOverview") }).click();
  await expect(page.getByText("Core mission control project")).toBeVisible();

  await page.getByRole("tab", { name: t("projectTabDocs") }).click();
  await expect(page.getByText(t("projectDocsEmpty"))).toBeVisible();

  await page.getByRole("tab", { name: t("projectTabActivity") }).click();
  await expect(page.getByText(parentIssue.identifier)).toBeVisible();
});
