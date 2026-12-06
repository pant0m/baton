import { screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { formatCalendarDate, t } from "../i18n";
import { ProjectOverviewTab } from "./project-overview-tab";
import { ProjectPage } from "./project-page";
import { forecastIntervals, trimProgressSeries } from "./project-progress-trend";
import { mountProject, project, projectPath } from "./project-test-support";

test("trimProgressSeries drops leading empty weeks while preserving a baseline point", () => {
  expect(trimProgressSeries([
    { weekStart: "2026-10-05", scope: 0, completed: 0 },
    { weekStart: "2026-10-12", scope: 0, completed: 0 },
  ])).toEqual([]);

  const trimmed = trimProgressSeries([
    { weekStart: "2026-10-05", scope: 0, completed: 0 },
    { weekStart: "2026-10-12", scope: 0, completed: 0 },
    { weekStart: "2026-10-19", scope: 4, completed: 1 },
    { weekStart: "2026-10-26", scope: 5, completed: 3 },
  ]);
  expect(trimmed.map(point => point.weekStart)).toEqual(["2026-10-12", "2026-10-19", "2026-10-26"]);
});

test("ProjectPage lazily loads weekly progress trend chart and forecast text in insights sidebar", async () => {
  mountProject(<ProjectPage id={project.id} board={<div>Atlas board</div>} />, (path, method) => {
    if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (path === "/api/issues" && method === "GET") return Response.json({ issues: [], next_cursor: null });
    if (path === `${projectPath}/activities` && method === "GET") return Response.json({ activities: [] });
    if (path === `${projectPath}/subscription` && method === "GET") return Response.json({ subscribed: false, subscriber_count: 1 });
    if (path === `${projectPath}/progress` && method === "GET") {
      return Response.json({
        points: [
          { week_start: "2026-11-02", scope: 0, completed: 0 },
          { week_start: "2026-11-09", scope: 6, completed: 1 },
          { week_start: "2026-11-16", scope: 8, completed: 2 },
          { week_start: "2026-11-23", scope: 8, completed: 3 },
        ],
        forecast_completion_date: "2026-12-18",
        weekly_completion_rate: 1.5,
      });
    }
  });

  await screen.findByText("Atlas board");
  const sidebar = screen.getByRole("complementary", { name: t("projectDetails") });
  const chart = await within(sidebar).findByRole("img", { name: t("projectProgressTrendAria") });
  expect(chart.tagName.toLowerCase()).toBe("svg");
  expect(within(sidebar).getByText(t("projectProgressTrendScope"))).toBeTruthy();
  expect(within(sidebar).getAllByText(t("projectProgressTrendCompleted")).length).toBeGreaterThanOrEqual(2);
  expect(within(sidebar).getByText(t("projectProgressForecast", {
    date: formatCalendarDate("2026-12-18"),
    rate: "1.5",
  }))).toBeTruthy();
  // Project target_date is 2026-12-01, forecast is 2026-12-18 -> past target badge.
  expect(within(sidebar).getByText(t("projectProgressForecastBehind"))).toBeTruthy();
});

test("ProjectOverviewTab shows unavailable forecast note when completion rate lacks signal", async () => {
  mountProject(
    <ProjectOverviewTab
      project={{
        id: project.id,
        name: project.name,
        icon: project.icon,
        description: "",
        status: "in_progress",
        priority: "medium",
        lead: { type: "member", id: "alice" },
        creator: { type: "member", id: "alice" },
        startDate: null,
        targetDate: "2026-12-01",
        workflowId: "flow",
        folderId: null,
        visibility: "workspace",
        memberCount: 1,
        createdAt: project.created_at,
        updatedAt: project.updated_at,
        archivedAt: null,
        archivedBy: null,
        progress: { done: 0, total: 4, cancelled: 0, percent: 0 },
      }}
      deleting={false}
      showStatsSummary
      canEdit
      onUpdate={async () => {}}
    />,
    (path, method) => {
      if (path === `${projectPath}/progress` && method === "GET") {
        return Response.json({
          points: [
            { week_start: "2026-11-16", scope: 4, completed: 0 },
            { week_start: "2026-11-23", scope: 4, completed: 0 },
          ],
          forecast_completion_date: null,
          weekly_completion_rate: null,
        });
      }
    },
  );

  await waitFor(() => {
    expect(screen.getByRole("img", { name: t("projectProgressTrendAria") })).toBeTruthy();
  });
  expect(screen.getByText(t("projectProgressForecastUnavailable"))).toBeTruthy();
});

test("forecast uses weekly intervals and tapers long horizons while keeping history visible", () => {
  const start = "2026-01-05";
  expect(forecastIntervals(25, start, "2026-01-19")).toBe(2);
  expect(forecastIntervals(25, start, "2026-04-13")).toBe(14);
  for (const history of [1, 25]) {
    const medium = forecastIntervals(history, start, "2026-04-13");
    const long = forecastIntervals(history, start, "2028-12-25");
    expect(medium).toBeGreaterThan(forecastIntervals(history, start, "2026-01-19"));
    expect(long).toBeGreaterThan(medium);
    expect(history / (history + long)).toBeGreaterThanOrEqual(0.35);
  }
});
