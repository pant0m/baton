import { createRequire } from "node:module";
import type { AppUpdater as ElectronAutoUpdater } from "electron-updater";
import type { DesktopUpdateState } from "./types.ts";

const PERIODIC_CHECK_INTERVAL_MS = 60 * 60 * 1000;
const INITIAL_CHECK_DELAY_MS = 5000;

const requireCjs = createRequire(import.meta.url);

function getElectronAutoUpdater(): ElectronAutoUpdater {
  const mod: { autoUpdater: ElectronAutoUpdater } = requireCjs("electron-updater");
  return mod.autoUpdater;
}

export interface DesktopUpdaterOptions {
  currentVersion: string;
  isPackaged: boolean;
  autoUpdateApp: boolean;
  onStateChange?: (state: DesktopUpdateState) => void;
  onBeforeInstall?: () => Promise<void> | void;
}

export class DesktopUpdater {
  private readonly isPackaged: boolean;
  private readonly currentVersion: string;
  private readonly onStateChange?: (state: DesktopUpdateState) => void;
  private readonly onBeforeInstall?: () => Promise<void> | void;
  private autoUpdateEnabled: boolean;
  private state: DesktopUpdateState;
  private periodicTimer: ReturnType<typeof setInterval> | null = null;
  private startupTimer: ReturnType<typeof setTimeout> | null = null;
  private updater: ElectronAutoUpdater | null = null;

  constructor(options: DesktopUpdaterOptions) {
    this.isPackaged = options.isPackaged;
    this.currentVersion = options.currentVersion;
    this.autoUpdateEnabled = options.autoUpdateApp;
    this.onStateChange = options.onStateChange;
    this.onBeforeInstall = options.onBeforeInstall;
    this.state = {
      status: options.isPackaged ? "idle" : "dev_mode",
      currentVersion: options.currentVersion,
      latestVersion: null,
      downloadPercent: null,
      checkedAt: null,
      error: null,
    };
  }

  getState(): DesktopUpdateState {
    return { ...this.state };
  }

  start(): void {
    if (!this.isPackaged) {
      this.updateState({ status: "dev_mode", error: null });
      return;
    }

    const autoUpdater = getElectronAutoUpdater();
    this.updater = autoUpdater;
    autoUpdater.autoDownload = this.autoUpdateEnabled;
    autoUpdater.autoInstallOnAppQuit = true;

    autoUpdater.on("checking-for-update", () => {
      this.updateState({
        status: "checking",
        checkedAt: new Date().toISOString(),
        error: null,
      });
    });

    autoUpdater.on("update-available", (info) => {
      this.updateState({
        status: this.autoUpdateEnabled ? "downloading" : "available",
        latestVersion: info.version,
        downloadPercent: this.autoUpdateEnabled ? 0 : null,
        checkedAt: new Date().toISOString(),
        error: null,
      });
    });

    autoUpdater.on("update-not-available", (info) => {
      this.updateState({
        status: "not_available",
        latestVersion: info?.version ?? this.currentVersion,
        downloadPercent: null,
        checkedAt: new Date().toISOString(),
        error: null,
      });
    });

    autoUpdater.on("download-progress", (progress) => {
      this.updateState({
        status: "downloading",
        downloadPercent: Math.round(progress.percent * 10) / 10,
        error: null,
      });
    });

    autoUpdater.on("update-downloaded", (info) => {
      this.updateState({
        status: "downloaded",
        latestVersion: info.version,
        downloadPercent: 100,
        error: null,
      });
    });

    autoUpdater.on("error", (err) => {
      this.updateState({
        status: "error",
        downloadPercent: null,
        error: err?.message ?? String(err),
      });
    });

    this.configureSchedule();
  }

  stop(): void {
    if (this.startupTimer) {
      clearTimeout(this.startupTimer);
      this.startupTimer = null;
    }
    if (this.periodicTimer) {
      clearInterval(this.periodicTimer);
      this.periodicTimer = null;
    }
  }

  setAutoUpdate(enabled: boolean): void {
    this.autoUpdateEnabled = enabled;
    if (this.updater) {
      this.updater.autoDownload = enabled;
    }
    if (this.isPackaged) {
      this.configureSchedule();
    }
  }

  async checkForUpdates(): Promise<DesktopUpdateState> {
    if (!this.isPackaged || !this.updater) {
      this.updateState({
        status: "dev_mode",
        checkedAt: new Date().toISOString(),
        error: null,
      });
      return this.getState();
    }

    try {
      await this.updater.checkForUpdates();
    } catch (err) {
      this.updateState({
        status: "error",
        downloadPercent: null,
        error: err instanceof Error ? err.message : String(err),
      });
    }
    return this.getState();
  }

  async downloadUpdate(): Promise<DesktopUpdateState> {
    if (!this.isPackaged || !this.updater) {
      return this.getState();
    }

    try {
      this.updateState({
        status: "downloading",
        downloadPercent: 0,
        error: null,
      });
      await this.updater.downloadUpdate();
    } catch (err) {
      this.updateState({
        status: "error",
        downloadPercent: null,
        error: err instanceof Error ? err.message : String(err),
      });
    }
    return this.getState();
  }

  async quitAndInstall(): Promise<void> {
    if (!this.isPackaged || !this.updater) {
      return;
    }
    await this.onBeforeInstall?.();
    this.updater.quitAndInstall(false, true);
  }

  private configureSchedule(): void {
    this.stop();
    if (!this.autoUpdateEnabled || !this.isPackaged) return;

    this.startupTimer = setTimeout(() => {
      this.startupTimer = null;
      void this.checkForUpdates();
    }, INITIAL_CHECK_DELAY_MS);
    this.startupTimer.unref?.();

    this.periodicTimer = setInterval(() => {
      void this.checkForUpdates();
    }, PERIODIC_CHECK_INTERVAL_MS);
    this.periodicTimer.unref?.();
  }

  private updateState(patch: Partial<DesktopUpdateState>): void {
    this.state = {
      ...this.state,
      ...patch,
    };
    this.onStateChange?.(this.getState());
  }
}
