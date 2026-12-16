import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import {
  app,
  BrowserWindow,
  clipboard,
  dialog,
  globalShortcut,
  ipcMain,
  Menu,
  nativeImage,
  Notification,
  safeStorage,
  shell,
  Tray,
} from "electron";
import { BridgeServer, normalizeServerUrl } from "./bridge-server.ts";
import { buildContextMenuTemplate } from "./context-menu.ts";
import { DaemonSupervisor, type SecretStore } from "./daemon-supervisor.ts";
import { activeRunsQuitDialog, createQuitGuard, resolveQuitDialogLocale, STOP_RUNS_RESPONSE } from "./quit-guard.ts";
import type {
  DesktopConfigPatch,
  DesktopDaemonStatus,
  DesktopState,
} from "./types.ts";
import { DesktopUpdater } from "./updater.ts";
import {
  clampConcurrency,
  defaultDesktopConfig,
  loadPersistedConfig,
  type PersistedDesktopConfig,
} from "./desktop-config.ts";

interface DesktopPreferencesPatch extends DesktopConfigPatch {
  notificationsEnabled?: boolean;
}

interface DesktopPreferencesState extends DesktopState {
  notificationsEnabled: boolean;
}

interface StoredSecretEntry {
  scheme: "safeStorage" | "plain";
  value: string;
}

const STATE_CHANNEL = "baton-desktop:state";
const NAVIGATE_CHANNEL = "baton:navigate";
const DESKTOP_NAVIGATE_CHANNEL = "desktop:navigate";

function desktopPlatform(): "darwin" | "win32" | "linux" {
  if (process.platform === "darwin" || process.platform === "win32") {
    return process.platform;
  }
  return "linux";
}

function savePrivateJsonFile(filePath: string, data: unknown): void {
  mkdirSync(dirname(filePath), { recursive: true, mode: 0o700 });
  writeFileSync(filePath, `${JSON.stringify(data, null, 2)}\n`, { mode: 0o600 });
  if (process.platform !== "win32") {
    try {
      chmodSync(filePath, 0o600);
    } catch {
      // Ignore permission errors on unsupported filesystems.
    }
  }
}

function createSafeStorageSecretStore(secretsFile: string): SecretStore {
  const readMap = (): Record<string, StoredSecretEntry> => {
    if (!existsSync(secretsFile)) return {};
    try {
      const raw: unknown = JSON.parse(readFileSync(secretsFile, "utf8"));
      if (typeof raw !== "object" || raw === null) return {};
      const out: Record<string, StoredSecretEntry> = {};
      for (const [key, entry] of Object.entries(raw)) {
        if (typeof entry !== "object" || entry === null) continue;
        const scheme = Reflect.get(entry, "scheme");
        const value = Reflect.get(entry, "value");
        if ((scheme === "safeStorage" || scheme === "plain") && typeof value === "string") {
          out[key] = { scheme, value };
        }
      }
      return out;
    } catch {
      return {};
    }
  };

  return {
    getToken(serverUrl) {
      const key = normalizeServerUrl(serverUrl);
      const entry = readMap()[key];
      if (!entry) return null;
      if (entry.scheme === "safeStorage") {
        if (!safeStorage.isEncryptionAvailable()) return null;
        try {
          return safeStorage.decryptString(Buffer.from(entry.value, "base64"));
        } catch {
          return null;
        }
      }
      return entry.value;
    },
    setToken(serverUrl, token) {
      const key = normalizeServerUrl(serverUrl);
      const map = readMap();
      if (safeStorage.isEncryptionAvailable()) {
        const encrypted = safeStorage.encryptString(token).toString("base64");
        map[key] = { scheme: "safeStorage", value: encrypted };
      } else {
        map[key] = { scheme: "plain", value: token };
      }
      savePrivateJsonFile(secretsFile, map);
    },
    deleteToken(serverUrl) {
      const key = normalizeServerUrl(serverUrl);
      const map = readMap();
      if (key in map) {
        delete map[key];
        savePrivateJsonFile(secretsFile, map);
      }
    },
  };
}

function formatDaemonStatusLabel(status: DesktopDaemonStatus, enabled: boolean): string {
  if (!enabled) return "Disabled";
  switch (status) {
    case "running":
      return "Running";
    case "starting":
      return "Starting…";
    case "waiting_auth":
      return "Waiting for Sign-In";
    case "error":
      return "Error";
    case "stopped":
      return "Stopped";
  }
}

const singleInstance = app.requestSingleInstanceLock();
if (!singleInstance) {
  app.quit();
} else {
  let mainWindow: BrowserWindow | null = null;
  let tray: Tray | null = null;
  let bridgeServer: BridgeServer | null = null;
  let supervisor: DaemonSupervisor | null = null;
  let updater: DesktopUpdater | null = null;
  let bridgeOrigin = "";
  let isQuitting = false;
  let config: PersistedDesktopConfig = defaultDesktopConfig();
  let configFilePath = "";
  const activeNotifications = new Set<Notification>();

  const buildDesktopState = (): DesktopPreferencesState => ({
    platform: desktopPlatform(),
    arch: process.arch,
    serverUrl: config.serverUrl,
    autoUpdateApp: config.autoUpdateApp,
    launchAtLogin: config.launchAtLogin,
    notificationsEnabled: config.notificationsEnabled,
    update: updater
      ? updater.getState()
      : {
          status: app.isPackaged ? "idle" : "dev_mode",
          currentVersion: app.getVersion(),
          latestVersion: null,
          downloadPercent: null,
          checkedAt: null,
          error: null,
          manualDownloadRequired: false,
          releaseUrl: null,
        },
    daemon: supervisor
      ? supervisor.getState()
      : {
          enabled: config.daemonEnabled,
          status: "stopped",
          pid: null,
          machineName: config.machineName,
          browseRoot: config.browseRoot,
          maxConcurrency: config.maxConcurrency,
          workspaceId: null,
          binaryPath: null,
          error: null,
          logs: [],
        },
  });

  const refreshTrayMenu = (): void => {
    if (!tray) return;
    const state = buildDesktopState();
    const statusText = formatDaemonStatusLabel(state.daemon.status, state.daemon.enabled);

    const contextMenu = Menu.buildFromTemplate([
      {
        label: "Open Baton",
        click: () => {
          showAndFocusMainWindow();
        },
      },
      {
        label: `Built-in Daemon: ${statusText}`,
        enabled: false,
      },
      { type: "separator" },
      {
        label: "Check for Updates…",
        click: () => {
          showAndFocusMainWindow();
          void updater?.checkForUpdates();
        },
      },
      {
        label: "Settings",
        click: () => {
          showAndFocusMainWindow();
          mainWindow?.webContents.send(NAVIGATE_CHANNEL, ":settings");
        },
      },
      { type: "separator" },
      {
        label: "Quit Baton",
        click: () => {
          isQuitting = true;
          app.quit();
        },
      },
    ]);

    tray.setToolTip(`Baton — Daemon: ${statusText}`);
    tray.setContextMenu(contextMenu);
  };

  const broadcastDesktopState = (): void => {
    const snapshot = buildDesktopState();
    for (const win of BrowserWindow.getAllWindows()) {
      if (!win.isDestroyed()) {
        win.webContents.send(STATE_CHANNEL, snapshot);
      }
    }
    refreshTrayMenu();
  };

  const applyLaunchAtLogin = (openAtLogin: boolean): void => {
    if (!app.isPackaged) return;
    if (process.platform === "darwin" || process.platform === "win32") {
      try {
        app.setLoginItemSettings({ openAtLogin });
      } catch {
        // Ignore login item registration errors in restricted sandboxes.
      }
    }
  };

  const createMainWindow = (): BrowserWindow => {
    const iconPath = join(import.meta.dirname, "..", "resources", "icon.png");
    const win = new BrowserWindow({
      width: 1360,
      height: 860,
      minWidth: 960,
      minHeight: 640,
      title: "Baton",
      icon: existsSync(iconPath) ? iconPath : undefined,
      show: false,
      webPreferences: {
        preload: join(import.meta.dirname, "preload.cjs"),
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
      },
    });

    win.once("ready-to-show", () => {
      win.show();
    });

    win.webContents.setWindowOpenHandler(({ url }) => {
      if (url.startsWith("http://") || url.startsWith("https://")) {
        if (bridgeOrigin && url.startsWith(bridgeOrigin)) {
          return { action: "allow" };
        }
        void shell.openExternal(url);
      }
      return { action: "deny" };
    });

    win.webContents.on("context-menu", (_event, params) => {
      const template = buildContextMenuTemplate(
        params,
        resolveQuitDialogLocale(app.getPreferredSystemLanguages()),
        {
          copyText: (text) => clipboard.writeText(text),
          openExternal: (url) => {
            void shell.openExternal(url);
          },
          resolvePublicUrl: (url) => {
            if (bridgeOrigin && url.startsWith(bridgeOrigin) && config.serverUrl) {
              return config.serverUrl.replace(/\/+$/, "") + url.slice(bridgeOrigin.length);
            }
            return url;
          },
        },
      );
      if (template.length > 0) {
        Menu.buildFromTemplate(template).popup({ window: win });
      }
    });

    win.on("close", (event) => {
      if (!isQuitting && config.daemonEnabled) {
        event.preventDefault();
        win.hide();
      }
    });

    win.on("closed", () => {
      if (mainWindow === win) {
        mainWindow = null;
      }
    });

    if (bridgeOrigin) {
      void win.loadURL(bridgeOrigin);
    }

    return win;
  };

  const showAndFocusMainWindow = (): void => {
    if (!mainWindow || mainWindow.isDestroyed()) {
      mainWindow = createMainWindow();
      return;
    }
    if (mainWindow.isMinimized()) {
      mainWindow.restore();
    }
    if (!mainWindow.isVisible()) {
      mainWindow.show();
    }
    mainWindow.focus();
  };

  const showMainWindow = showAndFocusMainWindow;

  const navigateMainWindow = (route: string): void => {
    if (!mainWindow || mainWindow.isDestroyed()) return;
    if (mainWindow.webContents.isLoadingMainFrame()) {
      mainWindow.webContents.once("did-finish-load", () => {
        if (mainWindow && !mainWindow.isDestroyed()) {
          mainWindow.webContents.send(DESKTOP_NAVIGATE_CHANNEL, route);
        }
      });
      return;
    }
    mainWindow.webContents.send(DESKTOP_NAVIGATE_CHANNEL, route);
  };

  const setupSystemTray = (): void => {
    const resourcesDir = join(import.meta.dirname, "..", "resources");
    const iconCandidate =
      process.platform === "darwin"
        ? join(resourcesDir, "trayTemplate.png")
        : join(resourcesDir, "icon.png");

    let image = existsSync(iconCandidate)
      ? nativeImage.createFromPath(iconCandidate)
      : nativeImage.createEmpty();

    if (!image.isEmpty()) {
      if (process.platform === "darwin") {
        image = image.resize({ width: 18, height: 18 });
        image.setTemplateImage(true);
      } else {
        image = image.resize({ width: 16, height: 16 });
      }
    }

    tray = new Tray(image);
    tray.on("double-click", () => {
      showAndFocusMainWindow();
    });
    refreshTrayMenu();
  };

  const registerIpcHandlers = (): void => {
    ipcMain.handle("baton-desktop:get-state", () => buildDesktopState());

    ipcMain.handle("baton-desktop:update-config", async (_event, patch: DesktopPreferencesPatch) => {
      const nextServerUrl =
        patch.serverUrl !== undefined ? normalizeServerUrl(patch.serverUrl) : config.serverUrl;
      const serverChanged = nextServerUrl !== config.serverUrl;

      config = {
        ...config,
        serverUrl: nextServerUrl,
        daemonEnabled: patch.daemonEnabled ?? config.daemonEnabled,
        machineName:
          patch.machineName !== undefined && patch.machineName.trim()
            ? patch.machineName.trim()
            : config.machineName,
        browseRoot:
          patch.browseRoot !== undefined && patch.browseRoot.trim()
            ? patch.browseRoot.trim()
            : config.browseRoot,
        maxConcurrency:
          patch.maxConcurrency !== undefined
            ? clampConcurrency(patch.maxConcurrency)
            : config.maxConcurrency,
        autoUpdateApp: patch.autoUpdateApp ?? config.autoUpdateApp,
        launchAtLogin: patch.launchAtLogin ?? config.launchAtLogin,
        notificationsEnabled: patch.notificationsEnabled ?? config.notificationsEnabled,
      };

      savePrivateJsonFile(configFilePath, config);

      // Update Bridge and Supervisor serverUrl back-to-back with no await between them:
      // bridgeServer.setServerUrl emits an empty context tagged with the new serverUrl
      // (ignored while supervisor is still on the previous server), then supervisor.updateConfig
      // synchronously switches to the new server with its remembered workspaceId before any I/O.
      if (serverChanged && bridgeServer) {
        bridgeServer.setServerUrl(config.serverUrl);
      }

      const supervisorUpdatePromise = supervisor
        ? supervisor.updateConfig(
            {
              serverUrl: config.serverUrl,
              daemonEnabled: config.daemonEnabled,
              machineName: config.machineName,
              browseRoot: config.browseRoot,
              maxConcurrency: config.maxConcurrency,
            },
            serverChanged ? (config.workspaceIdsByServer?.[config.serverUrl] ?? null) : undefined,
          )
        : null;

      if (serverChanged && bridgeOrigin && mainWindow && !mainWindow.isDestroyed()) {
        // Clear loopback auth cookies so renderer JS (baton_csrf) and initial requests
        // do not carry the previous server's credentials across the switch.
        const { cookies } = mainWindow.webContents.session;
        await Promise.allSettled([
          cookies.remove(bridgeOrigin, "baton_session"),
          cookies.remove(bridgeOrigin, "baton_csrf"),
          cookies.remove(bridgeOrigin, "baton_oauth_state"),
        ]);
      }

      if (patch.autoUpdateApp !== undefined && updater) {
        updater.setAutoUpdate(config.autoUpdateApp);
      }

      if (patch.launchAtLogin !== undefined) {
        applyLaunchAtLogin(config.launchAtLogin);
      }

      if (supervisorUpdatePromise) {
        await supervisorUpdatePromise;
      }

      broadcastDesktopState();
      return buildDesktopState();
    });

    ipcMain.handle("baton-desktop:pick-directory", async () => {
      const dialogOptions: Electron.OpenDialogOptions = {
        defaultPath: config.browseRoot,
        properties: ["openDirectory", "createDirectory"],
      };
      const result = mainWindow
        ? await dialog.showOpenDialog(mainWindow, dialogOptions)
        : await dialog.showOpenDialog(dialogOptions);
      if (result.canceled || result.filePaths.length === 0) {
        return null;
      }
      return result.filePaths[0] ?? null;
    });

    ipcMain.handle("baton-desktop:open-path", async (_event, targetPath: string) => {
      if (typeof targetPath !== "string" || !targetPath.trim()) return;
      const trimmed = targetPath.trim();
      if (trimmed.startsWith("http://") || trimmed.startsWith("https://")) {
        await shell.openExternal(trimmed);
        return;
      }
      await shell.openPath(trimmed);
    });

    ipcMain.handle("baton-desktop:restart-daemon", async () => {
      await supervisor?.restart();
      broadcastDesktopState();
      return buildDesktopState();
    });

    ipcMain.handle("baton-desktop:check-for-updates", async () => {
      await updater?.checkForUpdates();
      broadcastDesktopState();
      return buildDesktopState();
    });

    ipcMain.handle("baton-desktop:download-update", async () => {
      await updater?.downloadUpdate();
      broadcastDesktopState();
      return buildDesktopState();
    });

    ipcMain.handle("baton-desktop:quit-and-install-update", async () => {
      await updater?.quitAndInstall();
    });

    ipcMain.handle("desktop:notify", (_event, rawPayload: unknown) => {
      if (typeof rawPayload !== "object" || rawPayload === null) {
        return false;
      }
      const rawTitle = Reflect.get(rawPayload, "title");
      const rawBody = Reflect.get(rawPayload, "body");
      const rawRoute = Reflect.get(rawPayload, "route");
      const force = Reflect.get(rawPayload, "force") === true;

      if (typeof rawTitle !== "string" || !rawTitle.trim() || typeof rawBody !== "string") {
        return false;
      }
      if (!Notification.isSupported()) {
        return false;
      }
      if (!force && !config.notificationsEnabled) {
        return false;
      }

      const route = typeof rawRoute === "string" && rawRoute.trim() ? rawRoute.trim() : undefined;
      const notification = new Notification({
        title: rawTitle.trim(),
        body: rawBody.trim(),
      });

      if (activeNotifications.size >= 32) {
        const oldest = activeNotifications.values().next().value;
        if (oldest) activeNotifications.delete(oldest);
      }
      activeNotifications.add(notification);

      notification.on("click", () => {
        activeNotifications.delete(notification);
        showMainWindow();
        if (route) {
          navigateMainWindow(route);
        }
      });
      notification.once("close", () => {
        activeNotifications.delete(notification);
      });
      notification.show();
      return true;
    });
  };

  const shutdownAllServices = async (): Promise<void> => {
    updater?.stop();
    await supervisor?.stop();
    await bridgeServer?.stop();
  };

  const quitGuard = createQuitGuard({
    activeRunCount: () => (config.daemonEnabled ? supervisor?.getActiveRunCount() ?? 0 : 0),
    confirmStopRuns: async (activeRuns) => {
      const options = activeRunsQuitDialog(resolveQuitDialogLocale(app.getPreferredSystemLanguages()), activeRuns);
      // A sheet on a hidden or minimized window would go unseen, so a quit from the tray gets a standalone dialog.
      const parent = mainWindow && !mainWindow.isDestroyed() && mainWindow.isVisible() && !mainWindow.isMinimized() ? mainWindow : null;
      const { response } = parent ? await dialog.showMessageBox(parent, options) : await dialog.showMessageBox(options);
      return response === STOP_RUNS_RESPONSE;
    },
    shutdown: shutdownAllServices,
    exit: () => app.exit(0),
    onCancel: () => {
      isQuitting = false;
    },
  });

  app.on("second-instance", () => {
    showAndFocusMainWindow();
  });

  app.on("activate", () => {
    showAndFocusMainWindow();
  });

  app.on("window-all-closed", () => {
    if (process.platform !== "darwin" && !config.daemonEnabled) {
      app.quit();
    }
  });

  app.on("before-quit", (event) => {
    isQuitting = true;
    quitGuard.handleBeforeQuit(event);
  });

  app.on("will-quit", () => {
    globalShortcut.unregisterAll();
  });

  void app.whenReady().then(async () => {
    const userDataDir = app.getPath("userData");
    configFilePath = join(userDataDir, "desktop-config.json");
    const secretsFilePath = join(userDataDir, "desktop-secrets.json");
    config = loadPersistedConfig(configFilePath);

    const secretStore = createSafeStorageSecretStore(secretsFilePath);
    const initialWorkspaceId = config.workspaceIdsByServer?.[config.serverUrl] ?? null;

    supervisor = new DaemonSupervisor({
      stateRootDir: join(userDataDir, "runtime"),
      initialConfig: {
        serverUrl: config.serverUrl,
        daemonEnabled: config.daemonEnabled,
        machineName: config.machineName,
        browseRoot: config.browseRoot,
        maxConcurrency: config.maxConcurrency,
      },
      initialWorkspaceId,
      secretStore,
      isPackaged: app.isPackaged,
      resourcesPath: process.resourcesPath,
      onStateChange: () => {
        broadcastDesktopState();
      },
      onWorkspaceDiscovered: (serverUrl, workspaceId) => {
        const currentMap = config.workspaceIdsByServer ?? {};
        if (currentMap[serverUrl] !== workspaceId) {
          config = {
            ...config,
            workspaceIdsByServer: {
              ...currentMap,
              [serverUrl]: workspaceId,
            },
          };
          savePrivateJsonFile(configFilePath, config);
        }
      },
      onWorkspaceCleared: (serverUrl) => {
        const currentMap = config.workspaceIdsByServer ?? {};
        if (serverUrl in currentMap) {
          const nextMap = { ...currentMap };
          delete nextMap[serverUrl];
          config = {
            ...config,
            workspaceIdsByServer: nextMap,
          };
          savePrivateJsonFile(configFilePath, config);
        }
      },
    });

    bridgeServer = new BridgeServer({
      targetServerUrl: config.serverUrl,
      staticDir: join(import.meta.dirname, "..", "dist"),
      devRendererUrl: process.env.BATON_DESKTOP_DEV_RENDERER_URL || null,
      onAuthContext: (ctx, serverUrl) => {
        void supervisor?.setAuthContext(ctx, serverUrl);
      },
      onAuthInvalidated: (serverUrl) => {
        void supervisor?.invalidateAuth(serverUrl);
      },
    });

    bridgeOrigin = await bridgeServer.start();

    updater = new DesktopUpdater({
      currentVersion: app.getVersion(),
      isPackaged: app.isPackaged,
      autoUpdateApp: config.autoUpdateApp,
      onOpenExternal: async (url) => {
        await shell.openExternal(url);
      },
      onStateChange: () => {
        broadcastDesktopState();
      },
      onBeforeInstall: async () => {
        isQuitting = true;
        quitGuard.allowQuit();
        await shutdownAllServices();
      },
    });

    registerIpcHandlers();
    applyLaunchAtLogin(config.launchAtLogin);
    setupSystemTray();

    try {
      globalShortcut.register("Alt+Space", () => {
        if (mainWindow && !mainWindow.isDestroyed() && mainWindow.isVisible() && mainWindow.isFocused()) {
          mainWindow.hide();
        } else {
          showAndFocusMainWindow();
        }
      });
    } catch {
      // Shortcut may already be bound by another launcher utility.
    }

    mainWindow = createMainWindow();
    updater.start();
    void supervisor.start();
  });
}
