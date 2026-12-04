import { paths, type SavedIssueView, type UpdateSavedIssueViewInput } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { me, setup, workspace } from "../test-support";
import { ViewsDirectoryPage } from "./views-directory-page";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const now = "2026-11-27T00:00:00Z";

const sampleView: SavedIssueView = {
  id: "view-1",
  name: "紧急缺陷",
  projectId: null,
  layout: "table",
  filters: { statusKey: ["todo"], priority: "urgent" },
  hiddenColumns: ["cancelled"],
  unavailableFilters: [],
  shared: false,
  owner: { id: me.user.id, name: me.user.name },
  mine: true,
  pinned: false,
  issueCount: 5,
  createdAt: now,
  updatedAt: now,
};

function mountDirectory(initialViews: readonly SavedIssueView[]) {
  let views = [...initialViews];
  const listIssueViews = vi.fn(async () => ({ views }));
  const updateIssueView = vi.fn(async (id: string, input: UpdateSavedIssueViewInput): Promise<SavedIssueView> => {
    const current = views.find(view => view.id === id)!;
    const updated: SavedIssueView = {
      ...current,
      ...(input.name === undefined ? {} : { name: input.name }),
      ...(input.shared === undefined ? {} : { shared: input.shared }),
      ...(input.snapshot === undefined ? {} : {
        layout: input.snapshot.layout,
        hiddenColumns: [...input.snapshot.hiddenColumns],
        filters: input.snapshot.filters,
        ...(input.snapshot.groupBy === undefined ? {} : { groupBy: input.snapshot.groupBy }),
        ...(input.snapshot.swimlaneBy === undefined ? {} : { swimlaneBy: input.snapshot.swimlaneBy }),
        ...(input.snapshot.sortBy === undefined ? {} : { sortBy: input.snapshot.sortBy }),
        ...(input.snapshot.sortDir === undefined ? {} : { sortDir: input.snapshot.sortDir }),
        ...(input.snapshot.includeSubtasks === undefined ? {} : { includeSubtasks: input.snapshot.includeSubtasks }),
        ...(input.snapshot.cardProperties === undefined ? {} : { cardProperties: [...input.snapshot.cardProperties] }),
        ...(input.snapshot.pinned === undefined ? {} : { pinned: input.snapshot.pinned }),
      }),
    };
    views = views.map(view => view.id === id ? updated : view);
    return updated;
  });
  const createIssueView = vi.fn().mockResolvedValue({ ...sampleView, id: "view-2" });
  const deleteIssueView = vi.fn(async (id: string) => { views = views.filter(view => view.id !== id); });
  const { navigation } = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <ViewsDirectoryPage />
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: me,
      api: { listIssueViews, updateIssueView, createIssueView, deleteIssueView },
    },
  );
  return { listIssueViews, updateIssueView, createIssueView, deleteIssueView, navigation };
}

test("views directory puts built-in and saved views in one table and toggles the task tab", async () => {
  const { listIssueViews, updateIssueView } = mountDirectory([sampleView]);
  expect(await screen.findByRole("heading", { name: t("viewsDirectoryTitle") })).toBeTruthy();
  const tasksNav = screen.getByRole("navigation", { name: t("tasksNav") });
  expect(within(tasksNav).getByRole("link", { name: t("navAllViews") }).getAttribute("aria-current")).toBe("page");
  const table = within(screen.getByRole("table"));
  await table.findByRole("link", { name: sampleView.name });
  const rows = table.getAllByRole("row");
  expect(rows[1]?.textContent).toContain(t("issuePresetAll"));
  expect(rows.at(-1)?.textContent).toContain(sampleView.name);
  for (const col of [
    t("viewsColName"), t("viewsColLocation"), t("viewsColFilterSummary"), t("viewsColScope"), t("viewsColOwner"),
  ]) expect(table.getByRole("columnheader", { name: col })).toBeTruthy();
  const running = table.getByRole("link", { name: t("issuePresetRunning") });
  expect(running.getAttribute("href")).toBe("/acme-inc/issues?preset=running");
  expect(within(running.closest("tr")!).queryByRole("button")).toBeNull();
  expect(table.getByRole("link", { name: t("issuePresetSubscribed") }).getAttribute("href")).toBe("/acme-inc/issues?preset=subscribed");
  const saved = within(rows.at(-1)!);
  expect(saved.getByRole("link", { name: sampleView.name })).toBeTruthy();
  expect(saved.getByRole("cell", { name: sampleView.owner.name })).toBeTruthy();
  expect(saved.getByText(t("viewsIssueCount", { count: 5 }))).toBeTruthy();
  expect(listIssueViews).toHaveBeenCalledWith(undefined, expect.objectContaining({ includeCounts: true }));

  fireEvent.click(saved.getByRole("button", { name: t("viewsPinToggle"), pressed: false }));
  await waitFor(() => expect(updateIssueView).toHaveBeenCalledWith("view-1", expect.objectContaining({
    snapshot: expect.objectContaining({ pinned: true }),
  })));
  expect(await within(tasksNav).findByRole("link", { name: sampleView.name })).toBeTruthy();
  fireEvent.click(await saved.findByRole("button", { name: t("viewsUnpinToggle"), pressed: true }));
  await waitFor(() => expect(within(tasksNav).queryByRole("link", { name: sampleView.name })).toBeNull());
});

test("views directory shows a short empty state and creates a view via the plus button", async () => {
  const { createIssueView, navigation } = mountDirectory([]);
  const table = within(await screen.findByRole("table"));
  expect(await table.findByText(t("viewsSavedEmpty"))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("viewsNewButton") }));
  const dialog = within(screen.getByRole("dialog", { name: t("viewsNewDialogTitle") }));
  fireEvent.change(dialog.getByLabelText(t("viewName")), { target: { value: "迭代缺陷" } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(createIssueView).toHaveBeenCalledWith(expect.objectContaining({ name: "迭代缺陷" })));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`${paths.issues(workspace.slug)}?view=view-2`));
});

test("saved view row menus respect ownership and wire rename, sharing, links, duplication, and deletion", async () => {
  const shared = { ...sampleView, id: "shared", name: "共享缺陷", mine: false, shared: true, owner: { id: "bob", name: "Bob" } };
  const { updateIssueView, createIssueView, deleteIssueView } = mountDirectory([sampleView, shared]);
  const table = within(await screen.findByRole("table"));
  const other = within((await table.findByRole("link", { name: shared.name })).closest("tr")!);
  fireEvent.click(other.getByRole("button", { name: t("viewsRowActions", { name: shared.name }) }));
  expect(other.getAllByRole("menuitem").map(item => item.textContent)).toEqual([t("viewCopyLink"), t("viewsDuplicate")]);
  expect(other.queryByRole("menuitemcheckbox")).toBeNull();
  expect(other.queryByRole("button", { name: t("viewsPinToggle") })).toBeNull();

  const own = within(table.getByRole("link", { name: sampleView.name }).closest("tr")!);
  const openOwnMenu = (name: string) => fireEvent.click(own.getByRole("button", { name: t("viewsRowActions", { name }) }));
  openOwnMenu(sampleView.name);
  fireEvent.click(own.getByRole("menuitem", { name: t("viewRename") }));
  const rename = within(screen.getByRole("dialog", { name: t("viewRenameTitle") }));
  const newName = "发布筛选";
  fireEvent.change(rename.getByLabelText(t("viewName")), { target: { value: newName } });
  fireEvent.click(rename.getByRole("button", { name: t("save") }));
  expect(await own.findByRole("link", { name: newName })).toBeTruthy();
  expect(updateIssueView).toHaveBeenCalledWith(sampleView.id, { name: newName });

  openOwnMenu(newName);
  fireEvent.click(own.getByRole("menuitemcheckbox", { name: t("viewShare"), checked: false }));
  await waitFor(() => expect(updateIssueView).toHaveBeenCalledWith(sampleView.id, { shared: true }));
  expect(await own.findByRole("menuitemcheckbox", { name: t("viewShare"), checked: true })).toBeTruthy();

  const writeText = vi.fn().mockResolvedValue(undefined);
  const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  try {
    fireEvent.click(own.getByRole("menuitem", { name: t("viewCopyLink") }));
    const status = await screen.findByRole("status");
    expect(status.textContent).toContain(t("viewLinkCopied", { name: newName }));
    expect(writeText).toHaveBeenCalledWith(`${location.origin}${paths.issues(workspace.slug)}?view=${sampleView.id}`);
  } finally {
    if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
    else Reflect.deleteProperty(navigator, "clipboard");
  }

  openOwnMenu(newName);
  fireEvent.click(own.getByRole("menuitem", { name: t("viewsDuplicate") }));
  await waitFor(() => expect(createIssueView).toHaveBeenCalledWith(expect.objectContaining({
    name: `${newName}${t("viewsDuplicateSuffix")}`, shared: false, snapshot: expect.objectContaining({ pinned: false }),
  })));

  openOwnMenu(newName);
  fireEvent.click(own.getByRole("menuitem", { name: t("viewDelete") }));
  const remove = within(screen.getByRole("dialog", { name: t("viewDeleteTitle") }));
  expect(deleteIssueView).not.toHaveBeenCalled();
  fireEvent.click(remove.getByRole("button", { name: t("viewDeleteTitle") }));
  await waitFor(() => expect(table.queryByRole("link", { name: newName })).toBeNull());
  expect(deleteIssueView).toHaveBeenCalledWith(sampleView.id);
});
