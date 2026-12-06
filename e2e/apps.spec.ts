import { createHash, randomUUID } from "node:crypto";
import { createServer } from "node:http";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

// A stand-in OAuth provider: it approves every consent unless `deny` is set.
async function startProvider(access: string, refresh: string) {
  const grants = new Map<string, string>();
  const state = { deny: false };
  const server = createServer(async (req, res) => {
    const route = new URL(req.url ?? "/", "http://localhost");
    if (route.pathname === "/authorize" && route.searchParams.get("code_challenge_method") === "S256") {
      const callback = new URL(route.searchParams.get("redirect_uri")!);
      callback.searchParams.set("state", route.searchParams.get("state")!);
      if (state.deny) {
        callback.searchParams.set("error", "access_denied");
      } else {
        const code = randomUUID();
        grants.set(code, route.searchParams.get("code_challenge") ?? "");
        callback.searchParams.set("code", code);
      }
      res.writeHead(302, { location: callback.href }).end();
      return;
    }
    if (route.pathname === "/token" && req.method === "POST") {
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(Buffer.from(chunk));
      const body = new URLSearchParams(Buffer.concat(chunks).toString());
      const code = body.get("code") ?? "";
      const challenge = createHash("sha256").update(body.get("code_verifier") ?? "").digest("base64url");
      if (grants.get(code) === challenge && grants.delete(code)) {
        res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ access_token: access, refresh_token: refresh }));
        return;
      }
    }
    res.writeHead(400).end();
  });
  await new Promise<void>(resolve => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Missing OAuth fixture port");
  return {
    origin: "http://127.0.0.1:" + address.port, state,
    close: async () => {
      server.closeAllConnections();
      await new Promise<void>((resolve, reject) => server.close(err => err ? reject(err) : resolve()));
    },
  };
}

test("a personal app grant follows the member who sent the chat message", async ({ page, browser, baseURL }) => {
  test.setTimeout(120_000);
  const access = randomUUID();
  const refresh = randomUUID();
  const provider = await startProvider(access, refresh);
  const origin = provider.origin;
  const memberContext = await browser.newContext({ baseURL });
  try {
    const ws = await workspace(page);
    const member = await memberContext.newPage();
    await joinAsMember(member, ws);
    const app = await write(page, "POST", "/api/mcp-servers", ws.id, {
      name: "Calendar", transport: "http", url: "https://calendar.example.test/mcp", allowed_accounts: "personal",
      oauth: { enabled: true, client_id: "calendar-test", auth_url: origin + "/authorize", token_url: origin + "/token" },
    });
    expect(app.status(), await app.text()).toBe(201);
    const appId: string = (await app.json()).id;
    await member.goto(`/${ws.slug}/apps`);
    const card = member.getByRole("article", { name: "Calendar" });
    await card.getByRole("button", { name: t("appConnectPersonal") }).click();
    const dialog = member.getByRole("dialog");
    await expect(dialog.getByRole("radio", { name: t("appOwnMachines") })).toBeChecked();
    await dialog.getByRole("radio", { name: t("appSharedMachines") }).check();
    await dialog.getByRole("button", { name: t("appConnectPersonal") }).click();
    await expect(member).toHaveURL(`/${ws.slug}/apps?app=${appId}&oauth=connected`);
    await expect(card).toContainText(t("appPersonalConnected"));

    const pat = await write(page, "POST", "/api/tokens", ws.id, { name: "app test executor" });
    expect(pat.status()).toBe(201);
    const headers = { "X-Workspace-ID": ws.id, Authorization: "Bearer " + (await pat.json()).token };
    const register = await page.request.post("/api/daemon/register", { headers, data: {
      machine_id: "apps-e2e-host", machine_name: "App test executor", boot_id: randomUUID(), daemon_secret: randomUUID(),
      runtimes: [{ cli_kind: "codex", cli_version: "1.0.0", max_concurrency: 1 }],
    } });
    expect(register.status(), await register.text()).toBe(200);
    const [runtime] = (await register.json()).runtimes;
    const daemon = { runtime_id: runtime.id, generation: runtime.generation };
    const agent = await write(page, "POST", "/api/agents", ws.id, { name: "Scheduler", runtime_id: runtime.id });
    expect(agent.status(), await agent.text()).toBe(201);
    const created = await agent.json();
    const agentId: string = (created.agent ?? created).id;
    const grant = await write(page, "PUT", `/api/agents/${agentId}/mcp-servers/${appId}`, ws.id, { enabled: true, account_scope: "personal" });
    expect(grant.status(), await grant.text()).toBe(200);

    async function trigger(sender: Page) {
      const chat = await write(sender, "POST", "/api/chats", ws.id, { agent_id: agentId });
      expect(chat.ok(), await chat.text()).toBe(true);
      const chatId: string = (await chat.json()).chat.id;
      const message = await write(sender, "POST", `/api/chats/${chatId}/messages`, ws.id, { body: "Read my calendar" });
      expect(message.ok(), await message.text()).toBe(true);
      const claim = await page.request.post("/api/daemon/runs/claim", { headers, data: daemon });
      expect(claim.status(), await claim.text()).toBe(200);
      return await claim.json() as { run: { id: string }; workspace_mcp_servers: { name: string; headers: Record<string, string> }[] };
    }
    const connected = await trigger(member);
    expect(connected.workspace_mcp_servers.map(s => [s.name, s.headers.Authorization])).toEqual([["Calendar", "Bearer " + access]]);
    expect(JSON.stringify(connected)).not.toContain(refresh);
    for (const action of ["start", "finish"]) {
      const result = await page.request.post(`/api/daemon/runs/${connected.run.id}/${action}`, { headers,
        data: action === "start" ? daemon : { ...daemon, outcome: "completed", final_text: "Checked calendar" } });
      expect(result.ok(), await result.text()).toBe(true);
    }
    const missing = await trigger(page);
    expect(missing.workspace_mcp_servers).toEqual([]);
    await page.goto(`/${ws.slug}/inbox`);
    const link = page.locator(`a[href="/${ws.slug}/apps?app=${appId}"]`).first();
    await expect(link).toHaveText(t("appOpenApps"));
    await link.click();
    await expect(page.getByRole("article", { name: "Calendar" })).toContainText(t("appPersonalMissing"));
  } finally {
    await memberContext.close();
    await provider.close();
  }
});

test("the team account connects from the Apps page and a declined consent returns there", async ({ page }) => {
  const provider = await startProvider(randomUUID(), randomUUID());
  try {
    const ws = await workspace(page);
    const app = await write(page, "POST", "/api/mcp-servers", ws.id, {
      name: "Tracker", transport: "http", url: "https://tracker.example.test/mcp", allowed_accounts: "both",
      oauth: { enabled: true, client_id: "tracker-test", auth_url: provider.origin + "/authorize", token_url: provider.origin + "/token" },
    });
    expect(app.status(), await app.text()).toBe(201);
    const appId: string = (await app.json()).id;
    await page.goto(`/${ws.slug}/apps`);
    const card = page.getByRole("article", { name: "Tracker" });

    provider.state.deny = true;
    await card.getByRole("button", { name: t("appConnectPersonal") }).click();
    await page.getByRole("dialog").getByRole("button", { name: t("appConnectPersonal") }).click();
    await expect(page).toHaveURL(`/${ws.slug}/apps?app=${appId}&oauth=denied`);
    await expect(page.getByText(t("appOAuthDenied"))).toBeVisible();
    await expect(card).toContainText(t("appPersonalMissing"));

    provider.state.deny = false;
    await card.getByRole("button", { name: t("appConnectTeam") }).click();
    await page.getByRole("dialog").getByRole("button", { name: t("appConnectTeam") }).click();
    await expect(page).toHaveURL(`/${ws.slug}/apps?app=${appId}&oauth=connected`);
    await expect(page.getByText(t("appOAuthConnected"))).toBeVisible();
    await expect(card).toContainText(t("appTeamConnected"));

    // A consent that returns after its flow is gone still ends on a readable page.
    await page.goto("/api/mcp/oauth/callback?error=access_denied&state=" + randomUUID());
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(page.locator("body")).not.toContainText("oauth_denied");
    await page.getByRole("link").click();
    await expect(page).not.toHaveURL(/\/api\//);
  } finally {
    await provider.close();
  }
});
