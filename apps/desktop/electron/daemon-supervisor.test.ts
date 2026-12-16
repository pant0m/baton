import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, describe, it } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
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
