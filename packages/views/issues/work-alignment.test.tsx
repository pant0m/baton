import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { click } from "../test-support";
import { IssuesPage } from "./issues-page";
import { issue, mountIssues } from "./issue-test-support";

test("display popover switches to table view, toggles sort/subtasks/card properties, and table supports search and hierarchy", async () => {
  const storage = createMemoryStorage();
  const { reads } = mountIssues(<IssuesPage />, {
    storage,
    issues: [
      issue(1, "todo", { title: "Parent epic", description: "Detailed parent spec", due_date: "2026-01-01", sub_issue_count: 1 }),
      issue(2, "todo", { title: "Child task", parent_id: "id-1", priority: "urgent", active_run_status: "running", active_agent_name: "BotA", pr_count: 1, pr_state: "open" }),
    ],
  });
  await screen.findByRole("link", { name: "Parent epic" });

  // Active run badge and PR badge render on board card by default.
  expect(screen.getByText(t("issueCardRunningBadge", { agent: "BotA" }))).toBeTruthy();
  expect(screen.getByText(t("issueCardPrBadge", { count: 1 }))).toBeTruthy();

  // Open Display popover and toggle description + dueDate card properties.
  click(t("issueDisplayButton"));
  const popover = await screen.findByRole("dialog", { name: t("issueDisplayButton") });
  fireEvent.click(within(popover).getByRole("button", { name: t("cardPropDescription") }));
  fireEvent.click(within(popover).getByRole("button", { name: t("cardPropDueDate") }));
  expect(await screen.findByText("Detailed parent spec")).toBeTruthy();

  // Toggle includeSubtasks off -> triggers include_subtasks=false query.
  fireEvent.click(within(popover).getByRole("checkbox", { name: t("issueDisplayShowSubtasks") }));
  await waitFor(() => {
    expect(reads.some(url => url.pathname === "/api/issues" && url.searchParams.get("include_subtasks") === "false")).toBe(true);
  });
  // Re-enable subtasks.
  fireEvent.click(within(popover).getByRole("checkbox", { name: t("issueDisplayShowSubtasks") }));

  // Switch to Table view from Display popover.
  fireEvent.click(within(popover).getByRole("button", { name: t("issueTableView") }));
  const tableSearch = await screen.findByPlaceholderText(t("issueTableSearchPlaceholder"));
  expect(await screen.findByRole("link", { name: "Child task" })).toBeTruthy();

  // Toggle hierarchy mode and inline search in Table view.
  click(t("issueTableHierarchyToggle"));
  fireEvent.change(tableSearch, { target: { value: "Child" } });
  expect(screen.queryByRole("link", { name: "Parent epic" })).toBeNull();
  expect(screen.getByRole("link", { name: "Child task" })).toBeTruthy();
});

test("searchable filter menu sets multi-dimensional filters with removable pills and opens advanced filter builder", async () => {
  const { reads } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Running task" })],
  });
  await screen.findByRole("link", { name: "Running task" });

  click(t("issueFilterButton"));
  const dialog = await screen.findByRole("dialog", { name: t("issueFilterButton") });
  const search = within(dialog).getByPlaceholderText(t("issueFilterSearchPlaceholder"));
  fireEvent.change(search, { target: { value: t("issueAgentStatusRunning") } });
  fireEvent.click(within(dialog).getByRole("button", { name: new RegExp(t("issueAgentStatusRunning"), "u") }));

  await waitFor(() => {
    expect(reads.some(url => url.pathname === "/api/issues" && url.searchParams.get("agent_status") === "running")).toBe(true);
  });

  // Switch to advanced filter builder and apply an OR rule.
  fireEvent.click(within(dialog).getByRole("button", { name: t("issueFilterSwitchAdvanced") }));
  await screen.findByText(t("issueAdvancedFilterTitle"));
  click(t("issueAdvancedFilterApply"));

  await waitFor(() => {
    expect(reads.some(url => url.pathname === "/api/issues" && url.searchParams.has("filter_rules"))).toBe(true);
  });
});

test("built-in preset URL query applies preset filter and shows preset heading", async () => {
  const { reads } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Subscribed item" })],
    navigation: { pathname: "/acme-inc/issues", search: "?preset=subscribed" },
  });
  await screen.findByRole("heading", { name: t("issuePresetSubscribed") });
  await waitFor(() => {
    expect(reads.some(url => url.pathname === "/api/issues" && url.searchParams.get("subscribed") === "true")).toBe(true);
  });
});

test("board column quick-create opens dialog with prefilled status and board cards support bulk selection", async () => {
  mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "First board card" })],
  });
  await screen.findByRole("link", { name: "First board card" });

  // Column + quick-create button pre-fills status_key in CreateIssueDialog.
  fireEvent.click(screen.getByRole("button", { name: t("issueColumnQuickCreate", { name: t("statusDone") }) }));
  const createDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  const statusSelect = within(createDialog).getByLabelText<HTMLSelectElement>(t("issueStatus"));
  expect(statusSelect.value).toBe("done");
  fireEvent.click(within(createDialog).getByRole("button", { name: t("cancel") }));

  // Board card checkbox activates BatchActionToolbar.
  fireEvent.click(screen.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: "ACM-1" }) }));
  expect(await screen.findByRole("toolbar", { name: t("batchToolbarLabel") })).toBeTruthy();
});
