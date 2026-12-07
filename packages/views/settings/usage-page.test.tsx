import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { activeAgent, archivedAgent, workspace } from "../test-support";
import { mountSettings } from "./settings-test-support";
import { formatUsageCost, formatUsageDuration, UsagePage } from "./usage-page";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-28T12:00:00Z"));
});
afterEach(() => vi.useRealTimers());

const totals = {
  run_count: 12, completed_runs: 10, failed_runs: 1, cancelled_runs: 1,
  input_tokens: 15000, output_tokens: 4200, cache_read_tokens: 8000, cache_write_tokens: 500,
  total_tokens: 27700, duration_ms: 2_694_000, cost_usd: 0.1234, cost_reported_rows: 10, cost_total_rows: 12,
};
const modelRow = {
  provider: "openai", model: "gpt-5", run_count: 8, input_tokens: 10000, output_tokens: 3000,
  cache_read_tokens: 5000, cache_write_tokens: 0, total_tokens: 18000, duration_ms: 1_800_000, cost_usd: 0.0912,
  cost_reported_rows: 8, cost_total_rows: 8,
};
const agentRow = (agent_id: string, cost_usd: number | null = 0.05, overrides: Record<string, unknown> = {}) => ({
  agent_id, run_count: 4, completed_runs: 3, failed_runs: 1, total_tokens: 4000, duration_ms: 600_000,
  cost_usd, cost_reported_rows: cost_usd === null ? 0 : 4, cost_total_rows: 4,
  cost_missing_runs: cost_usd === null ? 4 : 0,
  ...overrides,
});
const summary = (range: string, scope: string, overrides: Record<string, unknown> = {}) => ({
  range, scope, totals,
  daily: [
    {
      date: "2026-11-28", run_count: 3, total_tokens: 9200,
      input_tokens: 5200, output_tokens: 1800, cache_read_tokens: 2000, cache_write_tokens: 200,
      duration_ms: 95_000, cost_usd: 0.0412,
    },
    {
      date: "2026-11-20", run_count: 1, total_tokens: 1200,
      input_tokens: 900, output_tokens: 300, cache_read_tokens: 0, cache_write_tokens: 0,
      duration_ms: 30_000, cost_usd: null,
    },
  ],
  by_model: [modelRow],
  by_agent: [
    agentRow(activeAgent.id, 0.05, { total_tokens: 8000, duration_ms: 900_000, cost_missing_runs: 0 }),
    agentRow(archivedAgent.id, 0.08, { total_tokens: 4000, duration_ms: 1_500_000, run_count: 6, completed_runs: 5, failed_runs: 1, cost_missing_runs: 2 }),
    agentRow("deleted-agent", null, { total_tokens: 2000, duration_ms: 294_000, run_count: 2, completed_runs: 2, failed_runs: 0, cost_missing_runs: 2 }),
  ],
  ...overrides,
});

const timestamp = "2026-11-27T00:00:00Z";
const runtime = (id: string, machine_name: string, online = true) => ({
  id, workspace_id: workspace.id, owner_user_id: "alice", machine_id: `machine-${id}`, machine_name,
  cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 2, boot_id: "boot", generation: 1,
  last_heartbeat_at: timestamp, created_at: timestamp, updated_at: timestamp, online,
});
const budgetCurrent = { scope: "issue", total_tokens: 1000000, cost_usd: 10, cost_reported_rows: 10, cost_total_rows: 10 };
const unconfigured = {
  configured: false, period: "30d", token_limit: null, cost_usd_limit: null, updated_at: null, current: budgetCurrent,
};
const configured = (overrides: Record<string, unknown> = {}) => ({
  configured: true, period: "30d", token_limit: 5000000, cost_usd_limit: 50, updated_at: "2026-11-28T11:30:00Z",
  current: budgetCurrent, ...overrides,
});
const providerList = (providers: unknown[] = []) => ({
  checked_at: "2026-11-28T11:30:00Z", default_model: "magpie/auto/kimi-k3.1-pro", providers,
});

type Respond = (method: string, body: unknown, search: URLSearchParams) => Response;
interface UsageMocks {
  role?: "owner" | "admin" | "member";
  budget?: Respond;
  runtimes?: unknown[];
  providers?: (runtimeId: string, search: URLSearchParams) => Response;
}

function mountUsage(overrides: Record<string, unknown> = {}, mocks: UsageMocks = {}) {
  const requests: string[] = [];
  const side: string[] = [];
  const mounted = mountSettings(<UsagePage />, (path, method, body, search) => {
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    if (path === "/api/usage/budget") {
      side.push(`${method} ${path}`);
      return mocks.budget?.(method, body, search) ?? Response.json(unconfigured);
    }
    if (path === "/api/runtimes") return Response.json({ runtimes: mocks.runtimes ?? [] });
    const provider = /^\/api\/runtimes\/([^/]+)\/providers$/u.exec(path);
    if (provider?.[1]) {
      side.push(`${path}?${search}`);
      return mocks.providers?.(decodeURIComponent(provider[1]), search) ?? Response.json(providerList());
    }
    requests.push(`${path}?${search}`);
    return Response.json(summary(search.get("range") ?? "", search.get("scope") ?? "", overrides));
  }, mocks.role ?? "member");
  return { ...mounted, requests, side };
}

const card = (label: string) => within(screen.getByText(label, { selector: "dt" }).closest("div") as HTMLElement);
const bars = (name: string) => within(screen.getByRole("group", { name })).getAllByRole("listitem");

test("formats reported, partial and unknown costs", () => {
  expect(formatUsageCost({ costUsd: 0.1234, costReportedRows: 3, costTotalRows: 3 })).toBe("$0.1234");
  expect(formatUsageCost({ costUsd: 0.1234, costReportedRows: 2, costTotalRows: 3 }))
    .toBe(t("runUsagePartialCost", { cost: "$0.1234" }));
  expect(formatUsageCost({ costUsd: null, costReportedRows: 0, costTotalRows: 3 })).toBe(t("runUnknown"));
});

test("formats usage durations across milliseconds, seconds, minutes and hours", () => {
  expect(formatUsageDuration(0)).toBe("0s");
  expect(formatUsageDuration(-100)).toBe("0s");
  expect(formatUsageDuration(450)).toBe("450ms");
  expect(formatUsageDuration(5_000)).toBe("5s");
  expect(formatUsageDuration(2_694_000)).toBe("44m 54s");
  expect(formatUsageDuration(4_320_000)).toBe("1h 12m");
  expect(formatUsageDuration(7_200_000)).toBe("2h");
});

test("shows 4 KPI cards including formatted total duration for the last 30 days of issue runs by default", async () => {
  const { requests } = mountUsage();
  expect(await screen.findByText(t("usageTotalRuns"))).toBeTruthy();
  expect(requests).toEqual(["/api/usage/summary?range=30d&scope=issue"]);
  expect(screen.getByRole("heading", { level: 1, name: t("usage") })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("usageRange30d") }).getAttribute("aria-pressed")).toBe("true");
  expect(screen.getByRole("button", { name: t("usageScopeIssue") }).getAttribute("aria-pressed")).toBe("true");
  expect(screen.queryByText(t("usageScopeMyChatsHint"))).toBeNull();

  expect(card(t("usageReportedCost")).getByText(t("runUsagePartialCost", { cost: "$0.1234" }))).toBeTruthy();
  expect(card(t("usageReportedCost")).getByText(t("usageCostPartialNote"))).toBeTruthy();
  expect(card(t("usageTotalTokens")).getByText("27,700")).toBeTruthy();
  expect(card(t("usageTotalTokens")).getByText(t("usageTokenBreakdown", { input: "15,000", output: "4,200" }))).toBeTruthy();
  expect(card(t("usageTotalTokens")).getByText(t("usageCacheReadHint", { count: "8,000" }))).toBeTruthy();
  expect(card(t("usageTotalDuration")).getByText("44m 54s")).toBeTruthy();
  expect(card(t("usageTotalDuration")).getByText(t("usageDurationRunsCaption", { count: "12" }))).toBeTruthy();
  expect(card(t("usageTotalRuns")).getByText("12")).toBeTruthy();
  expect(card(t("usageTotalRuns")).getByText(t("usageRunBreakdown", { completed: 10, failed: 1, cancelled: 1 }))).toBeTruthy();

  const agentsCard = within(screen.getByRole("region", { name: t("usageByAgent") }));
  expect(agentsCard.getByText(`${t("usageActiveAgents")} 3 · ${t("usageActiveModels", { count: "1" })}`)).toBeTruthy();
});

test("full and missing totals cost read as exact and unknown", async () => {
  mountUsage({ totals: { ...totals, cost_reported_rows: 12 } });
  expect(await screen.findByText("$0.1234")).toBeTruthy();
  expect(screen.getByText(t("usageCostCoverage", { reported: 12, total: 12 }))).toBeTruthy();
  expect(screen.queryByText(t("usageCostPartialNote"))).toBeNull();
});

test("a summary with no reported cost shows the cost as unknown", async () => {
  mountUsage({ totals: { ...totals, cost_usd: null, cost_reported_rows: 0 } });
  await screen.findByText(t("usageReportedCost"));
  expect(card(t("usageReportedCost")).getByText(t("runUnknown"))).toBeTruthy();
});

test("the daily trend fills every day, shows cache token tooltip lines, and switches all 4 metrics", async () => {
  mountUsage();
  const tokenChart = t("usageDailyChart", { metric: t("usageDailyTokens") });
  await screen.findByRole("group", { name: tokenChart });
  const days = bars(tokenChart);
  expect(days).toHaveLength(30);
  expect(days.at(-1)?.querySelector(".bg-chart\\/85")).toBeTruthy();
  const latestText = days.at(-1)?.textContent ?? "";
  expect(latestText).toContain("11月28日 · 9,200 Token · 3 次运行 · 费用 $0.0412");
  expect(latestText).toContain("5,200");
  expect(latestText).toContain("1,800");
  expect(latestText).toContain("2,000");
  expect(latestText).toContain("200");
  expect(days.at(-9)?.textContent).toContain("11月20日 · 1,200 Token · 1 次运行");
  expect(days.at(-9)?.textContent).not.toContain("费用");
  expect(days.at(-2)?.textContent).toContain("11月27日 · 0 Token · 0 次运行");

  fireEvent.click(screen.getByRole("button", { name: t("usageDailyMetricCost") }));
  const costChart = t("usageDailyChart", { metric: t("usageDailyMetricCost") });
  expect(bars(costChart).at(-1)?.textContent).toContain("11月28日 · $0.0412 · 3 次运行 · 9,200 Token");
  expect(screen.queryByRole("group", { name: tokenChart })).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: t("usageDailyMetricDuration") }));
  const durationChart = t("usageDailyChart", { metric: t("usageDailyMetricDuration") });
  expect(bars(durationChart).at(-1)?.textContent).toContain("11月28日 · 1m 35s · 3 次运行");

  fireEvent.click(screen.getByRole("button", { name: t("usageDailyRuns") }));
  const runChart = t("usageDailyChart", { metric: t("usageDailyRuns") });
  expect(bars(runChart).at(-1)?.textContent).toContain("11月28日 · 3 次运行 · 9,200 Token");
  expect(screen.queryByRole("group", { name: durationChart })).toBeNull();
});

test("leaderboard and model breakdown show proportional bars, duration, missing-cost subtext, and re-sort", async () => {
  mountUsage();
  const models = within(await screen.findByRole("region", { name: t("usageByModel") }));
  const modelRowEl = models.getByRole("row", { name: /gpt-5/u });
  const model = within(modelRowEl);
  expect(model.getByText("openai")).toBeTruthy();
  for (const text of ["8", "10,000", "3,000", "5,000 / 0", "18,000", "30m", "$0.0912"]) expect(model.getByText(text)).toBeTruthy();
  expect(modelRowEl.querySelector("[data-share-percent='100']")).toBeTruthy();

  const agentsRegion = screen.getByRole("region", { name: t("usageByAgent") });
  const agents = within(agentsRegion);
  const activeRow = await agents.findByRole("row", { name: new RegExp(activeAgent.name, "u") });
  const active = within(activeRow);
  expect(active.getByRole("link", { name: activeAgent.name }).getAttribute("href"))
    .toBe(`/${workspace.slug}/agents/${activeAgent.id}`);
  expect(active.getByText(t("usageAgentRunBreakdown", { completed: 3, failed: 1 }))).toBeTruthy();
  expect(active.getByText("8,000")).toBeTruthy();
  expect(active.getByText("$0.0500")).toBeTruthy();
  expect(active.getByText("15m")).toBeTruthy();
  expect(active.queryByText(t("agentArchived"))).toBeNull();
  expect(activeRow.querySelector("[data-share-percent='100']")).toBeTruthy();

  const archivedRow = agents.getByRole("row", { name: new RegExp(archivedAgent.name, "u") });
  const archived = within(archivedRow);
  expect(archived.getByText(t("agentArchived"))).toBeTruthy();
  expect(archived.getByText("25m")).toBeTruthy();
  expect(archived.getByText(t("usageMissingCostRuns", { count: "2" }))).toBeTruthy();
  expect(archivedRow.querySelector("[data-share-percent='50']")).toBeTruthy();

  const deletedRow = agents.getByRole("row", { name: new RegExp(t("usageUnknownAgent"), "u") });
  const deleted = within(deletedRow);
  expect(deleted.queryByRole("link")).toBeNull();
  expect(deleted.getByText(t("runUnknown"))).toBeTruthy();
  expect(deleted.getByText("4m 54s")).toBeTruthy();
  expect(deleted.getByText(t("usageMissingCostRuns", { count: "2" }))).toBeTruthy();

  // Default token sort puts activeAgent (8,000) first; switching to duration sort promotes archivedAgent (25m) to top.
  const bodyRows = () => agents.getAllByRole("row").slice(1);
  expect(bodyRows()[0]?.textContent).toContain(activeAgent.name);

  fireEvent.click(agents.getByRole("button", { name: t("usageSortDuration") }));
  expect(bodyRows()[0]?.textContent).toContain(archivedAgent.name);
  expect(bodyRows()[0]?.querySelector("[data-share-percent='100']")).toBeTruthy();
  expect(bodyRows()[1]?.textContent).toContain(activeAgent.name);
  expect(bodyRows()[1]?.querySelector("[data-share-percent='60']")).toBeTruthy();

  fireEvent.click(agents.getByRole("button", { name: t("usageSortCost") }));
  expect(bodyRows()[0]?.textContent).toContain(archivedAgent.name);

  fireEvent.click(agents.getByRole("button", { name: t("usageSortRuns") }));
  expect(bodyRows()[0]?.textContent).toContain(archivedAgent.name);
});

test("switching range and scope refetches and explains the private chat scope", async () => {
  const { requests } = mountUsage();
  await screen.findByText(t("usageTotalRuns"));
  fireEvent.click(screen.getByRole("button", { name: t("usageRange7d") }));
  const tokenChart = t("usageDailyChart", { metric: t("usageDailyTokens") });
  await vi.waitFor(() => expect(bars(tokenChart)).toHaveLength(7));
  fireEvent.click(screen.getByRole("button", { name: t("usageScopeMyChats") }));
  expect(screen.getByText(t("usageScopeMyChatsHint"))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("usageRangeAll") }));
  await vi.waitFor(() => expect(requests).toHaveLength(4));
  expect(requests).toEqual([
    "/api/usage/summary?range=30d&scope=issue",
    "/api/usage/summary?range=7d&scope=issue",
    "/api/usage/summary?range=7d&scope=my_chats",
    "/api/usage/summary?range=all&scope=my_chats",
  ]);
  // Without a fixed window, only reported days are drawn, oldest first.
  await vi.waitFor(() => expect(bars(tokenChart).map(bar => bar.textContent?.split(" · ")[0])).toEqual(["11月20日", "11月28日"]));
  expect(screen.getByRole("button", { name: t("usageRangeAll") }).getAttribute("aria-pressed")).toBe("true");
});

test("a window without runs shows the empty state", async () => {
  mountUsage({ totals: { ...totals, run_count: 0, completed_runs: 0, failed_runs: 0, cancelled_runs: 0 },
    daily: [], by_model: [], by_agent: [] });
  expect(await screen.findByText(t("usageEmpty"))).toBeTruthy();
  expect(screen.getByText(t("usageEmptyHint"))).toBeTruthy();
  expect(screen.queryByText(t("usageTotalRuns"))).toBeNull();
  expect(screen.queryByRole("table")).toBeNull();
  expect(screen.getByRole("button", { name: t("usageRange7d") })).toBeTruthy();
});

const budgetCard = async () => within(await screen.findByRole("region", { name: t("usageQuotaTitle") }));
const providersCard = () => within(screen.getByRole("region", { name: t("runtimeProvidersTitle") }));

test("an empty workspace still shows the unset budget and the no-runtime provider state", async () => {
  mountUsage({ totals: { ...totals, run_count: 0 } });
  expect(await screen.findByText(t("usageEmpty"))).toBeTruthy();
  const budget = await budgetCard();
  expect(await budget.findByText(t("usageQuotaEmpty"))).toBeTruthy();
  expect(budget.getByText(t("usageQuotaStatusUnset"))).toBeTruthy();
  expect(budget.getByText(t("usageQuotaPeriod30d"))).toBeTruthy();
  expect(budget.queryByRole("progressbar")).toBeNull();
  // Members can read the budget but not change it.
  expect(budget.queryByRole("button", { name: t("usageQuotaSetup") })).toBeNull();
  expect(await providersCard().findByText(t("runtimeProvidersNoOnline"))).toBeTruthy();
});

test("an admin sets a 7 day budget after fixing an invalid limit", async () => {
  let stored: Record<string, unknown> = unconfigured;
  const { writes } = mountUsage({}, {
    role: "admin",
    budget: (method, body) => {
      if (method === "PUT") {
        const input = body as { period: string; token_limit: number | null; cost_usd_limit: number | null };
        stored = configured({ period: input.period, token_limit: input.token_limit, cost_usd_limit: input.cost_usd_limit });
      }
      return Response.json(stored);
    },
  });
  const budget = await budgetCard();
  fireEvent.click(await budget.findByRole("button", { name: t("usageQuotaSetup") }));
  const dialog = within(screen.getByRole("dialog", { name: t("usageQuotaSetup") }));
  fireEvent.click(dialog.getByRole("radio", { name: t("usageQuotaPeriod7d") }));
  fireEvent.change(dialog.getByLabelText(t("usageQuotaFormTokens")), { target: { value: "2.5" } });
  fireEvent.change(dialog.getByLabelText(t("usageQuotaFormCost")), { target: { value: "-1" } });
  fireEvent.click(dialog.getByRole("button", { name: t("usageQuotaSave") }));
  expect(dialog.getByText(t("usageQuotaFormTokensInteger"))).toBeTruthy();
  expect(dialog.getByText(t("usageQuotaFormInvalid"))).toBeTruthy();
  expect(writes).toEqual([]);

  fireEvent.change(dialog.getByLabelText(t("usageQuotaFormTokens")), { target: { value: "2,000,000" } });
  fireEvent.change(dialog.getByLabelText(t("usageQuotaFormCost")), { target: { value: "25.5" } });
  fireEvent.click(dialog.getByRole("button", { name: t("usageQuotaSave") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{
    path: "/api/usage/budget", method: "PUT", body: { period: "7d", token_limit: 2000000, cost_usd_limit: 25.5 },
  }]);
  expect(await budget.findByRole("progressbar", { name: t("usageQuotaTokens") })).toBeTruthy();
  expect(budget.getByText(t("usageQuotaPeriod7d"))).toBeTruthy();
  expect(budget.getByRole("button", { name: t("usageQuotaEdit") })).toBeTruthy();
});

test("clearing both limits saves an uncapped budget", async () => {
  const { writes } = mountUsage({}, { role: "owner", budget: () => Response.json(configured()) });
  const budget = await budgetCard();
  fireEvent.click(await budget.findByRole("button", { name: t("usageQuotaEdit") }));
  const dialog = within(screen.getByRole("dialog", { name: t("usageQuotaEdit") }));
  expect((dialog.getByLabelText(t("usageQuotaFormTokens")) as HTMLInputElement).value).toBe("5000000");
  expect(dialog.getByRole("radio", { name: t("usageQuotaPeriod30d") }).getAttribute("aria-checked")).toBe("true");
  fireEvent.click(dialog.getByRole("button", { name: t("usageQuotaClear") }));
  expect((dialog.getByLabelText(t("usageQuotaFormCost")) as HTMLInputElement).value).toBe("");
  fireEvent.click(dialog.getByRole("button", { name: t("usageQuotaSave") }));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toEqual({ period: "30d", token_limit: null, cost_usd_limit: null });
});

test("a rejected save keeps the dialog open with the error", async () => {
  mountUsage({}, {
    role: "owner",
    budget: method => method === "PUT"
      ? Response.json({ error: { code: "forbidden", message: "forbidden" } }, { status: 403 })
      : Response.json(unconfigured),
  });
  fireEvent.click(await (await budgetCard()).findByRole("button", { name: t("usageQuotaSetup") }));
  const dialog = within(screen.getByRole("dialog", { name: t("usageQuotaSetup") }));
  fireEvent.change(dialog.getByLabelText(t("usageQuotaFormCost")), { target: { value: "10" } });
  fireEvent.click(dialog.getByRole("button", { name: t("usageQuotaSave") }));
  expect(await dialog.findByRole("alert")).toBeTruthy();
  expect(screen.getByRole("dialog")).toBeTruthy();
});

const meter = (card: ReturnType<typeof within>, name: string) => card.getByRole("progressbar", { name });

test.each([
  { tokens: 1000000, cost: 10, level: "ok", status: "usageQuotaStatusOk", tokenPercent: 20, costPercent: 20 },
  { tokens: 4000000, cost: 10, level: "near", status: "usageQuotaStatusNear", tokenPercent: 80, costPercent: 20 },
  { tokens: 1000000, cost: 60, level: "over", status: "usageQuotaStatusOver", tokenPercent: 20, costPercent: 120 },
] as const)("a budget at $tokenPercent% tokens and $costPercent% cost reads as $level", async ({
  tokens, cost, status, tokenPercent, costPercent,
}) => {
  mountUsage({}, {
    budget: () => Response.json(configured({ current: { ...budgetCurrent, total_tokens: tokens, cost_usd: cost } })),
  });
  const budget = await budgetCard();
  await budget.findByRole("progressbar", { name: t("usageQuotaTokens") });
  expect(budget.getByText(t(status))).toBeTruthy();
  const tokenBar = meter(budget, t("usageQuotaTokens"));
  const costBar = meter(budget, t("usageQuotaCost"));
  expect(tokenBar.getAttribute("aria-valuenow")).toBe(String(tokenPercent));
  expect(tokenBar.getAttribute("aria-valuemin")).toBe("0");
  expect(tokenBar.getAttribute("aria-valuemax")).toBe("100");
  expect(costBar.getAttribute("aria-valuenow")).toBe(String(Math.min(costPercent, 100)));
  expect(tokenBar.dataset.level).toBe(tokenPercent >= 100 ? "over" : tokenPercent >= 80 ? "near" : "ok");
  expect(costBar.dataset.level).toBe(costPercent >= 100 ? "over" : costPercent >= 80 ? "near" : "ok");
  expect(budget.getByText(t("usageQuotaUsed", {
    used: new Intl.NumberFormat("zh-CN").format(tokens), limit: "5,000,000",
  }))).toBeTruthy();
  if (cost > 50) {
    expect(budget.getByText(t("usageQuotaOver", { over: "$10.00" }))).toBeTruthy();
    expect(budget.getByText(t("usageQuotaPercent", { percent: 120 }))).toBeTruthy();
  } else {
    expect(budget.getByText(t("usageQuotaRemaining", { remaining: "$40.00" }))).toBeTruthy();
  }
});

test("partial and missing cost reports are called out on the cost meter", async () => {
  mountUsage({}, {
    budget: () => Response.json(configured({ token_limit: null, current: { ...budgetCurrent, cost_reported_rows: 4 } })),
  });
  const budget = await budgetCard();
  expect(await budget.findByText(t("usageQuotaCostPartial"))).toBeTruthy();
  expect(budget.queryByRole("progressbar", { name: t("usageQuotaTokens") })).toBeNull();
  cleanup();

  mountUsage({}, {
    budget: () => Response.json(configured({ current: { ...budgetCurrent, cost_usd: null, cost_reported_rows: 0 } })),
  });
  const none = await budgetCard();
  expect(await none.findByText(t("usageQuotaCostNone"))).toBeTruthy();
  expect(meter(none, t("usageQuotaCost")).getAttribute("aria-valuenow")).toBe("0");
});

test("online runtime providers show readiness, auth, expiry and reasons, and refresh on demand", async () => {
  const expiry = "2026-12-28T00:00:00Z";
  const { side } = mountUsage({}, {
    runtimes: [runtime("r1", "Build station"), runtime("r2", "Laptop"), runtime("r3", "Old box", false)],
    providers: (runtimeId, search) => Response.json(providerList(runtimeId === "r2" ? [] : [
      { provider: "claude", status: "ready", auth_type: "oauth", reason: "", expires_at: expiry, model_count: 3 },
      { provider: "openai", status: "not_ready", auth_type: "api_key", reason: "credentials_not_configured", model_count: 0 },
      { provider: "gemini", status: "invalid", auth_type: "env", reason: "token_expired", model_count: 2 },
      ...(search.get("refresh") ? [{ provider: "magpie", status: "ready", auth_type: "api_key", model_count: 28 }] : []),
    ])),
  });
  const card = within(await screen.findByRole("region", { name: t("runtimeProvidersTitle") }));
  const list = within(await card.findByRole("list", { name: t("runtimeProvidersList") }));
  const rows = () => list.getAllByRole("listitem").map(item => within(item));
  const [claude, openai, gemini] = rows();
  expect(claude?.getByText(t("runtimeProviderReady"))).toBeTruthy();
  expect(claude?.getByText(t("runtimeProviderAuthOauth"))).toBeTruthy();
  expect(claude?.getByText(t("runtimeProviderExpiresAt"))).toBeTruthy();
  expect(claude?.getByRole("time").getAttribute("datetime")).toBe(expiry);
  expect(claude?.getByText(t("runtimeProviderModelCount", { count: 3 }))).toBeTruthy();
  expect(openai?.getByText(t("runtimeProviderNotReady"))).toBeTruthy();
  expect(openai?.getByText(t("runtimeProviderAuthApiKey"))).toBeTruthy();
  expect(openai?.getByText(t("runtimeProviderReasonNotConfigured"))).toBeTruthy();
  // A count of zero means the runtime did not count the provider's models, not that it has none.
  expect(openai?.queryByText(t("runtimeProviderModelCount", { count: 0 }))).toBeNull();
  expect(gemini?.getByText(t("runtimeProviderInvalid"))).toBeTruthy();
  expect(gemini?.getByText(t("runtimeProviderAuthEnv"))).toBeTruthy();
  expect(gemini?.getByText(t("runtimeProviderReasonExpired"))).toBeTruthy();
  expect(card.getByText("magpie/auto/kimi-k3.1-pro")).toBeTruthy();
  expect(card.getByText(t("runtimeProvidersNote"))).toBeTruthy();

  const select = card.getByLabelText(t("runtimeProvidersSelect"));
  expect([...select.querySelectorAll("option")].map(option => option.textContent)).toEqual(["Build station · Pi", "Laptop · Pi"]);

  fireEvent.click(card.getByRole("button", { name: t("runtimeProvidersRefresh") }));
  await vi.waitFor(() => expect(rows()).toHaveLength(4));
  expect(side).toContain("/api/runtimes/r1/providers?refresh=true");

  fireEvent.change(select, { target: { value: "r2" } });
  expect(await card.findByText(t("runtimeProvidersEmpty"))).toBeTruthy();
  expect(side.filter(request => request.includes("/providers"))).toEqual([
    "/api/runtimes/r1/providers?", "/api/runtimes/r1/providers?refresh=true", "/api/runtimes/r2/providers?",
  ]);
});

test("a failed provider probe can be retried", async () => {
  let fail = true;
  mountUsage({}, {
    runtimes: [runtime("r1", "Build station")],
    providers: () => fail
      ? Response.json({ error: { code: "runtime_offline", message: "offline" } }, { status: 409 })
      : Response.json(providerList([{ provider: "claude", status: "ready", auth_type: "oauth", model_count: 1 }])),
  });
  await screen.findByRole("region", { name: t("runtimeProvidersTitle") });
  const card = providersCard();
  expect(await card.findByRole("alert")).toBeTruthy();
  fail = false;
  fireEvent.click(card.getByRole("button", { name: t("retry") }));
  expect(await card.findByText(t("runtimeProviderReady"))).toBeTruthy();
});
