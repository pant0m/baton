import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon } from "./support/daemon";
import { createIssue, issueLink, pickComposerChipById, workspace, write } from "./support/work";

async function issueRuns(page: Page, workspaceId: string, issueId: string) {
  const response = await page.request.get(`/api/runs?issue_id=${issueId}`, {
    headers: { "X-Workspace-ID": workspaceId },
  });
  expect(response.status()).toBe(200);
  const { runs } = await response.json() as {
    runs: { agent_id: string; trigger_kind: string; status: string }[];
  };
  return runs;
}

test("issue dependencies hold assignment until the last unmet blocker is complete or removed", async ({ page }) => {
  const owner = await workspace(page);
  const agentResponse = await write(page, "POST", "/api/agents", owner.id, { name: "Dependency runner" });
  expect(agentResponse.status()).toBe(201);
  const agent = await agentResponse.json() as { id: string };

  await page.goto(`/${owner.slug}/issues`);
  const a = await createIssue(page, "A · Publish");
  const b = await createIssue(page, "B · Draft");
  const c = await createIssue(page, "C · Review");
  const e = await createIssue(page, "E · Optional check");

  const dTitle = "D · Prepare release";
  await page.getByRole("button", { name: t("issueNew"), exact: true }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  await dialog.getByLabel(t("issueTitle"), { exact: true }).fill(dTitle);
  await pickComposerChipById(dialog, "issueAssignee", `agent:${agent.id}`);
  await dialog.getByRole("button", { name: t("issueCreateMoreFields"), exact: true }).click();
  await dialog.getByLabel(t("issueDependencyCreate"), { exact: true }).fill(`${b.identifier}, ${c.identifier}`);
  const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/issues" &&
    response.request().method() === "POST");
  await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  const d = await response.json() as { id: string; identifier: string };
  const waiting = (count: number) => t("issueWaitingCount", { count });
  const card = page.locator(`li[data-issue-id="${d.id}"]`);
  await expect(card.getByText(waiting(2), { exact: true })).toBeVisible();
  await card.getByRole("button", { name: waiting(2), exact: true }).hover();
  const explanation = card.getByRole("tooltip");
  await expect(explanation.getByText(t("issueWaitingProgress", { done: 0, total: 2 }), { exact: true })).toBeVisible();
  await expect(explanation.getByText(t("issueWaitingStartAuto"), { exact: true })).toBeVisible();
  await issueLink(page, dTitle).click();
  const dependencies = page.getByRole("region", { name: t("issueDependencies"), exact: true });
  await expect(dependencies.getByRole("link", { name: `${b.identifier} B · Draft` })).toBeVisible();
  await expect(dependencies.getByRole("link", { name: `${c.identifier} C · Review` })).toBeVisible();

  const runs = (id: string) => issueRuns(page, owner.id, id);
  const setStatus = async (id: string, status: string) => {
    const updated = await write(page, "PATCH", `/api/issues/${id}`, owner.id, { status_key: status });
    expect(updated.status()).toBe(200);
  };
  expect(await runs(d.id)).toEqual([]);
  await setStatus(b.id, "done");
  await expect(dependencies.getByText(waiting(1), { exact: true })).toBeVisible();
  expect(await runs(d.id)).toEqual([]);
  await setStatus(c.id, "done");
  await expect(dependencies.getByText(waiting(1), { exact: true })).toHaveCount(0);
  expect((await runs(d.id)).map(run => run.trigger_kind)).toEqual(["dependency"]);

  expect((await write(page, "POST", `/api/issues/${b.id}/dependencies`, owner.id, { blocker: d.identifier })).status()).toBe(409);
  expect((await write(page, "POST", `/api/issues/${a.id}/dependencies`, owner.id, { blocker: e.identifier })).status()).toBe(204);
  expect((await write(page, "PATCH", `/api/issues/${a.id}`, owner.id, { assignee: { type: "agent", id: agent.id } })).status()).toBe(200);
  await setStatus(e.id, "cancelled");
  expect(await runs(a.id)).toEqual([]);

  await page.goto(`/${owner.slug}/issues/${a.identifier}`);
  await expect(dependencies.getByText(t("issueDependencyCancelled"), { exact: true })).toBeVisible();
  await dependencies.getByRole("button", { name: t("issueDependencyRemoveNamed", { issue: e.identifier }) }).click();
  await expect(dependencies.getByText(t("issueDependencyCancelled"), { exact: true })).toHaveCount(0);
  expect((await runs(a.id)).map(run => run.trigger_kind)).toEqual(["dependency"]);
});

test("a squad leader sets a sub-issue prerequisite via MCP and the member runs after it is done", async ({ page }) => {
  test.setTimeout(60_000);
  const owner = await workspace(page);
  await withMultiCLIDaemon(page, owner.id, async daemon => {
    async function create<T>(path: string, data: object): Promise<T> {
      const response = await write(page, "POST", path, owner.id, data);
      expect(response.status(), path).toBe(201);
      return response.json();
    }

    const leader = await create<{ id: string }>("/api/agents", {
      name: "Dependency lead", runtime_id: daemon.runtimes.claude,
    });
    const member = await create<{ id: string }>("/api/agents", {
      name: "Dependency member", runtime_id: daemon.runtimes.claude,
    });
    const { squad } = await create<{ squad: { id: string } }>("/api/squads", {
      name: "Dependency squad", mode: "leader_dispatch", leader_agent_id: leader.id,
      members: [{ member_type: "agent", member_id: member.id, role: "Publish the release" }],
    });
    const parent = await create<{ id: string }>("/api/issues", { title: "Plan the release", status_key: "todo" });
    const child = await create<{ id: string; identifier: string }>("/api/issues", {
      title: "Publish the release", parent_id: parent.id, status_key: "todo",
    });
    const blocker = await create<{ id: string; identifier: string }>("/api/issues", {
      title: "Draft the release notes", status_key: "todo",
    });

    const assignedParent = await write(page, "PATCH", `/api/issues/${parent.id}`, owner.id, {
      assignee: { type: "squad", id: squad.id },
      description: `[e2e:mcp-dependency] ${child.identifier} ${blocker.identifier}`,
    });
    expect(assignedParent.status()).toBe(200);
    await expect.poll(() => issueRuns(page, owner.id, parent.id), {
      message: "The squad leader completes the MCP dependency calls", timeout: 15_000,
    }).toMatchObject([{ agent_id: leader.id, status: "completed" }]);

    const deps = await page.request.get(`/api/issues/${child.id}/dependencies`, {
      headers: { "X-Workspace-ID": owner.id },
    });
    expect(deps.status()).toBe(200);
    expect(await deps.json()).toMatchObject({
      waiting_on: [{ id: blocker.id, identifier: blocker.identifier, state: "waiting" }],
    });

    const assignedChild = await write(page, "PATCH", `/api/issues/${child.id}`, owner.id, {
      assignee: { type: "agent", id: member.id },
    });
    expect(assignedChild.status()).toBe(200);
    expect(await issueRuns(page, owner.id, child.id)).toEqual([]);

    const completedBlocker = await write(page, "PATCH", `/api/issues/${blocker.id}`, owner.id, { status_key: "done" });
    expect(completedBlocker.status()).toBe(200);
    await expect.poll(() => issueRuns(page, owner.id, child.id), { timeout: 15_000 }).toMatchObject([
      { agent_id: member.id, trigger_kind: "dependency", status: "completed" },
    ]);
  });
});
