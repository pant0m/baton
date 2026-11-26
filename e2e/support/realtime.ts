import { createConnection } from "node:net";
import { expect, type Page } from "@playwright/test";

export async function observeRealtime(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  const outcomes: { origin: string; status: number }[] = [];
  const origins = new Map<string, string>();
  cdp.on("Network.webSocketCreated", ({ requestId, url }) => {
    const endpoint = new URL(url);
    if (endpoint.pathname === "/api/realtime") {
      origins.set(requestId, endpoint.host);
    }
  });
  cdp.on("Network.webSocketHandshakeResponseReceived", ({ requestId, response }) => {
    const origin = origins.get(requestId);
    if (origin) outcomes.push({ origin, status: response.status });
  });
  await cdp.send("Network.enable");
  return {
    async connected() {
      await expect.poll(() => outcomes, { timeout: 10_000 }).toContainEqual({ origin: new URL(page.url()).host, status: 101 });
    },
    async blockUpgrades(block: boolean) {
      await cdp.send("Network.setBlockedURLs", { urls: block ? ["ws://*/api/realtime*"] : [] });
    },
  };
}

export function controlServer(command: "stop" | "start") {
  const path = process.env.BATON_E2E_CONTROL;
  if (!path) throw new Error("The end-to-end server control socket is unavailable");
  return new Promise<void>((resolve, reject) => {
    const socket = createConnection(path, () => socket.end(command));
    let response = "";
    socket.setEncoding("utf8").on("data", chunk => { response += chunk; });
    socket.on("error", reject);
    socket.on("end", () => response === "ok" ? resolve() : reject(new Error(`Could not ${command} the end-to-end server`)));
  });
}
