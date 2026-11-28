import { fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { format, t } from "../i18n";
import { activeAgent, archivedAgent, workspace } from "../test-support";
import { mountSettings } from "./settings-test-support";
import { formatUsageCost, UsagePage } from "./usage-page";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-28T12:00:00Z"));
});
afterEach(() => vi.useRealTimers());

const totals = {
  run_count: 12, completed_runs: 10, failed_runs: 1, cancelled_runs: 1,
  input_tokens: 15000, output_tokens: 4200, cache_read_tokens: 8000, cache_write_tokens: 500,
  total_tokens: 27700, cost_usd: 0.1234, cost_reported_rows: 10, cost_total_rows: 12,
};
const modelRow = {
  provider: "openai", model: "gpt-5", run_count: 8, input_tokens: 10000, output_tokens: 3000,
  cache_read_tokens: 5000, cache_write_tokens: 0, total_tokens: 18000, cost_usd: 0.0912,
  cost_reported_rows: 8, cost_total_rows: 8,
};
const agentRow = (agent_id: string, cost_usd: number | null = 0.05) => ({
  agent_id, run_count: 4, completed_runs: 3, failed_runs: 1, total_tokens: 4000,
  cost_usd, cost_reported_rows: cost_usd === null ? 0 : 4, cost_total_rows: 4,
});
const summary = (range: string, scope: string, overrides: Record<string, unknown> = {}) => ({
  range, scope, totals,
  daily: [
    { date: "2026-11-28", run_count: 3, total_tokens: 9200, cost_usd: 0.0412 },
    { date: "2026-11-20", run_count: 1, total_tokens: 1200, cost_usd: null },
  ],
  by_model: [modelRow],
  by_agent: [agentRow(activeAgent.id), agentRow(archivedAgent.id), agentRow("deleted-agent", null)],
  ...overrides,
});

function mountUsage(overrides: Record<string, unknown> = {}) {
  const requests: string[] = [];
  const mounted = mountSettings(<UsagePage />, (path, _method, _body, search) => {
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    requests.push(`${path}?${search}`);
    return Response.json(summary(search.get("range") ?? "", search.get("scope") ?? "", overrides));
  }, "member");
  return { ...mounted, requests };
}

const card = (label: string) => within(screen.getByText(label, { selector: "dt" }).closest("div") as HTMLElement);
const bars = (name: string) => within(screen.getByRole("group", { name })).getAllByRole("listitem");

test("formats reported, partial and unknown costs", () => {
  expect(formatUsageCost({ costUsd: 0.1234, costReportedRows: 3, costTotalRows: 3 })).toBe("$0.1234");
  expect(formatUsageCost({ costUsd: 0.1234, costReportedRows: 2, costTotalRows: 3 }))
    .toBe(format(t("runUsagePartialCost"), { cost: "$0.1234" }));
  expect(formatUsageCost({ costUsd: null, costReportedRows: 0, costTotalRows: 3 })).toBe(t("runUnknown"));
});

test("shows KPI cards for the last 30 days of issue runs by default", async () => {
  const { requests } = mountUsage();
  expect(await screen.findByText(t("usageTotalRuns"))).toBeTruthy();
  expect(requests).toEqual(["/api/usage/summary?range=30d&scope=issue"]);
  expect(screen.getByRole("heading", { level: 1, name: t("usage") })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("usageRange30d") }).getAttribute("aria-pressed")).toBe("true");
  expect(screen.getByRole("button", { name: t("usageScopeIssue") }).getAttribute("aria-pressed")).toBe("true");
  expect(screen.queryByText(t("usageScopeMyChatsHint"))).toBeNull();

  expect(card(t("usageTotalRuns")).getByText("12")).toBeTruthy();
  expect(card(t("usageTotalRuns")).getByText(format(t("usageRunBreakdown"), { completed: 10, failed: 1, cancelled: 1 }))).toBeTruthy();
  expect(card(t("usageTotalTokens")).getByText("27,700")).toBeTruthy();
  expect(card(t("usageTotalTokens")).getByText(format(t("usageTokenBreakdown"), { input: "15,000", output: "4,200" }))).toBeTruthy();
  expect(card(t("usageReportedCost")).getByText(format(t("runUsagePartialCost"), { cost: "$0.1234" }))).toBeTruthy();
  expect(card(t("usageReportedCost")).getByText(t("usageCostPartialNote"))).toBeTruthy();
  expect(card(t("usageActiveAgents")).getByText("3")).toBeTruthy();
  expect(card(t("usageActiveAgents")).getByText(format(t("usageActiveModels"), { count: 1 }))).toBeTruthy();
});

test("full and missing totals cost read as exact and unknown", async () => {
  mountUsage({ totals: { ...totals, cost_reported_rows: 12 } });
  expect(await screen.findByText("$0.1234")).toBeTruthy();
  expect(screen.getByText(format(t("usageCostCoverage"), { reported: 12, total: 12 }))).toBeTruthy();
  expect(screen.queryByText(t("usageCostPartialNote"))).toBeNull();
});

test("a summary with no reported cost shows the cost as unknown", async () => {
  mountUsage({ totals: { ...totals, cost_usd: null, cost_reported_rows: 0 } });
  await screen.findByText(t("usageReportedCost"));
  expect(card(t("usageReportedCost")).getByText(t("runUnknown"))).toBeTruthy();
});

test("the daily trend fills every day of the window and switches metric", async () => {
  mountUsage();
  const tokenChart = format(t("usageDailyChart"), { metric: t("usageDailyTokens") });
  await screen.findByRole("group", { name: tokenChart });
  const days = bars(tokenChart);
  expect(days).toHaveLength(30);
  expect(days.at(-1)?.textContent).toContain("11月28日 · 9,200 Token · 3 次运行 · 费用 $0.0412");
  expect(days.at(-9)?.textContent).toContain("11月20日 · 1,200 Token · 1 次运行");
  expect(days.at(-9)?.textContent).not.toContain("费用");
  expect(days.at(-2)?.textContent).toContain("11月27日 · 0 Token · 0 次运行");

  fireEvent.click(screen.getByRole("button", { name: t("usageDailyRuns") }));
  const runChart = format(t("usageDailyChart"), { metric: t("usageDailyRuns") });
  expect(bars(runChart).at(-1)?.textContent).toContain("11月28日 · 3 次运行 · 9,200 Token");
  expect(screen.queryByRole("group", { name: tokenChart })).toBeNull();
});

test("model and agent breakdowns link known agents and fall back for deleted ones", async () => {
  mountUsage();
  const models = within(await screen.findByRole("region", { name: t("usageByModel") }));
  const model = within(models.getByRole("row", { name: /gpt-5/u }));
  expect(model.getByText("openai")).toBeTruthy();
  for (const text of ["8", "10,000", "3,000", "5,000 / 0", "18,000", "$0.0912"]) expect(model.getByText(text)).toBeTruthy();

  const agents = within(screen.getByRole("region", { name: t("usageByAgent") }));
  const active = within(await agents.findByRole("row", { name: new RegExp(activeAgent.name, "u") }));
  expect(active.getByRole("link", { name: activeAgent.name }).getAttribute("href"))
    .toBe(`/${workspace.slug}/agents/${activeAgent.id}`);
  expect(active.getByText(format(t("usageAgentRunBreakdown"), { completed: 3, failed: 1 }))).toBeTruthy();
  expect(active.getByText("4,000")).toBeTruthy();
  expect(active.getByText("$0.0500")).toBeTruthy();
  expect(active.queryByText(t("agentArchived"))).toBeNull();
  const archived = within(agents.getByRole("row", { name: new RegExp(archivedAgent.name, "u") }));
  expect(archived.getByText(t("agentArchived"))).toBeTruthy();
  const deleted = within(agents.getByRole("row", { name: new RegExp(t("usageUnknownAgent"), "u") }));
  expect(deleted.queryByRole("link")).toBeNull();
  expect(deleted.getByText(t("runUnknown"))).toBeTruthy();
});

test("switching range and scope refetches and explains the private chat scope", async () => {
  const { requests } = mountUsage();
  await screen.findByText(t("usageTotalRuns"));
  fireEvent.click(screen.getByRole("button", { name: t("usageRange7d") }));
  const tokenChart = format(t("usageDailyChart"), { metric: t("usageDailyTokens") });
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
