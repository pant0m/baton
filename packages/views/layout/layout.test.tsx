import { ApiError, applyRealtimeEvents, createMemoryStorage, getCurrentWorkspaceId, paths, ProjectListItemSchema } from "@baton/core";
import { project } from "../issues/issue-test-support";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState, type ReactNode } from "react";
import { afterEach, beforeAll, beforeEach, describe, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { NavigationLink, NavigationProvider, useNavigation } from "../platform/navigation";
import { click, fill, me, setup, workspace } from "../test-support";
import { AppShell } from "./app-shell";
import { AuthGuard } from "../shared/auth-guard";
import { RootRedirect } from "./root-redirect";
import { WorkspaceGuard } from "../platform/workspace-guard";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

test("guests can leave from the workspace menu without opening the directory", async () => {
  const removeMember = vi.fn().mockResolvedValue(undefined);
  const { navigation } = setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>, {
    cachedMe: { ...me, workspaces: [{ ...workspace, role: "guest" }] },
    api: {
      listPins: vi.fn().mockResolvedValue({ pins: [] }), removeMember,
      getMe: vi.fn().mockResolvedValue({ ...me, workspaces: [] }),
      getDepartureImpact: vi.fn().mockResolvedValue({
        autopilots: 0, workflows: 0, pendingReviews: 0, squads: 0, privateAgents: 0, runtimes: 0, workspaceAgents: 0,
      }),
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: t("workspaceSwitchMenu") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("memberLeaveWorkspace") }));
  const dialog = await screen.findByRole("dialog", { name: t("memberConfirmLeaveWorkspace") });
  const submit = within(dialog).getByRole<HTMLButtonElement>("button", { name: t("memberConfirmLeaveWorkspace") });
  await waitFor(() => expect(submit.disabled).toBe(false));
  fireEvent.click(submit);
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(paths.onboarding()));
  expect(removeMember).toHaveBeenCalledWith(me.user.id, { workspaceId: workspace.id });
});

test("auth guard redirects to /login with next when me returns 401", async () => {
  const { navigation } = setup(<AuthGuard>content</AuthGuard>, {
    api: { getMe: vi.fn().mockRejectedValue(new ApiError("private", { status: 401, code: "unauthorized" })) },
    navigation: { pathname: "/cli-auth", search: "?port=5000&state=aaaaaaaaaaaaaaaa" },
  });
  await waitFor(() => expect(navigation.replace)
    .toHaveBeenCalledWith("/login?next=%2Fcli-auth%3Fport%3D5000%26state%3Daaaaaaaaaaaaaaaa"));
  expect(screen.queryByText("content")).toBeNull();
});

test("auth guard shows retry on a 500 and retries on click", async () => {
  const getMe = vi.fn().mockRejectedValue(new ApiError("private", { status: 500, code: "internal" }));
  setup(<AuthGuard>content</AuthGuard>, { api: { getMe } });
  await screen.findByRole("alert");
  expect(screen.queryByText("content")).toBeNull();
  expect(getMe).toHaveBeenCalledTimes(3);
  getMe.mockResolvedValueOnce(me);
  click(t("retry"));
  await screen.findByText("content");
  expect(getMe).toHaveBeenCalledTimes(4);
});

function Draft() {
  const [draft, setDraft] = useState("");
  return <input aria-label="Draft" value={draft} onChange={(event) => setDraft(event.target.value)} />;
}

test.each([500, 401])("auth guard handles a background me refetch returning %s", async (status) => {
  const getMe = vi.fn().mockResolvedValue(me);
  const { client, navigation } = setup(<AuthGuard><Draft /></AuthGuard>, {
    api: { getMe },
    staleTime: 0,
    navigation: { pathname: "/acme-inc" },
  });
  const input = await screen.findByLabelText("Draft");
  fill("Draft", "unfinished");
  getMe.mockRejectedValue(new ApiError("private", { status, code: status === 401 ? "unauthorized" : "internal" }));
  await act(async () => {
    await client.refetchQueries({ queryKey: ["me"] });
    // React Query schedules observer notifications after the refetch resolves.
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  expect(getMe).toHaveBeenCalledTimes(status === 401 ? 2 : 4);

  if (status === 401) {
    await waitFor(() => expect(navigation.replace).toHaveBeenCalledExactlyOnceWith("/login?next=%2Facme-inc"));
    expect(screen.queryByLabelText("Draft")).toBeNull();
  } else {
    expect(screen.getByLabelText("Draft")).toBe(input);
    expect(input).toHaveProperty("value", "unfinished");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(navigation.replace).not.toHaveBeenCalled();
  }
});

test("root redirect goes to /onboarding when there are no workspaces", async () => {
  const { navigation } = setup(<AuthGuard><RootRedirect /></AuthGuard>, { cachedMe: { ...me, workspaces: [] } });
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/onboarding"));
});

test.each([
  ["saved", "/saved"],
  ["unknown", "/acme-inc"],
])("root redirect resolves the last visited workspace %s", async (lastSlug, destination) => {
  const saved = { ...workspace, id: "two", slug: "saved" };
  const { navigation } = setup(<AuthGuard><RootRedirect /></AuthGuard>, {
    cachedMe: { ...me, workspaces: [workspace, saved] }, lastSlug,
  });
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(destination));
});

test("workspace guard sets and clears the current workspace", async () => {
  const { unmount, store } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}>content</WorkspaceGuard></AuthGuard>, { cachedMe: me });
  await screen.findByText("content");
  expect(getCurrentWorkspaceId()).toBe(workspace.id);
  expect(store.getState().slug).toBe(workspace.slug);
  unmount();
  expect(getCurrentWorkspaceId()).toBeNull();
});

test.each([true, false])("an open tab leaves a departed workspace (has next workspace: %s)", async hasNext => {
  const next = { ...workspace, id: "next", slug: "next" };
  const { client, navigation } = setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>content</WorkspaceGuard></AuthGuard>, {
    cachedMe: me, navigation: { pathname: paths.issues(workspace.slug) },
  });
  await screen.findByText("content");
  act(() => { client.setQueryData(["me"], { ...me, workspaces: hasNext ? [next] : [] }); });
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(hasNext ? "/next" : "/onboarding"));
  expect(screen.queryByText("content")).toBeNull();
});

test("a forbidden workspace query rechecks membership before redirecting", async () => {
  const getMe = vi.fn().mockResolvedValue(me);
  const { client, navigation } = setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>content</WorkspaceGuard></AuthGuard>, {
    cachedMe: me, api: { getMe }, navigation: { pathname: paths.issues(workspace.slug) },
  });
  await screen.findByText("content");
  const forbiddenRead = () => client.fetchQuery({
    queryKey: ["ws", workspace.id, "members"],
    queryFn: () => Promise.reject(new ApiError("forbidden", { status: 403, code: "forbidden" })), retry: false,
  });
  await act(async () => { await expect(forbiddenRead()).rejects.toMatchObject({ status: 403 }); });
  await waitFor(() => expect(getMe).toHaveBeenCalled());
  expect(navigation.replace).not.toHaveBeenCalled();
  getMe.mockResolvedValue({ ...me, workspaces: [] });
  await act(async () => { await expect(forbiddenRead()).rejects.toMatchObject({ status: 403 }); });
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/onboarding"));
});

test("workspace guard shows not-found for an unknown slug", async () => {
  setup(<AuthGuard><WorkspaceGuard slug="unknown">content</WorkspaceGuard></AuthGuard>, { cachedMe: me });
  await screen.findByText(t("workspaceNotFound"));
  expect(screen.getByRole("link", { name: t("backHome") }).getAttribute("href")).toBe("/");
  expect(screen.queryByText("content")).toBeNull();
});

test("shell shows workspace and user names; logout calls the api and navigates to /login", async () => {
  const { api, navigation } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>,
    { cachedMe: me },
  );
  expect(await screen.findByText(workspace.name)).toBeTruthy();
  expect(screen.getByRole("button", { name: t("accountMenu", { name: me.user.name }) }).textContent).toContain(me.user.name);
  const links = within(screen.getByRole("navigation", { name: t("workspaceNav") })).getAllByRole("link");
  expect(links.map(link => link.getAttribute("href"))).toEqual([
    "/acme-inc/issues", "/acme-inc/projects", "/acme-inc/docs",
    "/acme-inc/chats", "/acme-inc/agents", "/acme-inc/dashboard", "/acme-inc/settings",
  ]);
  expect(screen.queryByRole("link", { name: t("tokens") })).toBeNull();
  expect(screen.queryByRole("link", { name: t("statuses") })).toBeNull();
  expect(screen.queryByRole("link", { name: t("workflows") })).toBeNull();
  expect(screen.getByText("content")).toBeTruthy();
  click(t("accountMenu", { name: me.user.name }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("logout") }));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login"));
  expect(api.logout).toHaveBeenCalledTimes(1);
});

test("logging out of a guarded workspace redirects directly to login after me resets", async () => {
  const { navigation } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>,
    {
      cachedMe: me,
      navigation: { pathname: "/acme-inc" },
      api: { getMe: vi.fn().mockRejectedValue(new ApiError("private", { status: 401, code: "unauthorized" })) },
    },
  );
  await screen.findByText("content");
  click(t("accountMenu", { name: me.user.name }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("logout") }));
  await screen.findByRole("status");
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login"));
  expect(navigation.replace).toHaveBeenCalledExactlyOnceWith("/login");
});

function mountShell(children: ReactNode = <AppShell>content</AppShell>, options: Parameters<typeof setup>[1] = {}) {
  return setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard></AuthGuard>, {
    cachedMe: me,
    api: { listPins: vi.fn().mockResolvedValue({ pins: [] }) },
    ...options,
  });
}

test("the shell highlights a section while inline links keep exact matching", async () => {
  const projects = paths.projects(workspace.slug);
  const detail = paths.project(workspace.slug, "atlas");
  mountShell(<AppShell>
    <NavigationLink href={projects}>Back to projects</NavigationLink>
    <NavigationLink href={detail}>Project permalink</NavigationLink>
  </AppShell>, { navigation: { pathname: detail } });
  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  expect(within(nav).getByRole("link", { name: t("projects") }).getAttribute("aria-current")).toBe("page");
  expect(within(nav).getByRole("link", { name: t("issues") }).hasAttribute("aria-current")).toBe(false);
  const back = screen.getByRole("link", { name: "Back to projects" });
  expect(back.hasAttribute("aria-current")).toBe(false);
  expect(screen.getByRole("link", { name: "Project permalink" }).getAttribute("aria-current")).toBe("page");
});

test("chat routes get a fixed-height main without padding so only their panes scroll", async () => {
  const chats = paths.chats(workspace.slug);
  const view = mountShell(undefined, { navigation: { pathname: paths.chat(workspace.slug, "chat-1") } });
  const chatMain = await screen.findByRole("main");
  expect(chatMain.className).toContain("overflow-hidden");
  expect(chatMain.className).not.toMatch(/(^|\s)p-5(\s|$)/u);
  view.unmount();

  for (const pathname of [chats, paths.issues(workspace.slug)]) {
    const shell = mountShell(undefined, { navigation: { pathname } });
    const main = await screen.findByRole("main");
    expect(main.className.includes("overflow-hidden")).toBe(pathname === chats);
    shell.unmount();
  }
});

test("the desktop toggle persists collapse and keeps navigation names accessible", async () => {
  const sidebarStorage = createMemoryStorage();
  mountShell(undefined, { sidebarStorage });
  const toggle = await screen.findByRole("button", { name: t("collapseSidebar") });
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  click(t("collapseSidebar"));
  expect(screen.getByRole("button", { name: t("expandSidebar") })).toBe(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(JSON.parse(sidebarStorage.getItem("baton.sidebar") ?? "").state.collapsed).toBe(true);
  const issues = screen.getByRole("link", { name: t("issues") });
  expect(issues.getAttribute("title")).toBe(t("issues"));
  const settings = screen.getByRole("link", { name: t("settings") });
  expect(settings.getAttribute("title")).toBe(t("settings"));
  expect(screen.getByRole("button", { name: t("accountMenu", { name: me.user.name }) })).toBeTruthy();
  click(t("expandSidebar"));
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(JSON.parse(sidebarStorage.getItem("baton.sidebar") ?? "").state.collapsed).toBe(false);
  expect(screen.getByRole("link", { name: t("settings") }).getAttribute("title")).toBeNull();
});

test("issues is active across task, inbox, review, and view routes and combines unread and pending counts in both sidebar sizes", async () => {
  for (const pathname of [
    paths.issues(workspace.slug),
    paths.myIssues(workspace.slug),
    paths.inbox(workspace.slug),
    paths.myReviews(workspace.slug),
    paths.views(workspace.slug),
  ]) {
    const view = mountShell(undefined, {
      navigation: { pathname },
      api: {
        listPins: vi.fn().mockResolvedValue({ pins: [] }),
        getInboxCount: vi.fn().mockResolvedValue({ unreadCount: 4, nextSnoozeWakeAt: null }),
        listMyReviews: vi.fn().mockResolvedValue({
          reviews: [{ id: "rev-1", issueId: "iss-1", identifier: "ACM-1", title: "Need check", round: 1 }],
        }),
      },
    });
    const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
    const issues = await within(nav).findByRole("link", { name: new RegExp(t("issues")) });
    expect(await within(issues).findByText("5")).toBeTruthy();
    expect(issues.getAttribute("aria-current")).toBe("page");
    expect(issues.getAttribute("title")).toContain(t("myReviewsPendingCount", { count: 1 }));
    expect(within(nav).queryByRole("link", { name: new RegExp(t("inboxTitle")) })).toBeNull();
    expect(within(nav).queryByRole("link", { name: t("myReviews") })).toBeNull();
    if (pathname === paths.myReviews(workspace.slug)) {
      click(t("collapseSidebar"));
      expect(issues.querySelector('[data-collapsed-indicator="issues"]')).toBeTruthy();
      expect(issues.textContent).toContain(t("myReviewsPendingCount", { count: 1 }));
      click(t("expandSidebar"));
    }
    view.unmount();
  }
});

test("projects discloses its links independently and the sidebar keeps views inside tasks", async () => {
  mountShell(undefined, { api: { listIssueViews: vi.fn().mockResolvedValue({ views: [
    { id: "v1", name: "Pinned bugs", pinned: true }, { id: "v2", name: "Other bugs", pinned: false },
  ] }) } });
  const nav = within(await screen.findByRole("navigation", { name: t("workspaceNav") }));
  const projects = nav.getByRole("button", { name: t("navToggleProjects"), expanded: false });
  expect(nav.queryByRole("link", { name: "Pinned bugs" })).toBeNull();
  expect(nav.queryByRole("link", { name: t("myIssues") })).toBeNull();
  expect(nav.queryByRole("link", { name: t("navAllViews") })).toBeNull();
  expect(nav.queryByRole("link", { name: t("navNoProjectIssues") })).toBeNull();
  fireEvent.click(projects);
  expect(nav.getByRole("link", { name: t("navNoProjectIssues") }).getAttribute("href"))
    .toBe(paths.issuesPreset(workspace.slug, "unassigned_project"));
  fireEvent.click(projects);
  expect(nav.queryByRole("link", { name: t("navNoProjectIssues") })).toBeNull();
});

test("private projects in the sidebar carry a lock with an accessible name", async () => {
  const row = (id: string, name: string, visibility: string) => ProjectListItemSchema.parse({ ...project, id, name, visibility });
  mountShell(undefined, { api: { listProjects: vi.fn().mockResolvedValue({ projects: [row("p1", "Atlas", "workspace"), row("p2", "Vault", "private")], truncated: false }) } });
  const nav = within(await screen.findByRole("navigation", { name: t("workspaceNav") }));
  fireEvent.click(nav.getByRole("button", { name: t("navToggleProjects") }));
  const vault = await nav.findByRole("link", { name: /^Vault/u });
  expect(within(vault).getByRole("img", { name: t("projectVisibilityPrivateBadge") })).toBeTruthy();
  expect(within(nav.getByRole("link", { name: /^Atlas/u })).queryByRole("img")).toBeNull();
});

test("G R and the command palette still navigate to the standalone reviews route", async () => {
  const { navigation } = mountShell();
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "g" });
  fireEvent.keyDown(window, { key: "r" });
  expect(navigation.push).toHaveBeenCalledExactlyOnceWith(paths.myReviews(workspace.slug));
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  const dialog = within(await screen.findByRole("dialog", { name: t("commandPaletteLabel") }));
  fireEvent.change(dialog.getByRole("combobox"), { target: { value: t("myReviews") } });
  fireEvent.click(dialog.getByRole("option", { name: t("myReviews") }));
  expect(navigation.push).toHaveBeenCalledTimes(2);
  expect(navigation.push).toHaveBeenLastCalledWith(paths.myReviews(workspace.slug));
});

test("chat unread and launcher running counts follow workspace chat events", async () => {
  const getChatSummary = vi.fn().mockResolvedValue({ unreadCount: 4, runningCount: 2 });
  const { client } = mountShell(undefined, {
    api: { getChatSummary, listPins: vi.fn().mockResolvedValue({ pins: [] }) },
  });
  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  expect(await within(nav).findByRole("link", { name: new RegExp(`${t("navChats")}.*4`, "u") })).toBeTruthy();
  expect(await screen.findByRole("button", { name: /快捷对话.*2.*运行/u })).toBeTruthy();

  getChatSummary.mockResolvedValue({ unreadCount: 0, runningCount: 0 });
  act(() => applyRealtimeEvents(client, workspace.id, [{
    type: "run:changed", workspace_id: workspace.id, actor: null,
    payload: { id: "chat-run", chat_id: "chat-id", scope: "chat", status: "completed" },
  }]));
  await screen.findByRole("link", { name: t("navChats") });
  expect(screen.getByRole("button", { name: t("quickChatLauncher") })).toBeTruthy();
});

test("workforce link highlights across all Team Hub routes and settings highlights on /settings/*", async () => {
  for (const pathname of [
    paths.agents(workspace.slug),
    paths.squads(workspace.slug),
    paths.squad(workspace.slug, "sq-1"),
    paths.members(workspace.slug),
    paths.skills(workspace.slug),
    paths.runtimes(workspace.slug),
    paths.usage(workspace.slug),
  ]) {
    const view = mountShell(undefined, { navigation: { pathname } });
    const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
    expect(within(nav).getByRole("link", { name: t("navWorkforce") }).getAttribute("aria-current")).toBe("page");
    expect(within(nav).queryByRole("link", { name: t("skills") })).toBeNull();
    expect(within(nav).queryByRole("link", { name: t("runtimes") })).toBeNull();
    view.unmount();
  }
  const settingsView = mountShell(undefined, { navigation: { pathname: paths.settingsTokens(workspace.slug) } });
  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  expect(within(nav).getByRole("link", { name: t("settings") }).getAttribute("aria-current")).toBe("page");
  settingsView.unmount();
});

test("right-clicking the workspace header opens the workspace management context menu and executes actions", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const otherWorkspace = { ...workspace, id: "two", name: "Beta Labs", slug: "beta-labs" } as const;
  const { navigation } = mountShell(undefined, {
    cachedMe: { ...me, workspaces: [workspace, otherWorkspace] },
    navigation: { pathname: paths.issues(workspace.slug) },
  });

  const headerTitle = await screen.findByText(workspace.name);
  fireEvent.contextMenu(headerTitle, { clientX: 40, clientY: 28 });

  const menu = screen.getByRole("menu", { name: t("workspaceManageMenu") });
  expect(within(menu).getByRole("menuitem", { name: t("workspaceActionGeneral") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("workspaceActionMembers") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("workspaceActionWorkflows") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("workspaceActionCopyLink") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("workspaceActionCreateNew") })).toBeTruthy();

  fireEvent.click(within(menu).getByRole("menuitem", { name: t("workspaceActionMembers") }));
  expect(navigation.push).toHaveBeenCalledWith(paths.members(workspace.slug));
  expect(screen.queryByRole("menu", { name: t("workspaceManageMenu") })).toBeNull();

  // Copy link action copies the workspace issues URL and closes the context menu.
  fireEvent.contextMenu(headerTitle, { clientX: 48, clientY: 36 });
  const menuForCopy = screen.getByRole("menu", { name: t("workspaceManageMenu") });
  fireEvent.click(within(menuForCopy).getByRole("menuitem", { name: t("workspaceActionCopyLink") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(`${window.location.origin}${paths.issues(workspace.slug)}`));
  expect(await screen.findByText(t("workspaceLinkCopied"))).toBeTruthy();

  // Escape closes the context menu cleanly.
  fireEvent.contextMenu(headerTitle, { clientX: 48, clientY: 36 });
  expect(screen.getByRole("menu", { name: t("workspaceManageMenu") })).toBeTruthy();
  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.queryByRole("menu", { name: t("workspaceManageMenu") })).toBeNull();

  // Workspace switcher menu exposes management shortcuts and right-clicking another workspace targets it.
  fireEvent.click(screen.getByRole("button", { name: t("workspaceSwitchMenu") }));
  const switcherMenu = screen.getByRole("menu", { name: t("workspaceSwitchMenu") });
  expect(within(switcherMenu).getByText(t("workspaceManageGroup"))).toBeTruthy();
  expect(within(switcherMenu).getByRole("menuitem", { name: t("workspaceActionGeneral") })).toBeTruthy();
  const otherItem = within(switcherMenu).getByRole("menuitemradio", { name: "Beta Labs (beta-labs)" });
  fireEvent.contextMenu(otherItem, { clientX: 120, clientY: 90 });
  const otherMenu = screen.getByRole("menu", { name: t("workspaceManageMenu") });
  fireEvent.click(within(otherMenu).getByRole("menuitem", { name: t("workspaceActionMembers") }));
  expect(navigation.push).toHaveBeenCalledWith(paths.members("beta-labs"));
});

test("the sidebar settings entry opens the settings dialog over the page and leaves the URL alone", async () => {
  const { navigation } = mountShell(<AppShell>board content</AppShell>, { navigation: { pathname: paths.issues(workspace.slug) } });
  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  fireEvent.click(within(nav).getByRole("link", { name: t("settings") }));
  const dialog = screen.getByRole("dialog", { name: t("settings") });
  const sections = within(dialog).getAllByRole("navigation", { name: t("settingsNav") })[0]!;
  expect(within(sections).getByRole("link", { name: t("settingsGeneral") }).getAttribute("aria-current")).toBe("page");
  expect(screen.getByText("board content")).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
  fireEvent.click(within(dialog).getByRole("button", { name: t("settingsClose") }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("navigating between non-settings pages resets scroll to top while settings overlay leaves scroll intact", async () => {
  const scrollTo = vi.fn();
  vi.stubGlobal("scrollTo", scrollTo);
  try {
    let changePathname: (path: string) => void = () => {};
    function RoutedShell() {
      const outer = useNavigation();
      const [pathname, setPathname] = useState(paths.issue(workspace.slug, "ACM-4"));
      changePathname = setPathname;
      return (
        <NavigationProvider navigation={{
          ...outer,
          pathname,
          push: next => setPathname(next),
          replace: next => setPathname(next),
        }}>
          <AppShell>
            <NavigationLink href={paths.run(workspace.slug, "run-1")}>Open run</NavigationLink>
          </AppShell>
        </NavigationProvider>
      );
    }

    mountShell(<RoutedShell />);
    const main = await screen.findByRole("main");
    main.scrollTop = 420;
    scrollTo.mockClear();

    // Opening, switching sections in, and closing the settings overlay must preserve scroll.
    const nav = screen.getByRole("navigation", { name: t("workspaceNav") });
    fireEvent.click(within(nav).getByRole("link", { name: t("settings") }));
    const dialog = screen.getByRole("dialog", { name: t("settings") });
    const sections = within(dialog).getAllByRole("navigation", { name: t("settingsNav") })[0]!;
    fireEvent.click(within(sections).getByRole("button", { name: t("settingsGroupAdvanced") }));
    fireEvent.click(within(sections).getByRole("link", { name: t("tokens") }));
    fireEvent.click(within(dialog).getByRole("button", { name: t("settingsClose") }));
    expect(scrollTo).not.toHaveBeenCalled();
    expect(main.scrollTop).toBe(420);

    // Navigating from an issue page to a run page resets both window and main scroll.
    fireEvent.click(screen.getByRole("link", { name: "Open run" }));
    expect(scrollTo).toHaveBeenCalledExactlyOnceWith(0, 0);
    expect(main.scrollTop).toBe(0);

    // Direct transitions involving /settings routes also leave window scroll untouched.
    scrollTo.mockClear();
    act(() => changePathname(paths.settingsTokens(workspace.slug)));
    act(() => changePathname(paths.settingsAppearance(workspace.slug)));
    expect(scrollTo).not.toHaveBeenCalled();
  } finally {
    vi.unstubAllGlobals();
  }
});

describe("navigation drawer", () => {
  beforeEach(() => {
    vi.stubGlobal("matchMedia", () => Object.assign(new EventTarget(), { matches: false }));
  });
  afterEach(() => vi.unstubAllGlobals());

  test("opens a single labelled nav and returns focus after button, backdrop, or Escape dismissal", async () => {
    mountShell();
    const trigger = await screen.findByRole("button", { name: t("openNavMenu") });
    expect(trigger.getAttribute("aria-haspopup")).toBe("dialog");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(trigger.hasAttribute("aria-controls")).toBe(false);
    const dismiss = [
      () => click(t("closeNavMenu")),
      (dialog: HTMLElement) => fireEvent.click(dialog),
      (dialog: HTMLElement) => fireEvent(dialog, new Event("cancel", { cancelable: true })),
    ];
    for (const close of dismiss) {
      fireEvent.click(trigger);
      const dialog = screen.getByRole("dialog", { name: t("navMenu") });
      const nav = screen.getByRole("navigation", { name: t("workspaceNav") });
      expect(dialog.contains(nav)).toBe(true);
      expect(trigger.getAttribute("aria-expanded")).toBe("true");
      expect(trigger.getAttribute("aria-controls")).toBe(dialog.id);
      expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: t("closeNavMenu") }));
      expect(screen.getByRole("complementary")).toBeTruthy();
      expect(screen.getByRole("main")).toBeTruthy();
      expect(within(dialog).getByRole("button", { name: t("accountMenu", { name: me.user.name }) })).toBeTruthy();
      close(dialog);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(trigger.getAttribute("aria-expanded")).toBe("false");
      expect(trigger.hasAttribute("aria-controls")).toBe(false);
      expect(document.activeElement).toBe(trigger);
    }
  });

  test("closes on intercepted link clicks and stays open for modified clicks", async () => {
    const { navigation } = mountShell();
    await screen.findByRole("button", { name: t("openNavMenu") });
    click(t("openNavMenu"));
    const issues = within(screen.getByRole("dialog")).getByRole("link", { name: t("issues") });
    window.addEventListener("click", event => event.preventDefault(), { once: true });
    fireEvent.click(issues, { ctrlKey: true });
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(navigation.push).not.toHaveBeenCalled();
    fireEvent.click(issues);
    expect(navigation.push).toHaveBeenCalledExactlyOnceWith(paths.issues(workspace.slug));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  test("closes on route change and stays closed when the previous route returns", async () => {
    const issues = paths.issues(workspace.slug);
    const projects = paths.projects(workspace.slug);
    let changePathname: (path: string) => void = () => {};
    function RoutedShell() {
      const navigation = useNavigation();
      const [pathname, setPathname] = useState(issues);
      changePathname = setPathname;
      return (
        <NavigationProvider navigation={{ ...navigation, pathname }}><AppShell>content</AppShell></NavigationProvider>
      );
    }
    mountShell(<RoutedShell />);
    const trigger = await screen.findByRole("button", { name: t("openNavMenu") });
    fireEvent.click(trigger);
    expect(screen.getByRole("dialog")).toBeTruthy();
    act(() => changePathname(projects));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(trigger);
    act(() => changePathname(issues));
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
