import type { Runtime } from "@baton/core";

// The CLI's built-in defaults (server/internal/cli/config.go). Matching them means no extra flags are needed.
export const defaultAppUrl = "http://127.0.0.1:3000";
export const defaultServerUrl = "http://127.0.0.1:8080";

export type ConnectTarget = "this" | "other";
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

function shellSafeArg(value: string): string {
  return /[<>\s]/u.test(value) ? `'${value.replaceAll("'", "'\\''")}'` : value;
}

/**
 * Commands that connect a machine's execution daemon to this workspace.
 *
 * On this machine, `baton setup` configures non-default URLs, opens browser login, selects the
 * workspace, and starts the daemon in the background. Another machine installs the CLI from
 * `/api/cli/install.sh` (using `appUrl` directly when non-loopback, or `serverUrl` when the
 * browser opened a loopback origin) and runs `baton setup --token`.
 */
export function connectCommands({ target, appUrl, slug, serverUrl }: {
  target: ConnectTarget;
  appUrl: string;
  slug: string;
  serverUrl: string;
}): ConnectStep[] {
  const trimmedApp = trimSlash(appUrl);
  const trimmedServer = trimSlash(serverUrl);
  if (target === "other") {
    const installOrigin = isLoopbackHost(trimmedApp) ? trimmedServer : trimmedApp;
    return [
      { kind: "install", command: `curl -fsSL ${shellSafeArg(`${installOrigin}/api/cli/install.sh`)} | sh` },
      { kind: "setupToken", command: `baton setup --server-url ${shellSafeArg(trimmedServer)} --token --workspace ${slug}` },
    ];
  }
  const flags: string[] = [];
  if (trimmedApp !== defaultAppUrl) {
    flags.push(`--app-url ${shellSafeArg(trimmedApp)}`);
  }
  if (!isLoopbackDefaultPort(trimmedApp)) {
    flags.push(`--server-url ${shellSafeArg(trimmedServer)}`);
  }
  flags.push(`--workspace ${slug}`);
  return [{ kind: "setup", command: `baton setup ${flags.join(" ")}` }];
}

export function onlineRuntimeIds(runtimes: readonly Runtime[]): ReadonlySet<string> {
  return new Set(runtimes.filter(runtime => runtime.online).map(runtime => runtime.id));
}

/** The first runtime that is online now but was not online when the connect dialog opened. */
export function newOnlineRuntime(runtimes: readonly Runtime[], knownOnline: ReadonlySet<string>): Runtime | undefined {
  return runtimes.find(runtime => runtime.online && !knownOnline.has(runtime.id));
}
