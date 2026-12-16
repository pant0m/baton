export interface CliAuthParams {
  port: number;
  state: string;
  name: string;
}

const isValidPort = (port: number) => Number.isInteger(port) && port >= 1024 && port <= 65535;
const isValidState = (state: string) => typeof state === "string" && /^[A-Za-z0-9_-]{16,128}$/.test(state);
const CLI_REMOTE_CODE_PATTERN = /^[ABCDEFGHJKLMNPQRSTUVWXYZ23456789]{16}$/;

export function normalizeCliRemoteCode(raw: string): string | null {
  const cleaned = raw.trim().replace(/[-\s]+/g, "").toUpperCase();
  if (!CLI_REMOTE_CODE_PATTERN.test(cleaned)) {
    return null;
  }
  return `${cleaned.slice(0, 4)}-${cleaned.slice(4, 8)}-${cleaned.slice(8, 12)}-${cleaned.slice(12, 16)}`;
}

export function parseCliRemoteCode(search: string): string | null {
  const params = new URLSearchParams(search);
  if (params.has("port") || params.has("state")) {
    return null;
  }
  const remote = params.get("remote");
  if (!remote) {
    return null;
  }
  return normalizeCliRemoteCode(remote);
}

export function parseCliAuthParams(search: string): CliAuthParams | null {
  const params = new URLSearchParams(search);
  if (params.has("remote")) {
    return null;
  }
  const portValue = params.get("port");
  const state = params.get("state");
  if (portValue === null || !/^\d+$/.test(portValue) || state === null) {
    return null;
  }
  const port = Number(portValue);
  if (!isValidPort(port) || !isValidState(state)) {
    return null;
  }
  return { port, state, name: (params.get("name") || "CLI").slice(0, 60) };
}

export function cliAuthCallbackUrl(
  port: number,
  state: string,
  token: string,
  expiresAt: string | null,
): string {
  if (!isValidPort(port)) {
    throw new RangeError("CLI callback port must be an integer from 1024 to 65535");
  }
  if (!isValidState(state)) {
    throw new RangeError("Invalid CLI callback state");
  }
  const params = new URLSearchParams({ state, token, expires_at: expiresAt ?? "null" });
  return `http://127.0.0.1:${port}/callback?${params.toString()}`;
}
