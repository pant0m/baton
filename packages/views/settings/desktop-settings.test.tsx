import { paths } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, test, vi } from "vitest";
import { LoginPage } from "../auth/login-page";
import { t } from "../i18n";
import { CommandPalette } from "../layout/command-palette";
import {
  DesktopBridgeProvider,
  type DesktopBridge,
  type DesktopConfigPatch,
  type DesktopState,
} from "../platform/desktop-bridge";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { click, expectFieldError, fill, me, setup, workspace } from "../test-support";
import { DesktopSettingsPage } from "./desktop-settings-page";
import { SettingsDialogProvider, settingsViewOf } from "./settings-dialog";
import { getSettingsSections, SETTINGS_SECTIONS, settingsSections } from "./settings-sections";
import "./settings-test-support";

function initialDesktopState(overrides?: Partial<DesktopState>): DesktopState {
  return {
    platform: "darwin",
    arch: "arm64",
    serverUrl: "http://127.0.0.1:8080",
    autoUpdateApp: true,
    launchAtLogin: false,
    notificationsEnabled: true,
    update: {
      status: "idle",
      currentVersion: "0.4.0",
      latestVersion: null,
      downloadPercent: null,
      checkedAt: "2026-11-29T00:00:00Z",
      error: null,
    },
    daemon: {
      enabled: true,
      status: "running",
      pid: 4321,
      machineName: "Alice-MacBook",
      browseRoot: "/Users/alice/workspace",
      maxConcurrency: 4,
      workspaceId: workspace.id,
      binaryPath: "/Applications/Baton.app/Contents/Resources/baton",
      error: null,
      logs: ["[daemon] connected to workspace one", "[daemon] ready (maxConcurrency=4)"],
    },
    ...overrides,
  };
}

function createMockDesktopBridge(initial: DesktopState = initialDesktopState()) {
  let current = initial;
  const listeners = new Set<(state: DesktopState) => void>();

  const emit = (next: DesktopState) => {
    current = next;
    for (const listener of listeners) listener(current);
    return current;
  };

  const bridge = {
    getState: vi.fn<DesktopBridge["getState"]>(async () => current),
    subscribe: vi.fn<DesktopBridge["subscribe"]>((listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    }),
    updateConfig: vi.fn<DesktopBridge["updateConfig"]>(async (patch: DesktopConfigPatch) => emit({
      ...current,
      serverUrl: patch.serverUrl ?? current.serverUrl,
      autoUpdateApp: patch.autoUpdateApp ?? current.autoUpdateApp,
      launchAtLogin: patch.launchAtLogin ?? current.launchAtLogin,
      notificationsEnabled: patch.notificationsEnabled ?? current.notificationsEnabled,
      daemon: {
        ...current.daemon,
        enabled: patch.daemonEnabled ?? current.daemon.enabled,
        status: patch.daemonEnabled === false ? "stopped" : current.daemon.status,
        machineName: patch.machineName ?? current.daemon.machineName,
        browseRoot: patch.browseRoot ?? current.daemon.browseRoot,
        maxConcurrency: patch.maxConcurrency ?? current.daemon.maxConcurrency,
      },
    })),
    pickDirectory: vi.fn<DesktopBridge["pickDirectory"]>(async () => "/Users/alice/projects"),
    openPath: vi.fn<DesktopBridge["openPath"]>(async () => undefined),
    restartDaemon: vi.fn<DesktopBridge["restartDaemon"]>(async () => emit({
      ...current,
      daemon: { ...current.daemon, pid: 9876, status: "running" },
    })),
    checkForUpdates: vi.fn<DesktopBridge["checkForUpdates"]>(async () => emit({
      ...current,
      update: {
        ...current.update,
        status: "available",
        latestVersion: "0.5.0",
      },
    })),
    downloadUpdate: vi.fn<DesktopBridge["downloadUpdate"]>(async () => emit({
      ...current,
      update: {
        ...current.update,
        status: "downloaded",
        latestVersion: "0.5.0",
        downloadPercent: 100,
      },
    })),
    quitAndInstallUpdate: vi.fn<DesktopBridge["quitAndInstallUpdate"]>(async () => undefined),
    notify: vi.fn<DesktopBridge["notify"]>(async () => true),
    onNavigate: vi.fn<NonNullable<DesktopBridge["onNavigate"]>>(() => () => undefined),
  } satisfies DesktopBridge;

  return { bridge, emit, getCurrent: () => current };
}

describe("Desktop settings sections & dialog", () => {
  test("preserves web sections when desktop bridge is absent and exposes settingsDesktop only when active", () => {
    expect(SETTINGS_SECTIONS.some(section => section.labelKey === "settingsDesktop")).toBe(false);
    expect(settingsSections(false).some(section => section.labelKey === "settingsDesktop")).toBe(false);
    expect(getSettingsSections(true).map(section => section.labelKey)).toContain("settingsDesktop");

    const desktopPath = paths.settingsDesktop(workspace.slug);
    expect(settingsViewOf(workspace.slug, desktopPath, false)).toEqual({ section: "general" });
    expect(settingsViewOf(workspace.slug, desktopPath, true)).toEqual({ section: "desktop" });
  });

  test("SettingsDialog shows 桌面客户端 when bridge is provided and hides it when bridge is null", async () => {
    const { bridge } = createMockDesktopBridge();

    const webRender = setup(
      <DesktopBridgeProvider bridge={null}>
        <AuthGuard>
          <WorkspaceGuard slug={workspace.slug}>
            <SettingsDialogProvider>
              <p>board</p>
            </SettingsDialogProvider>
          </WorkspaceGuard>
        </AuthGuard>
      </DesktopBridgeProvider>,
      {
        cachedMe: me,
        navigation: { pathname: paths.settingsDesktop(workspace.slug) },
      },
    );

    const webDialog = await screen.findByRole("dialog", { name: t("settings") });
    const webNav = within(webDialog).getAllByRole("navigation", { name: t("settingsNav") })[0]!;
    fireEvent.click(within(webNav).getByRole("button", { name: t("settingsGroupAdvanced") }));
    expect(within(webNav).queryByRole("link", { name: "桌面客户端" })).toBeNull();
    expect(within(webNav).getByRole("link", { name: t("settingsGeneral") }).getAttribute("aria-current")).toBe("page");
    webRender.unmount();

    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <AuthGuard>
          <WorkspaceGuard slug={workspace.slug}>
            <SettingsDialogProvider>
              <p>board</p>
            </SettingsDialogProvider>
          </WorkspaceGuard>
        </AuthGuard>
      </DesktopBridgeProvider>,
      {
        cachedMe: me,
        navigation: { pathname: paths.settingsDesktop(workspace.slug) },
      },
    );

    const desktopDialog = await screen.findByRole("dialog", { name: t("settings") });
    const desktopNav = within(desktopDialog).getAllByRole("navigation", { name: t("settingsNav") })[0]!;
    const desktopLink = within(desktopNav).getByRole("link", { name: "桌面客户端" });
    expect(desktopLink.getAttribute("href")).toBe(paths.settingsDesktop(workspace.slug));
    expect(desktopLink.getAttribute("aria-current")).toBe("page");
    expect(await within(desktopDialog).findByText("v0.4.0")).toBeTruthy();
  });
});

describe("DesktopSettingsPage", () => {
  test("manages app updates, progress bar, auto-update toggle, and quitAndInstallUpdate", async () => {
    const { bridge, emit, getCurrent } = createMockDesktopBridge();

    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <DesktopSettingsPage />
      </DesktopBridgeProvider>,
    );

    expect(screen.getByRole("status").textContent).toBe(t("loading"));
    expect(await screen.findByText("v0.4.0")).toBeTruthy();
    expect(screen.getByText("darwin/arm64")).toBeTruthy();
    expect(screen.getByText(t("desktopUpdateLatest"))).toBeTruthy();

    fireEvent.click(screen.getByRole("checkbox", { name: t("desktopAutoUpdateLabel") }));
    await waitFor(() => expect(bridge.updateConfig).toHaveBeenCalledWith({ autoUpdateApp: false }));

    click(t("desktopCheckUpdate"));
    await waitFor(() => expect(bridge.checkForUpdates).toHaveBeenCalledOnce());
    expect(await screen.findByText(t("desktopUpdateAvailable", { latestVersion: "0.5.0" }))).toBeTruthy();

    act(() => {
      emit({
        ...getCurrent(),
        update: {
          ...getCurrent().update,
          status: "downloading",
          latestVersion: "0.5.0",
          downloadPercent: 42,
        },
      });
    });
    expect(screen.getByText(t("desktopUpdateDownloading", { latestVersion: "0.5.0", percent: 42 }))).toBeTruthy();
    expect(screen.getByRole("progressbar", { name: t("desktopUpdateTitle") }).getAttribute("aria-valuenow")).toBe("42");
    expect(screen.getByRole<HTMLButtonElement>("button", { name: t("desktopCheckUpdate") }).disabled).toBe(true);

    act(() => {
      emit({
        ...getCurrent(),
        update: {
          ...getCurrent().update,
          status: "available",
          latestVersion: "0.5.0",
          downloadPercent: null,
        },
      });
    });
    click(t("desktopDownloadUpdate"));
    await waitFor(() => expect(bridge.downloadUpdate).toHaveBeenCalledOnce());
    expect(await screen.findByText(t("desktopUpdateDownloaded", { latestVersion: "0.5.0" }))).toBeTruthy();
    expect(screen.getByText(t("desktopInstallDaemonNote"))).toBeTruthy();

    click(t("desktopInstallUpdate"));
    await waitFor(() => expect(bridge.quitAndInstallUpdate).toHaveBeenCalledOnce());
  });

  test("toggles native OS notifications switch and sends forced test notification", async () => {
    const { bridge } = createMockDesktopBridge();

    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <DesktopSettingsPage />
      </DesktopBridgeProvider>,
    );

    const notificationSwitch = await screen.findByRole<HTMLInputElement>("switch", {
      name: t("desktopNotificationsEnable"),
    });
    expect(notificationSwitch.checked).toBe(true);
    expect(notificationSwitch.getAttribute("aria-checked")).toBe("true");

    fireEvent.click(notificationSwitch);
    await waitFor(() => expect(bridge.updateConfig).toHaveBeenCalledWith({ notificationsEnabled: false }));
    expect(notificationSwitch.checked).toBe(false);
    expect(notificationSwitch.getAttribute("aria-checked")).toBe("false");

    click(t("desktopTestNotification"));
    await waitFor(() => {
      expect(bridge.notify).toHaveBeenCalledWith({
        title: t("desktopTestNotificationTitle"),
        body: t("desktopTestNotificationBody"),
        force: true,
      });
    });
    expect(await screen.findByText(t("desktopTestNotificationSent"))).toBeTruthy();

    bridge.notify.mockResolvedValueOnce(false);
    click(t("desktopTestNotification"));
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      t("desktopTestNotificationUnsupported"),
    );
  });

  test("picks directory, updates daemon settings, restarts daemon, displays logs, and updates serverUrl", async () => {
    const { bridge } = createMockDesktopBridge();

    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <DesktopSettingsPage />
      </DesktopBridgeProvider>,
    );

    expect(await screen.findByText(t("desktopDaemonRunningPid", { pid: 4321 }))).toBeTruthy();
    expect(screen.getByText(/\[daemon\] connected to workspace one/u)).toBeTruthy();

    click(t("desktopPickDirectory"));
    await waitFor(() => expect(bridge.pickDirectory).toHaveBeenCalledOnce());
    await waitFor(() => {
      expect(screen.getByLabelText<HTMLInputElement>(t("desktopBrowseRoot")).value).toBe("/Users/alice/projects");
    });

    click(t("desktopOpenDirectory"));
    expect(bridge.openPath).toHaveBeenCalledWith("/Users/alice/projects");

    fill(t("desktopMachineName"), "Alice-Studio");
    fill(t("desktopMaxConcurrency"), "20");
    click(t("desktopSaveDaemon"));
    expectFieldError(t("desktopMaxConcurrency"), t("desktopMaxConcurrencyInvalid"));

    fill(t("desktopMaxConcurrency"), "8");
    click(t("desktopSaveDaemon"));
    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenCalledWith({
        machineName: "Alice-Studio",
        maxConcurrency: 8,
        browseRoot: "/Users/alice/projects",
      });
    });
    expect(await screen.findByText(t("saved"))).toBeTruthy();

    click(t("desktopRestartDaemon"));
    await waitFor(() => expect(bridge.restartDaemon).toHaveBeenCalledOnce());
    expect(await screen.findByText(t("desktopDaemonRunningPid", { pid: 9876 }))).toBeTruthy();

    fireEvent.click(screen.getByRole("checkbox", { name: t("desktopLaunchAtLogin") }));
    await waitFor(() => expect(bridge.updateConfig).toHaveBeenCalledWith({ launchAtLogin: true }));

    fireEvent.click(screen.getByRole("checkbox", { name: t("desktopDaemonEnable") }));
    await waitFor(() => expect(bridge.updateConfig).toHaveBeenCalledWith({ daemonEnabled: false }));
    expect(await screen.findByText(t("desktopDaemonStopped"))).toBeTruthy();

    fill(t("desktopServerUrl"), "ftp://invalid.example.com");
    click(t("save"));
    expectFieldError(t("desktopServerUrl"), t("desktopServerUrlInvalid"));

    fill(t("desktopServerUrl"), "https://baton.example.com");
    click(t("save"));
    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenCalledWith({ serverUrl: "https://baton.example.com" });
    });
  });

  test("renders dev_mode, update error callout, daemon error callout, and empty logs state", async () => {
    const { bridge, emit, getCurrent } = createMockDesktopBridge(initialDesktopState({
      update: {
        status: "dev_mode",
        currentVersion: "0.4.0-dev",
        latestVersion: null,
        downloadPercent: null,
        checkedAt: null,
        error: null,
      },
      daemon: {
        enabled: true,
        status: "error",
        pid: null,
        machineName: "Alice-MacBook",
        browseRoot: "/Users/alice/workspace",
        maxConcurrency: 4,
        workspaceId: null,
        binaryPath: null,
        error: "Failed to spawn baton binary",
        logs: [],
      },
    }));

    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <DesktopSettingsPage />
      </DesktopBridgeProvider>,
    );

    expect(await screen.findByText(t("desktopUpdateDevMode"))).toBeTruthy();
    expect(screen.getByText(t("desktopDaemonError"))).toBeTruthy();
    expect(screen.getByText("Failed to spawn baton binary")).toBeTruthy();
    expect(screen.getByText(t("desktopLogsEmpty"))).toBeTruthy();

    act(() => {
      emit({
        ...getCurrent(),
        update: {
          ...getCurrent().update,
          status: "error",
          error: "Release server unreachable",
        },
      });
    });
    expect(screen.getByText(t("desktopUpdateError"))).toBeTruthy();
    expect(screen.getByText("Release server unreachable")).toBeTruthy();
  });

  test("renders unsigned macOS manual download guidance and button without broken in-place install", async () => {
    const { bridge } = createMockDesktopBridge(initialDesktopState({
      update: {
        status: "available",
        currentVersion: "0.4.0",
        latestVersion: "0.4.1",
        downloadPercent: null,
        checkedAt: "2026-11-30T00:00:00Z",
        error: null,
        manualDownloadRequired: true,
        releaseUrl: "https://github.com/pant0m/baton/releases/tag/v0.4.1",
      },
    }));

    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <DesktopSettingsPage />
      </DesktopBridgeProvider>,
    );

    expect(await screen.findByText(t("desktopManualUpdateNotice"))).toBeTruthy();
    expect(screen.getByRole("checkbox", { name: t("desktopAutoCheckLabel") })).toBeTruthy();
    click(t("desktopManualUpdateAction"));
    await waitFor(() => expect(bridge.downloadUpdate).toHaveBeenCalledOnce());
    expect(screen.queryByRole("button", { name: t("desktopInstallUpdate") })).toBeNull();
  });
});

describe("CommandPalette & LoginPage desktop integration", () => {
  test("CommandPalette finds 桌面客户端 when searching 自动更新", async () => {
    const { bridge } = createMockDesktopBridge();
    const onClose = vi.fn();

    const { navigation } = setup(
      <DesktopBridgeProvider bridge={bridge}>
        <AuthGuard>
          <WorkspaceGuard slug={workspace.slug}>
            <CommandPalette onClose={onClose} onCreateIssue={vi.fn()} />
          </WorkspaceGuard>
        </AuthGuard>
      </DesktopBridgeProvider>,
      {
        cachedMe: me,
        api: {
          listStatuses: vi.fn().mockResolvedValue({ statuses: [] }),
          listProjects: vi.fn().mockResolvedValue({ projects: [] }),
          listSkills: vi.fn().mockResolvedValue({ skills: [] }),
          listAgents: vi.fn().mockResolvedValue({ agents: [] }),
          listSquads: vi.fn().mockResolvedValue({ squads: [] }),
          listIssues: vi.fn().mockResolvedValue({ issues: [] }),
        },
      },
    );

    const dialog = await screen.findByRole("dialog", { name: t("commandPaletteLabel") });
    const searchInput = within(dialog).getByRole("combobox", { name: t("quickSearch") });
    fireEvent.change(searchInput, { target: { value: "自动更新" } });

    const desktopOption = await within(dialog).findByRole("option", { name: "桌面客户端" });
    fireEvent.click(desktopOption);
    expect(onClose).toHaveBeenCalledOnce();
    expect(navigation.push).toHaveBeenCalledWith(paths.settingsDesktop(workspace.slug));
  });

  test("LoginPage renders no desktop controls when bridge is null and switches serverUrl when bridge is provided", async () => {
    const webLogin = setup(
      <DesktopBridgeProvider bridge={null}>
        <LoginPage />
      </DesktopBridgeProvider>,
    );
    expect(screen.queryByRole("button", { name: t("desktopSwitchServer") })).toBeNull();
    webLogin.unmount();

    const { bridge } = createMockDesktopBridge();
    setup(
      <DesktopBridgeProvider bridge={bridge}>
        <LoginPage />
      </DesktopBridgeProvider>,
    );

    expect(await screen.findByText(t("desktopServerCurrent", { url: "http://127.0.0.1:8080" }))).toBeTruthy();
    click(t("desktopSwitchServer"));

    const urlInput = screen.getByRole<HTMLInputElement>("textbox", { name: t("desktopServerUrl") });
    expect(urlInput.value).toBe("http://127.0.0.1:8080");

    fireEvent.change(urlInput, { target: { value: "not-a-url" } });
    click(t("save"));
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", t("desktopServerUrlInvalid"));
    expect(bridge.updateConfig).not.toHaveBeenCalled();

    fireEvent.change(urlInput, { target: { value: "https://cloud.baton.dev" } });
    click(t("save"));
    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenCalledWith({ serverUrl: "https://cloud.baton.dev" });
    });
    expect(await screen.findByText(t("desktopServerCurrent", { url: "https://cloud.baton.dev" }))).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: t("desktopServerUrl") })).toBeNull();
  });

  test("the desktop sign-in offers no single sign-on, and says to use a browser when it is the only way in", async () => {
    const { bridge } = createMockDesktopBridge();
    const providers = [{ id: "oidc", name: "Company SSO" }];
    const mixed = setup(
      <DesktopBridgeProvider bridge={bridge}><LoginPage /></DesktopBridgeProvider>,
      { api: { getAuthProviders: vi.fn().mockResolvedValue({ emailCode: true, providers }) } },
    );
    expect(await screen.findByLabelText(t("email"))).toBeTruthy();
    await waitFor(() => expect(mixed.api.getAuthProviders).toHaveBeenCalled());
    expect(screen.queryByRole("link", { name: t("loginWithSso", { name: "Company SSO" }) })).toBeNull();
    expect(screen.queryByText(t("loginOrEmail"))).toBeNull();
    mixed.unmount();

    setup(
      <DesktopBridgeProvider bridge={bridge}><LoginPage /></DesktopBridgeProvider>,
      { api: { getAuthProviders: vi.fn().mockResolvedValue({ emailCode: false, providers }) } },
    );
    expect(await screen.findByText(t("loginDesktopSsoOnly"))).toBeTruthy();
    expect(screen.queryByLabelText(t("email"))).toBeNull();
    expect(screen.queryByRole("link", { name: t("loginWithSso", { name: "Company SSO" }) })).toBeNull();
    expect(screen.getByText(t("desktopServerCurrent", { url: "http://127.0.0.1:8080" }))).toBeTruthy();
  });
});
