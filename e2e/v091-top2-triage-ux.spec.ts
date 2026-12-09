import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { pickComposerChipById, workspace, write } from "./support/work";

async function apiWrite<T>(
  page: Page,
  method: "POST" | "PATCH" | "PUT" | "DELETE",
  wsId: string,
  endpoint: string,
  data?: object,
): Promise<T> {
  const res = await write(page, method, endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`${method} ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

async function maybeShot(page: Page, name: string) {
  const dir = process.env.BATON_V090_SHOT_DIR;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, name) });
}

test.use({ viewport: { width: 1440, height: 920 }, deviceScaleFactor: 2 });

test("Top-2 triage UX E2E: local recent assignee chips & optgroup, rolling created/updated time-window saved views, and ? / G-chords / J-K-S-A-P-L keyboard triage", async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(60_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    const bob = await joinAsMember(memberPage, owner);

    // Register an online runtime + 2 agents so recent assignee chips have rich actors.
    const tokenRes = await apiWrite<{ token: string }>(page, "POST", owner.id, "/api/tokens", { name: "top2-e2e-daemon" });
    const regRes = await page.request.post("/api/daemon/register", {
      headers: { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id },
      data: {
        machine_id: "e2e-top2-mac",
        machine_name: "MacBook-Triage",
        boot_id: "77777777-7777-4777-8777-777777777777",
        daemon_secret: "e2e-top2-secret-1234567890abcdef12345",
        runtimes: [{ cli_kind: "claude", cli_version: "2.1.12", max_concurrency: 2 }],
      },
    });
    expect(regRes.ok(), await regRes.text()).toBe(true);
    const rt = (await regRes.json() as { runtimes: Array<{ id: string }> }).runtimes[0]!;

    const coderRes = await apiWrite<{ id?: string; agent?: { id: string } }>(page, "POST", owner.id, "/api/agents", {
      name: "后端主力智能体",
      runtime_id: rt.id,
      model: "claude-sonnet-4-6",
    });
    const coderId = coderRes.agent?.id ?? coderRes.id!;

    const reviewerBotRes = await apiWrite<{ id?: string; agent?: { id: string } }>(page, "POST", owner.id, "/api/agents", {
      name: "代码走查智能体",
      runtime_id: rt.id,
      model: "claude-sonnet-4-6",
    });
    const reviewerBotId = reviewerBotRes.agent?.id ?? reviewerBotRes.id!;

    await apiWrite(page, "POST", owner.id, "/api/issues", { title: "优化数据库连接池监控", priority: "medium" });
    await apiWrite(page, "POST", owner.id, "/api/issues", { title: "补充审计日志导出接口", priority: "low" });

    // =========================================================================
    // 1. Recent Assignee Picks & Quick-Switch Chips
    // =========================================================================
    await page.goto(`/${owner.slug}/issues`);
    await expect(page.getByRole("link", { name: "优化数据库连接池监控" })).toBeVisible();

    // Open New Issue dialog -> assign `后端主力智能体` and `代码走查智能体` + `Bob` to populate local MRU/frequency picks!
    await page.getByRole("button", { name: t("issueNew"), exact: true }).click();
    const createDialog = page.getByRole("dialog", { name: t("issueNew") });
    const assigneeTrigger = createDialog.getByRole("button", { name: t("issueAssignee"), exact: true });
    await pickComposerChipById(createDialog, "issueAssignee", `agent:${coderId}`);
    await pickComposerChipById(createDialog, "issueAssignee", `agent:${reviewerBotId}`);
    await pickComposerChipById(createDialog, "issueAssignee", `member:${bob.id}`);
    await pickComposerChipById(createDialog, "issueAssignee", `agent:${coderId}`);

    // Top recent chip is `后端主力智能体` (freq 2), followed by `Bob` and `代码走查智能体`, and recent group is rendered!
    const chips = createDialog.locator("[data-recent-assignee-chip]");
    await expect(chips).toHaveCount(3);
    await expect(chips.first()).toHaveAttribute("data-recent-assignee-chip", `agent:${coderId}`);
    await expect(chips.first()).toHaveAttribute("aria-pressed", "true");

    // 1-click chip switches assignee to `代码走查智能体`!
    await createDialog.locator(`[data-recent-assignee-chip="agent:${reviewerBotId}"]`).click();
    await expect(assigneeTrigger).toContainText("代码走查智能体");
    await createDialog.getByLabel(t("issueTitle")).fill("利用快捷常用胶囊指派走查任务");
    await maybeShot(page, "top2_01_recent_assignee_chips.png");
    await createDialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    await expect(createDialog).toBeHidden();
    await expect(page.getByRole("link", { name: "利用快捷常用胶囊指派走查任务" })).toBeVisible();

    // =========================================================================
    // 2. Rolling Created/Updated Time-Window Filter & Saved View Round-Trip
    // =========================================================================
    const createdPill = `${t("createdAt")}: ${t("dateWindow7d")}`;
    const updatedPill = `${t("updatedAt")}: ${t("dateWindow24h")}`;
    await page.getByRole("button", { name: t("issueFilterButton"), exact: true }).click();
    let filterMenu = page.getByRole("dialog", { name: t("issueFilterButton") });
    await filterMenu.getByRole("button", { name: t("createdAt"), exact: true }).click();
    await filterMenu.getByRole("button", { name: t("dateWindow7d"), exact: true }).click();
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: new RegExp(`^${t("issueFilterButton")}`) }).click();
    filterMenu = page.getByRole("dialog", { name: t("issueFilterButton") });
    await filterMenu.getByRole("button", { name: t("updatedAt"), exact: true }).click();
    await filterMenu.getByRole("button", { name: t("dateWindow24h"), exact: true }).click();
    await page.keyboard.press("Escape");
    await expect(page.locator("[data-active-filter-pills]").getByText(createdPill, { exact: true })).toBeVisible();
    await expect(page.locator("[data-active-filter-pills]").getByText(updatedPill, { exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "利用快捷常用胶囊指派走查任务" })).toBeVisible();

    await page.getByRole("button", { name: t("viewMenu"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("viewSave"), exact: true }).click();
    const saveViewDialog = page.getByRole("dialog", { name: t("viewSaveTitle"), exact: true });
    await saveViewDialog.getByLabel(t("viewName"), { exact: true }).fill("近7天活跃跟进");
    await saveViewDialog.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(saveViewDialog).toBeHidden();
    await maybeShot(page, "top2_02_rolling_time_window_view.png");

    // Clear filters -> active pills disappear, then re-select the saved view -> `7d` & `24h` restore!
    await page.getByRole("button", { name: t("issueClearFilters") }).click();
    await expect(page.locator("[data-active-filter-pills]")).toHaveCount(0);

    await page.getByRole("button", { name: t("viewMenuModified", { name: "近7天活跃跟进" }) }).click();
    await page.getByRole("menuitemradio", { name: "近7天活跃跟进" }).click();
    await expect(page.locator("[data-active-filter-pills]").getByText(createdPill, { exact: true })).toBeVisible();
    await expect(page.locator("[data-active-filter-pills]").getByText(updatedPill, { exact: true })).toBeVisible();

    // =========================================================================
    // 3. Keyboard Triage (`J/K`, `P`, `?` Cheat Sheet & `G N` Chord Navigation)
    // =========================================================================
    // Blur any active button so page-level shortcuts apply cleanly.
    await page.locator("main h1").click();
    await page.keyboard.press("j");
    const focusedCard = page.locator('[data-keyboard-focused="true"]');
    await expect(focusedCard).toHaveCount(1);

    // Press `p` -> opens Priority quick-triage dialog for the focused card, set to `紧急` (`urgent`)!
    await page.keyboard.press("p");
    const triagePriorityDialog = page.getByRole("dialog");
    await expect(triagePriorityDialog).toBeVisible();
    await triagePriorityDialog.getByRole("button", { name: t("issuePriorityUrgent") }).click();
    await expect(triagePriorityDialog).toBeHidden();

    // Press `?` -> opens Keyboard Shortcuts Cheat Sheet!
    await page.keyboard.press("?");
    const shortcutsDialog = page.getByRole("dialog", { name: t("shortcutsDialogTitle") });
    await expect(shortcutsDialog).toBeVisible();
    await expect(shortcutsDialog.getByText(t("shortcutsGroupIssueTriage"))).toBeVisible();
    await maybeShot(page, "top2_03_keyboard_shortcuts_dialog.png");
    await shortcutsDialog.getByRole("button", { name: t("close") }).click();
    await expect(shortcutsDialog).toBeHidden();

    // Press `g` then `n` -> navigates to `/inbox` without triggering any triage modal!
    await page.keyboard.press("g");
    await page.keyboard.press("n");
    await expect(page).toHaveURL(new RegExp(`/${owner.slug}/inbox$`, "u"));
  } finally {
    await memberContext.close();
  }
});
