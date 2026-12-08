import { spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { childEnv } from "./support/child-env";
import { joinAsMember } from "./support/member";
import { serverUrl } from "./support/ports";
import { closeSettings, openSettings, settingsContent, settingsDialog } from "./support/settings";
import { observeRealtime } from "./support/realtime";
import { chooseIssueProperty, column, comment, createIssue, editDescription, issueLink, moveButton, startDrag, workspace, write } from "./support/work";

async function createProject(page: Page, name: string) {
  await page.getByRole("link", { name: t("projects"), exact: true }).click();
  await page.getByRole("button", { name: t("projectCreate"), exact: true }).click();
  const form = page.getByRole("dialog", { name: t("projectCreate"), exact: true });
  await form.getByLabel(t("projectCreateTitle"), { exact: true }).fill(name);
  const workflowButton = form.getByRole("button", { name: t("projectWorkflowLabel"), exact: true });
  await expect(workflowButton).not.toHaveText("");
  await workflowButton.click();
  const workflowMenu = form.getByRole("menu", { name: t("projectWorkflowLabel"), exact: true });
  await expect(workflowMenu.getByRole("menuitemradio", { checked: true })).toHaveCount(1);
  await page.keyboard.press("Escape");
  const created = page.waitForResponse(response =>
    new URL(response.url()).pathname === "/api/projects" && response.request().method() === "POST");
  await form.getByRole("button", { name: t("projectCreateSubmit"), exact: true }).click();
  const body = (await created).request().postDataJSON() as { workflow_id?: string };
  expect(body.workflow_id).toBeTruthy();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
}

async function createWorkflow(page: Page, name: string, handoff?: string) {
  const settings = await openSettings(page, "workflows");
  await settings.getByRole("link", { name: t("workflowNew"), exact: true }).click();
  await page.getByLabel(t("workflowName"), { exact: true }).fill(name);
  if (handoff) {
    await page.getByRole("checkbox", { name: t("statusInProgress"), exact: true }).check();
    await page.getByRole("group", { name: t("statusInProgress"), exact: true })
      .getByLabel(t("workflowHandoff")).selectOption({ label: handoff });
  }
  await page.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(page.getByRole("link", { name, exact: true })).toBeVisible();
  await closeSettings(page);
}

async function openBoard(page: Page) {
  await page.getByRole("navigation", { name: t("workspaceNav") })
    .getByRole("link", { name: t("issues"), exact: true }).click();
}

test("create a project, add a repository, create issues, and see them on the board", async ({ page }) => {
  await workspace(page);

  await openSettings(page, "statuses");
  await expect(page.getByRole("heading", { name: t("statuses"), exact: true })).toBeVisible();
  const started = column(page, t("started"));
  for (const name of ["Ready to ship", "Waiting for release"]) {
    await started.getByRole("button", { name: t("newStatus"), exact: true }).click();
    const status = settingsDialog(page).getByRole("dialog");
    await status.getByLabel(t("statusName"), { exact: true }).fill(name);
    await status.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(started.getByText(name, { exact: true })).toBeVisible();
  }
  const up = started.getByRole("button", { name: t("moveUp", { name: "Ready to ship" }) });
  await expect(up).toBeEnabled();
  const labels = started.getByRole("listitem").locator("strong");
  const order = await labels.allTextContents();
  const index = order.indexOf("Ready to ship");
  expect(index).toBeGreaterThan(0);
  expect(index).toBeLessThan(order.length - 1);
  order.splice(index, 1);
  order.splice(index - 1, 0, "Ready to ship");
  await up.click();
  await expect(labels).toHaveText(order);
  await expect(started.getByText(t("saving"), { exact: true })).toBeHidden();
  await expect(labels).toHaveText(order);
  await expect(up).toBeFocused();
  const down = started.getByRole("button", { name: t("moveDown", { name: "Ready to ship" }) });
  await down.click();
  [order[index - 1], order[index]] = [order[index]!, order[index - 1]!];
  await expect(labels).toHaveText(order);
  await expect(started.getByText(t("saving"), { exact: true })).toBeHidden();
  await expect(down).toBeFocused();

  await settingsDialog(page).getByRole("link", { name: t("workflows"), exact: true }).click();
  const workflows = settingsContent(page, "workflows");
  await workflows.getByRole("link", { name: "Default", exact: true }).click();
  await workflows.getByLabel(t("workflowName"), { exact: true }).fill("Atlas delivery");
  for (const name of ["Ready to ship", "Waiting for release"]) {
    const status = workflows.getByRole("checkbox", { name, exact: true });
    await expect(status).not.toBeChecked();
    await status.check();
  }
  await workflows.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(workflows.getByText(t("saved"), { exact: true })).toBeVisible();
  await expect(workflows.getByRole("heading", { name: "Atlas delivery", exact: true })).toBeVisible();

  await closeSettings(page);
  await openBoard(page);
  await expect(column(page, "Ready to ship")).toBeVisible();
  await createProject(page, "Atlas");
  await page.getByRole("button", { name: t("projectAddRepository"), exact: true }).click();
  const repository = page.getByRole("dialog", { name: t("projectAddRepository") });
  await repository.getByLabel(t("projectRepositoryUrl"), { exact: true }).fill("https://git.example.test/atlas");
  await repository.getByLabel(t("projectGitRef"), { exact: true }).fill("main");
  await repository.getByRole("button", { name: t("projectAdd"), exact: true }).click();
  await expect(page.getByText("https://git.example.test/atlas", { exact: true })).toBeVisible();
  await createIssue(page, "Draft deployment guide");
  await createIssue(page, "Publish deployment guide");
  await page.reload();
  await expect(column(page, t("statusTodo")).getByRole("link")).toHaveText([
    "Publish deployment guide", "Draft deployment guide",
  ]);
  await expect(page.getByText("https://git.example.test/atlas", { exact: true })).toBeVisible();
});

function moveResponse(page: Page, id: string) {
  return page.waitForResponse(response => new URL(response.url()).pathname === `/api/issues/${id}/move` &&
    response.request().method() === "POST");
}

test("drag a card to another column and within a column; the order survives a reload", async ({ page }) => {
  const socket = await observeRealtime(page);
  await workspace(page);
  await socket.connected();
  const a = await createIssue(page, "First card");
  const b = await createIssue(page, "Second card");
  await createIssue(page, "Third card");
  const todo = column(page, t("statusTodo"));
  const doing = column(page, t("statusInProgress"));
  const order = todo.getByRole("link");
  await expect(order).toHaveText(["Third card", "Second card", "First card"]);

  const move = moveButton(page, b.identifier);
  for (const [direction, expected] of [
    ["moveUp", ["Second card", "Third card", "First card"]],
    ["moveDown", ["Third card", "Second card", "First card"]],
  ] as const) {
    await move.press("Enter");
    await page.getByRole("menuitem", { name: t("issueActionMove"), exact: true }).press("Enter");
    const response = moveResponse(page, b.id);
    const refreshed = page.waitForResponse(async read => {
      const url = new URL(read.url());
      if (read.request().method() !== "GET" || url.pathname !== "/api/issues" ||
          url.searchParams.get("status_key") !== "todo" || !read.ok()) return false;
      const { issues } = await read.json() as { issues: { title: string }[] };
      return issues.length === expected.length && issues.every((issue, index) => issue.title === expected[index]);
    });
    await page.getByRole("menuitem", { name: t(direction, { name: b.identifier }) }).press("Enter");
    await expect(order).toHaveText(expected);
    await expect(move).toBeFocused();
    expect((await response).status()).toBe(200);
    await refreshed;
    await expect(order).toHaveText(expected);
    await expect(move).toBeFocused();
  }

  await startDrag(page, a.identifier, todo.getByRole("listitem").filter({ has: issueLink(page, "Third card") }), 0.25);
  await expect(page.getByText(t("issueDragOver", {
    name: a.identifier, status: t("statusTodo"), position: 1, count: 3,
  }), { exact: true })).toBeAttached();
  await page.mouse.up();
  await expect(order).toHaveText(["First card", "Third card", "Second card"]);

  await startDrag(page, b.identifier, doing.getByText(t("issueColumnEmpty"), { exact: true }), 0.5);
  const moved = moveResponse(page, b.id);
  await page.mouse.up();
  await expect(issueLink(doing, "Second card")).toBeVisible();
  expect((await moved).status()).toBe(200);
  await page.reload();
  await expect(order).toHaveText(["First card", "Third card"]);
  await expect(issueLink(doing, "Second card")).toBeVisible();
});

for (const { from, order } of [
  { from: "A", order: ["B", "A", "C"] },
  { from: "C", order: ["A", "C", "B"] },
]) {
  test(`drag ${from} onto the middle card and persist the announced position`, async ({ page }) => {
    await workspace(page);
    const c = await createIssue(page, "C");
    await createIssue(page, "B");
    const a = await createIssue(page, "A");
    const todo = column(page, t("statusTodo"));
    const moved = from === "A" ? a : c;
    await startDrag(page, moved.identifier, todo.getByRole("listitem").filter({ has: issueLink(page, "B") }), 0.5);
    await expect(page.getByText(t("issueDragOver", {
      name: moved.identifier, status: t("statusTodo"), position: 2, count: 3,
    }), { exact: true })).toBeAttached();
    const response = moveResponse(page, moved.id);
    await page.mouse.up();
    expect((await response).status()).toBe(200);
    await page.reload();
    await expect(todo.getByRole("link")).toHaveText(order);
  });
}

for (const { slot, fraction, order } of [
  { slot: "lower half of the first card", fraction: 0.75, order: ["B", "A", "C"] },
  { slot: "upper half of the first card", fraction: 0.25, order: ["A", "B", "C"] },
  { slot: "gap between the cards", fraction: 1, order: ["B", "A", "C"] },
  { slot: "end of the column", fraction: 0.5, order: ["B", "C", "A"] },
]) {
  test(`drag into a populated column at the ${slot} and persist the position`, async ({ page }) => {
    await workspace(page);
    await createIssue(page, "C", { status: "in_progress" });
    await createIssue(page, "B", { status: "in_progress" });
    const a = await createIssue(page, "A");
    const doing = column(page, t("statusInProgress"));
    await expect(doing.getByRole("link")).toHaveText(["B", "C"]);
    const first = doing.getByRole("listitem").filter({ has: issueLink(page, "B") });
    const target = slot === "end of the column" ? doing.locator("ul + div") : first;
    let offset = 0;
    if (slot === "gap between the cards") {
      const before = await first.boundingBox();
      const after = await doing.getByRole("listitem").filter({ has: issueLink(page, "C") }).boundingBox();
      if (!before || !after) throw new Error("The cards on either side of the gap are missing");
      offset = (after.y - before.y - before.height) / 2;
      expect(offset).toBeGreaterThan(0);
    }
    await startDrag(page, a.identifier, target, fraction, offset);
    const response = moveResponse(page, a.id);
    await page.mouse.up();
    expect((await response).status()).toBe(200);
    await page.reload();
    await expect(doing.getByRole("link")).toHaveText(order);
  });
}

test("a workflow hands the issue to another member after confirmation", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  const context = await browser.newContext({ baseURL });
  try {
    const reader = await context.newPage();
    const member = await joinAsMember(reader, owner, page);
    await createWorkflow(page, "Review flow", `${member.name} · ${member.email}`);
    await createProject(page, "Reviews");
    const workflow = page.getByLabel(t("workflows"), { exact: true });
    await workflow.selectOption({ label: "Review flow" });
    await expect(workflow).toBeEnabled();
    await expect(workflow.locator("option:checked")).toHaveText("Review flow");
    const issue = await createIssue(page, "Review release notes");
    await moveButton(page, issue.identifier).click();
    await page.getByRole("menuitem", { name: t("issueActionMove"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("issueMoveToTop", { status: t("statusInProgress") }) }).click();
    const confirm = page.getByRole("dialog", { name: t("issueConfirmMove") });
    await expect(confirm.getByText(t("issueHandoffMove", { status: t("statusInProgress"), member: member.name }))).toBeVisible();
    await expect(issueLink(column(page, t("statusTodo")), "Review release notes")).toBeVisible();
    const moved = moveResponse(page, issue.id);
    await confirm.getByRole("button", { name: t("issueConfirmMove"), exact: true }).click();
    expect((await moved).status()).toBe(200);
    await issueLink(column(page, t("statusInProgress")), "Review release notes").click();
    await expect(page.getByRole("button", { name: t("issueAssignee"), exact: true })).toHaveText(member.name);
    await reader.goto(page.url());
    await expect(reader.getByRole("button", { name: t("issueAssignee"), exact: true })).toHaveText(member.name);
  } finally {
    await context.close();
  }
});

test("a plain member can read the status library and workflows without write controls", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  await createWorkflow(page, "Shared review flow");
  const context = await browser.newContext({ baseURL });
  try {
    const member = await context.newPage();
    await joinAsMember(member, owner);
    await openSettings(member, "statuses");
    const library = settingsContent(member, "statuses");
    await expect(library.getByText(t("statusInProgress"), { exact: true })).toBeVisible();
    await expect(library.getByRole("button")).toHaveCount(0);

    await member.getByRole("link", { name: t("workflows"), exact: true }).click();
    const shared = member.getByRole("link", { name: "Shared review flow", exact: true });
    await expect(shared).toBeVisible();
    await expect(member.getByRole("link", { name: t("workflowNew"), exact: true })).toHaveCount(0);
    await expect(member.getByRole("button", { name: t("deleteWorkflow", { name: "Shared review flow" }) })).toHaveCount(0);
    await shared.click();
    const flow = settingsContent(member, "workflows");
    await expect(flow.getByRole("heading", { name: "Shared review flow", exact: true })).toBeVisible();
    await expect(flow.getByRole("heading", { name: t("statusTodo"), exact: true })).toBeVisible();
    await expect(flow.getByRole("button")).toHaveCount(0);
    await expect(flow.getByRole("textbox")).toHaveCount(0);
    await expect(flow.getByRole("checkbox")).toHaveCount(0);
    await expect(flow.getByRole("combobox")).toHaveCount(0);
  } finally {
    await context.close();
  }
});

test("a plain member cannot assign themselves as project lead or switch its workflow", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  await createWorkflow(page, "Restricted workflow");
  await createProject(page, "Owner project");
  const workflow = page.getByLabel(t("workflows"), { exact: true });
  const originalWorkflowId = await workflow.inputValue();
  await workflow.selectOption({ label: "Restricted workflow" });
  await expect(workflow).toBeEnabled();
  await expect(workflow.locator("option:checked")).toHaveText("Restricted workflow");
  const projectUrl = new URL(page.url());
  const projectApi = `/api/projects/${projectUrl.pathname.split("/").at(-1)}`;

  const context = await browser.newContext({ baseURL });
  try {
    const reader = await context.newPage();
    const member = await joinAsMember(reader, owner);
    await reader.goto(projectUrl.pathname);
    await reader.getByRole("button", { name: t("projectEdit"), exact: true }).click();
    const form = reader.getByRole("dialog", { name: t("projectEdit") });
    await expect(form.getByLabel(t("projectLead"), { exact: true })).toHaveCount(0);
    await expect(reader.getByLabel(t("workflows"), { exact: true })).toHaveCount(0);

    async function expectSwitchForbidden() {
      const response = await write(reader, "PUT", `${projectApi}/workflow`, owner.id, { workflow_id: originalWorkflowId });
      expect(response.status()).toBe(403);
      expect(await response.json()).toMatchObject({ error: { code: "forbidden" } });
    }

    await expectSwitchForbidden();
    const leadChange = await write(reader, "PATCH", projectApi, owner.id, { lead: { type: "member", id: member.id } });
    expect(leadChange.status()).toBe(403);
    expect(await leadChange.json()).toMatchObject({ error: { code: "forbidden" } });
    await expectSwitchForbidden();
  } finally {
    await context.close();
  }
});

test("switching a project's workflow asks where issues on a missing status should go", async ({ page }) => {
  await workspace(page);
  await createWorkflow(page, "Short flow");
  await createProject(page, "Operations");
  await createIssue(page, "Migrate this issue", { status: "in_progress" });
  await page.getByLabel(t("workflows"), { exact: true }).selectOption({ label: "Short flow" });
  const remap = page.getByRole("dialog", { name: t("workflowRemap") });
  await expect(remap.getByText(t("projectWorkflowRemapIntro"))).toBeVisible();
  const submit = remap.getByRole("button", { name: t("workflowRemapSave") });
  await expect(submit).toBeDisabled();
  await remap.getByRole("combobox", {
    name: t("workflowRemapRow", { name: t("statusInProgress"), count: 1 }),
  }).selectOption("todo");
  await submit.click();
  await expect(remap).toBeHidden();
  await expect(issueLink(column(page, t("statusTodo")), "Migrate this issue")).toBeVisible();
});

test("sub-issues: create a child, see parent progress, a cycle is refused via the api", async ({ page }) => {
  const owner = await workspace(page);
  const parent = await createIssue(page, "Parent issue");
  await issueLink(page, "Parent issue").click();
  const children = column(page, t("issueChildren"));
  await children.getByRole("button", { name: t("issueNewChild") }).click();
  await children.getByLabel(t("issueNewChildTitle")).fill("Child issue");
  const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/issues" &&
    response.request().method() === "POST");
  await children.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const { id: child } = await (await created).json() as { id: string };
  await expect(children.getByLabel(t("issueSubtaskProgress", { done: 0, total: 1 }))).toBeVisible();
  const cycle = await write(page, "PATCH", `/api/issues/${parent.id}`, owner.id, { parent_id: child });
  expect(cycle.status()).toBe(409);
  expect(await cycle.json()).toMatchObject({ error: { code: "parent_cycle" } });
  await children.getByRole("link", { name: /Child issue/ }).click();
  await expect(page.getByRole("heading", { name: "Child issue", exact: true })).toBeVisible();
  const status = page.getByRole("button", { name: t("issueStatus"), exact: true });
  await chooseIssueProperty(page, "issueStatus", t("statusDone"));
  await expect(status).toBeEnabled();
  await expect(status).toHaveText(t("statusDone"));
  await page.goBack();
  await expect(children.getByLabel(t("issueSubtaskProgress", { done: 1, total: 1 }))).toBeVisible();

  const assignees: string[] = [];
  for (const name of ["Initial synthesis agent", "Replacement synthesis agent"]) {
    const agent = await write(page, "POST", "/api/agents", owner.id, { name });
    expect(agent.status()).toBe(201);
    const { id } = await agent.json() as { id: string };
    assignees.push(id);
    const reassigned = await write(page, "PATCH", `/api/issues/${parent.id}`, owner.id, { assignee: { type: "agent", id } });
    expect(reassigned.ok()).toBe(true);
  }
  const response = await page.request.get(`/api/issues/${parent.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
  expect(response.ok()).toBe(true);
  const { runs } = await response.json() as { runs: Array<{ trigger_kind: string; status: string; agent_id: string }> };
  expect(runs.filter(run => run.trigger_kind === "children_completed")).toEqual(expect.arrayContaining([
    expect.objectContaining({ status: "cancelled", agent_id: assignees[0] }),
    expect.objectContaining({ status: "queued", agent_id: assignees[1] }),
  ]));
});

test("issue due dates before the start date are refused by the UI and create API", async ({ page }) => {
  const owner = await workspace(page);
  const title = "Schedule a release";
  const start = "2031-06-15";
  const earlier = "2031-06-14";
  const created = await write(page, "POST", "/api/issues", owner.id, { title, start_date: start });
  expect(created.status()).toBe(201);
  const { identifier } = await created.json() as { identifier: string };
  await page.goto(`/${owner.slug}/issues/${identifier}`);
  await page.getByRole("button", { name: t("issueDates"), exact: true }).click();
  await expect(page.getByLabel(t("projectStartDate"), { exact: true })).toHaveValue(start);

  const due = page.getByLabel(t("issueDueDate"), { exact: true });
  await due.fill(earlier);
  await due.blur();
  await expect(due).toHaveAccessibleDescription(t("issueDateOrder"));
  await expect(due).toHaveAttribute("aria-invalid", "true");
  await expect(due).toHaveValue("");

  const invalid = await write(page, "POST", "/api/issues", owner.id, {
    title: "Invalid dates", start_date: start, due_date: earlier,
  });
  expect(invalid.status()).toBe(400);
  expect(await invalid.json()).toMatchObject({ error: { code: "validation", field: "due_date" } });
});

test("issue page: edit description, comment, reply, edit and delete a comment with replies leaves a placeholder", async ({ page }) => {
  await workspace(page);
  const issue = await createIssue(page, "Release checklist");
  await issueLink(page, "Release checklist").click();
  const description = await editDescription(page, "**Release plan**");
  await description.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(description.getByText("Release plan", { exact: true })).toBeVisible();

  const patches: object[] = [];
  page.on("request", request => {
    if (request.method() === "PATCH" && new URL(request.url()).pathname === `/api/issues/${issue.id}`) {
      patches.push(request.postDataJSON());
    }
  });
  await page.getByRole("button", { name: t("issueAddProperty"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("issueDates"), exact: true }).click();
  const date = page.getByLabel(t("issueDueDate"), { exact: true });
  await date.focus();
  for (const digit of "06152031") await page.keyboard.press(digit);
  await expect(date).toHaveValue("2031-06-15");
  expect(patches).toEqual([]);
  await page.getByRole("heading", { name: "Release checklist", exact: true }).click();
  await expect.poll(() => patches).toEqual([{ due_date: "2031-06-15" }]);

  await comment(page, "Start with the changelog");
  const root = page.getByRole("article").filter({ hasText: "Start with the changelog" });
  await root.getByRole("button", { name: t("issueReply"), exact: true }).click();
  await page.getByRole("textbox", { name: t("issueReplyBody"), exact: true }).fill("Changelog updated");
  await root.getByRole("button", { name: t("issueSend"), exact: true }).click();
  await expect(page.getByText("Changelog updated", { exact: true })).toBeVisible();
  await root.getByRole("button", { name: t("commentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("commentActionPin"), exact: true }).click();
  const pinned = page.getByRole("region", { name: t("commentPinnedHeading"), exact: true });
  await expect(pinned.getByRole("link")).toContainText("Start with the changelog");
  await expect(root.getByText(t("commentPinnedBadge"), { exact: true })).toBeVisible();
  await root.getByRole("button", { name: t("commentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("issueEditComment"), exact: true }).click();
  await page.getByRole("textbox", { name: t("issueEditCommentBody"), exact: true }).fill("Review the changelog");
  await page.getByRole("button", { name: t("save"), exact: true }).click();
  const updated = page.getByRole("article").filter({ hasText: "Review the changelog" });
  await expect(pinned.getByRole("link")).toContainText("Review the changelog");
  await updated.getByRole("button", { name: t("commentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("issueDeleteComment"), exact: true }).click();
  await page.getByRole("dialog", { name: t("issueConfirmDeleteComment") })
    .getByRole("button", { name: t("issueConfirmDeleteComment"), exact: true }).click();
  await expect(page.getByText(t("issueCommentDeleted"), { exact: true })).toBeVisible();
  await expect(pinned).toHaveCount(0);
  await expect(page.getByText("Changelog updated", { exact: true })).toBeVisible();
  expect(patches).toEqual([{ due_date: "2031-06-15" }]);
  await page.reload();
  await page.getByRole("button", { name: t("issueDates"), exact: true }).click();
  await expect(date).toHaveValue("2031-06-15");
});

test("pin an issue and reorder pins in the sidebar", async ({ page }) => {
  await workspace(page);
  const first = await createIssue(page, "First pin");
  const second = await createIssue(page, "Second pin");
  const pins = column(page, t("sidebarPins"));
  for (const title of ["First pin", "Second pin"]) {
    await issueLink(page.getByRole("main"), title).click();
    await page.getByRole("button", { name: t("issueMoreActions"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("issueActionPinToSidebar"), exact: true }).click();
    await expect(pins.getByRole("link", { name: new RegExp(title) })).toBeVisible();
    await openBoard(page);
  }
  const names = [`${first.identifier} First pin`, `${second.identifier} Second pin`];
  const links = pins.getByRole("link");
  await expect(links).toHaveText(names);
  const reordered = page.waitForResponse(response => new URL(response.url()).pathname === "/api/pins/order" &&
    response.request().method() === "PUT");
  await pins.getByRole("button", { name: t("moveUp", { name: names[1]! }), exact: true }).click();
  expect((await reordered).status()).toBe(200);
  await expect(links).toHaveText([...names].reverse());
  await page.reload();
  await expect(links).toHaveText([...names].reverse());
});

// The exit codes scripts and agents branch on (server/internal/cli/exit.go).
const cliExit = { ok: 0, usage: 2, auth: 3, notFound: 4 } as const;

test("the cli lists and creates issues that then appear in the browser and reports failures by exit code", async ({ page }) => {
  const owner = await workspace(page);
  const result = await write(page, "POST", "/api/tokens", owner.id, { name: "CLI browser test", expires_in_days: null });
  expect(result.status()).toBe(201);
  const { token } = await result.json() as { token: string };
  const home = await mkdtemp(join(tmpdir(), "baton-e2e-cli-"));
  const loggedOutHome = await mkdtemp(join(tmpdir(), "baton-e2e-cli-logged-out-"));
  const baton = fileURLToPath(new URL("../server/bin/baton", import.meta.url));
  try {
    const base = childEnv();
    delete base.BATON_TOKEN;
    delete base.BATON_RUN_TOKEN;
    const env = { ...base, BATON_HOME: home, BATON_TOKEN: token };
    const invoke = (args: string[], status: number, commandEnv: NodeJS.ProcessEnv = env) => {
      const command = spawnSync(baton, args, { env: commandEnv, encoding: "utf8", timeout: 5000 });
      if (command.error) throw command.error;
      expect(command.status, `baton ${args.join(" ")} exit code\n${command.stderr}`).toBe(status);
      return command;
    };
    const run = (...args: string[]) => invoke(args, cliExit.ok).stdout;
    run("config", "set", "server_url", serverUrl);
    run("workspace", "use", owner.slug);
    await expect(column(page, t("statusTodo")).getByText(t("issueColumnEmpty"))).toBeVisible();
    run("issue", "create", "--title", "Created by Baton CLI");
    await expect(issueLink(page, "Created by Baton CLI")).toBeVisible();
    expect(JSON.parse(run("issue", "list", "--output", "json"))).toEqual([
      expect.objectContaining({ title: "Created by Baton CLI" }),
    ]);

    // 2: the command line is wrong, or the server rejected the request with 400 "validation".
    invoke(["issue", "list", "--unknown-flag"], cliExit.usage);
    invoke(["issue", "create"], cliExit.usage);
    invoke(["issue", "create", "--title", "   "], cliExit.usage);
    // 3: no saved login and no BATON_TOKEN.
    expect(invoke(["whoami"], cliExit.auth, { ...base, BATON_HOME: loggedOutHome }).stderr).toContain("not logged in");
    // 4: the server answered 404.
    invoke(["issue", "get", randomUUID()], cliExit.notFound);
    expect(JSON.parse(run("issue", "list", "--output", "json"))).toHaveLength(1);
  } finally {
    await rm(home, { recursive: true, force: true });
    await rm(loggedOutHome, { recursive: true, force: true });
  }
});
