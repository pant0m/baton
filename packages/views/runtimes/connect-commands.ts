import type { Runtime } from "@baton/core";

// The CLI's built-in defaults (server/internal/cli/config.go). Matching them means no config step is needed.
export const defaultAppUrl = "http://127.0.0.1:3000";
export const defaultServerUrl = "http://127.0.0.1:8080";

export type ConnectTarget = "this" | "other";
export type ConnectStepKind = "appUrl" | "serverUrl" | "login" | "loginToken" | "workspace" | "daemon";
export interface ConnectStep { kind: ConnectStepKind; command: string }

const trimSlash = (url: string) => url.replace(/\/+$/u, "");

function isLoopbackDefaultPort(url: string): boolean {
  try {
    const parsed = new URL(url);
    return parsed.protocol === "http:" &&
      parsed.port === "3000" &&
      (parsed.hostname === "127.0.0.1" || parsed.hostname === "localhost" || parsed.hostname === "[::1]" || parsed.hostname === "::1");
  } catch {
    return false;
  }
}

function shellSafeArg(value: string): string {
  return /[<>]/u.test(value) ? `'${value.replaceAll("'", "'\\''")}'` : value;
}

/**
 * Commands that connect a machine's execution daemon to this workspace.
 *
 * The browser only knows the web address; the API address is proxied behind it, so a needed
 * server_url step carries `serverUrl` (a placeholder unless the caller knows the real one).
 * Another machine cannot use browser login or loopback addresses, so it always sets server_url
 * and signs in with an API token.
 */
export function connectCommands({ target, appUrl, slug, serverUrl }: {
  target: ConnectTarget;
  appUrl: string;
  slug: string;
  serverUrl: string;
}): ConnectStep[] {
  const steps: ConnectStep[] = [];
  const trimmedApp = trimSlash(appUrl);
  const customApp = trimmedApp !== defaultAppUrl;
  if (target === "this" && customApp) {
    steps.push({ kind: "appUrl", command: `baton config set app_url ${trimmedApp}` });
  }
  if (target === "other" || !isLoopbackDefaultPort(trimmedApp)) {
    steps.push({ kind: "serverUrl", command: `baton config set server_url ${shellSafeArg(trimSlash(serverUrl))}` });
  }
  steps.push(target === "this"
    ? { kind: "login", command: "baton login" }
    : { kind: "loginToken", command: "baton login --token" });
  steps.push({ kind: "workspace", command: `baton workspace use ${slug}` });
  steps.push({ kind: "daemon", command: "baton daemon start" });
  return steps;
}

export function onlineRuntimeIds(runtimes: readonly Runtime[]): ReadonlySet<string> {
  return new Set(runtimes.filter(runtime => runtime.online).map(runtime => runtime.id));
}

/** The first runtime that is online now but was not online when the connect dialog opened. */
export function newOnlineRuntime(runtimes: readonly Runtime[], knownOnline: ReadonlySet<string>): Runtime | undefined {
  return runtimes.find(runtime => runtime.online && !knownOnline.has(runtime.id));
}
