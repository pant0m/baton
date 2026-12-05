import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { ProjectPage } from "./project-page";
import { ProjectsPage } from "./projects-page";
import { mountProject, projectPath } from "./project-test-support";

// The fixture project was created and is led by the signed-in user, as when a former member
// returns as a guest; those old roles must not unlock anything.
const guestReads = (path: string) => {
  if (path === "/api/pins") return Response.json({ pins: [] });
  if (path === "/api/issues") return Response.json({ issues: [], next_cursor: null });
  if (path === `${projectPath}/activities`) return Response.json({ activities: [] });
  if (path === `${projectPath}/subscription`) return Response.json({ subscribed: false, subscriber_count: 0 });
  if (path === `${projectPath}/members`) return Response.json({ members: [] });
};

test("a guest reads a project's details without editing or managing it", async () => {
  mountProject(
    <IssueViewProvider storage={createMemoryStorage()}>
      <ProjectPage id="project-1" board={<div>Atlas board</div>} />
    </IssueViewProvider>,
    guestReads,
    "guest",
  );
  await screen.findByText("Atlas board");
  expect(screen.queryByRole("button", { name: t("projectEdit") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("projectDelete") })).toBeNull();
  const sidebar = screen.getByRole("complementary", { name: t("projectDetails") });
  expect(within(sidebar).queryByRole("button", { name: t("projectInlineStatusAria") })).toBeNull();
  expect(within(sidebar).getByText(t("projectInProgress"))).toBeTruthy();
  expect(within(sidebar).queryByRole("button", { name: t("projectInlineTargetDateAria") })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("projectRowActions") }));
  const menu = within(await screen.findByRole("menu"));
  expect(menu.queryByRole("menuitem", { name: t("projectArchive") })).toBeNull();

  fireEvent.click(screen.getByRole("tab", { name: t("projectTabOverview") }));
  expect(screen.queryByLabelText(t("projectTitleEditAria"))).toBeNull();
  expect(screen.queryByLabelText(t("projectOverviewDescription"))).toBeNull();
  expect(screen.getByText(t("projectOverviewNoDescription"))).toBeTruthy();
});

test("a guest's project list opens projects but cannot create or change them", async () => {
  mountProject(<ProjectsPage />, guestReads, "guest");
  const row = within((await screen.findByRole("link", { name: "Atlas" })).closest("tr")!);
  expect(screen.queryByRole("button", { name: t("projectCreate") })).toBeNull();
  expect(row.getByText(t("projectInProgress"))).toBeTruthy();
  expect(row.queryByRole("button", { name: t("projectStatus") })).toBeNull();
  expect(row.queryByRole("button", { name: t("projectPriority") })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("projectRowActionsNamed", { name: "Atlas" }) }));
  const menu = within(await screen.findByRole("menu"));
  expect(menu.getAllByRole("menuitem").map(item => item.textContent)).toEqual([
    t("openInNewTab"), t("projectActionPin"), t("projectActionCopyLink"), t("projectActionCopyMarkdown"),
  ]);
});
