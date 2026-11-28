import { expect, test } from "@playwright/test";
import { format, t } from "../packages/views/i18n";
import { createIssue, issueLink, workspace, write } from "./support/work";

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
  await dialog.getByLabel(t("issueAssignee"), { exact: true }).selectOption(`agent:${agent.id}`);
  await dialog.getByLabel(t("issueDependencyCreate"), { exact: true }).fill(`${b.identifier}, ${c.identifier}`);
  const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/issues" &&
    response.request().method() === "POST");
  await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  const d = await response.json() as { id: string; identifier: string };
  const waiting = (count: number) => format(t("issueWaitingCount"), { count });
  const card = page.locator(`li[data-issue-id="${d.id}"]`);
  await expect(card.getByText(waiting(2), { exact: true })).toBeVisible();
  await issueLink(page, dTitle).click();
  const dependencies = page.getByRole("region", { name: t("issueDependencies"), exact: true });
  await expect(dependencies.getByRole("link", { name: `${b.identifier} B · Draft` })).toBeVisible();
  await expect(dependencies.getByRole("link", { name: `${c.identifier} C · Review` })).toBeVisible();

  const runs = async (id: string) => {
    const result = await page.request.get(`/api/runs?issue_id=${id}`, { headers: { "X-Workspace-ID": owner.id } });
    expect(result.status()).toBe(200);
    return (await result.json() as { runs: { trigger_kind: string }[] }).runs;
  };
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
  await dependencies.getByRole("button", { name: format(t("issueDependencyRemoveNamed"), { issue: e.identifier }) }).click();
  await expect(dependencies.getByText(t("issueDependencyCancelled"), { exact: true })).toHaveCount(0);
  expect((await runs(a.id)).map(run => run.trigger_kind)).toEqual(["dependency"]);
});
