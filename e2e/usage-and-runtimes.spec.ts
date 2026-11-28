import { expect, test as base, type Locator, type Page } from "@playwright/test";
import { paths } from "../packages/core/paths";
import { format, t } from "../packages/views/i18n";
import { tChats } from "../packages/views/i18n/zh-chats";
import { controlStack } from "./support/control";
import { releasePi, withDaemon, type TestDaemon } from "./support/daemon";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

const oauthSecret = "e2e-oauth-access-secret-123";

type Run = { id: string; status: string };
type UsageSummary = { totals: { run_count: number; total_tokens: number } };
type UsageBudget = {
  configured: boolean; period: string; token_limit: number | null; cost_usd_limit: number | null;
  current: { scope: string; total_tokens: number; cost_usd: number | null };
};
type ProviderList = { providers: { provider: string; status: string; auth_type?: string; reason?: string; model_count: number }[] };
type Key = Parameters<typeof t>[0];
const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const label = (root: Page | Locator, name: string) => root.getByLabel(name, { exact: true });

const test = base.extend<{ stack: { owner: Awaited<ReturnType<typeof workspace>>; daemon: TestDaemon } }>({
  stack: async ({ page, context }, use) => {
    await context.route(url => url.origin !== webUrl, route => route.abort());
    const owner = await workspace(page);
    await withDaemon(page, owner.id, daemon => use({ owner, daemon }));
  },
});

test.describe.configure({ timeout: 90_000 });
test.use({ actionTimeout: 10_000 });

async function get<T>(page: Page, workspaceId: string, path: string): Promise<T> {
  const response = await page.request.get(path, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status(), path).toBe(200);
  return response.json();
}

async function createAgent(page: Page, workspaceId: string, runtimeId: string, name: string) {
  const response = await write(page, "POST", "/api/agents", workspaceId, {
    name, runtime_id: runtimeId, instructions: "Review release work.", max_concurrency: 1,
  });
  expect(response.status()).toBe(201);
  const agent: { id: string; name: string } = await response.json();
  return agent;
}

// The value cell of a KPI card, located through the card's own term so other numbers on the page cannot match.
function stat(page: Page, key: Key) {
  return page.locator("dl > div").filter({ has: page.getByText(t(key), { exact: true }) }).locator("dd");
}

async function expectStats(page: Page, expected: { runs: string; tokens: string; cost: string }) {
  await expect(page.locator("[aria-busy]")).toHaveCount(0);
  await expect(stat(page, "usageTotalRuns").first()).toHaveText(expected.runs);
  await expect(stat(page, "usageTotalTokens").first()).toHaveText(expected.tokens);
  await expect(stat(page, "usageReportedCost").first()).toHaveText(expected.cost);
}

async function expectSingleRunBreakdown(page: Page, agentName: string) {
  await expect(stat(page, "usageTotalRuns").nth(1))
    .toHaveText(format(t("usageRunBreakdown"), { completed: "1", failed: "0", cancelled: "0" }));
  await expect(stat(page, "usageTotalTokens").nth(1)).toHaveText(format(t("usageTokenBreakdown"), { input: "125", output: "25" }));
  await expect(stat(page, "usageActiveAgents").first()).toHaveText("1");
  const model = page.getByRole("region", { name: t("usageByModel"), exact: true })
    .getByRole("row").filter({ hasText: "fake-pi-1.6.1" });
  await expect(model.getByRole("rowheader")).toContainText("baton-e2e");
  await expect(model.getByRole("cell")).toHaveText(["1", "125", "25", "64 / 0", "214", "$0.0012"]);
  const agent = page.getByRole("region", { name: t("usageByAgent"), exact: true })
    .getByRole("row").filter({ has: page.getByRole("link", { name: agentName, exact: true }) });
  await expect(agent.getByRole("cell")).toHaveText([/^1/u, "214", "$0.0012"]);
}

async function pick(page: Page, group: Key, option: Key, query: string) {
  const choice = button(page.getByRole("group", { name: t(group), exact: true }), t(option));
  const fetched = page.waitForResponse(response => {
    const url = new URL(response.url());
    return url.pathname === "/api/usage/summary" && url.search.includes(query);
  });
  await choice.click();
  expect((await fetched).status()).toBe(200);
  await expect(choice).toHaveAttribute("aria-pressed", "true");
}

test("usage analytics separate task runs from the caller's private chats", async ({ page, stack, browser, baseURL }) => {
  const { owner, daemon } = stack;
  const agent = await createAgent(page, owner.id, daemon.runtimeId, "Usage reviewer");

  await test.step("Complete one task run and one private chat turn on fake Pi", async () => {
    const issue = await createIssue(page, "[e2e:usage] Summarize release usage", { status: "in_progress", assignee: `agent:${agent.id}` });
    await expect.poll(async () => (await get<{ runs: Run[] }>(page, owner.id, `/api/issues/${issue.id}/runs`)).runs
      .map(run => run.status), { timeout: 15_000 }).toEqual(["completed"]);

    await page.goto(`/${owner.slug}/chats`);
    await button(page, tChats("chatNew")).click();
    const form = page.getByRole("dialog", { name: tChats("chatCreateTitle"), exact: true });
    await form.getByRole("radio", { name: new RegExp(agent.name, "u") }).check();
    await label(form, tChats("chatCreateTitleLabel")).fill("Private usage check");
    await button(form, tChats("chatCreateSubmit")).click();
    await expect(page.getByRole("heading", { name: "Private usage check", exact: true })).toBeVisible();
    const chat = `/api/chats/${new URL(page.url()).pathname.split("/").at(-1)!}`;
    await label(page, tChats("chatComposerLabel")).fill("Start the private conversation");
    await button(page, tChats("chatSend")).click();
    await expect(page.getByText(/^Streaming the first reply\./u)).toBeVisible();
    const { active_run: run } = await get<{ active_run: Run | null }>(page, owner.id, chat);
    await releasePi(daemon, run!.id, "finish");
    await expect(button(page, tChats("chatStop"))).toBeHidden();
    await expect.poll(async () => (await get<{ active_run: Run | null }>(page, owner.id, chat)).active_run).toBeNull();
  });

  await test.step("Read task-run usage from the settings hub across every range", async () => {
    await page.getByRole("link", { name: t("settings"), exact: true }).click();
    await page.getByRole("navigation", { name: t("settingsNav"), exact: true })
      .getByRole("link", { name: t("usage"), exact: true }).click();
    await expect(page).toHaveURL(`/${owner.slug}/settings/usage`);
    await expect(page.getByRole("heading", { name: t("usage"), level: 1 })).toBeVisible();
    const scope = page.getByRole("group", { name: t("usageScope"), exact: true });
    await expect(button(scope, t("usageScopeIssue"))).toHaveAttribute("aria-pressed", "true");
    await expect(button(page.getByRole("group", { name: t("usageRange"), exact: true }), t("usageRange30d")))
      .toHaveAttribute("aria-pressed", "true");
    // The chat turn also ran today on the same agent, so a single task run proves private chats stay out.
    const taskOnly = { runs: "1", tokens: "214", cost: "$0.0012" };
    await expectStats(page, taskOnly);
    await expectSingleRunBreakdown(page, agent.name);
    await expect(page.getByRole("group", { name: format(t("usageDailyChart"), { metric: t("usageDailyTokens") }), exact: true })).toBeVisible();

    await pick(page, "usageRange", "usageRange7d", "range=7d");
    await expectStats(page, taskOnly);
    await pick(page, "usageRange", "usageRangeAll", "range=all");
    await expectStats(page, taskOnly);
    await expectSingleRunBreakdown(page, agent.name);
    await button(page.getByRole("group", { name: t("usageRange"), exact: true }), t("usageRange30d")).click();
    await expectStats(page, taskOnly);
  });

  await test.step("See the private chat run only under my private chats", async () => {
    await pick(page, "usageScope", "usageScopeMyChats", "scope=my_chats");
    await expect(page.getByText(t("usageScopeMyChatsHint"), { exact: true })).toBeVisible();
    await expectStats(page, { runs: "1", tokens: "214", cost: "$0.0012" });
    await expectSingleRunBreakdown(page, agent.name);
    await button(page.getByRole("group", { name: t("usageScope"), exact: true }), t("usageScopeIssue")).click();
    await expectStats(page, { runs: "1", tokens: "214", cost: "$0.0012" });
  });

  await test.step("Track task-run usage against a persisted workspace budget", async () => {
    const card = page.getByRole("region", { name: t("usageQuotaTitle"), exact: true });
    await expect(card.getByText(t("usageQuotaStatusUnset"), { exact: true })).toBeVisible();
    await expect(card.getByText(t("usageQuotaEmpty"), { exact: true })).toBeVisible();
    await button(card, t("usageQuotaSetup")).click();
    const setup = page.getByRole("dialog", { name: t("usageQuotaSetup"), exact: true });
    await setup.getByRole("radio", { name: t("usageQuotaPeriod7d"), exact: true }).click();
    await label(setup, t("usageQuotaFormTokens")).fill("250");
    await label(setup, t("usageQuotaFormCost")).fill("0.0010");
    const saved = page.waitForResponse(response => new URL(response.url()).pathname === "/api/usage/budget" &&
      response.request().method() === "PUT");
    await button(setup, t("usageQuotaSave")).click();
    expect((await saved).status()).toBe(200);
    await expect(setup).toBeHidden();

    // The chat turn spent another 214 tokens, so 86% of 250 only holds if private chats stay out of the budget.
    await page.reload();
    await expect(card.getByText(t("usageQuotaPeriod7d"), { exact: true })).toBeVisible();
    await expect(card.getByText(t("usageQuotaStatusOver"), { exact: true })).toBeVisible();
    const tokens = card.getByRole("progressbar", { name: t("usageQuotaTokens"), exact: true });
    await expect(tokens).toHaveAttribute("data-level", "near");
    await expect(tokens).toHaveAttribute("aria-valuenow", "86");
    await expect(tokens).toHaveAttribute("aria-valuetext", `${format(t("usageQuotaUsed"), { used: "214", limit: "250" })} · 86%`);
    await expect(card.getByText(format(t("usageQuotaRemaining"), { remaining: "36" }), { exact: true })).toBeVisible();
    const cost = card.getByRole("progressbar", { name: t("usageQuotaCost"), exact: true });
    await expect(cost).toHaveAttribute("data-level", "over");
    await expect(cost).toHaveAttribute("aria-valuenow", "100");
    await expect(cost).toHaveAttribute("aria-valuetext",
      `${format(t("usageQuotaUsed"), { used: "$0.0012", limit: "$0.001" })} · 120%`);
    await expect(card.getByText(format(t("usageQuotaOver"), { over: "$0.0002" }), { exact: true })).toBeVisible();
    const budget = await get<UsageBudget>(page, owner.id, "/api/usage/budget");
    expect(budget).toMatchObject({
      configured: true, period: "7d", token_limit: 250, cost_usd_limit: 0.001,
      current: { scope: "issue", total_tokens: 214, cost_usd: 0.0012 },
    });

    await button(card, t("usageQuotaEdit")).click();
    const edit = page.getByRole("dialog", { name: t("usageQuotaEdit"), exact: true });
    await expect(label(edit, t("usageQuotaFormTokens"))).toHaveValue("250");
    await expect(edit.getByRole("radio", { name: t("usageQuotaPeriod7d"), exact: true })).toHaveAttribute("aria-checked", "true");
    await button(edit, t("usageQuotaClear")).click();
    await expect(label(edit, t("usageQuotaFormTokens"))).toHaveValue("");
    await expect(label(edit, t("usageQuotaFormCost"))).toHaveValue("");
    const cleared = page.waitForResponse(response => new URL(response.url()).pathname === "/api/usage/budget" &&
      response.request().method() === "PUT");
    await button(edit, t("usageQuotaSave")).click();
    expect((await cleared).status()).toBe(200);
    await expect(edit).toBeHidden();
    await page.reload();
    await expect(card.getByText(t("usageQuotaStatusUnset"), { exact: true })).toBeVisible();
    await expect(card.getByText(t("usageQuotaEmpty"), { exact: true })).toBeVisible();
    await expect(card.getByRole("progressbar")).toHaveCount(0);
    await expect(button(card, t("usageQuotaSetup"))).toBeVisible();
    expect(await get<UsageBudget>(page, owner.id, "/api/usage/budget"))
      .toMatchObject({ token_limit: null, cost_usd_limit: null, current: { total_tokens: 214 } });
  });

  const memberContext = await browser.newContext({ baseURL });
  try {
    const member = await memberContext.newPage();
    await test.step("Another member sees shared task usage but none of the owner's private chats", async () => {
      await joinAsMember(member, owner);
      await member.goto(`/${owner.slug}/settings/usage`);
      await expectStats(member, { runs: "1", tokens: "214", cost: "$0.0012" });
      await pick(member, "usageScope", "usageScopeMyChats", "scope=my_chats");
      await expect(member.getByText(t("usageEmpty"), { exact: true })).toBeVisible();
      await expect(member.getByRole("region", { name: t("usageByAgent"), exact: true })).toHaveCount(0);
      const summary = await get<UsageSummary>(member, owner.id, "/api/usage/summary?range=all&scope=my_chats");
      expect(summary.totals).toMatchObject({ run_count: 0, total_tokens: 0 });
    });

    await test.step("A member reads the workspace budget but cannot change it", async () => {
      const card = member.getByRole("region", { name: t("usageQuotaTitle"), exact: true });
      await expect(card.getByText(t("usageQuotaStatusUnset"), { exact: true })).toBeVisible();
      await expect(card.getByRole("button")).toHaveCount(0);
      expect((await get<UsageBudget>(member, owner.id, "/api/usage/budget")).current.total_tokens).toBe(214);
      const denied = await write(member, "PUT", "/api/usage/budget", owner.id, { period: "7d", token_limit: 1, cost_usd_limit: null });
      expect(denied.status()).toBe(403);
    });
  } finally {
    await memberContext.close();
  }
});

test("live provider readiness comes from the runtime without uploading credentials", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const piAuth = {
    "e2e-subscription": { type: "oauth", access: oauthSecret, refresh: oauthSecret, expires: Date.now() + 30 * 86_400_000 },
    "e2e-unconfigured": {},
  };
  await withDaemon(page, owner.id, async daemon => {
    const providersPath = `/api/runtimes/${daemon.runtimeId}/providers`;
    const isProviders = (refresh: boolean) => (response: { url(): string }) => {
      const url = new URL(response.url());
      return url.pathname === providersPath && (url.searchParams.get("refresh") === "true") === refresh;
    };
    const row = (root: Locator, provider: string) => root.getByRole("list", { name: t("runtimeProvidersList"), exact: true })
      .getByRole("listitem").filter({ has: page.getByText(provider, { exact: true }) });
    async function expectProviders(root: Locator) {
      const rows = root.getByRole("list", { name: t("runtimeProvidersList"), exact: true }).getByRole("listitem");
      await expect(rows).toHaveCount(3);
      const fake = row(root, "baton-e2e");
      await expect(fake.getByText(t("runtimeProviderReady"), { exact: true })).toBeVisible();
      await expect(fake.getByText(t("runtimeProviderAuthApiKey"), { exact: true })).toBeVisible();
      await expect(fake.getByText(format(t("runtimeProviderModelCount"), { count: 1 }), { exact: true })).toBeVisible();
      const subscription = row(root, "e2e-subscription");
      await expect(subscription.getByText(t("runtimeProviderReady"), { exact: true })).toBeVisible();
      await expect(subscription.getByText(t("runtimeProviderAuthOauth"), { exact: true })).toBeVisible();
      await expect(subscription.getByText(t("runtimeProviderExpiresAt"))).toBeVisible();
      const unconfigured = row(root, "e2e-unconfigured");
      await expect(unconfigured.getByText(t("runtimeProviderNotReady"), { exact: true })).toBeVisible();
      await expect(unconfigured.getByText(t("runtimeProviderReasonNotConfigured"), { exact: true })).toBeVisible();
      await expect(root.getByText(oauthSecret)).toHaveCount(0);
    }

    await test.step("Inspect provider readiness beside the workspace budget", async () => {
      const loaded = page.waitForResponse(isProviders(false));
      await page.goto(`/${owner.slug}/settings/usage`);
      expect((await loaded).status()).toBe(200);
      const card = page.getByRole("region", { name: t("runtimeProvidersTitle"), exact: true });
      await expectProviders(card);
      await expect(card.getByText(t("runtimeProvidersNote"), { exact: true })).toBeVisible();

      const refreshed = page.waitForResponse(isProviders(true));
      await button(card, t("runtimeProvidersRefresh")).click();
      const response = await refreshed;
      expect(response.status()).toBe(200);
      const body = await response.text();
      expect(body).not.toContain(oauthSecret);
      const { providers } = JSON.parse(body) as ProviderList;
      expect(providers).toEqual([
        { provider: "baton-e2e", status: "ready", auth_type: "api_key", model_count: 1 },
        expect.objectContaining({ provider: "e2e-subscription", status: "ready", auth_type: "oauth", model_count: 0 }),
        { provider: "e2e-unconfigured", status: "not_ready", reason: "credentials_not_configured", model_count: 0 },
      ]);
      await expect(button(card, t("runtimeProvidersRefresh"))).toBeEnabled();
      await expect(card.getByRole("alert")).toHaveCount(0);
      await expectProviders(card);
    });

    await test.step("Open the same live readiness from the runtimes page", async () => {
      await page.goto(`/${owner.slug}/runtimes`);
      const online = page.getByRole("row").filter({ hasText: daemon.machineName });
      await expect(online.getByText(t("runtimeOnline"), { exact: true })).toBeVisible();
      const toggle = button(page, t("runtimeProvidersShow"));
      await expect(toggle).toHaveAttribute("aria-expanded", "false");
      await toggle.click();
      const inspector = page.getByRole("region", { name: t("runtimeProvidersTitle"), exact: true });
      await expect(button(page, t("runtimeProvidersHide"))).toHaveAttribute("aria-expanded", "true");
      await expectProviders(inspector);
      await expect(online.getByRole("button")).toHaveCount(0);
      await button(page, t("runtimeProvidersHide")).click();
      await expect(inspector).toHaveCount(0);
    });
  }, { piAuth });
});

test("an offline runtime is deleted after confirming and its agents are unbound", async ({ page, stack }) => {
  const { owner, daemon } = stack;
  const retiredName = "Baton E2E retired laptop";
  let retiredId = "";
  let agent: { id: string; name: string } | undefined;
  await withDaemon(page, owner.id, async retired => {
    retiredId = retired.runtimeId;
    agent = await createAgent(page, owner.id, retired.runtimeId, "Retired reviewer");
  }, { machineName: retiredName });
  // The daemon is stopped; backdating its heartbeat avoids waiting out the online window.
  await controlStack(`expire-runtime ${owner.id} ${retiredId}`);

  await page.goto(paths.agent(owner.slug, agent!.id));
  await expect(page.getByText(retiredName, { exact: true })).toBeVisible();

  await page.goto(`/${owner.slug}/runtimes`);
  const deleteNamed = (name: string) => button(page, format(t("runtimeDeleteNamed"), { name }));
  const online = page.getByRole("row").filter({ hasText: daemon.machineName });
  await expect(online.getByText(t("runtimeOnline"), { exact: true })).toBeVisible();
  await expect(page.getByText(format(t("runtimeOfflineHidden"), { count: 1 }), { exact: true })).toBeVisible();
  await expect(page.getByRole("row").filter({ hasText: retiredName })).toHaveCount(0);
  await expect(deleteNamed(daemon.machineName)).toHaveCount(0);

  await page.getByRole("checkbox", { name: t("runtimeShowOffline"), exact: true }).check();
  const offline = page.getByRole("row").filter({ hasText: retiredName });
  await expect(offline.getByText(t("runtimeOffline"), { exact: true })).toBeVisible();
  await expect(deleteNamed(daemon.machineName)).toHaveCount(0);
  await expect(online.getByRole("button")).toHaveCount(0);

  await deleteNamed(retiredName).click();
  const confirm = page.getByRole("dialog", { name: t("runtimeConfirmDelete"), exact: true });
  await expect(confirm.getByText(format(t("runtimeDeleteWarning"), { name: retiredName }), { exact: true })).toBeVisible();
  const affected = confirm.getByRole("list", { name: t("runtimeDeleteAffectedAgents"), exact: true }).getByRole("listitem");
  await expect(affected).toHaveCount(1);
  await expect(affected.getByText(agent!.name, { exact: true })).toBeVisible();
  const deleted = page.waitForResponse(response => new URL(response.url()).pathname === `/api/runtimes/${retiredId}` &&
    response.request().method() === "DELETE");
  await button(confirm, t("runtimeConfirmDelete")).click();
  expect((await deleted).status()).toBe(200);
  await expect(confirm).toBeHidden();
  await expect(offline).toHaveCount(0);
  await expect(online).toBeVisible();
  await expect(page.getByRole("checkbox", { name: t("runtimeShowOffline"), exact: true })).toHaveCount(0);
  const { runtimes } = await get<{ runtimes: { id: string }[] }>(page, owner.id, "/api/runtimes");
  expect(runtimes.map(runtime => runtime.id)).not.toContain(retiredId);

  await page.goto(paths.agent(owner.slug, agent!.id));
  await expect(page.getByRole("heading", { name: agent!.name, exact: true })).toBeVisible();
  await expect(page.getByText(t("agentNoRuntime"), { exact: true })).toBeVisible();
  await expect(page.getByText(retiredName, { exact: true })).toHaveCount(0);
});
