import { ApiError, createMemoryStorage, paths, workKeys, type ApiClient } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { issue, mountIssues } from "../issues/issue-test-support";
import { IssuesPage } from "../issues/issues-page";
import { AppShell } from "../layout/app-shell";
import { DesktopBridgeProvider, type DesktopBridge, type DesktopState } from "../platform/desktop-bridge";
import { AuthGuard } from "../shared/auth-guard";
import { click, expectFieldError, fill, me, setup, workspace } from "../test-support";
import { OnboardingPage } from "./onboarding-page";

const createIssue = () => vi.fn<ApiClient["createIssue"]>().mockRejectedValue(new Error("no starter issues expected"));

async function fillWorkspace() {
  expect(await screen.findByLabelText(t("personalName"))).toHaveProperty("value", me.user.name);
  fill(t("workspaceName"), "Acme Inc");
}

test("slug and prefix follow the name until edited", async () => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  const slug = screen.getByLabelText(t("slug"));
  const prefix = screen.getByLabelText(t("issuePrefix"));
  expect(slug).toHaveProperty("value", "acme-inc");
  expect(prefix).toHaveProperty("value", "ACM");
  fill(t("slug"), "beta");
  expect(prefix).toHaveProperty("value", "BET");
  fill(t("slug"), "acme");
  expect(prefix).toHaveProperty("value", "ACM");
  fill(t("issuePrefix"), "XY");
  fill(t("workspaceName"), "Beta");
  expect(slug).toHaveProperty("value", "acme");
  expect(prefix).toHaveProperty("value", "XY");
});

test("a Chinese name leaves the slug empty and asks for one", async () => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  fill(t("workspaceName"), t("workspaceName"));
  expect(screen.getByLabelText(t("slug"))).toHaveProperty("value", "");
  expect(screen.getByText(t("slugEnglish"))).toBeTruthy();
});

test("an invalid slug is rejected locally without calling the api", async () => {
  const { api } = setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  fill(t("slug"), "not_valid");
  click(t("createWorkspace"));
  expectFieldError(t("slug"), t("slugInvalid"));
  expect(api.createWorkspace).not.toHaveBeenCalled();
});

test.each([
  [409, "slug_taken", undefined, "slug", "errorSlugTaken"],
  [400, "validation", "name", "workspaceName", "errorValidation"],
  [400, "validation", "issue_prefix", "issuePrefix", "errorValidation"],
] as const)("%s %s shows the message under the relevant field", async (status, code, field, label, message) => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createWorkspace: vi.fn().mockRejectedValue(new ApiError("private", { status, code, field })) },
  });
  await fillWorkspace();
  click(t("createWorkspace"));
  await screen.findByText(t(message));
  expectFieldError(t(label), t(message));
});

test("the prefix field previews the first issue identifier", async () => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  const prefix = screen.getByLabelText(t("issuePrefix"));
  const preview = () => document.getElementById(prefix.getAttribute("aria-describedby") ?? "")?.textContent;
  expect(preview()).toBe(t("issueIdentifierPreview", { identifier: "ACM-1" }));
  fill(t("issuePrefix"), "OPS");
  expect(preview()).toBe(t("issueIdentifierPreview", { identifier: "OPS-1" }));
  fill(t("issuePrefix"), "1x");
  expect(prefix.getAttribute("aria-describedby")).toBeNull();
});

test("success updates the name first when it changed, then navigates to /<slug>", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, { api: { createIssue: createIssue() } });
  await fillWorkspace();
  fireEvent.click(screen.getByLabelText(t("starterIssues")));
  fill(t("personalName"), "Alice Doe");
  click(t("createWorkspace"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(api.updateName).toHaveBeenCalledWith("Alice Doe");
  const button = screen.getByRole("button", { name: t("createWorkspace") });
  expect(button).toHaveProperty("disabled", true);
  expect(button.getAttribute("aria-busy")).toBe("true");
  click(t("createWorkspace"));
  expect(api.createWorkspace).toHaveBeenCalledExactlyOnceWith({ name: "Acme Inc", slug: "acme-inc", issuePrefix: "ACM" });
  expect(vi.mocked(api.updateName).mock.invocationCallOrder[0])
    .toBeLessThan(vi.mocked(api.createWorkspace).mock.invocationCallOrder[0]!);
});

test("starter issues are created in order in the new workspace before landing on the board", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createIssue: vi.fn<ApiClient["createIssue"]>().mockResolvedValue({} as Awaited<ReturnType<ApiClient["createIssue"]>>) },
  });
  await fillWorkspace();
  expect(screen.getByLabelText(t("starterIssues"))).toHaveProperty("checked", true);
  click(t("createWorkspace"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(vi.mocked(api.createIssue).mock.calls).toEqual([
    [{ title: t("starterIssueConnectTitle"), description: t("starterIssueConnectBody") }, { workspaceId: "one" }],
    [{ title: t("starterIssueAgentTitle"), description: t("starterIssueAgentBody") }, { workspaceId: "one" }],
    [{ title: t("starterIssueAssignTitle"), description: t("starterIssueAssignBody") }, { workspaceId: "one" }],
  ]);
  expect(vi.mocked(api.createWorkspace).mock.invocationCallOrder[0])
    .toBeLessThan(vi.mocked(api.createIssue).mock.invocationCallOrder[0]!);
});

test("starter issues are positioned in top-to-bottom reading order when issue records are returned", async () => {
  let seq = 0;
  const create = vi.fn<ApiClient["createIssue"]>().mockImplementation(async () => {
    seq += 1;
    return { id: `starter-${seq}`, identifier: `ACM-${seq}`, statusKey: "todo" } as Awaited<ReturnType<ApiClient["createIssue"]>>;
  });
  const move = vi.fn<ApiClient["moveIssue"]>().mockResolvedValue({} as Awaited<ReturnType<ApiClient["moveIssue"]>>);
  const { navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createIssue: create, moveIssue: move },
  });
  await fillWorkspace();
  click(t("createWorkspace"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(move.mock.calls).toEqual([
    ["starter-2", { statusKey: "todo", beforeId: "starter-1", afterId: null }, { workspaceId: "one" }],
    ["starter-3", { statusKey: "todo", beforeId: "starter-2", afterId: null }, { workspaceId: "one" }],
  ]);
});

test("a starter issue failure keeps the workspace and offers the board instead of an error", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createIssue: vi.fn<ApiClient["createIssue"]>().mockRejectedValue(new ApiError("private", { status: 500, code: "internal" })) },
  });
  await fillWorkspace();
  click(t("createWorkspace"));
  expect((await screen.findByRole("status")).textContent).toBe(t("starterIssuesFailed"));
  expect(api.createIssue).toHaveBeenCalledOnce();
  expect(navigation.replace).not.toHaveBeenCalled();
  expect(screen.queryByLabelText(t("workspaceName"))).toBeNull();
  click(t("openBoard"));
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc");
  expect(api.createWorkspace).toHaveBeenCalledOnce();
});

test("onboarding header displays signed-in email, journey roadmap, and logout button, and creation reopens the guide", async () => {
  const onboardingGuideStorage = createMemoryStorage();
  const first = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    onboardingGuideStorage,
    api: { createIssue: createIssue() },
  });
  first.onboardingGuide.getState().dismiss(workspace.id);
  expect(first.onboardingGuide.getState().dismissed[workspace.id]).toBe(true);

  expect(await screen.findByText(t("onboardingSignedInAs", { email: me.user.email }))).toBeTruthy();
  const roadmap = screen.getByRole("list", { name: t("onboardingRoadmapLabel") });
  const items = within(roadmap).getAllByRole("listitem");
  expect(items).toHaveLength(4);
  expect(items[0]?.getAttribute("aria-current")).toBe("step");
  expect(within(roadmap).getByText(t("onboardingStage2Title"))).toBeTruthy();
  expect(within(roadmap).getByText(t("onboardingStage4Title"))).toBeTruthy();

  await fillWorkspace();
  fireEvent.click(screen.getByLabelText(t("starterIssues")));
  click(t("createWorkspace"));
  await waitFor(() => expect(first.navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(first.onboardingGuide.getState().dismissed[workspace.id]).toBe(false);
  expect(first.api.createWorkspace).toHaveBeenCalledOnce();
  first.unmount();

  const second = setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await screen.findByText(t("onboardingSignedInAs", { email: me.user.email }));
  click(t("logout"));
  await waitFor(() => expect(second.navigation.replace).toHaveBeenCalledWith("/login"));
  expect(second.api.logout).toHaveBeenCalledOnce();
});

test("workspace setup guide walks through runtime, agent creation, starter task dispatch, dismiss, and sidebar reopen", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

  const timestamp = "2026-11-28T00:00:00Z";
  const onlineRuntime = {
    id: "rt-star",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    machine_id: "mac-studio-1",
    machine_name: "Starforge Mac",
    cli_kind: "claude",
    cli_version: "1.0.12",
    max_concurrency: 4,
    boot_id: "boot-1",
    generation: 1,
    last_heartbeat_at: "2026-11-30T00:00:00Z",
    created_at: "2026-11-30T00:00:00Z",
    updated_at: "2026-11-30T00:00:00Z",
    online: true,
  };

  let currentRuntimes: (typeof onlineRuntime)[] = [];
  let currentAgents: {
    id: string;
    workspace_id: string;
    runtime_id: string | null;
    name: string;
    description: string;
    instructions: string;
    model: string;
    thinking_level: string;
    env_var_keys: string[];
    custom_args: string[];
    max_concurrency: number;
    archived_at: string | null;
    created_by: string;
    created_at: string;
    updated_at: string;
  }[] = [];
  const boardIssues = [
    issue(1, "todo", { title: t("starterIssueConnectTitle") }),
    issue(2, "todo", { title: t("starterIssueAgentTitle") }),
    issue(3, "todo", { title: t("starterIssueAssignTitle") }),
  ];

  const onboardingGuideStorage = createMemoryStorage();
  const { client, navigation, writes } = mountIssues(<AppShell><IssuesPage /></AppShell>, {
    issues: boardIssues,
    onboardingGuideStorage,
    navigation: { pathname: paths.issues(workspace.slug) },
    respond: (url, method, body) => {
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/runtimes" && method === "GET") return Response.json({ runtimes: currentRuntimes });
      if (url.pathname === `/api/runtimes/${onlineRuntime.id}/models` && method === "GET") {
        return Response.json({ models: [] });
      }
      if (url.pathname === "/api/agents" && method === "GET") return Response.json({ agents: currentAgents });
      if (url.pathname === "/api/agents" && method === "POST") {
        const input = body as { name: string; runtime_id: string | null; max_concurrency: number };
        const saved = {
          id: "agent-new",
          workspace_id: workspace.id,
          runtime_id: input.runtime_id,
          name: input.name,
          description: "",
          instructions: "",
          model: "",
          thinking_level: "",
          env_var_keys: [],
          custom_args: [],
          max_concurrency: input.max_concurrency,
          archived_at: null,
          created_by: "alice",
          created_at: timestamp,
          updated_at: timestamp,
        };
        currentAgents = [saved];
        return Response.json(saved, { status: 201 });
      }
      if (url.pathname === "/api/issues/id-3" && method === "PATCH") {
        const patch = body as { assignee: { type: string; id: string } };
        const updated = { ...boardIssues[2]!, assignee: patch.assignee, revision: 2 };
        boardIssues[2] = updated;
        return Response.json(updated);
      }
    },
  });

  const guide = await screen.findByRole("group", { name: t("guideTitle") });
  expect(within(guide).getByText(t("guideProgress", { done: 0, total: 3 }))).toBeTruthy();
  // Starts collapsed as a compact single-row banner with primary CTA and expand button.
  expect(within(guide).queryByRole("button", { name: t("guideStepRuntime") })).toBeNull();
  expect(within(guide).getByRole("button", { name: t("guideCompactActionRuntime") })).toBeTruthy();
  fireEvent.click(within(guide).getByRole("button", { name: t("guideExpand") }));

  expect(within(guide).getByRole("button", { name: t("guideStepRuntime") }).getAttribute("aria-pressed")).toBe("true");
  expect(within(guide).getByText(t("guideRuntimeWaiting"))).toBeTruthy();

  // Copy command on Step 1 and verify "other machine" token link.
  fireEvent.click(within(guide).getByRole("button", { name: t("runtimeCopyCommand", { number: 1 }) }));
  await waitFor(() => expect(writeText).toHaveBeenCalledOnce());
  expect(writeText.mock.calls[0]?.[0]).toContain("baton setup");
  fireEvent.click(within(guide).getByRole("button", { name: t("runtimeConnectOther") }));
  expect(within(guide).getByRole("link", { name: t("runtimeStepLoginTokenLink") }).getAttribute("href"))
    .toBe(paths.settingsTokens(workspace.slug));

  // Runtime comes online -> Step 1 completes (1/3) and guide auto-advances to Step 2.
  currentRuntimes = [onlineRuntime];
  await act(async () => {
    await client.invalidateQueries({ queryKey: workKeys.runtimes(workspace.id) });
  });
  await waitFor(() => expect(within(guide).getByText(t("guideProgress", { done: 1, total: 3 }))).toBeTruthy());
  expect(within(guide).getByRole("button", { name: t("guideStepAgent") }).getAttribute("aria-pressed")).toBe("true");

  // Create an agent right in place via CreateAgentWizard -> Step 2 completes (2/3) and auto-advances to Step 3.
  fireEvent.click(within(guide).getByRole("button", { name: t("agentCreate") }));
  const wizard = await screen.findByRole("dialog", { name: t("agentCreate") });
  fireEvent.click(within(wizard).getByRole("button", { name: t("agentNext") }));
  fireEvent.change(within(wizard).getByLabelText(t("agentName")), { target: { value: "Code Pilot" } });
  fireEvent.click(within(wizard).getByRole("button", { name: t("agentCreateSubmit") }));
  const createdDialog = await screen.findByRole("dialog", { name: t("agentCreated") });
  fireEvent.click(within(createdDialog).getByRole("button", { name: t("close") }));
  expect(screen.queryByRole("dialog")).toBeNull();

  await waitFor(() => expect(within(guide).getByText(t("guideProgress", { done: 2, total: 3 }))).toBeTruthy());
  expect(within(guide).getByRole("button", { name: t("guideStepTask") }).getAttribute("aria-pressed")).toBe("true");

  // Verify sample task button pre-fills CreateIssueDialog with title, description, and selected agent.
  await screen.findByRole("link", { name: t("starterIssueAssignTitle") });
  fireEvent.click(within(guide).getByRole("button", { name: t("guideCreateSampleTask", { agent: "Code Pilot" }) }));
  const sampleDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  expect(within(sampleDialog).getByLabelText(t("issueTitle"))).toHaveProperty("value", t("guideSampleTaskTitle"));
  expect(within(sampleDialog).getByLabelText(t("issueDescription"))).toHaveProperty("value", t("guideSampleTaskBody"));
  await waitFor(() => expect(within(sampleDialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain("Code Pilot"));
  fireEvent.click(within(sampleDialog).getByRole("button", { name: t("cancel") }));

  // Confirm the first assignment before dispatching ACM-3 to Code Pilot.
  fireEvent.click(within(guide).getByRole("button", {
    name: t("guideAssignStarter", { identifier: "ACM-3", agent: "Code Pilot" }),
  }));
  const assignment = await screen.findByRole("dialog", { name: t("issueAssignStarts", { name: "Code Pilot" }) });
  expect(writes.some(write => write.path === "/api/issues/id-3" && write.method === "PATCH")).toBe(false);
  fireEvent.click(within(assignment).getByRole("button", { name: t("issueAssignAndStart") }));
  await waitFor(() => expect(writes.some(write =>
    write.path === "/api/issues/id-3" && write.method === "PATCH")).toBe(true));
  await waitFor(() => expect(within(guide).getByText(t("guideProgress", { done: 3, total: 3 }))).toBeTruthy());
  expect(within(guide).getByText(t("guideAllDoneTitle"))).toBeTruthy();

  // Collapse and expand toggle.
  fireEvent.click(within(guide).getByRole("button", { name: t("guideCollapse") }));
  expect(within(guide).queryByText(t("guideAllDoneTitle"))).toBeNull();
  fireEvent.click(within(guide).getByRole("button", { name: t("guideExpand") }));
  expect(within(guide).getByText(t("guideAllDoneTitle"))).toBeTruthy();

  // Dismiss hides the guide and exposes the sidebar reopen button; clicking reopen brings it back.
  const nav = screen.getByRole("navigation", { name: t("workspaceNav") });
  expect(within(nav).queryByRole("button", { name: t("guideReopen") })).toBeNull();
  fireEvent.click(within(guide).getByRole("button", { name: t("guideFinish") }));
  expect(screen.queryByRole("group", { name: t("guideTitle") })).toBeNull();

  const reopenButton = within(nav).getByRole("button", { name: t("guideReopen") });
  fireEvent.click(reopenButton);
  expect(navigation.push).toHaveBeenCalledWith(paths.issues(workspace.slug));
  expect(await screen.findByRole("group", { name: t("guideTitle") })).toBeTruthy();
});

test("workspace switcher menu and command palette actions navigate to workspaces, onboarding, and setup guide", async () => {
  const otherWorkspace = { id: "two", name: "Beta Labs", slug: "beta-labs", issuePrefix: "BET", role: "member" as const, agentIssueCompletion: "allowed" as const };
  const onboardingGuideStorage = createMemoryStorage();
  const guarded = mountIssues(<AppShell><IssuesPage /></AppShell>, {
    onboardingGuideStorage,
    respond: (url) => {
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/skills") return Response.json({ skills: [] });
    },
  });
  act(() => {
    guarded.onboardingGuide.getState().dismiss(workspace.id);
    guarded.client.setQueryData(["me"], { ...me, workspaces: [workspace, otherWorkspace] });
  });

  await screen.findByRole("heading", { name: t("issues") });
  expect(screen.queryByRole("group", { name: t("guideTitle") })).toBeNull();

  // Workspace switcher menu switches workspace and offers "+ 新建工作区".
  const switcher = screen.getByRole("button", { name: t("workspaceSwitchMenu") });
  fireEvent.click(switcher);
  const menu = screen.getByRole("menu", { name: t("workspaceSwitchMenu") });
  fireEvent.click(within(menu).getByRole("menuitemradio", { name: "Beta Labs (beta-labs)" }));
  expect(guarded.navigation.push).toHaveBeenCalledWith("/beta-labs");

  fireEvent.click(switcher);
  fireEvent.click(within(screen.getByRole("menu", { name: t("workspaceSwitchMenu") }))
    .getByRole("menuitem", { name: t("workspaceCreateNew") }));
  expect(guarded.navigation.push).toHaveBeenLastCalledWith("/onboarding");

  // Command palette action reopens the dismissed setup guide.
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  const palette = await screen.findByRole("dialog", { name: t("commandPaletteLabel") });
  fireEvent.change(within(palette).getByRole("combobox", { name: t("quickSearch") }), { target: { value: "快速上手" } });
  fireEvent.click(within(palette).getByRole("option", { name: t("commandOpenGuide") }));
  expect(await screen.findByRole("group", { name: t("guideTitle") })).toBeTruthy();
});

test("workspace setup guide auto-collapses when custom non-starter issues exist until explicitly expanded", async () => {
  mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Ship customer billing integration" })],
  });
  await screen.findByRole("link", { name: "Ship customer billing integration" });
  const guide = screen.getByRole("group", { name: t("guideTitle") });
  expect(within(guide).queryByRole("button", { name: t("guideStepRuntime") })).toBeNull();
  const expand = within(guide).getByRole("button", { name: t("guideExpand") });
  expect(expand.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(expand);
  expect(within(guide).getByRole("button", { name: t("guideStepRuntime") })).toBeTruthy();
});

test("connect runtime dialog opened from compact guide strip freezes knownOnline and detects newly online runtime", async () => {
  const freshRuntime = {
    id: "rt-new-online",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    machine_id: "machine-new",
    machine_name: "Fresh Laptop",
    cli_kind: "pi",
    cli_version: "1.6.1",
    max_concurrency: 2,
    boot_id: "boot-new",
    generation: 1,
    last_heartbeat_at: "2026-11-30T00:00:00Z",
    created_at: "2026-11-30T00:00:00Z",
    updated_at: "2026-11-30T00:00:00Z",
    online: true,
  };
  let currentRuntimes: (typeof freshRuntime)[] = [];
  const { client } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: t("starterIssueConnectTitle") })],
    respond: (url, method) => {
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/runtimes" && method === "GET") return Response.json({ runtimes: currentRuntimes });
      if (url.pathname === "/api/agents" && method === "GET") return Response.json({ agents: [] });
      if (url.pathname === "/api/daemon/setup-tokens" && method === "POST") {
        return Response.json({ token: "bat_setup_tok123", expires_at: "2099-01-01T00:00:00Z" }, { status: 201 });
      }
    },
  });

  const guide = await screen.findByRole("group", { name: t("guideTitle") });
  fireEvent.click(within(guide).getByRole("button", { name: t("guideCompactActionRuntime") }));
  const dialog = await screen.findByRole("dialog", { name: t("runtimeConnect") });
  expect(within(dialog).getByText(t("runtimeConnectWaiting"))).toBeTruthy();

  currentRuntimes = [freshRuntime];
  await act(async () => {
    await client.invalidateQueries({ queryKey: workKeys.runtimes(workspace.id) });
  });

  expect(await within(dialog).findByText(t("runtimeConnectSuccess", { name: freshRuntime.machine_name }))).toBeTruthy();
});

test("OnboardingPage shows a back-to-workspace link only when the user already belongs to a workspace", async () => {
  const withWorkspace = setup(<AuthGuard><OnboardingPage /></AuthGuard>, { cachedMe: me });
  const backLink = await screen.findByRole("link", { name: t("onboardingBackToWorkspace") });
  expect(backLink.getAttribute("href")).toBe(paths.workspace(workspace.slug));
  withWorkspace.unmount();

  setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    cachedMe: { ...me, workspaces: [] },
    api: { getMe: vi.fn().mockResolvedValue({ ...me, workspaces: [] }) },
  });
  await screen.findByText(t("onboardingSignedInAs", { email: me.user.email }));
  expect(screen.queryByRole("link", { name: t("onboardingBackToWorkspace") })).toBeNull();
});

test("WorkspaceSetupGuide shows built-in desktop daemon callout and hides download CTA inside Electron desktop", async () => {
  const desktopState: DesktopState = {
    platform: "darwin",
    arch: "arm64",
    serverUrl: "https://baton.test",
    autoUpdateApp: true,
    launchAtLogin: false,
    notificationsEnabled: true,
    update: { status: "idle", currentVersion: "0.7.0", latestVersion: null, downloadPercent: null, checkedAt: null, error: null },
    daemon: {
      enabled: true, status: "running", pid: 4321, machineName: "Mac", browseRoot: "/tmp",
      maxConcurrency: 4, workspaceId: workspace.id, binaryPath: "/usr/local/bin/baton", error: null, logs: [],
    },
  };
  const bridge: DesktopBridge = {
    getState: async () => desktopState,
    subscribe: () => () => undefined,
    updateConfig: async () => desktopState,
    pickDirectory: async () => null,
    openPath: async () => undefined,
    restartDaemon: async () => desktopState,
    checkForUpdates: async () => desktopState,
    downloadUpdate: async () => desktopState,
    quitAndInstallUpdate: async () => undefined,
    notify: async () => true,
  };

  mountIssues(
    <DesktopBridgeProvider bridge={bridge}>
      <IssuesPage />
    </DesktopBridgeProvider>,
    {
      issues: [issue(1, "todo", { title: t("starterIssueConnectTitle") })],
      respond: (url) => {
        if (url.pathname === "/api/pins") return Response.json({ pins: [] });
        if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [] });
        if (url.pathname === "/api/agents") return Response.json({ agents: [] });
      },
    },
  );

  const guide = await screen.findByRole("group", { name: t("guideTitle") });
  fireEvent.click(within(guide).getByRole("button", { name: t("guideExpand") }));
  expect(await within(guide).findByText(t("runtimeDesktopBuiltInNotice"))).toBeTruthy();
  expect(within(guide).queryByRole("link", { name: t("runtimeDownloadDesktop") })).toBeNull();
});

test("the invitations heading shows the number of received invitations", async () => {
  const invite = { id: "invite", workspaceId: "team", workspaceName: "Team", workspaceSlug: "team", email: me.user.email,
    role: "member" as const, inviterName: "Alice", projectCount: 0, createdAt: "2026-11-28T00:00:00Z", expiresAt: "2099-12-31T00:00:00Z" };
  setup(<AuthGuard><OnboardingPage /></AuthGuard>, { api: { listPersonalInvites: vi.fn().mockResolvedValue([invite]) } });
  const region = within(await screen.findByRole("region", { name: t("personalInvitesTitle") }));
  expect(region.getByRole("heading", { name: t("personalInvitesTitle") }).parentElement?.textContent).toContain("1");
  expect(region.getByText("1")).toBeTruthy();
});
