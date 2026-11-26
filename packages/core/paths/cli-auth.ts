export interface CliAuthParams {
  port: number;
  state: string;
  name: string;
}

const isValidPort = (port: number) => Number.isInteger(port) && port >= 1024 && port <= 65535;
const isValidState = (state: string) => typeof state === "string" && /^[A-Za-z0-9_-]{16,128}$/.test(state);

export function parseCliAuthParams(search: string): CliAuthParams | null {
  const params = new URLSearchParams(search);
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
