import { createMemoryStorage, paths } from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { me, setup, workspace } from "../test-support";
import { AuthGuard } from "./auth-guard";
import { IssueViewProvider, useIssueView } from "./issue-view-provider";
import { TasksShell, type TasksSection } from "./tasks-shell";

const now = "2026-11-28T01:00:00Z";

function sampleView(id: string, name: string, pinned: boolean) {
  return {
    id,
    name,
    projectId: null,
    layout: "board" as const,
    filters: { statusKey: [] },
    hiddenColumns: ["cancelled"],
    unavailableFilters: [],
    shared: false,
    owner: { id: me.user.id, name: me.user.name },
    mine: true,
    pinned,
    createdAt: now,
    updatedAt: now,
  };
}

function mountTasksShell(
  section: TasksSection,
  { activeViewId, storage }: { activeViewId?: string; storage?: ReturnType<typeof createMemoryStorage> } = {},
) {
  return setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssueViewProvider storage={storage ?? createMemoryStorage()}>
          <TasksShell activeSection={section} activeViewId={activeViewId}>
            <div>Task body</div>
          </TasksShell>
        </IssueViewProvider>
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: me,
      api: {
        getInboxCount: vi.fn().mockResolvedValue({ unreadCount: 3, nextSnoozeWakeAt: null }),
        listMyReviews: vi.fn().mockResolvedValue({
          reviews: [{ id: "rev-1", issueId: "iss-1", identifier: "ACM-1", title: "Review me", round: 1 }],
        }),
        listIssueViews: vi.fn().mockResolvedValue({
          views: [sampleView("v-pin", "高优缺陷", true), sampleView("v-other", "隐藏草稿", false)],
        }),
      },
    },
  );
}

test("TasksShell renders task tabs, combined inbox+review badge, pinned views, and highlights active section", async () => {
  const { navigation } = mountTasksShell("all");
  const nav = within(await screen.findByRole("navigation", { name: t("tasksNav") }));

  expect(nav.getByRole("link", { name: t("issuePresetAll") }).getAttribute("aria-current")).toBe("page");
  expect(nav.getByRole("link", { name: t("myIssues") }).getAttribute("href")).toBe(paths.myIssues(workspace.slug));
  expect(nav.getByRole("link", { name: t("navRunningIssues") }).getAttribute("href"))
    .toBe(paths.issuesPreset(workspace.slug, "running"));
  expect(nav.getByRole("link", { name: t("navSubscribedIssues") }).getAttribute("href"))
    .toBe(paths.issuesPreset(workspace.slug, "subscribed"));
  expect(nav.getByRole("link", { name: t("navAllViews") }).getAttribute("href")).toBe(paths.views(workspace.slug));

  const inboxTab = await nav.findByRole("link", { name: new RegExp(t("inboxTitle")) });
  expect(await within(inboxTab).findByText("4")).toBeTruthy();
  expect(inboxTab.getAttribute("href")).toBe(paths.inbox(workspace.slug));
  expect(inboxTab.getAttribute("title")).toContain(t("myReviewsPendingCount", { count: 1 }));

  const pinnedLink = await nav.findByRole("link", { name: "高优缺陷" });
  expect(pinnedLink.getAttribute("href")).toBe(`${paths.issues(workspace.slug)}?view=v-pin`);
  expect(nav.queryByRole("link", { name: "隐藏草稿" })).toBeNull();

  fireEvent.click(pinnedLink);
  expect(navigation.push).toHaveBeenCalledWith(`${paths.issues(workspace.slug)}?view=v-pin`);
});

test("TasksShell highlights inbox for reviews route and pinned view when activeViewId matches", async () => {
  const reviewsView = mountTasksShell("reviews");
  const reviewsNav = within(await screen.findByRole("navigation", { name: t("tasksNav") }));
  expect((await reviewsNav.findByRole("link", { name: new RegExp(t("inboxTitle")) })).getAttribute("aria-current")).toBe("page");
  expect(reviewsNav.getByRole("link", { name: t("issuePresetAll") }).hasAttribute("aria-current")).toBe(false);
  reviewsView.unmount();

  const pinnedView = mountTasksShell("all", { activeViewId: "v-pin" });
  const pinnedNav = within(await screen.findByRole("navigation", { name: t("tasksNav") }));
  expect((await pinnedNav.findByRole("link", { name: "高优缺陷" })).getAttribute("aria-current")).toBe("page");
  expect(pinnedNav.getByRole("link", { name: t("issuePresetAll") }).hasAttribute("aria-current")).toBe(false);
  pinnedView.unmount();
});

test("clicking 全部任务 or 运行中 from an active saved view clears the saved view and workspace filters", async () => {
  const storage = createMemoryStorage();
  function Probe() {
    const view = useIssueView(workspace.id);
    return (
      <TasksShell activeSection="all" activeViewId={view.activeViews.workspace}>
        <button
          type="button"
          onClick={() => view.applyView(undefined, {
            id: "v-pin",
            layout: "list",
            hiddenColumns: ["cancelled"],
            filters: { statusKey: [], priority: "urgent" },
          })}
        >
          seed-view
        </button>
        <output data-testid="active-view">{view.activeViews.workspace ?? "none"}</output>
        <output data-testid="priority">{view.filters.workspace.priority ?? "none"}</output>
      </TasksShell>
    );
  }
  const { navigation } = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssueViewProvider storage={storage}>
          <Probe />
        </IssueViewProvider>
      </WorkspaceGuard>
    </AuthGuard>,
    { cachedMe: me, api: { listIssueViews: vi.fn().mockResolvedValue({ views: [sampleView("v-pin", "高优缺陷", true)] }) } },
  );

  fireEvent.click(await screen.findByRole("button", { name: "seed-view" }));
  expect(screen.getByTestId("active-view").textContent).toBe("v-pin");
  expect(screen.getByTestId("priority").textContent).toBe("urgent");

  const nav = within(screen.getByRole("navigation", { name: t("tasksNav") }));
  fireEvent.click(nav.getByRole("link", { name: t("issuePresetAll") }));
  expect(screen.getByTestId("active-view").textContent).toBe("none");
  expect(screen.getByTestId("priority").textContent).toBe("none");
  expect(navigation.push).toHaveBeenCalledWith(paths.issues(workspace.slug));
});
