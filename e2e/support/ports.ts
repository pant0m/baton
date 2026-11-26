export const host = "127.0.0.1";

export function port(variable: string, fallback: number): number {
  const value = process.env[variable] ?? String(fallback);
  const parsed = Number(value);
  if (!/^\d+$/.test(value) || parsed < 1 || parsed > 65535) {
    throw new Error(`${variable} must be a TCP port between 1 and 65535`);
  }
  return parsed;
}

export const serverPort = port("BATON_E2E_SERVER_PORT", 18080);
export const webPort = port("BATON_E2E_WEB_PORT", 13000);
export const serverUrl = `http://${host}:${serverPort}`;
export const webUrl = `http://${host}:${webPort}`;
