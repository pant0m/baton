import { existsSync, readFileSync } from "node:fs";
import { homedir, hostname as osHostname } from "node:os";
import { normalizeServerUrl } from "./bridge-server.ts";
import type { DesktopConfig } from "./types.ts";

// Applies to each agent CLI on this machine, so it matches the default agent limit.
export const DEFAULT_MAX_CONCURRENCY = 6;
export const MAX_CONCURRENCY = 16;

export function clampConcurrency(value: number): number {
  if (!Number.isFinite(value)) return DEFAULT_MAX_CONCURRENCY;
  return Math.max(1, Math.min(MAX_CONCURRENCY, Math.round(value)));
}

const DEFAULT_SERVER_URL = "http://127.0.0.1:8080";

export interface DesktopPreferences extends DesktopConfig {
  notificationsEnabled: boolean;
}

export interface PersistedDesktopConfig extends DesktopPreferences {
  workspaceIdsByServer?: Record<string, string>;
}

export function defaultDesktopConfig(): PersistedDesktopConfig {
  let initialServer = DEFAULT_SERVER_URL;
  if (process.env.BATON_SERVER_URL) {
    try {
      initialServer = normalizeServerUrl(process.env.BATON_SERVER_URL);
    } catch {
      initialServer = DEFAULT_SERVER_URL;
    }
  }
  return {
    serverUrl: initialServer,
    daemonEnabled: true,
    machineName: osHostname() || "desktop",
    browseRoot: homedir(),
    maxConcurrency: DEFAULT_MAX_CONCURRENCY,
    autoUpdateApp: true,
    launchAtLogin: false,
    notificationsEnabled: true,
    workspaceIdsByServer: {},
  };
}

export function loadPersistedConfig(configFile: string): PersistedDesktopConfig {
  const defaults = defaultDesktopConfig();
  if (!existsSync(configFile)) return defaults;

  try {
    const parsed: unknown = JSON.parse(readFileSync(configFile, "utf8"));
    if (typeof parsed !== "object" || parsed === null) return defaults;

    const rawServerUrl = Reflect.get(parsed, "serverUrl");
    const rawDaemonEnabled = Reflect.get(parsed, "daemonEnabled");
    const rawMachineName = Reflect.get(parsed, "machineName");
    const rawBrowseRoot = Reflect.get(parsed, "browseRoot");
    const rawMaxConcurrency = Reflect.get(parsed, "maxConcurrency");
    const rawAutoUpdateApp = Reflect.get(parsed, "autoUpdateApp");
    const rawLaunchAtLogin = Reflect.get(parsed, "launchAtLogin");
    const rawNotificationsEnabled = Reflect.get(parsed, "notificationsEnabled");
    const rawWorkspaces = Reflect.get(parsed, "workspaceIdsByServer");

    let serverUrl = defaults.serverUrl;
    if (typeof rawServerUrl === "string" && rawServerUrl.trim()) {
      try {
        serverUrl = normalizeServerUrl(rawServerUrl);
      } catch {
        serverUrl = defaults.serverUrl;
      }
    }

    const workspaceIdsByServer: Record<string, string> = {};
    if (typeof rawWorkspaces === "object" && rawWorkspaces !== null) {
      for (const [k, v] of Object.entries(rawWorkspaces)) {
        if (typeof v === "string" && v.trim()) {
          workspaceIdsByServer[k] = v.trim();
        }
      }
    }

    return {
      serverUrl,
      daemonEnabled: typeof rawDaemonEnabled === "boolean" ? rawDaemonEnabled : defaults.daemonEnabled,
      machineName:
        typeof rawMachineName === "string" && rawMachineName.trim()
          ? rawMachineName.trim()
          : defaults.machineName,
      browseRoot:
        typeof rawBrowseRoot === "string" && rawBrowseRoot.trim()
          ? rawBrowseRoot.trim()
          : defaults.browseRoot,
      maxConcurrency:
        typeof rawMaxConcurrency === "number" && Number.isFinite(rawMaxConcurrency)
          ? clampConcurrency(rawMaxConcurrency)
          : defaults.maxConcurrency,
      autoUpdateApp: typeof rawAutoUpdateApp === "boolean" ? rawAutoUpdateApp : defaults.autoUpdateApp,
      launchAtLogin: typeof rawLaunchAtLogin === "boolean" ? rawLaunchAtLogin : defaults.launchAtLogin,
      notificationsEnabled:
        typeof rawNotificationsEnabled === "boolean"
          ? rawNotificationsEnabled
          : defaults.notificationsEnabled,
      workspaceIdsByServer,
    };
  } catch {
    return defaults;
  }
}
