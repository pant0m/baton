import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { formatCalendarDate, formatUtcMonthDay, t } from "../i18n";
import { AppShell } from "../layout/app-shell";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { RuntimesPage } from "../runtimes/runtimes-page";
import { mountSettings } from "../settings/settings-test-support";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { DashboardPage, errorCategoryLabel } from "./dashboard-page";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});

const timestamp = "2026-12-01T10:00:00Z";
const resetAt = "2026-12-01T15:00:00Z";

test("AppShell renders Dashboard primary nav link, G+O chord, and KeyboardShortcutsDialog entry", async () => {
  const { navigation } = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <AppShell>board</AppShell>
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: me,
      navigation: { pathname: paths.issues(workspace.slug) },
      api: {
        listPins: vi.fn().mockResolvedValue({ pins: [] }),
        getInboxCount: vi.fn().mockResolvedValue({ unreadCount: 0, nextSnoozeWakeAt: null }),
        listMyReviews: vi.fn().mockResolvedValue({ reviews: [] }),
      },
    },
  );

  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  const dashLink = within(nav).getByRole("link", { name: t("navDashboard") });
  expect(dashLink.getAttribute("href")).toBe(paths.dashboard(workspace.slug));

  // Trigger G then O chord
  fireEvent.keyDown(window, { key: "g" });
  fireEvent.keyDown(window, { key: "o" });
  expect(navigation.push).toHaveBeenCalledWith(paths.dashboard(workspace.slug));

  // Open Keyboard Shortcuts dialog with ?
  fireEvent.keyDown(window, { key: "?", shiftKey: true });
  const dialog = await screen.findByRole("dialog", { name: t("shortcutsDialogTitle") });
  expect(within(dialog).getByText(t("navDashboard"))).toBeTruthy();
});

test("DashboardPage renders KPI cards, interactive SVG trend chart, leaderboard, error attribution, and filters", async () => {
  // Verify all 9 error category labels resolve cleanly through i18n
  for (const category of [
    "quota_exceeded",
    "auth_failed",
    "verification_failed",
    "budget_exceeded",
    "doom_loop",
    "runtime_offline",
    "timeout",
    "worktree_error",
    "other",
  ]) {
    expect(errorCategoryLabel(category).length).toBeGreaterThan(0);
  }

  const summaryCalls: string[] = [];
  mountSettings(
    <DashboardPage />,
    (path, _method, _body, search) => {
      if (path === "/api/projects") {
        return Response.json({
          projects: [
            {
              id: "proj-alpha",
              name: "Alpha Core",
              icon: "A",
              status: "in_progress",
              priority: "high",
              lead: null,
              start_date: null,
              target_date: null,
              workflow_id: "wf-1",
              visibility: "workspace",
              member_count: 2,
              creator: { type: "member", id: "alice" },
              created_at: timestamp,
              updated_at: timestamp,
              progress: { done: 3, total: 5, cancelled: 0, percent: 60 },
            },
          ],
        });
      }
      if (path === "/api/dashboard/summary") {
        summaryCalls.push(`${path}?${search.toString()}`);
        const isFiltered = search.get("project_id") === "proj-alpha";
        const reqRange = search.get("range");
        return Response.json({
          range: reqRange === "7d" ? "7d" : reqRange === "90d" ? "90d" : "30d",
          totals: {
            run_count: isFiltered ? 20 : 120,
            completed_runs: isFiltered ? 19 : 102,
            failed_runs: isFiltered ? 1 : 14,
            cancelled_runs: isFiltered ? 0 : 4,
            success_rate_pct: isFiltered ? 95.0 : 85.0,
            duration_ms: 540_000,
            total_tokens: 2_450_000,
            cost_usd: 18.75,
          },
          daily: [
            {
              date: "2026-11-30",
              run_count: 8,
              completed_runs: 7,
              failed_runs: 1,
              duration_ms: 35_000,
              input_tokens: 120_000,
              output_tokens: 40_000,
              total_tokens: 160_000,
              cost_usd: 1.25,
            },
            {
              date: "2026-12-01",
              run_count: 12,
              completed_runs: 10,
              failed_runs: 2,
              duration_ms: 52_000,
              input_tokens: 200_000,
              output_tokens: 80_000,
              total_tokens: 280_000,
              cost_usd: 2.5,
            },
          ],
          leaderboard: [
            {
              agent_id: "agent-1",
              agent_name: "Architect Fox",
              agent_avatar: "preset:animal-fox",
              run_count: 64,
              completed_runs: 60,
              failed_runs: 4,
              success_rate_pct: 93.8,
              avg_duration_ms: 8_400,
              total_tokens: 1_500_000,
              cost_usd: 11.4,
            },
          ],
          errors_by_category: [
            {
              category: "quota_exceeded",
              count: 8,
              share_pct: 57.1,
              latest_at: timestamp,
            },
            {
              category: "verification_failed",
              count: 6,
              share_pct: 42.9,
              latest_at: null,
            },
          ],
          errors_by_agent: [
            {
              agent_id: "agent-1",
              agent_name: "Architect Fox",
              failed_runs: 4,
              top_category: "quota_exceeded",
            },
          ],
        });
      }
      return Response.json({});
    },
    "owner",
  );

  // KPI cards render initial 30d values
  expect(await screen.findByText("85.0%")).toBeTruthy();
  expect(screen.getByText("$18.75")).toBeTruthy();
  expect(screen.getByText("120")).toBeTruthy();

  // Hover interactive SVG bar to inspect tooltip
  const trendSection = screen.getByRole("region", { name: t("dashboardDailyTrendTitle") });
  const targetBar = trendSection.querySelector('[data-trend-date="2026-12-01"]') as Element;
  expect(targetBar).toBeTruthy();
  fireEvent.mouseEnter(targetBar);
  const tooltip = await screen.findByTestId("dashboard-trend-tooltip");
  expect(tooltip.textContent).toContain(formatCalendarDate("2026-12-01"));
  expect(tooltip.textContent).toContain("$2.50");

  // Switch trend metric to Tokens and Spend
  fireEvent.click(within(trendSection).getByRole("button", { name: t("dashboardMetricTokens") }));
  fireEvent.click(within(trendSection).getByRole("button", { name: t("dashboardMetricSpend") }));

  // Leaderboard renders agent link and reliability stats
  const leaderboard = screen.getByRole("region", { name: t("dashboardLeaderboardTitle") });
  const agentLink = within(leaderboard).getByRole("link", { name: "Architect Fox" });
  expect(agentLink.getAttribute("href")).toBe(paths.agent(workspace.slug, "agent-1"));
  expect(within(leaderboard).getByText("93.8%")).toBeTruthy();

  // Switch to Error Attribution tab
  fireEvent.click(screen.getByRole("tab", { name: new RegExp(t("dashboardTabErrors"), "u") }));
  const categoryCard = await screen.findByRole("region", { name: t("dashboardErrorsByCategoryTitle") });
  expect(within(categoryCard).getByText(t("dashboardErrQuotaExceeded"))).toBeTruthy();
  expect(within(categoryCard).getByText(t("dashboardErrVerificationFailed"))).toBeTruthy();

  const agentErrorsCard = screen.getByRole("region", { name: t("dashboardErrorsByAgentTitle") });
  expect(within(agentErrorsCard).getByText("Architect Fox")).toBeTruthy();

  // Switch range to 7d and filter by project Alpha Core
  fireEvent.click(screen.getByRole("button", { name: t("dashboardRange7d") }));
  await waitFor(() => expect(summaryCalls.some(url => url.includes("range=7d"))).toBe(true));

  const projectSelect = await screen.findByLabelText(t("dashboardProjectFilter"));
  await waitFor(() => expect(within(projectSelect).getByRole("option", { name: "Alpha Core" })).toBeTruthy());
  fireEvent.change(projectSelect, { target: { value: "proj-alpha" } });
  expect(await screen.findByText("95.0%")).toBeTruthy();
  expect(summaryCalls.some(url => url.includes("project_id=proj-alpha"))).toBe(true);
});

test("RuntimesPage renders 26-week ActivityHeatmap, RateLimitSection windows & editor, and ModelPricingDialog CRUD", async () => {
  let rateLimits = [
    {
      id: "rl-1",
      runtime_id: "runtime-1",
      window_kind: "5h",
      utilization_pct: 84,
      resets_at: resetAt,
      detail: "Claude Max 5h quota",
      updated_at: timestamp,
    },
    {
      id: "rl-2",
      runtime_id: "runtime-1",
      window_kind: "7d",
      utilization_pct: 96,
      resets_at: null,
      detail: "Weekly cap",
      updated_at: timestamp,
    },
  ];

  let pricings = [
    {
      id: "mp-1",
      workspace_id: workspace.id,
      provider: "anthropic",
      model: "claude-sonnet-4-5",
      input_per_1m: 3,
      output_per_1m: 15,
      cache_read_per_1m: 0.3,
      cache_write_per_1m: 3.75,
      updated_by: "alice",
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];

  let metricsSearch = "";
  const { writes } = mountSettings(
    <RuntimesPage />,
    (path, method, body, search) => {
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/members") return Response.json({ members: [] });
      if (path === "/api/runtime-profiles") return Response.json({ profiles: [] });
      if (path === "/api/runtimes/runtime-1/metrics") {
        metricsSearch = search.toString();
        return Response.json({
          runtime_id: "runtime-1",
          machine_id: "machine-1",
          days: 182,
          daily: [
            {
              date: "2026-12-01",
              run_count: 15,
              completed_runs: 14,
              failed_runs: 1,
              total_tokens: 320_000,
              cost_usd: 4.2,
            },
          ],
          rate_limits: rateLimits,
        });
      }
      if (path === "/api/runtimes/runtime-1/rate-limits" && method === "PUT") {
        const payload = body as { windows: Array<Record<string, unknown>> };
        rateLimits = payload.windows.map((w, idx) => ({
          id: `rl-saved-${idx}`,
          runtime_id: "runtime-1",
          window_kind: String(w.window_kind),
          utilization_pct: Number(w.utilization_pct),
          resets_at: (w.resets_at as string | null) ?? null,
          detail: String(w.detail ?? ""),
          updated_at: timestamp,
        }));
        return Response.json({ rate_limits: rateLimits });
      }
      if (path === "/api/usage/model-pricing" && method === "GET") {
        return Response.json({ pricings });
      }
      if (path === "/api/usage/model-pricing" && method === "PUT") {
        const payload = body as Record<string, unknown>;
        const saved = {
          id: "mp-2",
          workspace_id: workspace.id,
          provider: String(payload.provider),
          model: String(payload.model),
          input_per_1m: Number(payload.input_per_1m),
          output_per_1m: Number(payload.output_per_1m),
          cache_read_per_1m: Number(payload.cache_read_per_1m ?? 0),
          cache_write_per_1m: Number(payload.cache_write_per_1m ?? 0),
          updated_by: "alice",
          created_at: timestamp,
          updated_at: timestamp,
        };
        pricings = [...pricings.filter(p => !(p.provider === saved.provider && p.model === saved.model)), saved];
        return Response.json({ pricing: saved });
      }
      if (path.startsWith("/api/usage/model-pricing/") && method === "DELETE") {
        const id = path.slice("/api/usage/model-pricing/".length);
        pricings = pricings.filter(p => p.id !== id);
        return new Response(null, { status: 204 });
      }
      return Response.json({
        runtimes: [
          {
            id: "runtime-1",
            workspace_id: workspace.id,
            owner_user_id: "alice",
            machine_id: "machine-1",
            machine_name: "Mac Studio M3",
            cli_kind: "claude",
            cli_version: "1.0.24",
            max_concurrency: 4,
            boot_id: "boot-1",
            generation: 1,
            last_heartbeat_at: timestamp,
            created_at: timestamp,
            updated_at: timestamp,
            online: true,
          },
        ],
      });
    },
    "admin",
  );

  // Expand machine details row
  const expandButton = await screen.findByRole("button", {
    name: t("runtimeExpandMachine", { name: "Mac Studio M3" }),
  });
  fireEvent.click(expandButton);

  // Verify 26-week ActivityHeatmap renders 182 cells, busiest day pill, and active cell tooltip
  const heatmapSection = await screen.findByRole("region", { name: t("runtimeHeatmapTitle") });
  await waitFor(() => {
    expect(within(heatmapSection).getByText(t("runtimeHeatmapTotalRuns", { count: "15" }))).toBeTruthy();
  });
  expect(metricsSearch).toBe("days=182&scope=machine");
  expect(within(heatmapSection).getByText(t("runtimeHeatmapTotalSpend", { cost: "$4.20" }))).toBeTruthy();
  const cells = within(heatmapSection).getAllByRole("gridcell");
  expect(cells).toHaveLength(182);
  const peakCell = heatmapSection.querySelector('[data-date="2026-12-01"]') as HTMLElement;
  expect(peakCell.getAttribute("data-level")).toBe("4");
  fireEvent.mouseEnter(peakCell);
  expect(within(heatmapSection).getByRole("status").textContent).toContain(formatUtcMonthDay("2026-12-01"));

  // Verify RateLimitSection renders warning (>=80%) and danger (>=95%) windows + Configure dialog
  const rateSection = screen.getByRole("region", { name: t("runtimeRateLimitTitle") });
  expect(within(rateSection).getByText(t("runtimeRateLimitNear"))).toBeTruthy();
  expect(within(rateSection).getByText(t("runtimeRateLimitCritical"))).toBeTruthy();

  fireEvent.click(within(rateSection).getByRole("button", { name: t("runtimeRateLimitConfigure") }));
  const rateDialog = within(await screen.findByRole("dialog", { name: t("runtimeRateLimitDialogTitle") }));
  const pctInputs = rateDialog.getAllByLabelText(t("runtimeRateLimitUtilizationLabel"));
  fireEvent.change(pctInputs[0]!, { target: { value: "45" } });
  fireEvent.click(rateDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.some(w => w.path === "/api/runtimes/runtime-1/rate-limits" && w.method === "PUT")).toBe(true);

  // Open ModelPricingDialog from RuntimesPage header, add a custom override, and delete an override
  fireEvent.click(screen.getByRole("button", { name: t("modelPricingButton") }));
  const pricingDialog = within(await screen.findByRole("dialog", { name: t("modelPricingDialogTitle") }));
  expect(await pricingDialog.findByText("claude-sonnet-4-5")).toBeTruthy();

  fireEvent.change(pricingDialog.getByLabelText(t("modelPricingColProvider")), {
    target: { value: "openai" },
  });
  fireEvent.change(pricingDialog.getByLabelText(t("modelPricingColModel")), {
    target: { value: "gpt-5" },
  });
  fireEvent.change(pricingDialog.getByLabelText(t("modelPricingColInput")), {
    target: { value: "2.5" },
  });
  fireEvent.change(pricingDialog.getByLabelText(t("modelPricingColOutput")), {
    target: { value: "10" },
  });
  fireEvent.click(pricingDialog.getByRole("button", { name: t("modelPricingSave") }));

  expect(await pricingDialog.findByText("gpt-5")).toBeTruthy();
  expect(writes.some(w => w.path === "/api/usage/model-pricing" && w.method === "PUT")).toBe(true);

  // Delete first override
  const deleteButtons = pricingDialog.getAllByRole("button", { name: t("modelPricingDelete") });
  fireEvent.click(deleteButtons[0]!);
  await waitFor(() => expect(pricingDialog.queryByText("claude-sonnet-4-5")).toBeNull());
  expect(writes.some(w => w.path === "/api/usage/model-pricing/mp-1" && w.method === "DELETE")).toBe(true);
});
