import { workKeys } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { issue, mountIssues } from "../issues/issue-test-support";
import { IssuePage } from "../issues/issue-page";
import { sortLabels } from "../settings/settings-controls";
import { ProjectPage } from "../projects/project-page";
import { mountProject, project, projectPath } from "../projects/project-test-support";
import { click, fill, workspace } from "../test-support";
import { AppShell } from "./app-shell";

const task = issue(12);
const title = "A longer title that remains readable in full";
const taskPin = {
  id: "task-pin", item_type: "issue", item_id: task.id, title, identifier: task.identifier,
  icon: null, position: 3, created_at: task.created_at,
};
const projectPin = {
  ...taskPin, id: "project-pin", item_type: "project", item_id: "atlas", identifier: null,
  title: "Atlas", icon: "🧭", position: 21,
};
const unknownPin = { ...projectPin, id: "unknown-pin", title: "Hidden target", item_type: "other", position: 10 };
const pinName = `${task.identifier} ${title}`;
const pinRegion = () => screen.findByRole("region", { name: t("sidebarPins") });

type PinFixture = typeof taskPin | typeof projectPin | typeof unknownPin;
function mountPins(initial: PinFixture[], options: {
  read?: (count: number) => Response | undefined;
  unpin?: Promise<Response>;
  reorder?: (body: unknown) => Promise<Response>;
  issuePage?: boolean;
} = {}) {
  let pins = initial;
  let reads = 0;
  return mountIssues(<AppShell>{options.issuePage ? <IssuePage issue={task.identifier} /> : "Main content"}</AppShell>, {
    issues: [task],
    respond: ({ pathname }, method, body) => {
      if (pathname === "/api/pins" && method === "GET") {
        return options.read?.(++reads) ?? Response.json({ pins });
      }
      if (pathname === "/api/pins" && method === "POST") {
        pins = [taskPin];
        return Response.json(taskPin);
      }
      if (pathname === `/api/pins/issue/${task.id}` && method === "DELETE") {
        pins = pins.filter(pin => pin.id !== taskPin.id);
        return options.unpin ?? new Response(null, { status: 204 });
      }
      if (pathname === "/api/pins/order" && method === "PUT") return options.reorder?.(body);
      if (pathname === `/api/issues/${task.id}/comments`) return Response.json({ comments: [] });
      if (pathname === `/api/issues/${task.id}/activities`) return Response.json({ activities: [] });
      if (pathname === `/api/issues/${task.id}/attachments`) return Response.json({ attachments: [] });
      if (pathname === `/api/issues/${task.id}/children`) return Response.json({ issues: [] });
    },
  });
}

test.each([{ pins: [] }, { pins: [unknownPin] }])("hides the section while loading and when there are no visible pins ($pins)", async ({ pins }) => {
  const { reads, client } = mountPins(pins);
  expect(screen.queryByRole("region", { name: t("sidebarPins") })).toBeNull();
  await waitFor(() => expect(reads.some(url => url.pathname === "/api/pins")).toBe(true));
  await waitFor(() => expect(client.isFetching()).toBe(0));
  expect(screen.queryByRole("region", { name: t("sidebarPins") })).toBeNull();
});

test("renders known pins by position with their links, icon and full title", async () => {
  mountPins([projectPin, unknownPin, taskPin, { ...projectPin, id: "quiet", item_id: "quiet", title: "Quiet", icon: "" }]);
  const region = await pinRegion();
  const links = within(region).getAllByRole("link");
  expect(links.map(link => link.getAttribute("href"))).toEqual([
    "/acme-inc/issues/ACM-12", "/acme-inc/projects/atlas", "/acme-inc/projects/quiet",
  ]);
  expect(within(region).getByRole("link", { name: pinName }).title).toBe(pinName);
  expect(within(links[1]!).getByText("🧭")).toBeTruthy();
  expect(links[2]?.textContent).toBe("Quiet");
  expect(within(region).queryByText(unknownPin.title)).toBeNull();
});

const readFailure = () => Response.json({ error: { code: "internal", message: "Unlisted" } }, { status: 500 });

test("a failed background pin read retains the list above the retry line", async () => {
  const { client } = mountPins([taskPin], { read: count => count === 2 ? readFailure() : undefined });
  const link = await screen.findByRole("link", { name: pinName });
  await act(async () => client.invalidateQueries({ queryKey: workKeys.pins(workspace.id), exact: true }));
  const retry = await screen.findByRole("button", { name: t("retry") });
  expect(screen.getByRole("link", { name: pinName })).toBe(link);
  expect(link.compareDocumentPosition(retry) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  fireEvent.click(retry);
  await waitFor(() => expect(screen.queryByRole("button", { name: t("retry") })).toBeNull());
});

test("a failed pin load shows one retry line and retry loads the list", async () => {
  mountPins([taskPin], { read: count => count === 1 ? readFailure() : undefined });
  const region = await pinRegion();
  expect(within(region).queryByRole("list")).toBeNull();
  expect(within(region).getByText(t("sidebarPinsLoadFailed"))).toBeTruthy();
  fireEvent.click(within(region).getByRole("button", { name: t("retry") }));
  await within(region).findByRole("link", { name: pinName });
});

test("move buttons update the list before the response and submit all IDs", async () => {
  let finish!: (value: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const { writes } = mountPins([projectPin, unknownPin, taskPin], { reorder: () => response });
  const section = within(await pinRegion());
  fireEvent.click(section.getByRole("button", { name: sortLabels.down(pinName) }));
  await waitFor(() => {
    expect(section.getAllByRole("link").map(link => link.getAttribute("title"))).toEqual(["Atlas", pinName]);
    expect(writes).toEqual([{ method: "PUT", path: "/api/pins/order", body: {
      ids: [projectPin.id, unknownPin.id, taskPin.id],
    } }]);
  });
  finish(Response.json({ pins: [
    { ...projectPin, position: 0 }, { ...unknownPin, position: 1 }, { ...taskPin, position: 2 },
  ] }));
});

test("an ids validation failure explains that the pinned list changed and refetches", async () => {
  const { reads } = mountPins([taskPin, projectPin], { reorder: async () => Response.json({
    error: { code: "validation", message: "mismatch", field: "ids" },
  }, { status: 400 }) });
  const section = within(await pinRegion());
  fireEvent.click(section.getByRole("button", { name: sortLabels.down(pinName) }));
  expect((await section.findByRole("alert")).textContent).toBe(t("sidebarPinsChanged"));
  expect(section.getAllByRole("link")[0]?.textContent).toBe(pinName);
  expect(reads.filter(url => url.pathname === "/api/pins")).toHaveLength(2);
});

test.each(["next", "previous", "following link"])("unpin sends one DELETE and focuses the %s", async fallback => {
  let finish!: (value: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const pins: PinFixture[] = [taskPin];
  if (fallback === "next") pins.push({ ...projectPin, id: "earlier", item_id: "earlier", title: "Earlier", position: 0 });
  if (fallback !== "following link") {
    pins.push({ ...projectPin, position: fallback === "previous" ? 0 : projectPin.position });
  }
  const { writes } = mountPins(pins, { unpin: response });
  const section = within(await pinRegion());
  const button = section.getByRole("button", { name: t("sidebarUnpin", { title }) });
  button.focus();
  fireEvent.click(button);
  await waitFor(() => expect(button.getAttribute("aria-disabled")).toBe("true"));
  expect(button).toHaveProperty("disabled", false);
  expect(document.activeElement).toBe(button);
  fireEvent.click(button);
  finish(new Response(null, { status: 204 }));
  await waitFor(() => expect(screen.queryByRole("link", { name: pinName })).toBeNull());
  const target = fallback === "following link" ? screen.getByRole("link", { name: t("settings") }) :
    section.getByRole("button", { name: t("sidebarUnpin", { title: projectPin.title }) });
  expect(document.activeElement).toBe(target);
  expect(writes).toEqual([{ method: "DELETE", path: `/api/pins/issue/${task.id}`, body: undefined }]);
});

test("pin toggles on the issue page update the sidebar", async () => {
  const { writes } = mountPins([], { issuePage: true });
  fireEvent.click(await screen.findByRole("button", { name: t("issueMoreActions") }));
  const toggle = await screen.findByRole("menuitem", { name: t("issueActionPinToSidebar") });
  await waitFor(() => expect(toggle).toHaveProperty("disabled", false));
  fireEvent.click(toggle);
  const region = await pinRegion();
  expect(within(region).getByRole("link", { name: pinName })).toBeTruthy();
  expect(within(region).queryByRole("button", { name: sortLabels.drag(pinName) })).toBeNull();
  expect(within(region).queryByRole("button", { name: sortLabels.up(pinName) })).toBeNull();
  expect(within(region).queryByRole("button", { name: sortLabels.down(pinName) })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueActionUnpinFromSidebar") }));
  await waitFor(() => expect(screen.queryByRole("region", { name: t("sidebarPins") })).toBeNull());
  expect(writes).toEqual([
    { method: "POST", path: "/api/pins", body: { item_type: "issue", item_id: task.id } },
    { method: "DELETE", path: `/api/pins/issue/${task.id}`, body: undefined },
  ]);
});

test("renaming a pinned issue refreshes the sidebar without a socket", async () => {
  const renamed = "Renamed task";
  let saved = false;
  mountIssues(<AppShell><IssuePage issue={task.identifier} /></AppShell>, {
    issues: [task],
    respond: ({ pathname }, method) => {
      if (pathname === "/api/pins") return Response.json({ pins: [{ ...taskPin, title: saved ? renamed : title }] });
      if (method === "PATCH" && pathname === `/api/issues/${task.id}`) {
        saved = true;
        return Response.json({ ...task, title: renamed, revision: 2, attachments: [] });
      }
    },
  });
  const region = within(await pinRegion());
  expect(region.getByRole("link", { name: pinName })).toBeTruthy();
  fireEvent.click(await screen.findByRole("heading", { level: 1, name: task.title }));
  fill(t("issueTitle"), renamed);
  fireEvent.keyDown(screen.getByLabelText(t("issueTitle")), { key: "Enter" });
  await region.findByRole("link", { name: `${task.identifier} ${renamed}` });
});

test("renaming a pinned project refreshes the sidebar without a socket", async () => {
  const renamed = "Renamed project";
  let saved = false;
  mountProject(<AppShell><ProjectPage id={project.id} /></AppShell>, (path, method) => {
    if (path === "/api/pins") return Response.json({
      pins: [{ ...projectPin, item_id: project.id, title: saved ? renamed : project.name }],
    });
    if (path === projectPath && method === "PATCH") {
      saved = true;
      return Response.json({ ...project, name: renamed });
    }
  });
  const region = within(await pinRegion());
  expect(region.getByRole("link", { name: project.name })).toBeTruthy();
  await waitFor(() => expect(screen.getByRole("button", { name: t("projectEdit") })).toHaveProperty("disabled", false));
  click(t("projectEdit"));
  fill(t("projectName"), renamed);
  click(t("save"));
  await region.findByRole("link", { name: renamed });
});
