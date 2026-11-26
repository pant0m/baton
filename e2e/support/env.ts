import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { randomBytes } from "node:crypto";
import { closeSync, mkdirSync, openSync } from "node:fs";
import { createRequire } from "node:module";
import { createServer } from "node:net";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { childEnv } from "./child-env";
import { host, port, serverPort, serverUrl, webPort, webUrl } from "./ports";

const root = fileURLToPath(new URL("../..", import.meta.url));
const web = resolve(root, "apps/web");
const logs = resolve(root, ".baton-dev/e2e");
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

function withLog<T>(name: string, action: (fd: number) => T): T {
  const path = join(logs, `${name}.log`);
  const fd = openSync(path, "w", 0o600);
  try {
    return action(fd);
  } catch (cause) {
    throw new Error(`${name} failed. See ${path}`, { cause });
  } finally {
    closeSync(fd);
  }
}

function run(name: string, command: string, args: string[], cwd: string, env: NodeJS.ProcessEnv) {
  withLog(name, (fd) => execFileSync(command, args, { cwd, env, stdio: ["ignore", fd, fd] }));
}

function start(name: string, command: string, args: string[], cwd: string, env: NodeJS.ProcessEnv) {
  const child = withLog(name, (fd) => spawn(command, args, {
    cwd, env, detached: true, stdio: ["ignore", fd, fd],
  }));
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

function signalGroup(pid: number, signal: NodeJS.Signals | 0) {
  try {
    process.kill(-pid, signal);
    return true;
  } catch (cause) {
    if ((cause as NodeJS.ErrnoException).code !== "ESRCH") throw cause;
    return false;
  }
}

async function stop({ pid }: ChildProcess) {
  if (!pid || !signalGroup(pid, "SIGTERM")) return;
  const deadline = Date.now() + 3000;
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
  if (serverPort === webPort) throw new Error("BATON_E2E_SERVER_PORT and BATON_E2E_WEB_PORT must differ.");
  await checkFree(serverPort, "BATON_E2E_SERVER_PORT");
  await checkFree(webPort, "BATON_E2E_WEB_PORT");
  mkdirSync(logs, { recursive: true });

  const go = process.env.GO || "go";
  const serverDir = join(root, "server");
  const serverBinary = join(logs, "server");
  const cleanEnv = childEnv();
  const serverEnv = {
    ...cleanEnv,
    BATON_DATABASE_URL: database.test,
    BATON_ENV: "development",
    BATON_HOST: host,
    BATON_PORT: String(serverPort),
    BATON_APP_URL: webUrl,
    BATON_JWT_SECRET: randomBytes(32).toString("hex"),
    BATON_DEV_VERIFICATION_CODE: "888888",
    BATON_ALLOW_SIGNUP: "true",
    BATON_ALLOWED_EMAILS: "",
    BATON_ALLOWED_EMAIL_DOMAINS: "",
    BATON_AUTH_TOKEN_TTL: "720h",
  };
  const webEnv = { ...cleanEnv, NODE_ENV: "production", BATON_API_URL: serverUrl };
  const next = createRequire(join(web, "package.json")).resolve("next/dist/bin/next");

  run("database", go, ["run", "../e2e/support/reset-db.go"], serverDir, {
    ...cleanEnv, BATON_DATABASE_URL: database.admin,
  });
  run("migrate", go, ["run", "./cmd/migrate", "up"], serverDir, serverEnv);
  run("build-server", go, ["build", "-o", serverBinary, "./cmd/server"], serverDir, cleanEnv);
  run("build-cli", go, ["build", "-o", "bin/baton", "./cmd/baton"], serverDir, cleanEnv);
  run("build-web", process.execPath, [next, "build"], web, webEnv);

  const children: ChildProcess[] = [];
  const teardown = async () => {
    await Promise.all(children.map(stop));
  };
  try {
    const server = start("server", serverBinary, [], serverDir, serverEnv);
    children.push(server.child);
    await ready(server, `${serverUrl}/health`);

    const site = start("web", process.execPath, [next, "start", "--hostname", host, "--port", String(webPort)], web, webEnv);
    children.push(site.child);
    await ready(site, webUrl);
  } catch (cause) {
    await teardown();
    throw cause;
  }
  return teardown;
}
