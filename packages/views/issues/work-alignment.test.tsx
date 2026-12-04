import { createMemoryStorage, type IssueViewFilters } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { expect, test } from "vitest";
import { t, type MessageKey } from "../i18n";
import { click } from "../test-support";
import { IssuesPage } from "./issues-page";
import { IssueFilters } from "./issue-filters";
import { builtinIssueTypes, filterPill, issue, mountIssues, project, toggleFilter } from "./issue-test-support";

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
  click(t("issueFilterPillRemove", { label: t("issueAdvancedFilterPill", { count: 1 }) }));
  expect(filterPill("issueFilterFacetAgentStatus", t("issueAgentStatusRunning"))).toBeTruthy();
});

test("each board filter can be applied from search and removed independently while the title query stays active", async () => {
  mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusTodo") });
  const query = screen.getByRole("searchbox", { name: t("issueSearch") });
  fireEvent.change(query, { target: { value: "investigate" } });
  const choices: [MessageKey, string][] = [
    ["issueFilterFacetStatus", t("statusTodo")],
    ["issueFilterFacetStatus", t("statusDone")],
    ["issueFilterFacetProject", project.name],
    ["issueFilterFacetAssignee", "Alice"],
    ["issueFilterFacetPriority", t("issuePriorityHigh")],
    ["issueFilterFacetLabel", "UI"],
    ["issueTypeFieldLabel", builtinIssueTypes[1]!.name],
    ["createdWindowFilterLabel", t("dateWindow7d")],
    ["updatedWindowFilterLabel", t("dateWindow24h")],
    ["issueFilterFacetAssigneeType", t("issueAssigneeTypeAgent")],
    ["issueFilterFacetAgentStatus", t("issueAgentStatusRunning")],
    ["issueFilterFacetReadState", t("issueReadStateUnread")],
    ["issueFilterFacetRelation", t("issueRelationBlocking")],
    ["issueFilterFacetProjectStatus", t("projectPlanned")],
    ["issueFilterFacetDue", t("issueDueToday")],
    ["issueFilterFacetCreator", "Alice"],
  ];
  for (const [facet, option] of choices) {
    await toggleFilter(facet, option);
    expect(filterPill(facet, option)).toBeTruthy();
  }
  await toggleFilter("issueFilterFacetSubscribed", t("issueSubscribedOnly"));
  expect(screen.getByRole("button", { name: `${t("issueFilterButton")} (${choices.length + 1})` })).toBeTruthy();
  click(t("issueFilterPillRemove", { label: t("issueSubscribedOnly") }));
  for (const [facet, option] of choices) {
    fireEvent.click(filterPill(facet, option)!);
    expect(filterPill(facet, option)).toBeNull();
  }
  expect(screen.getByRole("button", { name: t("issueFilterButton") })).toBeTruthy();
  expect(query).toHaveProperty("value", "investigate");
  click(t("issueClearFilters"));
  expect(query).toHaveProperty("value", "");
  expect(screen.queryByRole("button", { name: t("issueClearFilters") })).toBeNull();
});

test("saved filters with missing references, multiple values and a false subscription remain individually removable", async () => {
  function SavedFilters() {
    const [filters, setFilters] = useState<IssueViewFilters>({
      labelId: "deleted", typeKey: "deleted", assignee: "squad:deleted", priority: "high", priorities: ["high", "low"], subscribed: false,
    });
    return <IssueFilters filters={filters} onChange={setFilters} projects={[]} members={[]} squads={[]}
      labels={[]} issueTypes={[]} statusKeys={[]} statusName={key => key} />;
  }
  mountIssues(<SavedFilters />);
  await screen.findByRole("button", { name: `${t("issueFilterButton")} (6)` });
  await toggleFilter("issueFilterFacetPriority", t("issuePriorityHigh"));
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeNull();
  for (const [facet, value] of [
    ["issueFilterFacetLabel", "labelUnavailable"], ["issueTypeFieldLabel", "typeFilterUnavailable"],
    ["issueFilterFacetAssignee", "squadUnavailable"],
    ["issueFilterFacetPriority", "issuePriorityLow"],
  ] as const) {
    fireEvent.click(filterPill(facet, t(value))!);
    expect(filterPill(facet, t(value))).toBeNull();
  }
  click(t("issueFilterPillRemove", { label: t("issueUnsubscribedOnly") }));
  expect(screen.queryByRole("button", { name: t("issueClearFilters") })).toBeNull();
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
