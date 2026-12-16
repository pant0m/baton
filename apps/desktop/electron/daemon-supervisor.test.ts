import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, describe, it } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { BridgeServer } from "./bridge-server.ts";
import { createMemorySecretStore, DaemonSupervisor, readActiveRunCount } from "./daemon-supervisor.ts";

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

async function waitFor(predicate: () => boolean, timeoutMs = 4000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (predicate()) return;
    await delay(25);
  }
  throw new Error("Timed out waiting for condition");
}

describe("DaemonSupervisor", () => {
  const tempDirs: string[] = [];

  after(() => {
    for (const dir of tempDirs) {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("auto-provisions a PAT via /api/tokens, spawns fake baton daemon with --all-workspaces, captures redacted logs, keeps running across workspace switch, and shuts down cleanly", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const mintedToken = "bat_0123456789abcdef0123456789abcdef01234567";

    // Fake CLI built on the current Node binary so tests never touch real installed agent CLIs.
    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ args: process.argv.slice(2), cfg }) + "\\n");`,
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} secret=${cfg.token}`);',
        'process.on("SIGTERM", () => { console.log("fake-daemon shutting down"); process.exit(0); });',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const tokenRequests: Array<{
      cookie: string | undefined;
      csrf: string | string[] | undefined;
      body: { name?: string; expires_in_days?: number };
    }> = [];

    const apiServer = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ user: { id: "user-live" }, workspaces: [{ id: "ws-alpha" }, { id: "ws-beta" }] }));
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        let rawBody = "";
        req.setEncoding("utf8");
        req.on("data", (chunk: string) => {
          rawBody += chunk;
        });
        req.on("end", () => {
          tokenRequests.push({
            cookie: req.headers.cookie,
            csrf: req.headers["x-csrf-token"],
            body: JSON.parse(rawBody) as { name?: string; expires_in_days?: number },
          });
          res.writeHead(201, { "content-type": "application/json" });
          res.end(
            JSON.stringify({
              id: "00000000-0000-0000-0000-000000000001",
              name: "Baton Desktop",
              prefix: "bat_0123",
              expires_at: null,
              created_at: new Date().toISOString(),
              token: mintedToken,
            }),
          );
        });
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const port = await listenLoopback(apiServer);
    const serverUrl = `http://127.0.0.1:${port}`;
    const secretStore = createMemorySecretStore();

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 3,
      },
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
    });

    try {
      const initial = await supervisor.start();
      assert.equal(initial.status, "waiting_auth");
      assert.equal(initial.pid, null);

      // Deliver browser auth cookies + workspace ID from bridge server
      await supervisor.setAuthContext({
        sessionCookie: "sess_live",
        csrfCookie: "csrf_live",
        workspaceId: "ws-alpha",
      });

      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-alpha"));
      });

      // Verify /api/tokens was called once with session + CSRF headers
      assert.equal(tokenRequests.length, 1);
      assert.equal(tokenRequests[0]?.cookie, "baton_session=sess_live; baton_csrf=csrf_live");
      assert.equal(tokenRequests[0]?.csrf, "csrf_live");
      assert.equal(tokenRequests[0]?.body.name, "Baton Desktop (unit-host)");
      assert.equal(tokenRequests[0]?.body.expires_in_days, 90);
      assert.equal(await secretStore.getToken(serverUrl), mintedToken);

      // Verify PAT is redacted in captured ring-buffer logs
      const runningState = supervisor.getState();
      assert.equal(runningState.status, "running");
      assert.ok(typeof runningState.pid === "number" && runningState.pid > 0);
      const firstPid = runningState.pid;
      assert.ok(runningState.logs.some((line) => line.includes("bat_[REDACTED]")));
      assert.ok(runningState.logs.every((line) => !line.includes(mintedToken)));

      // Switching workspace reuses the saved PAT and keeps the running --all-workspaces child alive without restarting it
      await supervisor.setAuthContext({
        sessionCookie: "sess_live",
        csrfCookie: "csrf_live",
        workspaceId: "ws-beta",
      });

      assert.equal(supervisor.getState().status, "running");
      assert.equal(supervisor.getState().pid, firstPid);
      assert.equal(supervisor.getState().workspaceId, "ws-beta");
      assert.equal(tokenRequests.length, 1);

      // Explicit restart spawns a fresh process with updated default workspace_id
      await supervisor.restart();
      await waitFor(() => {
        const st = supervisor.getState();
        return (
          st.status === "running" &&
          st.pid !== firstPid &&
          st.logs.some((line) => line.includes("workspace=ws-beta"))
        );
      });

      assert.equal(tokenRequests.length, 1);
      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { args: string[]; cfg: { workspace_id: string; auto_update: boolean } });
      assert.equal(records.length, 2);
      assert.equal(records[0]?.cfg.workspace_id, "ws-alpha");
      assert.equal(records[0]?.cfg.auto_update, false);
      assert.ok(records[0]?.args.includes("--all-workspaces"));
      assert.equal(records[1]?.cfg.workspace_id, "ws-beta");
      assert.ok(records[1]?.args.includes("--all-workspaces"));
      assert.ok(records[1]?.args.includes("--auto-update=false"));
      assert.ok(records[1]?.args.includes("--max-concurrency"));

      await supervisor.stop();
      assert.equal(supervisor.getState().status, "stopped");
      assert.equal(supervisor.getState().pid, null);
    } finally {
      await supervisor.stop();
      await closeServer(apiServer);
    }
  });

  it("clears cached PAT on invalidateAuth and re-mints for the next signed-in account", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-logout-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const tokenAlice = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenBob = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ workspace: cfg.workspace_id, token: cfg.token }) + "\\n");`,
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const apiServer = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        const cookie = req.headers.cookie ?? "";
        const isBob = cookie.includes("sess_bob");
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({
          user: { id: isBob ? "user-bob" : "user-alice" },
          workspaces: [{ id: isBob ? "ws-bob" : "ws-alice" }],
        }));
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        const cookie = req.headers.cookie ?? "";
        const token = cookie.includes("sess_bob") ? tokenBob : tokenAlice;
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const port = await listenLoopback(apiServer);
    const serverUrl = `http://127.0.0.1:${port}`;
    const secretStore = createMemorySecretStore();
    const clearedServers: string[] = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
      onWorkspaceCleared: (url) => {
        clearedServers.push(url);
      },
    });

    try {
      await supervisor.start();
      await supervisor.setAuthContext({
        sessionCookie: "sess_alice",
        csrfCookie: "csrf_alice",
        workspaceId: "ws-alice",
      });
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-alice"));
      });
      assert.equal(await secretStore.getToken(serverUrl), tokenAlice);

      // Logout or 401 invalidates the cached PAT and stops the daemon
      await supervisor.invalidateAuth(serverUrl);
      assert.equal(supervisor.getState().status, "waiting_auth");
      assert.equal(supervisor.getState().pid, null);
      assert.equal(supervisor.getState().workspaceId, null);
      assert.equal(await secretStore.getToken(serverUrl), null);
      assert.deepEqual(clearedServers, [serverUrl]);

      // Next account signs in and receives a freshly minted PAT
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: "ws-bob",
      });
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-bob"));
      });
      assert.equal(await secretStore.getToken(serverUrl), tokenBob);

      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { workspace: string; token: string });
      assert.deepEqual(records, [
        { workspace: "ws-alice", token: tokenAlice },
        { workspace: "ws-bob", token: tokenBob },
      ]);
    } finally {
      await supervisor.stop();
      await closeServer(apiServer);
    }
  });

  it("re-mints PAT when cached token belongs to a different account than the active session, while keeping same-account renewals alive without restart", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-mismatch-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const tokenAlice = "bat_1111111111111111111111111111111111111111";
    const tokenBob = "bat_2222222222222222222222222222222222222222";
    const tokenBobRenewed = "bat_3333333333333333333333333333333333333333";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ workspace: cfg.workspace_id, token: cfg.token }) + "\\n");`,
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    let bobRevoked = false;
    let tokenMintCount = 0;

    const apiServer = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenAlice}`) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-alice" }, workspaces: [{ id: "ws-alice" }] }));
          return;
        }
        if (auth === `Bearer ${tokenBob}`) {
          if (bobRevoked) {
            res.writeHead(401, { "content-type": "application/json" });
            res.end(JSON.stringify({ error: { code: "unauthorized" } }));
            return;
          }
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" }, workspaces: [{ id: "ws-bob" }] }));
          return;
        }
        if (auth === `Bearer ${tokenBobRenewed}`) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" }, workspaces: [{ id: "ws-bob" }] }));
          return;
        }
        if (cookie.includes("sess_bob")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" }, workspaces: [{ id: "ws-bob" }] }));
          return;
        }
        res.writeHead(401, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        return;
      }

      if (req.url === "/api/tokens" && req.method === "POST") {
        tokenMintCount += 1;
        const minted = bobRevoked ? tokenBobRenewed : tokenBob;
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token: minted }));
        return;
      }

      res.writeHead(404);
      res.end();
    });

    const port = await listenLoopback(apiServer);
    const serverUrl = `http://127.0.0.1:${port}`;
    const secretStore = createMemorySecretStore();
    // Simulate a stale PAT from Alice still cached on disk while Bob is logged in
    await secretStore.setToken(serverUrl, tokenAlice);

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-alice",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
    });

    try {
      // Cold start boots on cached Alice token before browser delivers Bob's session
      await supervisor.start();
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-alice"));
      });
      const alicePid = supervisor.getState().pid;

      // Browser delivers Bob's live session cookie without a prior logout/401
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob_1",
        csrfCookie: "csrf_bob_1",
        workspaceId: "ws-bob",
      });

      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.pid !== alicePid && st.logs.some((line) => line.includes("tag=bat_2222"));
      });

      assert.equal(await secretStore.getToken(serverUrl), tokenBob);
      assert.equal(tokenMintCount, 1);
      const bobPid = supervisor.getState().pid;

      // Sliding session renewal for the SAME account (Bob) must NOT re-mint or restart the daemon
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob_2",
        csrfCookie: "csrf_bob_2",
        workspaceId: "ws-bob",
      });

      assert.equal(supervisor.getState().status, "running");
      assert.equal(supervisor.getState().pid, bobPid);
      assert.equal(tokenMintCount, 1);

      // If Bob's cached PAT gets revoked on the server, the next session check re-mints automatically
      bobRevoked = true;
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob_3",
        csrfCookie: "csrf_bob_3",
        workspaceId: "ws-bob",
      });

      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.pid !== bobPid && st.logs.some((line) => line.includes("tag=bat_3333"));
      });
      assert.equal(await secretStore.getToken(serverUrl), tokenBobRenewed);
      assert.equal(tokenMintCount, 2);

      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { workspace: string; token: string });
      assert.deepEqual(records, [
        { workspace: "ws-alice", token: tokenAlice },
        { workspace: "ws-bob", token: tokenBob },
        { workspace: "ws-bob", token: tokenBobRenewed },
      ]);
    } finally {
      await supervisor.stop();
      await closeServer(apiServer);
    }
  });

  it("B1: pauses the old daemon, preserves cached PAT, and schedules retry when session identity verification is indeterminate (HTTP 503)", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-b1-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const tokenAlice = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenBob = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ server: cfg.server_url, workspace: cfg.workspace_id, token: cfg.token }) + "\\n");`,
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    let sessionMeUnavailable = true;
    const apiServer = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenAlice}`) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-alice" }, workspaces: [{ id: "ws-alice" }] }));
          return;
        }
        if (cookie.includes("sess_bob")) {
          if (sessionMeUnavailable) {
            res.writeHead(503, { "content-type": "application/json" });
            res.end(JSON.stringify({ error: { code: "unavailable" } }));
            return;
          }
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" }, workspaces: [{ id: "ws-bob" }] }));
          return;
        }
        res.writeHead(401, { "content-type": "application/json" });
        res.end();
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token: tokenBob }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const port = await listenLoopback(apiServer);
    const serverUrl = `http://127.0.0.1:${port}`;
    const secretStore = createMemorySecretStore();
    await secretStore.setToken(serverUrl, tokenAlice);

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-alice",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 60,
      retryMaxMs: 120,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
    });

    try {
      // Cold start boots Alice's cached daemon
      await supervisor.start();
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-alice"));
      });

      // Bob's session arrives while /api/me returns 503: old Alice daemon must stop, cached PAT stays, retry is scheduled
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: "ws-bob",
      });
      assert.equal(supervisor.getState().status, "error");
      assert.equal(supervisor.getState().pid, null);
      assert.equal(await secretStore.getToken(serverUrl), tokenAlice);

      // Once 503 clears, the scheduled retry verifies mismatch, replaces PAT with Bob's, and spawns Bob's daemon
      sessionMeUnavailable = false;
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("tag=bat_bbbb"));
      });

      assert.equal(await secretStore.getToken(serverUrl), tokenBob);
      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { server: string; workspace: string; token: string });
      assert.deepEqual(records, [
        { server: serverUrl, workspace: "ws-alice", token: tokenAlice },
        { server: serverUrl, workspace: "ws-bob", token: tokenBob },
      ]);
    } finally {
      await supervisor.stop();
      await closeServer(apiServer);
    }
  });

  it("B2: switching servers mid-restart never launches Server B with Server A's PAT or workspace", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-b2-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const tokenA = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenB = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    // Fake daemon ignores immediate exit for 150ms on SIGTERM so server switch races with stopChildProcess
    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ server: cfg.server_url, workspace: cfg.workspace_id, token: cfg.token }) + "\\n");`,
        'console.log(`fake-daemon online server=${cfg.server_url} workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => { setTimeout(() => process.exit(0), 150); });',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const urlA = "https://a.invalid";
    const urlB = "https://b.invalid";
    const secretStore = createMemorySecretStore();
    await secretStore.setToken(urlA, tokenA);
    await secretStore.setToken(urlB, tokenB);
    const observedConfigsAtResolveEnv: Array<{ server_url: string; workspace_id: string; token: string }> = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl: urlA,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-a",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => {
        const cfgPath = join(extra.BATON_HOME ?? "", "config.json");
        try {
          const parsed = JSON.parse(readFileSync(cfgPath, "utf8")) as {
            server_url: string;
            workspace_id: string;
            token: string;
          };
          observedConfigsAtResolveEnv.push(parsed);
        } catch {
          // config.json may legitimately be written after resolveEnv returns.
        }
        return { ...process.env, ...extra };
      },
    });

    try {
      await supervisor.start();
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("fake-daemon online"));
      });

      // Trigger restart on A, and while A's daemon is stopping (waiting on 150ms SIGTERM handler), switch to B
      const restartPromise = supervisor.restart();
      await delay(30);
      const switchPromise = supervisor.updateConfig({ serverUrl: urlB }, "ws-b");
      await Promise.all([restartPromise, switchPromise]);

      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("tag=bat_bbbb"));
      });

      for (const observed of observedConfigsAtResolveEnv) {
        if (observed.server_url === urlB) {
          assert.equal(observed.token, tokenB);
          assert.equal(observed.workspace_id, "ws-b");
        } else {
          assert.equal(observed.server_url, urlA);
          assert.equal(observed.token, tokenA);
          assert.equal(observed.workspace_id, "ws-a");
        }
      }

      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { server: string; workspace: string; token: string });
      assert.equal(records.length, 2);
      for (const rec of records) {
        if (rec.server === urlB) {
          assert.equal(rec.token, tokenB);
          assert.equal(rec.workspace, "ws-b");
        } else {
          assert.equal(rec.server, urlA);
          assert.equal(rec.token, tokenA);
          assert.equal(rec.workspace, "ws-a");
        }
      }
      assert.deepEqual(records[records.length - 1], {
        server: urlB,
        workspace: "ws-b",
        token: tokenB,
      });
    } finally {
      await supervisor.stop();
    }
  });

  it("M1: wired BridgeServer + DaemonSupervisor server switch preserves both servers' PATs and never fires onWorkspaceCleared", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-m1-test-"));
    tempDirs.push(workDir);
    const staticDir = join(workDir, "static");
    writeFileSync(join(workDir, "dummy"), "");
    const fakeBin = join(workDir, "fake-baton");
    const tokenA = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenB = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const upstreamA = createServer((req, res) => {
      if (req.url === "/api/me") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ user: { id: "user-a" }, workspaces: [{ id: "ws-a" }] }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });
    const upstreamB = createServer((_req, res) => {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    // Async secret store that yields on deleteToken just like Electron safeStorage IPC/file writes
    const tokenMap = new Map<string, string>([
      [urlA, tokenA],
      [urlB, tokenB],
    ]);
    const secretStore = {
      async getToken(url: string) {
        return tokenMap.get(url) ?? null;
      },
      async setToken(url: string, tok: string) {
        tokenMap.set(url, tok);
      },
      async deleteToken(url: string) {
        await delay(20);
        tokenMap.delete(url);
      },
    };
    const clearedUrls: string[] = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl: urlA,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-a",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
      onWorkspaceCleared: (url) => {
        clearedUrls.push(url);
      },
    });

    // Mirror main.ts wiring verbatim
    const bridge = new BridgeServer({
      targetServerUrl: urlA,
      staticDir,
      onAuthContext: (ctx, serverUrl) => {
        void supervisor.setAuthContext(ctx, serverUrl);
      },
      onAuthInvalidated: (url) => {
        void supervisor.invalidateAuth(url);
      },
    });

    try {
      const origin = await bridge.start();
      await supervisor.start();

      // Establish active browser session on A
      await fetch(`${origin}/api/issues`, {
        headers: {
          Cookie: "baton_session=sess_a; baton_csrf=csrf_a",
          "X-Workspace-ID": "ws-a",
        },
      });
      await waitFor(() => supervisor.getState().status === "running");

      // Perform server switch in the exact order main.ts uses
      bridge.setServerUrl(urlB);
      await supervisor.updateConfig({ serverUrl: urlB }, "ws-b");

      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("tag=bat_bbbb"));
      });
      await delay(50);

      assert.equal(await secretStore.getToken(urlA), tokenA);
      assert.equal(await secretStore.getToken(urlB), tokenB);
      assert.deepEqual(clearedUrls, []);
    } finally {
      await supervisor.stop();
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  it("M2: delayed 401 from Server A token minting after switching to Server B does not clear Server B's auth", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-m2-mint-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const tokenB = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    let releaseMintA: (() => void) | undefined;
    let markMintAStarted: (() => void) | undefined;
    const mintAStarted = new Promise<void>((resolveStarted) => {
      markMintAStarted = resolveStarted;
    });

    const serverA = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ user: { id: "user-a" }, workspaces: [{ id: "ws-a" }] }));
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        releaseMintA = () => {
          res.writeHead(401, { "content-type": "application/json" });
          res.end(JSON.stringify({ error: { code: "unauthorized" } }));
        };
        markMintAStarted?.();
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const serverB = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ user: { id: "user-b" }, workspaces: [{ id: "ws-b" }] }));
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token: tokenB }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const [portA, portB] = await Promise.all([listenLoopback(serverA), listenLoopback(serverB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;
    const secretStore = createMemorySecretStore();

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl: urlA,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
    });

    try {
      await supervisor.start();

      // Start minting on Server A (will stall until released with 401)
      const setAuthAPromise = supervisor.setAuthContext({
        sessionCookie: "sess_a",
        csrfCookie: "csrf_a",
        workspaceId: "ws-a",
      });
      await mintAStarted;

      // Switch to Server B and supply B's credentials before A's 401 arrives
      const switchPromise = supervisor.updateConfig({ serverUrl: urlB }, null);
      const setAuthBPromise = supervisor.setAuthContext({
        sessionCookie: "sess_b",
        csrfCookie: "csrf_b",
        workspaceId: "ws-b",
      });

      // Now reject A's delayed /api/tokens request with 401
      releaseMintA?.();
      await Promise.all([setAuthAPromise, switchPromise, setAuthBPromise]);

      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("tag=bat_bbbb"));
      });
      assert.equal(supervisor.getState().workspaceId, "ws-b");
      assert.equal(await secretStore.getToken(urlB), tokenB);
    } finally {
      await supervisor.stop();
      await closeServer(serverA);
      await closeServer(serverB);
    }
  });

  it("M3: switching to Bob before Bob selects a workspace clears Alice's workspace and never pairs Bob's PAT with Alice's workspace", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-m3-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const tokenAlice = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenBob = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ workspace: cfg.workspace_id, token: cfg.token }) + "\\n");`,
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const apiServer = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenAlice}`) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-alice" }, workspaces: [{ id: "ws-alice" }] }));
          return;
        }
        if (cookie.includes("sess_bob")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" }, workspaces: [{ id: "ws-bob" }] }));
          return;
        }
        res.writeHead(401);
        res.end();
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token: tokenBob }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const port = await listenLoopback(apiServer);
    const serverUrl = `http://127.0.0.1:${port}`;
    const secretStore = createMemorySecretStore();
    await secretStore.setToken(serverUrl, tokenAlice);
    const clearedServers: string[] = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-alice",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
      onWorkspaceCleared: (url) => {
        clearedServers.push(url);
      },
    });

    try {
      // Cold start boots Alice's daemon
      await supervisor.start();
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-alice"));
      });

      // Bob's session arrives with NO csrf and NO workspace yet
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: null,
        workspaceId: null,
      });

      assert.equal(supervisor.getState().status, "waiting_auth");
      assert.equal(supervisor.getState().pid, null);
      assert.equal(supervisor.getState().workspaceId, null);
      assert.equal(await secretStore.getToken(serverUrl), null);
      assert.deepEqual(clearedServers, [serverUrl]);

      // Even after Bob gets a CSRF cookie without selecting a workspace yet, supervisor waits instead of using ws-alice
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: null,
      });
      assert.equal(supervisor.getState().status, "waiting_auth");
      assert.equal(supervisor.getState().workspaceId, null);

      // Once Bob selects ws-bob, Bob's PAT is minted and launched with ws-bob
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: "ws-bob",
      });
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("tag=bat_bbbb"));
      });

      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { workspace: string; token: string });
      assert.deepEqual(records, [
        { workspace: "ws-alice", token: tokenAlice },
        { workspace: "ws-bob", token: tokenBob },
      ]);
    } finally {
      await supervisor.stop();
      await closeServer(apiServer);
    }
  });

  it("M3-round2: rejects stale Alice workspaceId sent by Bob even after Alice's PAT was deleted, and never persists unverified workspaces", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-m3-r2-test-"));
    tempDirs.push(workDir);

    const fakeBin = join(workDir, "fake-baton");
    const markerPath = join(workDir, "spawn-records.jsonl");
    const tokenAlice = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenBob = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { appendFileSync, readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        `appendFileSync(${JSON.stringify(markerPath)}, JSON.stringify({ workspace: cfg.workspace_id, token: cfg.token }) + "\\n");`,
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const bobWorkspaces = [{ id: "ws-bob" }];
    let mintCount = 0;

    const apiServer = createServer((req, res) => {
      if (req.url === "/api/me" && req.method === "GET") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenAlice}`) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-alice" }, workspaces: [{ id: "ws-alice" }] }));
          return;
        }
        if (auth === `Bearer ${tokenBob}` || cookie.includes("sess_bob")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" }, workspaces: bobWorkspaces }));
          return;
        }
        res.writeHead(401);
        res.end();
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        mintCount += 1;
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token: tokenBob }));
        return;
      }
      res.writeHead(404);
      res.end();
    });

    const port = await listenLoopback(apiServer);
    const serverUrl = `http://127.0.0.1:${port}`;
    const secretStore = createMemorySecretStore();
    await secretStore.setToken(serverUrl, tokenAlice);
    const discoveredWorkspaces: string[] = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-alice",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
      onWorkspaceDiscovered: (_url, wsId) => {
        discoveredWorkspaces.push(wsId);
      },
    });

    try {
      await supervisor.start();
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("workspace=ws-alice"));
      });

      // Step 1: Bob signs in with no workspace -> Alice's PAT deleted, workspace cleared, waiting_auth
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: null,
      });
      assert.equal(supervisor.getState().status, "waiting_auth");
      assert.equal(await secretStore.getToken(serverUrl), null);

      // Step 2: Bob's next request carries stale ws-alice -> must be REJECTED (no mint, no launch, not persisted!)
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: "ws-alice",
      });
      assert.equal(supervisor.getState().status, "waiting_auth");
      assert.equal(supervisor.getState().workspaceId, null);
      assert.equal(mintCount, 0);
      assert.equal(await secretStore.getToken(serverUrl), null);
      assert.deepEqual(discoveredWorkspaces, []);

      // Step 3: Bob selects his real workspace ws-bob -> accepted, persisted, minted, launched
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: "ws-bob",
      });
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.logs.some((line) => line.includes("tag=bat_bbbb"));
      });
      assert.deepEqual(discoveredWorkspaces, ["ws-bob"]);

      // Step 4: Bob creates a brand-new workspace ws-bob-2 mid-session -> re-check /api/me accepts it
      bobWorkspaces.push({ id: "ws-bob-2" });
      await supervisor.setAuthContext({
        sessionCookie: "sess_bob",
        csrfCookie: "csrf_bob",
        workspaceId: "ws-bob-2",
      });
      assert.equal(supervisor.getState().status, "running");
      assert.equal(supervisor.getState().workspaceId, "ws-bob-2");
      assert.deepEqual(discoveredWorkspaces, ["ws-bob", "ws-bob-2"]);

      const records = readFileSync(markerPath, "utf8")
        .trim()
        .split("\n")
        .map((line) => JSON.parse(line) as { workspace: string; token: string });
      assert.deepEqual(records, [
        { workspace: "ws-alice", token: tokenAlice },
        { workspace: "ws-bob", token: tokenBob },
      ]);
    } finally {
      await supervisor.stop();
      await closeServer(apiServer);
    }
  });

  it("M1-round2: wired BridgeServer + DaemonSupervisor isolates cookies across B -> A -> B switch even when browser replays A's cookies", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-m1-r2-test-"));
    tempDirs.push(workDir);
    const staticDir = join(workDir, "static");
    writeFileSync(join(workDir, "dummy"), "");
    const fakeBin = join(workDir, "fake-baton");
    const tokenA = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenB = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const bSeenCookies: string[] = [];
    const upstreamA = createServer((req, res) => {
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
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
      if (req.url === "/api/me") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenA}` || cookie.includes("baton_session=sess_a")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-a" }, workspaces: [{ id: "ws-a" }] }));
          return;
        }
        res.writeHead(401);
        res.end();
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const upstreamB = createServer((req, res) => {
      bSeenCookies.push(req.headers.cookie ?? "");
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
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenB}` || cookie.includes("baton_session=sess_b")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-b" }, workspaces: [{ id: "ws-b" }] }));
          return;
        }
        res.writeHead(401);
        res.end();
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    const secretStore = createMemorySecretStore();
    await secretStore.setToken(urlA, tokenA);
    await secretStore.setToken(urlB, tokenB);
    const clearedUrls: string[] = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl: urlB,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-b",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
      onWorkspaceCleared: (url) => {
        clearedUrls.push(url);
      },
    });

    const bridge = new BridgeServer({
      targetServerUrl: urlB,
      staticDir,
      onAuthContext: (ctx, serverUrl) => {
        void supervisor.setAuthContext(ctx, serverUrl);
      },
      onAuthInvalidated: (url) => {
        void supervisor.invalidateAuth(url);
      },
    });

    try {
      const origin = await bridge.start();
      await supervisor.start();

      // 1. User signs in on B
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);
      await waitFor(() => supervisor.getState().status === "running");

      // 2. Switch to A and sign in on A
      bridge.setServerUrl(urlA);
      await supervisor.updateConfig({ serverUrl: urlA }, "ws-a");
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);
      await waitFor(() => supervisor.getState().logs.some((l) => l.includes("tag=bat_aaaa")));

      // 3. Switch back to B, and browser replays A's cookies on the first /api/me request
      bridge.setServerUrl(urlB);
      await supervisor.updateConfig({ serverUrl: urlB }, "ws-b");
      const firstMeOnB = await fetch(`${origin}/api/me`, {
        headers: { Cookie: "baton_session=sess_a; baton_csrf=csrf_a" },
      });
      assert.equal(firstMeOnB.status, 200);
      await waitFor(() => supervisor.getState().status === "running" && supervisor.getState().logs.some((l) => l.includes("tag=bat_bbbb")));

      // Server B must never have seen sess_a or csrf_a, and neither server's PAT or workspace was cleared
      for (const seen of bSeenCookies) {
        assert.doesNotMatch(seen, /sess_a|csrf_a/);
      }
      assert.equal(await secretStore.getToken(urlA), tokenA);
      assert.equal(await secretStore.getToken(urlB), tokenB);
      assert.deepEqual(clearedUrls, []);
    } finally {
      await supervisor.stop();
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  it("Round 3 Blocker + M3: ignores auth context from another server during switch window, and treats missing workspaces or 503 session /api/me during PAT 401 as indeterminate", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-r3-test-"));
    tempDirs.push(workDir);
    const staticDir = join(workDir, "static");
    writeFileSync(join(workDir, "dummy"), "");
    const fakeBin = join(workDir, "fake-baton");
    const tokenA = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenB = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";
    const tokenBob = "bat_cccccccccccccccccccccccccccccccccccccccc";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const serverASeenCookies: string[] = [];
    let aMeMode: "normal" | "missing_workspaces" | "pat401_session503" = "normal";
    let aMintCount = 0;

    const upstreamA = createServer((req, res) => {
      if (req.headers.cookie) {
        serverASeenCookies.push(req.headers.cookie);
      }
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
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
      if (req.url === "/api/me") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (aMeMode === "missing_workspaces" && cookie.includes("sess_bob")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-bob" } }));
          return;
        }
        if (aMeMode === "pat401_session503") {
          if (auth === `Bearer ${tokenA}`) {
            res.writeHead(401, { "content-type": "application/json" });
            res.end(JSON.stringify({ error: { code: "unauthorized" } }));
            return;
          }
          if (cookie.includes("sess_bob")) {
            res.writeHead(503, { "content-type": "application/json" });
            res.end(JSON.stringify({ error: { code: "unavailable" } }));
            return;
          }
        }
        if (auth === `Bearer ${tokenA}` || cookie.includes("sess_a")) {
          res.writeHead(200, { "content-type": "application/json" });
          res.end(JSON.stringify({ user: { id: "user-a" }, workspaces: [{ id: "ws-a" }] }));
          return;
        }
        res.writeHead(401);
        res.end();
        return;
      }
      if (req.url === "/api/tokens" && req.method === "POST") {
        aMintCount += 1;
        res.writeHead(201, { "content-type": "application/json" });
        res.end(JSON.stringify({ token: tokenBob }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const upstreamB = createServer((req, res) => {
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
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ user: { id: "user-b" }, workspaces: [{ id: "ws-b" }] }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true }));
    });

    const [portA, portB] = await Promise.all([listenLoopback(upstreamA), listenLoopback(upstreamB)]);
    const urlA = `http://127.0.0.1:${portA}`;
    const urlB = `http://127.0.0.1:${portB}`;

    const secretStore = createMemorySecretStore();
    await secretStore.setToken(urlA, tokenA);
    await secretStore.setToken(urlB, tokenB);
    const discovered: string[] = [];

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl: urlB,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-b",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 500,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
      onWorkspaceDiscovered: (_url, wsId) => discovered.push(wsId),
    });

    const bridge = new BridgeServer({
      targetServerUrl: urlB,
      staticDir,
      onAuthContext: (ctx, serverUrl) => {
        void supervisor.setAuthContext(ctx, serverUrl);
      },
      onAuthInvalidated: (url) => {
        void supervisor.invalidateAuth(url);
      },
    });

    try {
      const origin = await bridge.start();
      await supervisor.start();

      // 1. Log into B, then switch both Bridge and Supervisor to A and log into A
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);
      bridge.setServerUrl(urlA);
      await supervisor.updateConfig({ serverUrl: urlA }, "ws-a");
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);
      await waitFor(() => supervisor.getState().status === "running");

      // 2. Round 3 Blocker: Bridge switches to B BEFORE Supervisor switches to B; a request triggers B's cookie restore.
      // Supervisor (still pointing to A) MUST ignore B's authContext and NEVER send sess_b to Server A or delete tokenA!
      bridge.setServerUrl(urlB);
      assert.equal((await fetch(`${origin}/api/probe`)).status, 200);
      await delay(80);
      for (const seen of serverASeenCookies) {
        assert.doesNotMatch(seen, /sess_b/);
      }
      assert.equal(await secretStore.getToken(urlA), tokenA);

      // 3. Round 3 M3 case 1: PAT returns 401 while browser session /api/me returns 503 -> must treat as indeterminate (error, no mint, no workspace persist)
      discovered.length = 0;
      aMeMode = "pat401_session503";
      await supervisor.setAuthContext(
        { sessionCookie: "sess_bob", csrfCookie: "csrf_bob", workspaceId: "ws-a" },
        urlA,
      );
      assert.equal(supervisor.getState().status, "error");
      assert.equal(aMintCount, 0);
      assert.deepEqual(discovered, []);

      // 4. Round 3 M3 case 2: /api/me returns valid user but omits workspaces[] -> must treat as indeterminate (not allow ws-a or mint)
      await secretStore.deleteToken(urlA);
      aMeMode = "missing_workspaces";
      await supervisor.setAuthContext(
        { sessionCookie: "sess_bob_2", csrfCookie: "csrf_bob_2", workspaceId: "ws-a" },
        urlA,
      );
      assert.equal(supervisor.getState().status, "error");
      assert.equal(aMintCount, 0);
      assert.deepEqual(discovered, []);
    } finally {
      await supervisor.stop();
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });

  it("Round 4 M2: keeps remembered workspace and running daemon when first /api/me after switching back performs same-account sliding renewal", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-supervisor-r4-m2-test-"));
    tempDirs.push(workDir);
    const staticDir = join(workDir, "static");
    writeFileSync(join(workDir, "dummy"), "");
    const fakeBin = join(workDir, "fake-baton");
    const tokenA = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const tokenB = "bat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { readFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const home = process.env.BATON_HOME || "";',
        'const cfg = JSON.parse(readFileSync(join(home, "config.json"), "utf8"));',
        'console.log(`fake-daemon online workspace=${cfg.workspace_id} tag=${cfg.token.slice(0, 8)}`);',
        'process.on("SIGTERM", () => process.exit(0));',
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    let renewNextMeOnA = false;
    const upstreamA = createServer((req, res) => {
      if (req.url === "/api/auth/verify-code" && req.method === "POST") {
        res.writeHead(200, {
          "content-type": "application/json",
          "set-cookie": [
            "baton_session=sess_a_l3; Path=/; HttpOnly",
            "baton_csrf=csrf_a_c3; Path=/",
          ],
        });
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === "/api/me") {
        const auth = req.headers.authorization ?? "";
        const cookie = req.headers.cookie ?? "";
        if (auth === `Bearer ${tokenA}` || cookie.includes("sess_a_l3") || cookie.includes("sess_a_r3")) {
          const headers: Record<string, string | string[]> = { "content-type": "application/json" };
          if (renewNextMeOnA && cookie.includes("sess_a_l3")) {
            renewNextMeOnA = false;
            headers["set-cookie"] = [
              "baton_session=sess_a_r3; Path=/; HttpOnly",
              "baton_csrf=csrf_a_c3; Path=/",
            ];
          }
          res.writeHead(200, headers);
          res.end(JSON.stringify({ user: { id: "user-a" }, workspaces: [{ id: "ws-a" }] }));
          return;
        }
        res.writeHead(401);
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

    const secretStore = createMemorySecretStore();
    await secretStore.setToken(urlA, tokenA);
    await secretStore.setToken(urlB, tokenB);

    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: {
        serverUrl: urlA,
        daemonEnabled: true,
        machineName: "test-mac",
        browseRoot: workDir,
        maxConcurrency: 2,
      },
      initialWorkspaceId: "ws-a",
      secretStore,
      binaryPath: fakeBin,
      hostname: "unit-host",
      retryBaseMs: 50,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
    });

    const bridge = new BridgeServer({
      targetServerUrl: urlA,
      staticDir,
      onAuthContext: (ctx, serverUrl) => {
        void supervisor.setAuthContext(ctx, serverUrl);
      },
      onAuthInvalidated: (url) => {
        void supervisor.invalidateAuth(url);
      },
    });

    try {
      const origin = await bridge.start();
      await supervisor.start();

      // Sign in on A so Bridge caches sess_a_l3
      assert.equal((await fetch(`${origin}/api/auth/verify-code`, { method: "POST" })).status, 200);
      await waitFor(() => supervisor.getState().status === "running");

      // Switch A -> B -> A with remembered workspace ws-a
      bridge.setServerUrl(urlB);
      await supervisor.updateConfig({ serverUrl: urlB }, "ws-b");
      bridge.setServerUrl(urlA);
      await supervisor.updateConfig({ serverUrl: urlA }, "ws-a");
      await waitFor(() => {
        const st = supervisor.getState();
        return st.status === "running" && st.workspaceId === "ws-a";
      });
      const pidBeforeRenewal = supervisor.getState().pid;

      // First /api/me on A (no X-Workspace-ID header!) triggers same-account sliding renewal l3 -> r3
      renewNextMeOnA = true;
      const meRes = await fetch(`${origin}/api/me`);
      assert.equal(meRes.status, 200);
      await delay(100);

      // Daemon must stay running with ws-a and unchanged PAT (must NOT drop into waiting_auth or lose ws-a!)
      assert.equal(supervisor.getState().status, "running");
      assert.equal(supervisor.getState().workspaceId, "ws-a");
      assert.equal(supervisor.getState().pid, pidBeforeRenewal);
      assert.equal(await secretStore.getToken(urlA), tokenA);
    } finally {
      await supervisor.stop();
      await bridge.stop();
      await closeServer(upstreamA);
      await closeServer(upstreamB);
    }
  });
});

describe("readActiveRunCount", () => {
  it("trusts only a well-formed report from the given process", () => {
    const dir = mkdtempSync(join(tmpdir(), "baton-run-activity-test-"));
    try {
      const file = join(dir, "run-activity.json");
      assert.equal(readActiveRunCount(file, 4242), 0, "missing file");
      const report = (fields: Record<string, unknown>) =>
        writeFileSync(file, JSON.stringify({ pid: 4242, active_runs: 3, updated_at: "2026-12-05T08:00:00Z", ...fields }));
      report({});
      assert.equal(readActiveRunCount(file, 4242), 3);
      assert.equal(readActiveRunCount(file, 4243), 0, "a report from an earlier daemon process");
      for (const activeRuns of [0, -1, 1.5, "2", null]) {
        report({ active_runs: activeRuns });
        assert.equal(readActiveRunCount(file, 4242), 0, `active_runs ${JSON.stringify(activeRuns)}`);
      }
      writeFileSync(file, "{");
      assert.equal(readActiveRunCount(file, 4242), 0, "unreadable JSON");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
