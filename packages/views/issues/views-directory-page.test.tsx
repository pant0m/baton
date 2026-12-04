import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { me, setup, workspace } from "../test-support";
import { ViewsDirectoryPage } from "./views-directory-page";

const now = "2026-11-27T00:00:00Z";

test("views directory renders built-in views, saved views with counts, pin toggle, duplicate, and create", async () => {
  const sampleView = {
    id: "view-1",
    name: "紧急缺陷",
    projectId: null,
    layout: "table" as const,
    filters: { statusKey: ["todo"], priority: "urgent" as const },
    hiddenColumns: ["cancelled"],
    unavailableFilters: [],
    shared: true,
    owner: { id: me.user.id, name: me.user.name },
    mine: true,
    pinned: false,
    issueCount: 5,
    createdAt: now,
    updatedAt: now,
  };
  const listIssueViews = vi.fn().mockResolvedValue({ views: [sampleView] });
  const updateIssueView = vi.fn().mockResolvedValue({ ...sampleView, pinned: true });
  const createIssueView = vi.fn().mockResolvedValue({ ...sampleView, id: "view-2", name: "紧急缺陷 副本" });

  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <ViewsDirectoryPage />
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: me,
      api: { listIssueViews, updateIssueView, createIssueView },
    },
  );

  expect(await screen.findByRole("heading", { name: t("viewsDirectoryTitle") })).toBeTruthy();
  const tasksNav = screen.getByRole("navigation", { name: t("tasksNav") });
  expect(within(tasksNav).getByRole("link", { name: t("navAllViews") }).getAttribute("aria-current")).toBe("page");
  const builtInTable = within(screen.getAllByRole("table")[0]!);
  expect(builtInTable.getByRole("link", { name: t("issuePresetRunning") }).getAttribute("href")).toBe("/acme-inc/issues?preset=running");
  expect(builtInTable.getByRole("link", { name: t("issuePresetSubscribed") }).getAttribute("href")).toBe("/acme-inc/issues?preset=subscribed");
  expect(await screen.findByRole("link", { name: "紧急缺陷" })).toBeTruthy();
  expect(screen.getByText("5")).toBeTruthy();
  expect(listIssueViews).toHaveBeenCalledWith(undefined, expect.objectContaining({ includeCounts: true }));

  // Pin toggle calls updateIssueView with pinned: true.
  fireEvent.click(screen.getByRole("button", { name: t("viewsPinToggle") }));
  await waitFor(() => expect(updateIssueView).toHaveBeenCalledWith("view-1", expect.objectContaining({
    snapshot: expect.objectContaining({ pinned: true }),
  })));

  // Duplicate button creates a copy.
  fireEvent.click(screen.getByRole("button", { name: t("viewsDuplicate") }));
  await waitFor(() => expect(createIssueView).toHaveBeenCalledWith(expect.objectContaining({
    name: `紧急缺陷${t("viewsDuplicateSuffix")}`,
  })));
});
