import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { switchIssueLayout, workspace, write } from "./support/work";

test("batch editing sets the parent and dates, then removes a label from the selected issues", async ({ page }) => {
  const owner = await workspace(page);
  async function create<T>(path: string, data: object): Promise<T> {
    const response = await write(page, "POST", path, owner.id, data);
    expect(response.status(), path).toBe(201);
    return response.json() as Promise<T>;
  }
  const label = await create<{ id: string }>("/api/labels", { name: "Needs copy", color: "#3b82f6" });
  const parent = await create<{ id: string; identifier: string }>("/api/issues", { title: "Launch plan" });
  const first = await create<{ id: string; identifier: string }>("/api/issues", { title: "Write the notes", label_ids: [label.id] });
  const second = await create<{ id: string; identifier: string }>("/api/issues", { title: "Record the demo", label_ids: [label.id] });

  await page.goto(`/${owner.slug}/issues`);
  await switchIssueLayout(page, "issueListView");
  const toolbar = page.getByRole("toolbar", { name: t("batchToolbarLabel") });
  async function select() {
    for (const issue of [first, second]) {
      await page.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: issue.identifier }), exact: true }).check();
    }
  }

  await select();
  await toolbar.getByLabel(t("batchActionParent"), { exact: true }).selectOption("__set__");
  const parentDialog = page.getByRole("dialog", { name: t("issueSetParent"), exact: true });
  await parentDialog.getByLabel(t("issueParent"), { exact: true }).fill(parent.identifier);
  await parentDialog.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(toolbar).toBeHidden();

  await select();
  await toolbar.getByLabel(t("batchActionDueDate"), { exact: true }).selectOption("__pick__");
  const dateDialog = page.getByRole("dialog", { name: t("cardPropDueDate"), exact: true });
  await dateDialog.getByLabel(t("cardPropDueDate"), { exact: true }).fill("2027-03-01");
  await dateDialog.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(toolbar).toBeHidden();

  await select();
  await toolbar.getByLabel(t("batchActionRemoveLabel"), { exact: true }).selectOption(label.id);
  await expect(toolbar).toBeHidden();

  for (const issue of [first, second]) {
    const response = await page.request.get(`/api/issues/${issue.id}`, { headers: { "X-Workspace-ID": owner.id } });
    expect(await response.json()).toMatchObject({ parent_id: parent.id, due_date: "2027-03-01", labels: [] });
  }
});
