import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, onTestFinished, test, vi } from "vitest";
import { t } from "../i18n";
import { issue, mountIssues, project } from "../issues/issue-test-support";
import { activeAgent, archivedAgent, click, fill, workspace } from "../test-support";
import { AppShell } from "./app-shell";

const timestamp = "2026-11-27T00:00:00Z";
const skill = {
  id: "skill-1", workspace_id: workspace.id, name: "Release Notes", description: "Drafts changelog entries",
  source_kind: "manual", source_url: "", source_ref: "", created_by: "alice", created_at: timestamp, updated_at: timestamp,
};

afterEach(() => {
  delete document.documentElement.dataset.theme;
});

function mountShell(options: Parameters<typeof mountIssues>[1] = {}) {
  return mountIssues(<AppShell>content</AppShell>, {
    ...options,
    respond: (url, method, body) => {
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/skills") return Response.json({ skills: [skill] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
      return options.respond?.(url, method, body);
    },
  });
}

async function openWithShortcut(init: KeyboardEventInit = { metaKey: true }) {
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "k", ...init });
  return screen.findByRole("dialog", { name: t("commandPaletteLabel") });
}

function search(value: string) {
  const input = screen.getByRole("combobox", { name: t("quickSearch") });
  fireEvent.change(input, { target: { value } });
  return input;
}

function optionNames(dialog: HTMLElement) {
  return within(dialog).queryAllByRole("option").map(option => option.textContent);
}

test("⌘K and Ctrl+K toggle the palette, Escape closes it, and lookups wait until it opens", async () => {
  const { reads } = mountShell();
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "k", metaKey: true, shiftKey: true });
  fireEvent.keyDown(window, { key: "k" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(reads.some(url => ["/api/skills", "/api/projects", "/api/agents"].includes(url.pathname))).toBe(false);

  const dialog = await openWithShortcut();
  const input = within(dialog).getByRole("combobox", { name: t("quickSearch") });
  expect(document.activeElement).toBe(input);
  expect(input.getAttribute("placeholder")).toBe(t("quickSearchPlaceholder"));
  expect(input.getAttribute("aria-controls")).toBe(within(dialog).getByRole("listbox").id);
  expect(within(dialog).getByRole("group", { name: t("commandGroupActions") })).toBeTruthy();
  expect(within(dialog).getByRole("group", { name: t("commandGroupPages") })).toBeTruthy();
  expect(within(dialog).getByText(t("commandHint"))).toBeTruthy();
  await waitFor(() => expect(reads.some(url => url.pathname === "/api/skills")).toBe(true));

  fireEvent.keyDown(input, { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();

  await openWithShortcut({ ctrlKey: true, key: "K" });
  fireEvent.keyDown(window, { key: "k", ctrlKey: true });
  expect(screen.queryByRole("dialog")).toBeNull();

  click(t("quickSearch"));
  const reopened = await screen.findByRole("dialog", { name: t("commandPaletteLabel") });
  fireEvent.click(reopened);
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("arrow keys wrap across groups and Enter opens the active page", async () => {
  const { navigation } = mountShell();
  const dialog = await openWithShortcut();
  const input = search("settings");
  expect(optionNames(dialog)).toEqual([
    t("settingsGeneral"), t("settingsProfile"), t("appearance"), t("settingsNotifications"),
    t("statuses"), t("labels"), t("issueTypeCfgNav"), t("issuePropertiesNav"), t("workflows"),
    t("settingsPlugins"), t("mcpSettings"), t("settingsQuickActions"), t("settingsAutopilots"),
    t("settingsCode"), t("settingsWebhooks"), t("tokens"),
    t("settingsNavMembers"), t("settingsSecurity"), t("usage"),
  ]);
  const selected = () => within(dialog).getAllByRole("option").find(option => option.getAttribute("aria-selected") === "true");
  expect(selected()?.textContent).toBe(t("settingsGeneral"));
  expect(input.getAttribute("aria-activedescendant")).toBe(selected()?.id);

  fireEvent.keyDown(input, { key: "ArrowUp" });
  expect(selected()?.textContent).toBe(t("usage"));
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(selected()?.textContent).toBe(t("settingsGeneral"));
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(selected()?.textContent).toBe(t("labels"));
  expect(input.getAttribute("aria-activedescendant")).toBe(selected()?.id);

  fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
  expect(navigation.push).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: "Enter" });
  // Settings pages open in the settings dialog rather than navigating away.
  expect(navigation.push).not.toHaveBeenCalled();
  expect(screen.queryByRole("dialog", { name: t("commandPaletteLabel") })).toBeNull();
  const settings = screen.getByRole("dialog", { name: t("settings") });
  const sections = within(settings).getAllByRole("navigation", { name: t("settingsNav") })[0]!;
  expect(within(sections).getByRole("link", { name: t("labels") }).getAttribute("href")).toBe(paths.settingsLabels(workspace.slug));
  expect(within(sections).getByRole("link", { name: t("labels") }).getAttribute("aria-current")).toBe("page");
});

test("theme commands switch the document theme and mark the current choice", async () => {
  const { theme } = mountShell();
  let dialog = await openWithShortcut();
  search("深色");
  expect(optionNames(dialog)).toEqual([t("commandSwitchDark")]);
  fireEvent.click(within(dialog).getByRole("option", { name: t("commandSwitchDark") }));
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(theme.getState().theme).toBe("dark");
  expect(screen.queryByRole("dialog")).toBeNull();

  dialog = await openWithShortcut();
  search("theme");
  const dark = within(dialog).getByRole("option", { name: t("commandSwitchDark") });
  expect(within(dark).getByText(t("commandActiveTheme"))).toBeTruthy();
  expect(within(within(dialog).getByRole("option", { name: t("commandSwitchLight") })).queryByText(t("commandActiveTheme"))).toBeNull();
  fireEvent.click(within(dialog).getByRole("option", { name: t("commandSwitchSystem") }));
  expect(document.documentElement.dataset.theme).toBeUndefined();
});

test("issue search is debounced, queries the server, and opens the chosen issue", async () => {
  const { navigation, reads } = mountShell({
    issues: [issue(1, "todo", { title: "Fix login flow" }), issue(2, "done", { title: "Write docs" })],
  });
  const dialog = await openWithShortcut();
  search("l");
  search("lo");
  const input = search("login");
  expect(await within(dialog).findByRole("status")).toBeTruthy();
  const result = await within(dialog).findByRole("option", { name: /ACM-1/u });
  expect(result.textContent).toContain("Fix login flow");
  expect(result.textContent).toContain(t("statusTodo"));
  expect(within(dialog).getByRole("group", { name: t("commandGroupIssues") }).contains(result)).toBe(true);
  expect(within(dialog).queryByRole("option", { name: /ACM-2/u })).toBeNull();

  const searches = reads.filter(url => url.pathname === "/api/issues");
  expect(searches.map(url => [url.searchParams.get("q"), url.searchParams.get("limit")])).toEqual([["login", "8"]]);

  expect(result.getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "Enter" });
  expect(navigation.push).toHaveBeenCalledExactlyOnceWith(paths.issue(workspace.slug, "ACM-1"));
});

test.each([["ACM-1", false], ["ACM-2", true], ["id-2", true]] as const)("comment search from %s opens the matched comment on ACM-2", async (identifier, sameIssue) => {
  const original = window.location.href;
  const pathname = paths.issue(workspace.slug, identifier);
  const currentSearch = "?panel=activity";
  window.history.replaceState(null, "", pathname + currentSearch);
  const onHash = vi.fn();
  window.addEventListener("hashchange", onHash);
  onTestFinished(() => {
    window.removeEventListener("hashchange", onHash);
    window.history.replaceState(null, "", original);
  });
  const push = vi.fn((href: string) => queueMicrotask(() => window.history.pushState(null, "", href)));
  mountShell({
    issues: [issue(2, "todo")],
    navigation: { pathname, search: currentSearch, push },
    respond: url => url.pathname === "/api/search" ? Response.json({ results: [
      { kind: "comment", id: "reply/2", issue_identifier: "ACM-2", title: "Design discussion" },
    ] }) : undefined,
  });
  const dialog = await openWithShortcut();
  search("discussion");
  fireEvent.click(await within(dialog).findByRole("option", { name: /Design discussion/u }));
  const target = sameIssue ? pathname + currentSearch : paths.issue(workspace.slug, "ACM-2");
  expect(push).toHaveBeenCalledExactlyOnceWith(`${target}#comment-reply%2F2`);
  await waitFor(() => expect(window.location.hash).toBe("#comment-reply%2F2"));
  if (sameIssue) expect(onHash).toHaveBeenCalled();
});

test("project search localizes statuses and keeps cancelled projects last", async () => {
  const statuses = ["cancelled", "planned", "in_progress", "paused", "completed", "canceled", "Project"];
  mountShell({ respond: url => url.pathname === "/api/search" ? Response.json({ results: statuses.map((subtitle, i) => ({
    kind: "project", id: String(i), title: `Roadmap ${i}`, subtitle,
  })) }) : undefined });
  const dialog = await openWithShortcut();
  search("Roadmap");
  const group = await within(dialog).findByRole("group", { name: t("commandGroupProjects") });
  expect(optionNames(group)).toEqual([
    `Roadmap 1${t("projectPlanned")}`, `Roadmap 2${t("projectInProgress")}`,
    `Roadmap 3${t("projectPaused")}`, `Roadmap 4${t("projectCompleted")}`,
    `Roadmap 6${t("commandSearchCategoryProjects")}`,
    `Roadmap 0${t("projectCancelled")}`, `Roadmap 5${t("projectCancelled")}`,
  ]);
});

test("search omits title-only snippets and keeps highlights in distinct excerpts", async () => {
  const snippets = ["  计划\n调整  ", " ACM-2\t计划   调整 ", "另一个计划需要调整"];
  mountShell({ respond: url => url.pathname === "/api/search" ? Response.json({ results: snippets.map((snippet, i) => ({
    kind: "issue", id: String(i), issue_identifier: `ACM-${i + 1}`, title: "计划 调整", snippet, match_ranges: [[3, 5]],
  })) }) : undefined });
  const dialog = await openWithShortcut();
  search("计划");
  for (const identifier of ["ACM-1", "ACM-2"]) {
    const option = await within(dialog).findByRole("option", { name: new RegExp(identifier, "u") });
    expect(within(option).queryByRole("paragraph")).toBeNull();
  }
  const excerpt = within(await within(dialog).findByRole("option", { name: /ACM-3/u })).getByRole("paragraph");
  expect(excerpt.textContent).toBe(snippets[2]);
  expect(within(excerpt).getByText("计划").tagName).toBe("MARK");
});

test("workspace entities match by name and skip archived agents", async () => {
  const { navigation } = mountShell();
  const dialog = await openWithShortcut();
  search("bot");
  const agents = await within(dialog).findByRole("group", { name: t("commandGroupAgents") });
  expect(within(agents).getByRole("option", { name: /Dispatch Bot/u })).toBeTruthy();
  expect(within(dialog).queryByRole("option", { name: /Retired Bot/u })).toBeNull();

  search("changelog");
  fireEvent.click(await within(dialog).findByRole("option", { name: /Release Notes/u }));
  expect(navigation.push).toHaveBeenCalledExactlyOnceWith(paths.skill(workspace.slug, skill.id));

  await openWithShortcut();
  search("atl");
  fireEvent.click(await screen.findByRole("option", { name: /Atlas/u }));
  expect(navigation.push).toHaveBeenLastCalledWith(paths.project(workspace.slug, "atlas"));
});

test("an unmatched query shows the empty state once the issue search settles", async () => {
  mountShell();
  const dialog = await openWithShortcut();
  search("zzzz-nothing");
  expect(await within(dialog).findByText(t("commandEmpty"))).toBeTruthy();
  expect(within(dialog).queryAllByRole("option")).toEqual([]);
});

test("the palette action and the sidebar quick-create button both open the create issue dialog", async () => {
  const rows: ReturnType<typeof issue>[] = [];
  const { writes } = mountShell({
    issues: rows,
    respond: (url, method) => {
      if (url.pathname === "/api/issues" && method === "POST") {
        const row = issue(1, "todo", { title: "From palette" });
        rows.push(row);
        return Response.json(row);
      }
    },
  });
  const palette = await openWithShortcut();
  const input = search("新建");
  expect(optionNames(palette)).toEqual([t("issueNew"), t("projectCreate"), t("commandCreateWorkspace")]);
  fireEvent.keyDown(input, { key: "Enter" });
  expect(screen.queryByRole("dialog", { name: t("commandPaletteLabel") })).toBeNull();
  const create = await screen.findByRole("dialog", { name: t("issueNew") });
  fill(t("issueTitle"), "From palette");
  fireEvent.click(within(create).getByRole("button", { name: t("issueCreate") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: { title: "From palette" } }]);

  click(t("quickNewIssue"));
  const quickDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  expect((within(quickDialog).getByLabelText(t("projects")) as HTMLSelectElement).value).toBe("");
  expect(screen.queryByRole("button", { name: t("issueNew") })).toBeNull();
  click(t("cancel"));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("opening the create issue dialog on a project page preselects that project while keeping other routes unset", async () => {
  const { writes } = mountShell({
    navigation: { pathname: paths.project(workspace.slug, project.id) },
    respond: (url, method) => {
      if (url.pathname === "/api/issues" && method === "POST") {
        return Response.json(issue(1, "todo", { title: "In Atlas", project_id: project.id }));
      }
    },
  });
  await screen.findByText("content");

  click(t("quickNewIssue"));
  const quickDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  const quickChip = within(quickDialog).getByRole("button", { name: t("projects") }) as HTMLButtonElement;
  expect(quickChip.disabled).toBe(false);
  await waitFor(() => expect(quickChip.textContent).toContain(project.name));
  fireEvent.click(quickChip);
  expect(await within(quickDialog).findByRole("menuitemradio", { name: project.name, checked: true })).toBeTruthy();
  click(t("cancel"));

  await openWithShortcut();
  const input = search(t("issueNew"));
  fireEvent.keyDown(input, { key: "Enter" });
  const paletteDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  const paletteChip = within(paletteDialog).getByRole("button", { name: t("projects") });
  await waitFor(() => expect(paletteChip.textContent).toContain(project.name));
  fill(t("issueTitle"), "In Atlas");
  fireEvent.click(within(paletteDialog).getByRole("button", { name: t("issueCreate") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: { title: "In Atlas", project_id: project.id } }]);
});

test("the quick-chat action only appears inside the app shell and matches chat keywords", async () => {
  mountShell({ respond: url => (url.pathname === "/api/chats" ? Response.json({ chats: [], next_cursor: null }) : undefined) });
  const dialog = await openWithShortcut();
  search("quick chat");
  expect(optionNames(dialog)).toEqual([t("commandOpenQuickChat")]);
  fireEvent.click(within(dialog).getByRole("option", { name: t("commandOpenQuickChat") }));
  expect(screen.queryByRole("dialog", { name: t("commandPaletteLabel") })).toBeNull();
  expect(await screen.findByRole("region", { name: t("quickChatTitle") })).toBeTruthy();
});
