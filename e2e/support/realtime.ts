import { expect, type Page } from "@playwright/test";

export async function observeRealtime(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  const outcomes: { endpointHost: string; status: number }[] = [];
  const endpointHosts = new Map<string, string>();
  cdp.on("Network.webSocketCreated", ({ requestId, url }) => {
    const endpoint = new URL(url);
    // Onboarding opens a personal socket before the workspace connection.
    if (endpoint.pathname === "/api/realtime" && endpoint.searchParams.has("workspace_id")) {
      endpointHosts.set(requestId, endpoint.host);
    }
  });
  cdp.on("Network.webSocketHandshakeResponseReceived", ({ requestId, response }) => {
    const endpointHost = endpointHosts.get(requestId);
    if (endpointHost) outcomes.push({ endpointHost, status: response.status });
  });
  await cdp.send("Network.enable");
  return {
    async connected() {
      await expect.poll(() => outcomes, { timeout: 10_000 }).toContainEqual({ endpointHost: new URL(page.url()).host, status: 101 });
    },
    upgrades() {
      return outcomes.filter(outcome => outcome.status === 101).length;
    },
  };
}
