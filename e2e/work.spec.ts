import { spawnSync } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { format, t } from "../packages/views/i18n";
import { childEnv } from "./support/child-env";
import { serverUrl } from "./support/ports";
import { column, comment, createIssue, editDescription, issueLink, moveButton, workspace, write } from "./support/work";

test.use({ locale: "en-US" });

async function createProject(page: Page, name: string) {
  await page.getByRole("link", { name: t("projects"), exact: true }).click();
  await page.getByRole("button", { name: t("projectCreate"), exact: true }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel(t("projectName"), { exact: true }).fill(name);
  await form.getByRole("button", { name: t("projectCreateSubmit"), exact: true }).click();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
}

async function createWorkflow(page: Page, name: string, handoff?: string) {
  await page.getByRole("link", { name: t("workflows"), exact: true }).click();
  await page.getByRole("link", { name: t("workflowNew"), exact: true }).click();
  await page.getByLabel(t("workflowName"), { exact: true }).fill(name);
  if (handoff) {
    await page.getByRole("checkbox", { name: t("statusInProgress"), exact: true }).check();
    await page.getByRole("group", { name: t("statusInProgress"), exact: true })
      .getByLabel(t("workflowHandoff")).selectOption({ label: handoff });
  }
  await page.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(page.getByRole("link", { name, exact: true })).toBeVisible();
}

async function openBoard(page: Page) {
  await page.getByRole("navigation", { name: t("workspaceNav") })
    .getByRole("link", { name: t("issues"), exact: true }).click();
}

test("create a project, add a repository, create issues, and see them on the board", async ({ page }) => {
  await workspace(page);

  await page.getByRole("link", { name: t("statuses"), exact: true }).click();
  const started = column(page, t("started"));
  await started.getByRole("button", { name: t("newStatus"), exact: true }).click();
  const status = page.getByRole("dialog");
  await status.getByLabel(t("statusName"), { exact: true }).fill("Ready to ship");
  await status.getByRole("button", { name: t("save"), exact: true }).click();
  const up = started.getByRole("button", { name: format(t("moveUp"), { name: "Ready to ship" }) });
  await expect(up).toBeEnabled();
  const labels = started.getByRole("listitem").locator("strong");
  const order = await labels.allTextContents();
  const index = order.indexOf("Ready to ship");
  expect(index).toBeGreaterThan(0);
  order.splice(index, 1);
  order.splice(index - 1, 0, "Ready to ship");
  await up.click();
  await expect(labels).toHaveText(order);
  await expect(started.getByText(t("saving"), { exact: true })).toBeHidden();
  await expect(labels).toHaveText(order);
  await expect(up).toBeFocused();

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

async function startDrag(page: Page, identifier: string, target: Locator, verticalFraction: number) {
  const handle = page.getByRole("button", { name: format(t("issueDrag"), { name: identifier }), exact: true });
  await handle.scrollIntoViewIfNeeded();
  const from = await handle.boundingBox();
  const to = await target.boundingBox();
  if (!from || !to) throw new Error("Drag endpoints are missing");
  const x = from.x + from.width / 2;
  const y = from.y + from.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x, y + 8);
  await page.mouse.move(to.x + to.width / 2, to.y + to.height * verticalFraction, { steps: 10 });
}

test("drag a card to another column and within a column; the order survives a reload", async ({ page }) => {
  await workspace(page);
  const a = await createIssue(page, "First card");
  const b = await createIssue(page, "Second card");
  await createIssue(page, "Third card");
  const todo = column(page, t("statusTodo"));
  const doing = column(page, t("statusInProgress"));
  const order = todo.getByRole("link");
  await expect(order).toHaveText(["Third card", "Second card", "First card"]);

  const move = moveButton(page, b.identifier);
  await move.press("Enter");
  await page.getByRole("menuitem", { name: format(t("moveUp"), { name: b.identifier }) }).press("Enter");
  await expect(order).toHaveText(["Second card", "Third card", "First card"]);
  await expect(move).toBeFocused();
  await move.press("Enter");
  await page.getByRole("menuitem", { name: format(t("moveDown"), { name: b.identifier }) }).press("Enter");
  await expect(order).toHaveText(["Third card", "Second card", "First card"]);
  await expect(move).toBeFocused();

  await startDrag(page, a.identifier, todo.getByRole("listitem").filter({ has: issueLink(page, "Third card") }), 0.25);
  await expect(page.getByText(format(t("issueDragOver"), {
    name: a.identifier, status: t("statusTodo"), position: 1, count: 3,
  }), { exact: true })).toBeAttached();
  await page.mouse.up();
  await expect(order).toHaveText(["First card", "Third card", "Second card"]);

  await startDrag(page, b.identifier, doing.getByText(t("issueColumnEmpty"), { exact: true }), 0.5);
  const moved = page.waitForResponse(response => new URL(response.url()).pathname === `/api/issues/${b.id}/move` &&
    response.request().method() === "POST");
  await page.mouse.up();
  await expect(issueLink(doing, "Second card")).toBeVisible();
  expect((await moved).status()).toBe(200);
  await page.reload();
  await expect(order).toHaveText(["First card", "Third card"]);
  await expect(issueLink(doing, "Second card")).toBeVisible();
});

test("a workflow with a member handoff reassigns the issue after confirmation", async ({ page }) => {
  const owner = await workspace(page);
  const members = await page.request.get("/api/members", { headers: { "X-Workspace-ID": owner.id } });
  expect(members.status()).toBe(200);
  const { members: [member] } = await members.json() as { members: { name: string }[] };
  if (!member) throw new Error("Workspace owner is missing from the member list");
  await createWorkflow(page, "Review flow", `${member.name} · ${owner.email}`);
  await createProject(page, "Reviews");
  const workflow = page.getByLabel(t("workflows"), { exact: true });
  await workflow.selectOption({ label: "Review flow" });
  await expect(workflow).toBeEnabled();
  await expect(workflow.locator("option:checked")).toHaveText("Review flow");
  const issue = await createIssue(page, "Review release notes");
  await moveButton(page, issue.identifier).click();
  await page.getByRole("menuitem", { name: format(t("issueMoveToTop"), { status: t("statusInProgress") }) }).click();
  const confirm = page.getByRole("dialog", { name: t("issueConfirmMove") });
  await expect(confirm.getByText(format(t("issueHandoffMove"), { status: t("statusInProgress"), member: member.name }))).toBeVisible();
  await expect(issueLink(column(page, t("statusTodo")), "Review release notes")).toBeVisible();
  await confirm.getByRole("button", { name: t("issueConfirmMove"), exact: true }).click();
  await issueLink(column(page, t("statusInProgress")), "Review release notes").click();
  await expect(page.getByLabel(t("issueAssignee"), { exact: true }).locator("option:checked")).toHaveText(member.name);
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
    name: format(t("workflowRemapRow"), { name: t("statusInProgress"), count: 1 }),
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
  await expect(children.getByLabel(format(t("issueSubtaskProgress"), { done: 0, total: 1 }))).toBeVisible();
  const cycle = await write(page, "PATCH", `/api/issues/${parent.id}`, owner.id, { parent_id: child });
  expect(cycle.status()).toBe(409);
  expect(await cycle.json()).toMatchObject({ error: { code: "parent_cycle" } });
  await children.getByRole("link", { name: /Child issue/ }).click();
  await expect(page.getByRole("heading", { name: "Child issue", exact: true })).toBeVisible();
  const status = page.getByLabel(t("issueStatus"), { exact: true });
  await status.selectOption("done");
  await expect(status).toBeEnabled();
  await expect(status).toHaveValue("done");
  await page.goBack();
  await expect(children.getByLabel(format(t("issueSubtaskProgress"), { done: 1, total: 1 }))).toBeVisible();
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
  await root.getByRole("button", { name: t("issueEditComment"), exact: true }).click();
  await page.getByRole("textbox", { name: t("issueEditCommentBody"), exact: true }).fill("Review the changelog");
  await page.getByRole("button", { name: t("save"), exact: true }).click();
  const updated = page.getByRole("article").filter({ hasText: "Review the changelog" });
  await updated.getByRole("button", { name: t("issueDeleteComment"), exact: true }).click();
  await page.getByRole("dialog", { name: t("issueConfirmDeleteComment") })
    .getByRole("button", { name: t("issueConfirmDeleteComment"), exact: true }).click();
  await expect(page.getByText(t("issueCommentDeleted"), { exact: true })).toBeVisible();
  await expect(page.getByText("Changelog updated", { exact: true })).toBeVisible();
  expect(patches).toEqual([{ due_date: "2031-06-15" }]);
  await page.reload();
  await expect(date).toHaveValue("2031-06-15");
});

test("pin an issue and reorder pins in the sidebar", async ({ page }) => {
  await workspace(page);
  const first = await createIssue(page, "First pin");
  const second = await createIssue(page, "Second pin");
  const pins = column(page, t("sidebarPins"));
  for (const title of ["First pin", "Second pin"]) {
    await issueLink(page.getByRole("main"), title).click();
    await page.getByRole("button", { name: t("issuePin"), exact: true }).click();
    await expect(pins.getByRole("link", { name: new RegExp(title) })).toBeVisible();
    await openBoard(page);
  }
  const names = [`${first.identifier} First pin`, `${second.identifier} Second pin`];
  const links = pins.getByRole("link");
  await expect(links).toHaveText(names);
  const reordered = page.waitForResponse(response => new URL(response.url()).pathname === "/api/pins/order" &&
    response.request().method() === "PUT");
  await pins.getByRole("button", { name: format(t("moveUp"), { name: names[1]! }), exact: true }).click();
  expect((await reordered).status()).toBe(200);
  await expect(links).toHaveText([...names].reverse());
  await page.reload();
  await expect(links).toHaveText([...names].reverse());
});

test("the cli lists and creates issues that then appear in the browser", async ({ page }) => {
  const owner = await workspace(page);
  const result = await write(page, "POST", "/api/tokens", owner.id, { name: "CLI browser test", expires_in_days: null });
  expect(result.status()).toBe(201);
  const { token } = await result.json() as { token: string };
  const home = await mkdtemp(join(tmpdir(), "baton-e2e-cli-"));
  const baton = fileURLToPath(new URL("../server/bin/baton", import.meta.url));
  try {
    const env = { ...childEnv(), BATON_HOME: home, BATON_TOKEN: token };
    const run = (...args: string[]) => {
      const command = spawnSync(baton, args, { env, encoding: "utf8", timeout: 5000 });
      if (command.error) throw command.error;
      expect(command.status, `baton ${args.join(" ")} exit code`).toBe(0);
      return command.stdout;
    };
    run("config", "set", "server_url", serverUrl);
    run("workspace", "use", owner.slug);
    await expect(column(page, t("statusTodo")).getByText(t("issueColumnEmpty"))).toBeVisible();
    run("issue", "create", "--title", "Created by Baton CLI");
    await expect(issueLink(page, "Created by Baton CLI")).toBeVisible();
    expect(JSON.parse(run("issue", "list", "--output", "json"))).toEqual([
      expect.objectContaining({ title: "Created by Baton CLI" }),
    ]);
  } finally {
    await rm(home, { recursive: true, force: true });
  }
});
