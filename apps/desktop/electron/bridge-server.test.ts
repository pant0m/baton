import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request as httpRequest, type Server } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, describe, it } from "node:test";
import { BridgeServer, rewriteSetCookie } from "./bridge-server.ts";
import type { BridgeAuthContext } from "./types.ts";

const WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";

function listenLoopback(server: Server): Promise<number> {
  return new Promise((resolvePort, rejectPort) => {
    server.once("error", rejectPort);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      if (!addr || typeof addr === "string") {
        rejectPort(new Error("Expected numeric loopback port"));
        return;
      }
      resolvePort(addr.port);
    });
  });
}

function closeServer(server: Server): Promise<void> {
  return new Promise((resolveClose) => server.close(() => resolveClose()));
}

describe("BridgeServer", () => {
  const tempDirs: string[] = [];

  after(() => {
    for (const dir of tempDirs) {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("rewrites Set-Cookie headers by stripping Secure, Domain, and downgrading SameSite=None", () => {
    const rewritten = rewriteSetCookie(
      "baton_session=tok123; Path=/; Domain=baton.example.com; HttpOnly; Secure; SameSite=None",
    );
    assert.equal(rewritten, "baton_session=tok123; Path=/; HttpOnly; SameSite=Lax");
  });

  it("serves static files, falls back to index.html for SPA routes, proxies /api/*, captures auth context, and switches servers dynamically", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-static-"));
    tempDirs.push(staticDir);
    mkdirSync(join(staticDir, "assets"), { recursive: true });
    writeFileSync(join(staticDir, "index.html"), "<!doctype html><title>Baton SPA</title>");
    writeFileSync(join(staticDir, "assets", "app.js"), "console.log('ready');");

    const authSnapshots: BridgeAuthContext[] = [];

    const upstreamA = createServer((req, res) => {
      if (req.url === "/health") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ server: "A", ok: true }));
        return;
      }
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=sess_abc; Path=/; Domain=prod.example.com; HttpOnly; Secure; SameSite=Lax",
            "baton_csrf=csrf_xyz; Path=/; Domain=prod.example.com; Secure; SameSite=Lax",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/api/issues") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(
          JSON.stringify({
            server: "A",
            workspaceId: req.headers["x-workspace-id"] ?? null,
            cookie: req.headers.cookie ?? null,
          }),
        );
        return;
      }
      if (req.url === "/api/auth/logout" && req.method === "POST") {
        res.writeHead(204, {
          "set-cookie": [
            "baton_session=; Path=/; Max-Age=0; HttpOnly",
            "baton_csrf=; Path=/; Max-Age=0",
          ],
        });
        res.end();
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const upstreamB = createServer((req, res) => {
      if (req.url === "/health") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ server: "B", ok: true }));
        return;
      }
      res.writeHead(401, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: { code: "unauthorized" } }));
    });

    const portA = await listenLoopback(upstreamA);
    const portB = await listenLoopback(upstreamB);

    const bridge = new BridgeServer({
      targetServerUrl: `http://127.0.0.1:${portA}`,
      staticDir,
      onAuthContext: (ctx) => {
        authSnapshots.push(ctx);
      },
    });

    try {
      const origin = await bridge.start();
      assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);

      // Static JS asset
      const assetRes = await fetch(`${origin}/assets/app.js`);
      assert.equal(assetRes.status, 200);
      assert.equal(await assetRes.text(), "console.log('ready');");

      // Missing /assets/* returns 404 rather than SPA HTML
      const missingAssetRes = await fetch(`${origin}/assets/missing.js`);
      assert.equal(missingAssetRes.status, 404);

      // Deep SPA route falls back to index.html
      const spaRes = await fetch(`${origin}/acme/issues/BAT-42`);
      assert.equal(spaRes.status, 200);
      assert.match(await spaRes.text(), /Baton SPA/);

      // /api/auth/verify-code rewrites Set-Cookie and captures session + csrf
      const loginRes = await fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      assert.equal(loginRes.status, 200);
      const setCookies = loginRes.headers.getSetCookie();
      assert.equal(setCookies.length, 2);
      for (const cookie of setCookies) {
        assert.doesNotMatch(cookie, /Secure/i);
        assert.doesNotMatch(cookie, /Domain=/i);
      }
      const afterLogin = bridge.currentAuthContext;
      assert.deepEqual(afterLogin, {
        sessionCookie: "sess_abc",
        csrfCookie: "csrf_xyz",
        workspaceId: null,
      });

      // Request with X-Workspace-ID updates captured workspaceId
      const issuesRes = await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_abc; baton_csrf=csrf_xyz",
          "X-Workspace-ID": "ws-uuid-123",
        },
      });
      assert.equal(issuesRes.status, 200);
      const issuesJson = (await issuesRes.json()) as { server: string; workspaceId: string };
      assert.equal(issuesJson.server, "A");
      assert.equal(issuesJson.workspaceId, "ws-uuid-123");
      const afterIssues = bridge.currentAuthContext;
      assert.deepEqual(afterIssues, {
        sessionCookie: "sess_abc",
        csrfCookie: "csrf_xyz",
        workspaceId: "ws-uuid-123",
      });

      // Dynamic setServerUrl switches upstream and resets captured auth context
      bridge.setServerUrl(`http://127.0.0.1:${portB}/`);
      assert.equal(bridge.targetUrl, `http://127.0.0.1:${portB}`);
      const afterSwitch = bridge.currentAuthContext;
      assert.deepEqual(afterSwitch, {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });

      const healthBRes = await fetch(`${origin}/health`);
      assert.deepEqual(await healthBRes.json(), { server: "B", ok: true });

      // Switch back to A, capture cookies via request, then verify logout clears auth context
      bridge.setServerUrl(`http://127.0.0.1:${portA}`);
      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_2; baton_csrf=csrf_2",
          "X-Workspace-ID": "ws-uuid-999",
        },
      });
      const afterRelogin = bridge.currentAuthContext;
      assert.equal(afterRelogin.workspaceId, "ws-uuid-999");

      const logoutRes = await fetch(`${origin}/api/auth/logout`, { method: "POST" });
      assert.equal(logoutRes.status, 204);
      const afterLogout = bridge.currentAuthContext;
      assert.deepEqual(afterLogout, {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });
      assert.ok(authSnapshots.length >= 4);
    } finally {
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  for (const path of ["/api/realtime", "/api/collab"]) it(`tunnels ${path} WebSocket upgrades with Origin rewritten to targetServerUrl`, async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-ws-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    let observedOrigin: string | undefined;
    let observedHost: string | undefined;

    const upstreamSockets = new Set<import("node:stream").Duplex>();
    const upstream = createServer();
    upstream.on("upgrade", (req, socket) => {
      upstreamSockets.add(socket);
      socket.on("close", () => upstreamSockets.delete(socket));
      socket.on("error", () => socket.destroy());
      socket.on("end", () => socket.end());
      observedOrigin = req.headers.origin;
      observedHost = req.headers.host;

      const key = req.headers["sec-websocket-key"];
      assert.equal(typeof key, "string");
      const accept = createHash("sha1").update(`${key}${WS_GUID}`).digest("base64");

      socket.write(
        [
          "HTTP/1.1 101 Switching Protocols",
          "Upgrade: websocket",
          "Connection: Upgrade",
          `Sec-WebSocket-Accept: ${accept}`,
          "",
          "",
        ].join("\r\n"),
      );

      socket.on("data", (chunk: Buffer) => {
        socket.write(Buffer.from(`echo:${chunk.toString("utf8")}`));
      });
    });

    const upstreamPort = await listenLoopback(upstream);
    const upstreamOrigin = `http://127.0.0.1:${upstreamPort}`;

    const bridge = new BridgeServer({
      targetServerUrl: upstreamOrigin,
      staticDir,
    });

    try {
      const bridgeOrigin = await bridge.start();
      const bridgeUrl = new URL(bridgeOrigin);
      const wsKey = randomBytes(16).toString("base64");

      const echoed = await new Promise<string>((resolveEcho, rejectEcho) => {
        const req = httpRequest({
          hostname: bridgeUrl.hostname,
          port: Number(bridgeUrl.port),
          path: path + "?workspace_id=ws-rt-1",
          method: "GET",
          headers: {
            Connection: "Upgrade",
            Upgrade: "websocket",
            Origin: bridgeOrigin,
            Cookie: "baton_session=sess_ws; baton_csrf=csrf_ws",
            "Sec-WebSocket-Version": "13",
            "Sec-WebSocket-Key": wsKey,
          },
        });

        req.on("upgrade", (_res, socket, head) => {
          if (head.length > 0) {
            resolveEcho(head.toString("utf8"));
            socket.destroy();
            return;
          }
          socket.once("data", (chunk: Buffer) => {
            resolveEcho(chunk.toString("utf8"));
            socket.destroy();
          });
          socket.write("ping-baton");
        });

        req.on("error", rejectEcho);
        req.end();
      });

      assert.equal(echoed, "echo:ping-baton");
      assert.equal(observedOrigin, upstreamOrigin);
      assert.equal(observedHost, `127.0.0.1:${upstreamPort}`);
      assert.deepEqual(bridge.currentAuthContext, {
        sessionCookie: "sess_ws",
        csrfCookie: "csrf_ws",
        workspaceId: "ws-rt-1",
      });
    } finally {
      await bridge.stop();
      for (const s of upstreamSockets) s.destroy();
      await closeServer(upstream);
    }
  });

  it("returns 504 gateway_timeout promptly when an upstream port accepts TCP but never responds", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-timeout-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    const hungSockets = new Set<import("node:net").Socket>();
    const silentUpstream = createServer(() => {
      // Intentionally never respond, simulating a non-HTTP or hung service on port 8080.
    });
    silentUpstream.on("connection", (socket) => {
      hungSockets.add(socket);
      socket.on("close", () => hungSockets.delete(socket));
    });

    const silentPort = await listenLoopback(silentUpstream);
    const bridge = new BridgeServer({
      targetServerUrl: `http://127.0.0.1:${silentPort}`,
      staticDir,
      probeTimeoutMs: 120,
    });

    try {
      const origin = await bridge.start();
      const started = Date.now();
      const res = await fetch(`${origin}/api/me`);
      const elapsed = Date.now() - started;

      assert.equal(res.status, 504);
      const body = (await res.json()) as { error?: { code?: string } };
      assert.equal(body.error?.code, "gateway_timeout");
      assert.ok(elapsed < 2000, `expected fast timeout, took ${elapsed}ms`);
    } finally {
      await bridge.stop();
      for (const s of hungSockets) s.destroy();
      await closeServer(silentUpstream);
    }
  });

  it("notifies onAuthInvalidated on logout, 401 (even with empty auth context), and server-cleared session cookies, while ignoring server switches and stale responses", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-invalidate-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    let markDelayedStarted: (() => void) | undefined;
    const delayed401Started = new Promise<void>((resolveStarted) => {
      markDelayedStarted = resolveStarted;
    });
    const delayed: { release?: () => void } = {};

    const upstreamA = createServer((req, res) => {
      if (req.url === "/api/me") {
        res.writeHead(401, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        return;
      }
      if (req.url === "/api/auth/logout" && req.method === "POST") {
        res.writeHead(204);
        res.end();
        return;
      }
      if (req.url === "/api/me/delete" && req.method === "POST") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=; Path=/; Max-Age=0; HttpOnly",
            "baton_csrf=; Path=/; Max-Age=0",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/api/slow-401") {
        delayed.release = () => {
          res.writeHead(401, { "content-type": "application/json" });
          res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        };
        markDelayedStarted?.();
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const upstreamB = createServer((_req, res) => {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "B" }));
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    const invalidated: string[] = [];
    const bridge = new BridgeServer({
      targetServerUrl: urlA,
      staticDir,
      onAuthInvalidated: (serverUrl) => {
        invalidated.push(serverUrl);
      },
    });

    try {
      const origin = await bridge.start();

      // 1. Freshly initialized (empty authContext): 401 on /api/me must still fire onAuthInvalidated
      const meRes = await fetch(`${origin}/api/me`);
      assert.equal(meRes.status, 401);
      assert.deepEqual(invalidated, [urlA]);

      // 2. Logout fires onAuthInvalidated even when authContext was already empty
      const logoutRes = await fetch(`${origin}/api/auth/logout`, { method: "POST" });
      assert.equal(logoutRes.status, 204);
      assert.deepEqual(invalidated, [urlA, urlA]);

      // 3. Server-cleared baton_session cookie (e.g. account deletion) clears authContext and notifies
      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_live; baton_csrf=csrf_live",
          "X-Workspace-ID": "ws-1",
        },
      });
      assert.equal(bridge.currentAuthContext.workspaceId, "ws-1");
      const delRes = await fetch(`${origin}/api/me/delete`, { method: "POST" });
      assert.equal(delRes.status, 200);
      assert.deepEqual(bridge.currentAuthContext, {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });
      assert.deepEqual(invalidated, [urlA, urlA, urlA]);

      // 4. Switching servers must NOT invalidate tokens, and an in-flight 401 from server A must be ignored after switch to B
      const slowFetch = fetch(`${origin}/api/slow-401`);
      await delayed401Started;
      bridge.setServerUrl(urlB);
      assert.deepEqual(invalidated, [urlA, urlA, urlA]);

      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_b; baton_csrf=csrf_b",
          "X-Workspace-ID": "ws-b",
        },
      });
      assert.equal(bridge.currentAuthContext.workspaceId, "ws-b");

      assert.ok(delayed.release);
      delayed.release();
      const slowRes = await slowFetch;
      assert.equal(slowRes.status, 401);
      assert.deepEqual(invalidated, [urlA, urlA, urlA]);
      assert.deepEqual(bridge.currentAuthContext, {
        sessionCookie: "sess_b",
        csrfCookie: "csrf_b",
        workspaceId: "ws-b",
      });
    } finally {
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  it("ignores stale same-server 401 and Set-Cookie after account switch, strips stale Set-Cookie across server switches, and ignores non-session 401 or failed logout", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-m2-m3-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    let releaseAlice401: (() => void) | undefined;
    let markAlice401Started: (() => void) | undefined;
    const alice401Started = new Promise<void>((resolveStarted) => {
      markAlice401Started = resolveStarted;
    });

    let releaseAliceRenewal: (() => void) | undefined;
    let markAliceRenewalStarted: (() => void) | undefined;
    const aliceRenewalStarted = new Promise<void>((resolveStarted) => {
      markAliceRenewalStarted = resolveStarted;
    });

    let releaseServerACookie: (() => void) | undefined;
    let markServerACookieStarted: (() => void) | undefined;
    const serverACookieStarted = new Promise<void>((resolveStarted) => {
      markServerACookieStarted = resolveStarted;
    });

    let verifyCodeMode: "invalid" | "bob_full" | "carol_no_csrf" | "bob_delayed" = "invalid";
    let releaseDelayedLogin: (() => void) | undefined;
    let markDelayedLoginStarted: (() => void) | undefined;
    const delayedLoginStarted = new Promise<void>((resolveStarted) => {
      markDelayedLoginStarted = resolveStarted;
    });
    let releaseSecond401: (() => void) | undefined;
    let markSecond401Started: (() => void) | undefined;
    const second401Started = new Promise<void>((resolveStarted) => {
      markSecond401Started = resolveStarted;
    });

    const upstreamA = createServer((req, res) => {
      if (req.url === "/api/alice-slow-401") {
        releaseAlice401 = () => {
          res.writeHead(401, { "content-type": "application/json" });
          res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        };
        markAlice401Started?.();
        return;
      }
      if (req.url === "/api/alice-slow-renewal") {
        releaseAliceRenewal = () => {
          res.writeHead(200, {
            "content-type": "application/json",
            "set-cookie": ["baton_session=sess_alice_renewed; Path=/; HttpOnly"],
          });
          res.end(JSON.stringify({ ok: true }));
        };
        markAliceRenewalStarted?.();
        return;
      }
      if (req.url === "/api/server-a-slow-cookie") {
        releaseServerACookie = () => {
          res.writeHead(200, {
            "content-type": "application/json",
            "set-cookie": ["baton_session=sess_from_a; Path=/; HttpOnly"],
          });
          res.end(JSON.stringify({ ok: true }));
        };
        markServerACookieStarted?.();
        return;
      }
      if (req.url === "/api/me-slow-401") {
        releaseSecond401 = () => {
          res.writeHead(401, { "content-type": "application/json" });
          res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        };
        markSecond401Started?.();
        return;
      }
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        if (verifyCodeMode === "invalid") {
          res.writeHead(401, { "content-type": "application/json" });
          res.end(JSON.stringify({ error: { code: "invalid_code" } }));
          return;
        }
        if (verifyCodeMode === "bob_delayed") {
          releaseDelayedLogin = () => {
            res.writeHead(200, {
              "content-type": "application/json",
              "set-cookie": [
                "baton_session=sess_bob; Path=/; HttpOnly",
                "baton_csrf=csrf_bob; Path=/",
              ],
            });
            res.end(JSON.stringify({ ok: true }));
          };
          markDelayedLoginStarted?.();
          return;
        }
        if (verifyCodeMode === "bob_full") {
          res.writeHead(200, {
            "content-type": "application/json",
            "set-cookie": [
              "baton_session=sess_bob; Path=/; HttpOnly",
              "baton_csrf=csrf_bob; Path=/",
            ],
          });
          res.end(JSON.stringify({ ok: true }));
          return;
        }
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": ["baton_session=sess_carol; Path=/; HttpOnly"],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/api/auth/logout" && req.method === "POST") {
        res.writeHead(500, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: { code: "internal" } }));
        return;
      }
      if (req.url === "/api/mcp/oauth/callback") {
        res.writeHead(401, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: { code: "oauth_denied" } }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const upstreamB = createServer((_req, res) => {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "B" }));
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    const invalidated: string[] = [];
    const bridge = new BridgeServer({
      targetServerUrl: urlA,
      staticDir,
      onAuthInvalidated: (serverUrl) => {
        invalidated.push(serverUrl);
      },
    });

    try {
      const origin = await bridge.start();

      // Establish Alice's session and workspace
      const snapshot = (): BridgeAuthContext => bridge.currentAuthContext;
      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_alice; baton_csrf=csrf_alice",
          "X-Workspace-ID": "ws-alice",
        },
      });
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_alice",
        csrfCookie: "csrf_alice",
        workspaceId: "ws-alice",
      });

      // Non-session 401 (/api/auth/verify-code wrong code, MCP OAuth denied) and failed logout (500) must NOT invalidate Alice
      const badCodeRes = await fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      assert.equal(badCodeRes.status, 401);
      const deniedMcpRes = await fetch(`${origin}/api/mcp/oauth/callback`);
      assert.equal(deniedMcpRes.status, 401);
      const failedLogoutRes = await fetch(`${origin}/api/auth/logout`, { method: "POST" });
      assert.equal(failedLogoutRes.status, 500);
      assert.deepEqual(invalidated, []);
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_alice",
        csrfCookie: "csrf_alice",
        workspaceId: "ws-alice",
      });

      // Start Alice's slow 401 and slow sliding-renewal requests
      const slow401Fetch = fetch(`${origin}/api/alice-slow-401`, {
        headers: { Cookie: "baton_session=sess_alice; baton_csrf=csrf_alice" },
      });
      const slowRenewalFetch = fetch(`${origin}/api/alice-slow-renewal`, {
        headers: { Cookie: "baton_session=sess_alice; baton_csrf=csrf_alice" },
      });
      await Promise.all([alice401Started, aliceRenewalStarted]);

      // Bob signs in on the SAME server -> workspaceId must reset to null (M3)
      verifyCodeMode = "bob_full";
      const bobLoginRes = await fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      assert.equal(bobLoginRes.status, 200);
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: null,
      });

      // Release Alice's stale 401 and stale Set-Cookie: must NOT invalidate Bob or forward Alice's cookie (M2)
      releaseAlice401?.();
      releaseAliceRenewal?.();
      const [slow401Res, slowRenewalRes] = await Promise.all([slow401Fetch, slowRenewalFetch]);
      assert.equal(slow401Res.status, 401);
      assert.equal(slowRenewalRes.status, 200);
      assert.deepEqual(slowRenewalRes.headers.getSetCookie(), []);
      assert.deepEqual(invalidated, []);
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: null,
      });

      // Give Bob a workspace, then verify new session cookie without CSRF or workspace clears both (M3)
      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_bob; baton_csrf=csrf_bob",
          "X-Workspace-ID": "ws-bob",
        },
      });
      assert.equal(snapshot().workspaceId, "ws-bob");

      // Request carrying only a new baton_session must not inherit Bob's csrfCookie or workspaceId
      await fetch(`${origin}/api/me`, {
        headers: {
          Cookie: "baton_session=sess_dave_only",
        },
      });
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_dave_only",
        csrfCookie: null,
        workspaceId: null,
      });

      // Login response setting only baton_session (no baton_csrf) must not inherit prior csrfCookie or workspaceId
      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_dave_only; baton_csrf=csrf_dave",
          "X-Workspace-ID": "ws-dave",
        },
      });
      verifyCodeMode = "carol_no_csrf";
      const carolLoginRes = await fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      assert.equal(carolLoginRes.status, 200);
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_carol",
        csrfCookie: null,
        workspaceId: null,
      });

      // Delayed Set-Cookie from Server A after switching to Server B must be stripped from response headers (M2)
      const slowCookieFetch = fetch(`${origin}/api/server-a-slow-cookie`, {
        headers: { Cookie: "baton_session=sess_carol" },
      });
      await serverACookieStarted;
      bridge.setServerUrl(urlB);
      releaseServerACookie?.();
      const slowCookieRes = await slowCookieFetch;
      assert.equal(slowCookieRes.status, 200);
      assert.deepEqual(slowCookieRes.headers.getSetCookie(), []);
      assert.deepEqual(snapshot(), {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });

      // Login response arriving after a concurrent unauthenticated 401 on the SAME server still captures session + forwards Set-Cookie
      bridge.setServerUrl(urlA);
      verifyCodeMode = "bob_delayed";
      const concurrentMe401 = fetch(`${origin}/api/me-slow-401`);
      const concurrentLoginPromise = fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      await Promise.all([second401Started, delayedLoginStarted]);
      // Complete the 401 FIRST (bumping authEpoch), then complete the in-flight login response
      releaseSecond401?.();
      const me401Res = await concurrentMe401;
      assert.equal(me401Res.status, 401);
      releaseDelayedLogin?.();
      const loginAfter401Res = await concurrentLoginPromise;
      assert.equal(loginAfter401Res.status, 200);
      assert.ok(loginAfter401Res.headers.getSetCookie().some((c) => c.startsWith("baton_session=sess_bob")));
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: null,
      });
    } finally {
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  it("isolates auth cookies across server switches (HTTP and WebSocket) and resolves concurrent login and renewal-vs-logout races", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-round2-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    let releaseLogin1: (() => void) | undefined;
    let markLogin1Started: (() => void) | undefined;
    const login1Started = new Promise<void>((r) => { markLogin1Started = r; });

    let releaseLogin2: (() => void) | undefined;
    let markLogin2Started: (() => void) | undefined;
    const login2Started = new Promise<void>((r) => { markLogin2Started = r; });

    let releaseRenewal: (() => void) | undefined;
    let markRenewalStarted: (() => void) | undefined;
    const renewalStarted = new Promise<void>((r) => { markRenewalStarted = r; });

    let releaseLogout: (() => void) | undefined;
    let markLogoutStarted: (() => void) | undefined;
    const logoutStarted = new Promise<void>((r) => { markLogoutStarted = r; });

    let loginCallCount = 0;

    const serverACookies: Array<{ path: string; cookie: string | undefined; csrf: string | string[] | undefined }> = [];
    const serverBCookies: Array<{ path: string; cookie: string | undefined; csrf: string | string[] | undefined }> = [];
    const serverCCookies: Array<{ path: string; cookie: string | undefined; csrf: string | string[] | undefined }> = [];

    const upstreamA = createServer((req, res) => {
      serverACookies.push({ path: req.url ?? "", cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        loginCallCount += 1;
        if (loginCallCount === 1) {
          // Normal initial login on A
          res.writeHead(200, {
            "content-type": "application/json",
            "set-cookie": [
              "baton_session=sess_a; Path=/; HttpOnly",
              "baton_csrf=csrf_a; Path=/",
            ],
          });
          res.end(JSON.stringify({ ok: true }));
          return;
        }
        if (loginCallCount === 2) {
          // Concurrent login #1 (older, will finish LAST)
          releaseLogin1 = () => {
            res.writeHead(200, {
              "content-type": "application/json",
              "set-cookie": [
                "baton_session=sess_login_older; Path=/; HttpOnly",
                "baton_csrf=csrf_login_older; Path=/",
              ],
            });
            res.end(JSON.stringify({ ok: true }));
          };
          markLogin1Started?.();
          return;
        }
        // Concurrent login #2 (newer, will finish FIRST)
        releaseLogin2 = () => {
          res.writeHead(200, {
            "content-type": "application/json",
            "set-cookie": [
              "baton_session=sess_login_newer; Path=/; HttpOnly",
              "baton_csrf=csrf_login_newer; Path=/",
            ],
          });
          res.end(JSON.stringify({ ok: true }));
        };
        markLogin2Started?.();
        return;
      }
      if (req.url === "/api/slow-renew") {
        releaseRenewal = () => {
          res.writeHead(200, {
            "content-type": "application/json",
            "set-cookie": [
              "baton_session=sess_login_newer_renewed; Path=/; HttpOnly",
              "baton_csrf=csrf_login_newer; Path=/",
            ],
          });
          res.end(JSON.stringify({ ok: true }));
        };
        markRenewalStarted?.();
        return;
      }
      if (req.url === "/api/auth/logout" && req.method === "POST") {
        releaseLogout = () => {
          res.writeHead(204, {
            "set-cookie": [
              "baton_session=; Path=/; Max-Age=0; HttpOnly",
              "baton_csrf=; Path=/; Max-Age=0",
            ],
          });
          res.end();
        };
        markLogoutStarted?.();
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "A" }));
    });

    const upstreamB = createServer((req, res) => {
      serverBCookies.push({ path: req.url ?? "", cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=sess_b; Path=/; HttpOnly",
            "baton_csrf=csrf_b; Path=/",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/api/me") {
        if ((req.headers.cookie ?? "").includes("baton_session=sess_b")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-b" } }));
          return;
        }
        res.writeHead(401, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "B" }));
    });
    upstreamB.on("upgrade", (req, socket) => {
      serverBCookies.push({ path: `WS:${req.url ?? ""}`, cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      const key = req.headers["sec-websocket-key"];
      const accept = createHash("sha1").update(`${String(key)}${WS_GUID}`).digest("base64");
      socket.write([
        "HTTP/1.1 101 Switching Protocols",
        "Upgrade: websocket",
        "Connection: Upgrade",
        `Sec-WebSocket-Accept: ${accept}`,
        "",
        "",
      ].join("\r\n"));
      socket.end();
    });

    const upstreamC = createServer((req, res) => {
      serverCCookies.push({ path: req.url ?? "", cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      res.writeHead(401, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: { code: "unauthorized" } }));
    });
    upstreamC.on("upgrade", (req, socket) => {
      serverCCookies.push({ path: `WS:${req.url ?? ""}`, cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      socket.end("HTTP/1.1 401 Unauthorized\r\nConnection: close\r\n\r\n");
    });

    const [portA, portB, portC] = await Promise.all([
      listenLoopback(upstreamA),
      listenLoopback(upstreamB),
      listenLoopback(upstreamC),
    ]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;
    const urlC = `http://127.0.0.1:${portC}`;

    const invalidated: string[] = [];
    const bridge = new BridgeServer({
      targetServerUrl: urlB,
      staticDir,
      onAuthInvalidated: (serverUrl) => {
        invalidated.push(serverUrl);
      },
    });

    try {
      const origin = await bridge.start();
      const bridgeUrl = new URL(origin);
      const snapshot = (): BridgeAuthContext => bridge.currentAuthContext;

      // 1. Log into B, then switch to A and log into A
      const loginB = await fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      assert.equal(loginB.status, 200);
      bridge.setServerUrl(urlA);
      const loginA = await fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      assert.equal(loginA.status, 200);

      // 2. Switch to C (never logged in) and replay A's cookies on HTTP + WebSocket: C must NEVER receive A's session/CSRF cookies
      bridge.setServerUrl(urlC);
      const meOnC = await fetch(`${origin}/api/me`, {
        headers: {
          Cookie: "baton_session=sess_a; baton_csrf=csrf_a; theme=dark",
          "X-CSRF-Token": "csrf_a",
        },
      });
      assert.equal(meOnC.status, 401);
      assert.equal(serverCCookies[0]?.cookie, "theme=dark");
      assert.equal(serverCCookies[0]?.csrf, undefined);
      const purgeCookies = meOnC.headers.getSetCookie();
      assert.ok(purgeCookies.some((c) => c.startsWith("baton_session=;") && c.includes("Max-Age=0")));
      assert.ok(purgeCookies.some((c) => c.startsWith("baton_csrf=;") && c.includes("Max-Age=0")));

      await new Promise<void>((resolveWs) => {
        const wsReq = httpRequest({
          hostname: bridgeUrl.hostname,
          port: Number(bridgeUrl.port),
          path: "/api/realtime",
          method: "GET",
          headers: {
            Connection: "Upgrade",
            Upgrade: "websocket",
            Cookie: "baton_session=sess_a; baton_csrf=csrf_a",
            "Sec-WebSocket-Version": "13",
            "Sec-WebSocket-Key": randomBytes(16).toString("base64"),
          },
        });
        wsReq.on("response", (res) => {
          res.resume();
          resolveWs();
        });
        wsReq.on("upgrade", (_res, socket) => {
          socket.destroy();
          resolveWs();
        });
        wsReq.end();
      });
      assert.equal(serverCCookies[1]?.path, "WS:/api/realtime");
      assert.equal(serverCCookies[1]?.cookie, undefined);

      // 3. Switch back to B and replay A's stale cookies: Bridge must strip A's cookies, inject B's saved session, and return 200
      bridge.setServerUrl(urlB);
      const meBackOnB = await fetch(`${origin}/api/me`, {
        headers: {
          Cookie: "baton_session=sess_a; baton_csrf=csrf_a",
        },
      });
      assert.equal(meBackOnB.status, 200);
      assert.match(serverBCookies.at(-1)?.cookie ?? "", /baton_session=sess_b/);
      assert.doesNotMatch(serverBCookies.at(-1)?.cookie ?? "", /sess_a/);
      const syncedCookies = meBackOnB.headers.getSetCookie();
      assert.ok(syncedCookies.some((c) => c.startsWith("baton_session=sess_b")));
      assert.ok(syncedCookies.some((c) => c.startsWith("baton_csrf=csrf_b")));
      assert.equal(snapshot().sessionCookie, "sess_b");

      // Also verify WS upgrade back on B sends B's session (not A's)
      await new Promise<void>((resolveWs) => {
        const wsReq = httpRequest({
          hostname: bridgeUrl.hostname,
          port: Number(bridgeUrl.port),
          path: "/api/realtime",
          method: "GET",
          headers: {
            Connection: "Upgrade",
            Upgrade: "websocket",
            Cookie: "baton_session=sess_a; baton_csrf=csrf_a",
            "Sec-WebSocket-Version": "13",
            "Sec-WebSocket-Key": randomBytes(16).toString("base64"),
          },
        });
        wsReq.on("upgrade", (_res, socket) => {
          socket.destroy();
          resolveWs();
        });
        wsReq.on("response", (res) => {
          res.resume();
          resolveWs();
        });
        wsReq.end();
      });
      assert.equal(serverBCookies.at(-1)?.path, "WS:/api/realtime");
      assert.match(serverBCookies.at(-1)?.cookie ?? "", /baton_session=sess_b/);
      assert.doesNotMatch(serverBCookies.at(-1)?.cookie ?? "", /sess_a/);

      // 4. Switch to A: two concurrent verify-code logins where the NEWER one finishes first; older must NOT overwrite newer
      bridge.setServerUrl(urlA);
      invalidated.length = 0;
      const login1Promise = fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      await login1Started;
      const login2Promise = fetch(`${origin}/api/auth/verify-code`, { method: "POST" });
      await login2Started;

      releaseLogin2?.();
      const login2Res = await login2Promise;
      assert.equal(login2Res.status, 200);
      assert.equal(snapshot().sessionCookie, "sess_login_newer");

      releaseLogin1?.();
      const login1Res = await login1Promise;
      assert.equal(login1Res.status, 200);
      assert.deepEqual(login1Res.headers.getSetCookie(), []);
      assert.deepEqual(snapshot(), {
        sessionCookie: "sess_login_newer",
        csrfCookie: "csrf_login_newer",
        workspaceId: null,
      });

      // 5. Same-account sliding renewal finishes BEFORE concurrent logout returns 204: logout must still invalidate & forward clearing Set-Cookie
      const renewPromise = fetch(`${origin}/api/slow-renew`, {
        headers: { Cookie: "baton_session=sess_login_newer; baton_csrf=csrf_login_newer" },
      });
      const logoutPromise = fetch(`${origin}/api/auth/logout`, {
        method: "POST",
        headers: { Cookie: "baton_session=sess_login_newer; baton_csrf=csrf_login_newer" },
      });
      await Promise.all([renewalStarted, logoutStarted]);

      releaseRenewal?.();
      const renewRes = await renewPromise;
      assert.equal(renewRes.status, 200);
      assert.equal(snapshot().sessionCookie, "sess_login_newer_renewed");

      releaseLogout?.();
      const logoutRes = await logoutPromise;
      assert.equal(logoutRes.status, 204);
      assert.ok(logoutRes.headers.getSetCookie().some((c) => c.startsWith("baton_session=;") && c.includes("Max-Age=0")));
      assert.deepEqual(invalidated, [urlA]);
      assert.deepEqual(snapshot(), {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });
    } finally {
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
      await closeServer(upstreamC);
    }
  });

  it("Round 3: preserves cookie restoration across concurrent requests and WebSocket-first switches, strips standalone foreign X-CSRF-Token, and never regresses saved cookies on pre-renewal requests", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-r3-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    let releaseHealth: (() => void) | undefined;
    let markHealthStarted: (() => void) | undefined;
    const healthStarted = new Promise<void>((r) => { markHealthStarted = r; });

    const serverACookies: Array<{ path: string; cookie: string | undefined; csrf: string | string[] | undefined }> = [];
    const serverBCookies: Array<{ path: string; cookie: string | undefined; csrf: string | string[] | undefined }> = [];

    const upstreamA = createServer((req, res) => {
      serverACookies.push({ path: req.url ?? "", cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=sess_a_initial; Path=/; HttpOnly",
            "baton_csrf=csrf_a; Path=/",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/api/renew") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=sess_a_renewed; Path=/; HttpOnly",
            "baton_csrf=csrf_a; Path=/",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "A" }));
    });

    const upstreamB = createServer((req, res) => {
      serverBCookies.push({ path: req.url ?? "", cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=sess_b; Path=/; HttpOnly",
            "baton_csrf=csrf_b; Path=/",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/health") {
        releaseHealth = () => {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ ok: true }));
        };
        markHealthStarted?.();
        return;
      }
      if (req.url === "/api/me") {
        if ((req.headers.cookie ?? "").includes("baton_session=sess_b")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-b" }, workspaces: [{ id: "ws-b" }] }));
          return;
        }
        res.writeHead(401, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "B" }));
    });
    upstreamB.on("upgrade", (req, socket) => {
      serverBCookies.push({ path: `WS:${req.url ?? ""}`, cookie: req.headers.cookie, csrf: req.headers["x-csrf-token"] });
      const key = req.headers["sec-websocket-key"];
      const accept = createHash("sha1").update(`${String(key)}${WS_GUID}`).digest("base64");
      socket.write([
        "HTTP/1.1 101 Switching Protocols",
        "Upgrade: websocket",
        "Connection: Upgrade",
        `Sec-WebSocket-Accept: ${accept}`,
        "",
        "",
      ].join("\r\n"));
      socket.end();
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    const invalidated: string[] = [];
    const bridge = new BridgeServer({
      targetServerUrl: urlB,
      staticDir,
      onAuthInvalidated: (url) => invalidated.push(url),
    });

    try {
      const origin = await bridge.start();
      const bridgeUrl = new URL(origin);

      // Log into B, then switch to A and log into A
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);
      bridge.setServerUrl(urlA);
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);

      // M2 regression: renew A to sess_a_renewed, then send a stale pre-renewal request carrying sess_a_initial.
      // Saved cookies for A must NOT regress back to sess_a_initial.
      assert.equal((await fetch(`${origin}/api/renew`, { headers: { Cookie: "baton_session=sess_a_initial; baton_csrf=csrf_a" } })).status, 200);
      assert.equal(bridge.currentAuthContext.sessionCookie, "sess_a_renewed");
      await fetch(`${origin}/api/issues`, { headers: { Cookie: "baton_session=sess_a_initial; baton_csrf=csrf_a" } });
      assert.equal(bridge.currentAuthContext.sessionCookie, "sess_a_renewed");

      // M1 case 1: switch back to B with cleared browser cookies; concurrent /health + /api/me must BOTH receive restored sess_b
      bridge.setServerUrl(urlB);
      const healthFetch = fetch(`${origin}/health`);
      await healthStarted;
      const meDuringHealth = await fetch(`${origin}/api/me`);
      releaseHealth?.();
      await healthFetch;
      assert.equal(meDuringHealth.status, 200);
      assert.deepEqual(invalidated, []);

      // M1 case 2: switch to A and back to B; WebSocket first (no cookies) must NOT consume cookie restore before /api/me
      bridge.setServerUrl(urlA);
      // Verify A restored sess_a_renewed (NOT regressed sess_a_initial!)
      await fetch(`${origin}/api/issues`);
      assert.match(serverACookies.at(-1)?.cookie ?? "", /baton_session=sess_a_renewed/);
      assert.doesNotMatch(serverACookies.at(-1)?.cookie ?? "", /sess_a_initial/);

      bridge.setServerUrl(urlB);
      await new Promise<void>((resolveWs) => {
        const wsReq = httpRequest({
          hostname: bridgeUrl.hostname,
          port: Number(bridgeUrl.port),
          path: "/api/realtime",
          method: "GET",
          headers: {
            Connection: "Upgrade",
            Upgrade: "websocket",
            "X-CSRF-Token": "csrf_a",
            "Sec-WebSocket-Version": "13",
            "Sec-WebSocket-Key": randomBytes(16).toString("base64"),
          },
        });
        wsReq.on("upgrade", (_res, socket) => {
          socket.destroy();
          resolveWs();
        });
        wsReq.on("response", (res) => {
          res.resume();
          resolveWs();
        });
        wsReq.end();
      });
      // Standalone foreign X-CSRF-Token on WS must not forward csrf_a to B
      assert.notEqual(serverBCookies.at(-1)?.csrf, "csrf_a");

      // Subsequent /api/me with NO cookies (because WS did not sync browser cookies) must STILL restore sess_b and return 200
      const meAfterWs = await fetch(`${origin}/api/me`, {
        headers: { "X-CSRF-Token": "csrf_a" },
      });
      assert.equal(meAfterWs.status, 200);
      assert.notEqual(serverBCookies.at(-1)?.csrf, "csrf_a");
      assert.deepEqual(invalidated, []);
    } finally {
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  it("Round 4 M1: OAuth-only cookie restoration never overwrites a newly issued or cleared baton_oauth_state from upstream", async () => {
    const staticDir = mkdtempSync(join(tmpdir(), "baton-bridge-r4-oauth-"));
    tempDirs.push(staticDir);
    writeFileSync(join(staticDir, "index.html"), "<!doctype html>");

    let oauthStartCount = 0;
    const upstreamA = createServer((req, res) => {
      if (req.url === "/api/auth/oauth/github/start") {
        oauthStartCount += 1;
        const val = oauthStartCount === 1 ? "v1" : "v2";
        res.writeHead(302, {
          location: "https://idp.invalid/authorize",
          "set-cookie": [`baton_oauth_state=${val}; Path=/; Max-Age=600; HttpOnly`],
        });
        res.end();
        return;
      }
      if (req.url === "/api/auth/oauth/github/callback?code=ok") {
        res.writeHead(302, {
          location: "/",
          "set-cookie": [
            "baton_oauth_state=; Path=/; Max-Age=0; HttpOnly",
            "baton_session=sess_oauth_a; Path=/; HttpOnly",
            "baton_csrf=csrf_oauth_a; Path=/",
          ],
        });
        res.end();
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });
    const upstreamB = createServer((_req, res) => {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ server: "B" }));
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    const bridge = new BridgeServer({ targetServerUrl: urlA, staticDir });
    try {
      const origin = await bridge.start();

      // 1. Start OAuth on A (saves baton_oauth_state=v1, no session yet)
      const start1 = await fetch(`${origin}/api/auth/oauth/github/start`, { redirect: "manual" });
      assert.equal(start1.status, 302);
      assert.deepEqual(start1.headers.getSetCookie(), ["baton_oauth_state=v1; Path=/; Max-Age=600; HttpOnly"]);

      // 2. Switch A -> B -> A, probe /health (restores v1)
      bridge.setServerUrl(urlB);
      bridge.setServerUrl(urlA);
      const healthA = await fetch(`${origin}/health`);
      assert.equal(healthA.status, 200);
      assert.ok(healthA.headers.getSetCookie().some((c) => c.startsWith("baton_oauth_state=v1;")));

      // 3. Restart OAuth on A -> upstream issues v2; Bridge must NOT append stale v1 after v2!
      const start2 = await fetch(`${origin}/api/auth/oauth/github/start`, { redirect: "manual" });
      assert.equal(start2.status, 302);
      const start2Cookies = start2.headers.getSetCookie();
      assert.equal(start2Cookies.filter((c) => c.startsWith("baton_oauth_state=")).length, 1);
      assert.ok(start2Cookies[0]?.startsWith("baton_oauth_state=v2;"));

      // 4. Callback clears baton_oauth_state=; Max-Age=0 -> Bridge must NOT append stale v1/v2 after the clear!
      const cbRes = await fetch(`${origin}/api/auth/oauth/github/callback?code=ok`, { redirect: "manual" });
      assert.equal(cbRes.status, 302);
      const cbOauthCookies = cbRes.headers.getSetCookie().filter((c) => c.startsWith("baton_oauth_state="));
      assert.equal(cbOauthCookies.length, 1);
      assert.ok(cbOauthCookies[0]?.includes("Max-Age=0"));
    } finally {
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });
});
