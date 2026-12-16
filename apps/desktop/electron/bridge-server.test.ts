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
});
