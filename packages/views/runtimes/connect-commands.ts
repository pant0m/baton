import type { Runtime } from "@baton/core";

// The CLI's built-in defaults (server/internal/cli/config.go). Matching them means no extra flags are needed.
export const defaultAppUrl = "http://127.0.0.1:3000";
export const defaultServerUrl = "http://127.0.0.1:8080";
export const desktopReleasesUrl = "https://github.com/pant0m/baton/releases/latest";

export type ConnectTarget = "this" | "other";
export type ConnectOS = "unix" | "windows";
export type ConnectStepKind = "install" | "setup" | "setupToken";
export interface ConnectStep { kind: ConnectStepKind; command: string }

const trimSlash = (url: string) => url.replace(/\/+$/u, "");

function isLoopbackHost(url: string): boolean {
  try {
    const { hostname } = new URL(url);
    return hostname === "127.0.0.1" || hostname === "localhost" || hostname === "[::1]" || hostname === "::1";
  } catch {
    return false;
  }
}

function isLoopbackDefaultPort(url: string): boolean {
  try {
    const parsed = new URL(url);
    return parsed.protocol === "http:" && parsed.port === "3000" && isLoopbackHost(url);
  } catch {
    return false;
  }
}

function shellSafeArg(value: string, os: ConnectOS = "unix"): string {
  if (!/[<>\s]/u.test(value)) return value;
  if (os === "windows") return `'${value.replaceAll("'", "''")}'`;
  return `'${value.replaceAll("'", "'\\''")}'`;
}

export function detectConnectOS(desktopPlatform?: string | null): ConnectOS {
  if (desktopPlatform === "win32") return "windows";
  if (desktopPlatform === "darwin" || desktopPlatform === "linux") return "unix";
  if (typeof navigator !== "undefined" && /Windows/iu.test(navigator.userAgent)) {
    return "windows";
  }
  return "unix";
}

/**
 * Resolves the server URL shown in `baton setup` commands.
 * Prefers an explicit absolute API base URL, then the Desktop client's configured server URL
 * (allowing loopback only for "this" machine), then a non-loopback same-origin web URL
 * (e.g. a reverse proxy like `https://114.55.231.136`) instead of falling back to a placeholder.
 */
export function resolveServerUrl({ appUrl, apiBaseUrl, desktopServerUrl, target = "this", fallback }: {
  appUrl: string;
  apiBaseUrl?: string;
  desktopServerUrl?: string | null;
  target?: ConnectTarget;
  fallback: string;
}): string {
  const trimmedApi = apiBaseUrl ? trimSlash(apiBaseUrl.trim()) : "";
  if (/^https?:\/\//iu.test(trimmedApi)) {
    return trimmedApi;
  }
  const trimmedDesktop = desktopServerUrl ? trimSlash(desktopServerUrl.trim()) : "";
  if (/^https?:\/\//iu.test(trimmedDesktop) && (target === "this" || !isLoopbackHost(trimmedDesktop))) {
    return trimmedDesktop;
  }
  const trimmedApp = trimSlash(appUrl.trim());
  if (/^https?:\/\//iu.test(trimmedApp) && !isLoopbackHost(trimmedApp)) {
    return trimmedApp;
  }
  return fallback;
}

/**
 * Resolves the web app URL passed to `--app-url` in `baton setup`.
 * In the Desktop client, the renderer runs on an ephemeral loopback proxy (`http://127.0.0.1:<port>`),
 * so when connected to a non-loopback server we use that real server URL instead of the temporary proxy.
 */
export function resolveAppUrl({ windowOrigin, desktopServerUrl }: {
  windowOrigin: string;
  desktopServerUrl?: string | null;
}): string {
  const trimmedOrigin = trimSlash(windowOrigin.trim());
  const trimmedDesktop = desktopServerUrl ? trimSlash(desktopServerUrl.trim()) : "";
  if (/^https?:\/\//iu.test(trimmedDesktop) && !isLoopbackHost(trimmedDesktop) && isLoopbackHost(trimmedOrigin)) {
    return trimmedDesktop;
  }
  return trimmedOrigin;
}

/**
 * Commands that connect a machine's execution daemon to this workspace.
 *
 * On this machine, `baton setup` configures non-default URLs, opens browser login, selects the
 * workspace, and starts the daemon in the background. When accessed from a non-loopback origin,
 * step 1 also installs the CLI from `/api/cli/install.sh`. Another machine installs the CLI from
 * `/api/cli/install.sh` (using `appUrl` directly when non-loopback, or `serverUrl` when the
 * browser opened a loopback origin) and runs `baton setup --token`.
 */
export function connectCommands({ target, appUrl, slug, serverUrl, os = "unix" }: {
  target: ConnectTarget;
  appUrl: string;
  slug: string;
  serverUrl: string;
  os?: ConnectOS;
}): ConnectStep[] {
  const trimmedApp = trimSlash(appUrl);
  const trimmedServer = trimSlash(serverUrl);
  const installOrigin = isLoopbackHost(trimmedApp) ? trimmedServer : trimmedApp;
  const installCommand = os === "windows"
    ? `irm ${shellSafeArg(`${installOrigin}/api/cli/install.ps1`, "windows")} | iex`
    : `curl -fsSL ${shellSafeArg(`${installOrigin}/api/cli/install.sh`, "unix")} | sh`;
  if (target === "other") {
    return [
      { kind: "install", command: installCommand },
      { kind: "setupToken", command: `baton setup --server-url ${shellSafeArg(trimmedServer, os)} --token --workspace ${slug} --all-workspaces` },
    ];
  }
  const flags: string[] = [];
  if (trimmedApp !== defaultAppUrl) {
    flags.push(`--app-url ${shellSafeArg(trimmedApp, os)}`);
  }
  if (!isLoopbackDefaultPort(trimmedApp)) {
    flags.push(`--server-url ${shellSafeArg(trimmedServer, os)}`);
  }
  flags.push(`--workspace ${slug}`, "--all-workspaces");
  const setupStep: ConnectStep = { kind: "setup", command: `baton setup ${flags.join(" ")}` };
  if (!isLoopbackHost(trimmedApp)) {
    return [
      { kind: "install", command: installCommand },
      setupStep,
    ];
  }
  return [setupStep];
}

export function onlineRuntimeIds(runtimes: readonly Runtime[]): ReadonlySet<string> {
  return new Set(runtimes.filter(runtime => runtime.online).map(runtime => runtime.id));
}

/** The first runtime that is online now but was not online when the connect dialog opened. */
export function newOnlineRuntime(runtimes: readonly Runtime[], knownOnline: ReadonlySet<string>): Runtime | undefined {
  return runtimes.find(runtime => runtime.online && !knownOnline.has(runtime.id));
}
