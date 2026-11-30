import { spawnSync } from "node:child_process";
import { createRequire } from "node:module";
import { dirname, parse } from "node:path";
import type { AppUpdater as ElectronAutoUpdater } from "electron-updater";
import type { DesktopUpdateState } from "./types.ts";

const PERIODIC_CHECK_INTERVAL_MS = 60 * 60 * 1000;
const INITIAL_CHECK_DELAY_MS = 5000;
const RELEASES_BASE_URL = "https://github.com/pant0m/baton/releases";
const CODESIGN_TIMEOUT_MS = 3000;

const requireCjs = createRequire(import.meta.url);

function getElectronAutoUpdater(): ElectronAutoUpdater {
  const mod: { autoUpdater: ElectronAutoUpdater } = requireCjs("electron-updater");
  return mod.autoUpdater;
}

export function releaseUrlForVersion(version: string | null | undefined): string {
  const cleaned = (version ?? "").trim().replace(/^[vV]+/u, "");
  if (cleaned && /^[0-9A-Za-z._-]+$/u.test(cleaned)) {
    return `${RELEASES_BASE_URL}/tag/v${cleaned}`;
  }
  return `${RELEASES_BASE_URL}/latest`;
}

export function isCodeSignatureValidationError(message: string): boolean {
  return /code signature|did not pass validation|ShipIt|errSecCS|代码未能满足指定的代码要求/iu.test(message);
}

export function resolveMacAppBundlePath(execPath: string): string | null {
  if (!execPath) return null;
  let current = execPath;
  const root = parse(current).root;
  while (current && current !== root) {
    if (current.toLowerCase().endsWith(".app")) {
      return current;
    }
    const parent = dirname(current);
    if (parent === current) break;
    current = parent;
  }
  return null;
}

export function isMacAppCodeSignedForAutoUpdate(
  execPath: string = process.execPath,
  platform: NodeJS.Platform = process.platform,
): boolean {
  if (platform !== "darwin") return true;
  const bundlePath = resolveMacAppBundlePath(execPath);
  if (!bundlePath) return false;
  try {
    const result = spawnSync("codesign", ["-dvv", bundlePath], {
      encoding: "utf8",
      timeout: CODESIGN_TIMEOUT_MS,
    });
    if (result.status !== 0) return false;
    const output = `${result.stdout ?? ""}\n${result.stderr ?? ""}`;
    if (/^Signature=adhoc$/mu.test(output)) return false;
    return /^Authority=Developer ID Application:/mu.test(output);
  } catch {
    return false;
  }
}

export interface DesktopUpdaterOptions {
  currentVersion: string;
  isPackaged: boolean;
  autoUpdateApp: boolean;
  platform?: NodeJS.Platform;
  manualDownloadRequired?: boolean;
  autoUpdaterFactory?: () => ElectronAutoUpdater;
  onOpenExternal?: (url: string) => Promise<void> | void;
  onStateChange?: (state: DesktopUpdateState) => void;
  onBeforeInstall?: () => Promise<void> | void;
}

export class DesktopUpdater {
  private readonly isPackaged: boolean;
  private readonly currentVersion: string;
  private readonly platform: NodeJS.Platform;
  private readonly autoUpdaterFactory: () => ElectronAutoUpdater;
  private readonly onOpenExternal?: (url: string) => Promise<void> | void;
  private readonly onStateChange?: (state: DesktopUpdateState) => void;
  private readonly onBeforeInstall?: () => Promise<void> | void;
  private manualDownloadRequired: boolean;
  private autoUpdateEnabled: boolean;
  private state: DesktopUpdateState;
  private periodicTimer: ReturnType<typeof setInterval> | null = null;
  private startupTimer: ReturnType<typeof setTimeout> | null = null;
  private updater: ElectronAutoUpdater | null = null;

  constructor(options: DesktopUpdaterOptions) {
    this.isPackaged = options.isPackaged;
    this.currentVersion = options.currentVersion;
    this.platform = options.platform ?? process.platform;
    this.autoUpdaterFactory = options.autoUpdaterFactory ?? getElectronAutoUpdater;
    this.onOpenExternal = options.onOpenExternal;
    this.manualDownloadRequired = options.manualDownloadRequired
      ?? (options.isPackaged && this.platform === "darwin" ? !isMacAppCodeSignedForAutoUpdate(process.execPath, this.platform) : false);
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
      manualDownloadRequired: this.manualDownloadRequired,
      releaseUrl: this.manualDownloadRequired ? releaseUrlForVersion(null) : null,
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

    const autoUpdater = this.autoUpdaterFactory();
    this.updater = autoUpdater;
    autoUpdater.autoDownload = this.autoUpdateEnabled && !this.manualDownloadRequired;
    autoUpdater.autoInstallOnAppQuit = !this.manualDownloadRequired;

    autoUpdater.on("checking-for-update", () => {
      this.updateState({
        status: "checking",
        checkedAt: new Date().toISOString(),
        error: null,
      });
    });

    autoUpdater.on("update-available", (info) => {
      const shouldAutoDownload = this.autoUpdateEnabled && !this.manualDownloadRequired;
      this.updateState({
        status: shouldAutoDownload ? "downloading" : "available",
        latestVersion: info.version,
        downloadPercent: shouldAutoDownload ? 0 : null,
        checkedAt: new Date().toISOString(),
        error: null,
        manualDownloadRequired: this.manualDownloadRequired,
        releaseUrl: releaseUrlForVersion(info.version),
      });
    });

    autoUpdater.on("update-not-available", (info) => {
      this.updateState({
        status: "not_available",
        latestVersion: info?.version ?? this.currentVersion,
        downloadPercent: null,
        checkedAt: new Date().toISOString(),
        error: null,
        manualDownloadRequired: this.manualDownloadRequired,
        releaseUrl: null,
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
        manualDownloadRequired: false,
        releaseUrl: releaseUrlForVersion(info.version),
      });
    });

    autoUpdater.on("error", (err) => {
      this.handleUpdaterError(err);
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
      this.updater.autoDownload = enabled && !this.manualDownloadRequired;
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
      this.handleUpdaterError(err);
    }
    return this.getState();
  }

  async downloadUpdate(): Promise<DesktopUpdateState> {
    if (!this.isPackaged || !this.updater) {
      return this.getState();
    }

    if (this.manualDownloadRequired) {
      const url = this.state.releaseUrl ?? releaseUrlForVersion(this.state.latestVersion);
      this.updateState({
        manualDownloadRequired: true,
        releaseUrl: url,
        error: null,
      });
      await this.onOpenExternal?.(url);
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
      this.handleUpdaterError(err);
    }
    return this.getState();
  }

  async quitAndInstall(): Promise<void> {
    if (!this.isPackaged || !this.updater || this.manualDownloadRequired) {
      return;
    }
    await this.onBeforeInstall?.();
    this.updater.quitAndInstall(false, true);
  }

  private handleUpdaterError(err: unknown): void {
    const message = err instanceof Error ? err.message : String(err);
    if (this.platform === "darwin" && isCodeSignatureValidationError(message)) {
      this.manualDownloadRequired = true;
      if (this.updater) {
        this.updater.autoDownload = false;
        this.updater.autoInstallOnAppQuit = false;
      }
      const url = releaseUrlForVersion(this.state.latestVersion);
      if (this.state.latestVersion) {
        this.updateState({
          status: "available",
          downloadPercent: null,
          error: null,
          manualDownloadRequired: true,
          releaseUrl: url,
        });
        return;
      }
      this.updateState({
        status: "error",
        downloadPercent: null,
        error: message,
        manualDownloadRequired: true,
        releaseUrl: url,
      });
      return;
    }
    this.updateState({
      status: "error",
      downloadPercent: null,
      error: message,
    });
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
