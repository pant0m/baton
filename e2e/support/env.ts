import { execFileSync, spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { closeSync, mkdirSync, mkdtempSync, openSync, readFileSync, rmSync } from "node:fs";
import { createRequire } from "node:module";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { childEnv } from "./child-env";
import { host, port, serverPort, serverUrl, webPort, webUrl } from "./ports";

const root = fileURLToPath(new URL("../..", import.meta.url));
const web = resolve(root, "apps/web");
const logs = resolve(root, ".baton-e2e");
function databaseURLs() {
  let configured: URL | undefined;
  if (process.env.BATON_DATABASE_URL) {
    try {
      configured = new URL(process.env.BATON_DATABASE_URL);
    } catch {
      throw new Error("BATON_DATABASE_URL must be a PostgreSQL URL.");
    }
    if (configured.protocol !== "postgres:" && configured.protocol !== "postgresql:") {
      throw new Error("BATON_DATABASE_URL must be a PostgreSQL URL.");
    }
  }
  const dbHost = configured?.hostname.toLowerCase() || host;
  if (!["127.0.0.1", "localhost", "[::1]"].includes(dbHost)) {
    throw new Error("BATON_DATABASE_URL must use a loopback host because the end-to-end tests recreate baton_e2e.");
  }
  const dbPort = configured?.port || port("BATON_DB_PORT", 5433);
  const admin = new URL(`postgres://baton:baton@${dbHost}:${dbPort}/postgres?sslmode=disable`);
  const test = new URL("/baton_e2e", admin);
  test.search = admin.search;
  return { admin: admin.href, test: test.href };
}

async function checkFree(port: number, variable: string) {
  const socket = createServer();
  try {
    await new Promise<void>((done, reject) => {
      socket.once("error", reject);
      socket.listen(port, host, done);
    });
  } catch (cause) {
    throw new Error(`Cannot bind ${host}:${port}. Free the port or set ${variable}.`, { cause });
  }
  await new Promise<void>((done, reject) => {
    socket.close((error) => error ? reject(error) : done());
  });
}

function withLog<T>(name: string, action: (fd: number) => T, append = false): T {
  const path = join(logs, `${name}.log`);
  const fd = openSync(path, append ? "a" : "w", 0o600);
  try {
    return action(fd);
  } catch (cause) {
    throw new Error(`${name} failed. See ${path}`, { cause });
  } finally {
    closeSync(fd);
  }
}

function runAsync(name: string, command: string, args: string[], cwd: string, env: NodeJS.ProcessEnv, append = false): Promise<void> {
  const path = join(logs, `${name}.log`);
  const fd = openSync(path, append ? "a" : "w", 0o600);
  return new Promise<void>((resolvePromise, reject) => {
    const child = spawn(command, args, { cwd, env, stdio: ["ignore", fd, fd] });
    const done = (error?: Error) => {
      closeSync(fd);
      if (error) reject(new Error(`${name} failed. See ${path}`, { cause: error }));
      else resolvePromise();
    };
    child.on("error", done);
    child.on("close", (code, signal) => {
      if (code === 0) done();
      else done(new Error(`${command} exited with ${signal ? `signal ${signal}` : `code ${String(code)}`}`));
    });
  });
}

function canSkipWebBuild(webDir: string, expectedApiUrl: string): boolean {
  if (process.env.BATON_E2E_SKIP_BUILD !== "1") return false;
  try {
    const manifest = JSON.parse(readFileSync(join(webDir, ".next/routes-manifest.json"), "utf8")) as {
      rewrites?:
        | { beforeFiles?: { destination?: string }[]; afterFiles?: { destination?: string }[]; fallback?: { destination?: string }[] }
        | { destination?: string }[];
    };
    const rules = Array.isArray(manifest.rewrites)
      ? manifest.rewrites
      : [
        ...(manifest.rewrites?.beforeFiles ?? []),
        ...(manifest.rewrites?.afterFiles ?? []),
        ...(manifest.rewrites?.fallback ?? []),
      ];
    return rules.some(rule => rule.destination?.startsWith(`${expectedApiUrl}/api/`));
  } catch {
    return false;
  }
}

function start(name: string, command: string, args: string[], cwd: string, env: NodeJS.ProcessEnv, append = false) {
  const child = withLog(name, (fd) => spawn(command, args, {
    cwd, env, detached: true, stdio: ["ignore", fd, fd],
  }), append);
  let launchError: Error | undefined;
  child.on("error", (error) => { launchError = error; });
  return { child, name, launchError: () => launchError };
}

async function ready(service: ReturnType<typeof start>, url: string) {
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    if (service.launchError() || service.child.exitCode !== null || service.child.signalCode !== null) break;
    const response = await fetch(url, { signal: AbortSignal.timeout(1000) }).catch(() => undefined);
    await response?.body?.cancel();
    if (response?.ok) return;
    await delay(200);
  }
  throw new Error(`${service.name} did not become ready at ${url}. See ${join(logs, `${service.name}.log`)}`, {
    cause: service.launchError(),
  });
}

export function signalGroup(pid: number, signal: NodeJS.Signals | 0) {
  try {
    process.kill(-pid, signal);
    return true;
  } catch (cause) {
    const code = (cause as NodeJS.ErrnoException).code;
    if (code === "ESRCH") return false;
    if (code === "EPERM" && process.platform === "darwin") {
      // During Darwin process-group teardown the last member may already be
      // a zombie. Verify that nothing can still run before accepting the exit.
      const rows = execFileSync("/bin/ps", ["-axo", "pgid=,stat="], { encoding: "utf8" });
      const live = rows.split("\n").some(row => {
        const [group, state] = row.trim().split(/\s+/u);
        return group === String(pid) && state && !state.startsWith("Z");
      });
      if (!live) return false;
    }
    throw cause;
  }
}

export async function stopProcessGroup(pid: number | undefined, graceMs = 3000) {
  if (!pid || !signalGroup(pid, "SIGTERM")) return;
  const deadline = Date.now() + graceMs;
  while (signalGroup(pid, 0)) {
    if (Date.now() >= deadline) {
      signalGroup(pid, "SIGKILL");
      return;
    }
    await delay(50);
  }
}

export default async function setup() {
  const database = databaseURLs();
  const mode = process.env.BATON_E2E_WEB_MODE ?? "production";
  if (mode !== "production" && mode !== "development") {
    throw new Error("BATON_E2E_WEB_MODE must be production or development.");
  }
  if (serverPort === webPort) throw new Error("BATON_E2E_SERVER_PORT and BATON_E2E_WEB_PORT must differ.");
  await checkFree(serverPort, "BATON_E2E_SERVER_PORT");
  await checkFree(webPort, "BATON_E2E_WEB_PORT");
  mkdirSync(logs, { recursive: true });

  const go = process.env.GO || "go";
  const serverDir = join(root, "server");
  const serverBinary = join(logs, "server");
  const resetBinary = join(logs, "reset-db");
  const cleanEnv = { ...childEnv(), GOPROXY: "off", GOSUMDB: "off", GOTOOLCHAIN: "local" };
  const next = createRequire(join(web, "package.json")).resolve("next/dist/bin/next");
  const runtime = mkdtempSync(join(tmpdir(), "baton-e2e-"));
  const serverEnv: NodeJS.ProcessEnv = {
    ...cleanEnv,
    BATON_DATABASE_URL: database.test,
    BATON_STORAGE_DIR: join(runtime, "storage"),
    BATON_ENV: "development",
    BATON_HOST: host,
    BATON_PORT: String(serverPort),
    BATON_APP_URL: webUrl,
    BATON_ALLOWED_ORIGINS: "",
    BATON_JWT_SECRET: randomBytes(32).toString("hex"),
    BATON_DEV_VERIFICATION_CODE: "888888",
    BATON_ALLOW_SIGNUP: "true",
    BATON_ALLOWED_EMAILS: "",
    BATON_ALLOWED_EMAIL_DOMAINS: "",
    BATON_AUTH_TOKEN_TTL: "720h",
    BATON_ASSIST_LLM_BASE_URL: "",
    BATON_ASSIST_LLM_MODEL: "",
    BATON_ASSIST_LLM_API_KEY: "",
  };
  const webEnv: NodeJS.ProcessEnv = {
    ...cleanEnv, NODE_ENV: mode, BATON_API_URL: serverUrl, NEXT_TELEMETRY_DISABLED: "1",
  };
  delete webEnv.NEXT_PUBLIC_BATON_REALTIME_URL;

  let server: ReturnType<typeof start> | undefined;
  let site: ReturnType<typeof start> | undefined;
  const livePort = port("BATON_E2E_COLLAB_PORT", 28121);
  const internalPort = port("BATON_E2E_INTERNAL_PORT", 28122);
  const secret = randomBytes(32).toString("hex");
  let collab: ReturnType<typeof start> | undefined;
  async function startCollab() {
    await checkFree(livePort, "BATON_E2E_COLLAB_PORT");
    collab = start("collab", process.execPath, ["apps/collab/dist/collab.cjs"], root, {
      ...cleanEnv, BATON_COLLAB_INTERNAL_URL: "http://" + host + ":" + internalPort,
      BATON_COLLAB_STATE_DIR: join(runtime, "collab"), BATON_COLLAB_SECRET: secret,
      BATON_COLLAB_MAX_CONNECTIONS: "1", BATON_COLLAB_MAX_DOCS: "1",
      BATON_COLLAB_HOST: host, BATON_COLLAB_PORT: String(livePort),
    }, true);
  }
  let restarting = false;
  const startServer = async () => {
    server = start("server", serverBinary, [], serverDir, serverEnv, restarting);
    restarting = true;
    try {
      await ready(server, `${serverUrl}/health`);
    } catch (cause) {
      await stopServer();
      throw cause;
    }
  };
  const stopServer = async () => {
    if (!server) return;
    await stopProcessGroup(server.child.pid);
    server = undefined;
  };
  const control = createServer({ allowHalfOpen: true }, socket => {
    socket.setEncoding("utf8");
    let command = "";
    socket.on("data", chunk => { command += chunk; });
    socket.on("error", () => socket.destroy());
    socket.on("end", async () => {
      try {
        if (command === "enable-live") {
          await checkFree(internalPort, "BATON_E2E_INTERNAL_PORT");
          await stopServer();
          Object.assign(serverEnv, {
            BATON_COLLAB_INTERNAL_ADDR: host + ":" + internalPort,
            BATON_COLLAB_URL: "http://" + host + ":" + livePort, BATON_COLLAB_SECRET: secret,
          });
          await startServer();
          await startCollab();
        } else if (command === "disable-live") {
          await stopProcessGroup(collab?.child.pid);
          collab = undefined;
          await stopServer();
          delete serverEnv.BATON_COLLAB_URL;
          delete serverEnv.BATON_COLLAB_SECRET;
          await startServer();
        } else if (command === "kill-live" && collab?.child.pid) {
          const child = collab.child;
          await new Promise<void>((resolve, reject) => {
            child.once("exit", () => resolve());
            if (!child.kill("SIGKILL")) reject(new Error("Collaboration process already exited"));
          });
          collab = undefined;
        } else if (command === "start-live" && !collab) await startCollab();
        else if (command === "stop") await stopServer();
        else if (command === "start") {
          if (!server) await startServer();
        } else if (command.startsWith("member ") || command.startsWith("expire-runtime ") || command.startsWith("reset-epoch ") || command.startsWith("oversize ") || command.startsWith("oversize-word ")) {
          const args = command.split(" ");
          if (args.length !== 3) throw new Error("Expected a workspace ID and a row ID");
          await runAsync("fixture", resetBinary, args, serverDir, {
            ...cleanEnv, BATON_DATABASE_URL: database.test,
          }, true);
        } else throw new Error("Invalid server lifecycle command");
        socket.end("ok");
      } catch (err) {
        console.error("End-to-end fixture command failed", command.split(" ")[0], err);
        socket.end("failed");
      }
    });
  });
  const teardown = async () => {
    try {
      if (control.listening) {
        await new Promise<void>(resolve => control.close(() => resolve()));
      }
      await Promise.all([stopServer(), stopProcessGroup(site?.child.pid), stopProcessGroup(collab?.child.pid)]);
    } finally {
      rmSync(runtime, { recursive: true, force: true });
    }
  };
  try {
    const prepareDatabase = async () => {
      await runAsync("build-reset-db", go, ["build", "-o", resetBinary, "../e2e/support/reset-db.go"], serverDir, cleanEnv);
      await runAsync("database", resetBinary, [], serverDir, {
        ...cleanEnv, BATON_DATABASE_URL: database.admin,
      });
      await runAsync("migrate", go, ["run", "./cmd/migrate", "up"], serverDir, serverEnv);
    };
    const buildSteps: Promise<void>[] = [
      prepareDatabase(),
      runAsync("build-server", go, ["build", "-o", serverBinary, "./cmd/server"], serverDir, cleanEnv),
      runAsync("build-cli", go, ["build", "-o", "bin/baton", "./cmd/baton"], serverDir, cleanEnv),
    ];
    if (mode === "production" && !canSkipWebBuild(web, serverUrl)) {
      buildSteps.push(runAsync("build-web", process.execPath, [next, "build"], web, webEnv));
    }
    await Promise.all(buildSteps);

    site = start("web", process.execPath, [next, mode === "production" ? "start" : "dev", "--hostname", host, "--port", String(webPort)], web, webEnv);
    await Promise.all([startServer(), ready(site, webUrl)]);

    const socketPath = join(runtime, "ctl");
    await new Promise<void>((resolve, reject) => {
      control.once("error", reject);
      control.listen(socketPath, resolve);
    });
    process.env.BATON_E2E_CONTROL = socketPath;
  } catch (cause) {
    await teardown();
    throw cause;
  }
  return teardown;
}
