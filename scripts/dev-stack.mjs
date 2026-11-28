import { spawn, spawnSync } from "node:child_process";
import console from "node:console";
import { closeSync, mkdirSync, openSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import process from "node:process";
import { setTimeout as delay } from "node:timers/promises";
import { URL } from "node:url";

const nodeMajor = Number(process.versions.node.split(".")[0]);
if (nodeMajor < 22) {
  console.error(
    `Baton needs Node.js 22 or newer, but ${process.execPath} is ${process.version}.\n` +
      "Install Node 22 (see .node-version) and put it first on PATH, then run this command again.",
  );
  process.exit(1);
}

const directory = ".baton-dev";
const { BATON_HOST, BATON_PORT, BATON_API_URL, BATON_WEB_PORT, BATON_DATABASE_URL, BATON_DB_PORT, BATON_DEV_GO } = process.env;
const webHost = "127.0.0.1";
const webUrl = `http://${webHost}:${BATON_WEB_PORT}`;
const services = ["server", "web"];

function run(command, args, { cwd, capture = false } = {}) {
  const result = spawnSync(command, args, { cwd, encoding: "utf8", stdio: capture ? ["ignore", "pipe", "inherit"] : "inherit" });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} ${args.join(" ")} exited with ${result.status}`);
  return result.stdout?.trim();
}

function readState(file) {
  try {
    return readFileSync(`${directory}/${file}`, "utf8").trim();
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
    return "";
  }
}

function processStart(pid) {
  return spawnSync("ps", ["-p", String(pid), "-o", "lstart="], { encoding: "utf8" }).stdout?.trim();
}

function runningPid(name) {
  const [pidText, start] = readState(`${name}.pid`).split("\n");
  const pid = Number(pidText);
  return Number.isSafeInteger(pid) && pid > 1 && start && processStart(pid) === start ? pid : null;
}

function runningDatabase() {
  return run("docker", ["compose", "ps", "--status", "running", "-q", "postgres"], { capture: true });
}

async function checkFreePort(host, port) {
  const socket = createServer();
  await new Promise((resolve, reject) => {
    socket.once("error", reject);
    socket.listen(Number(port), host, resolve);
  });
  await new Promise((resolve) => socket.close(resolve));
}

async function launch(name, command, args) {
  const log = openSync(`${directory}/${name}.log`, "a");
  try {
    const child = spawn(command, args, { detached: true, stdio: ["ignore", log, log] });
    await new Promise((resolve, reject) => {
      child.once("spawn", resolve);
      child.once("error", reject);
    });
    child.unref();
    const start = processStart(child.pid);
    if (!start) throw new Error(`${name} exited during launch. See ${directory}/${name}.log`);
    writeFileSync(`${directory}/${name}.pid`, `${child.pid}\n${start}\n`);
  } finally {
    closeSync(log);
  }
}

async function waitForHttp(name, url) {
  for (let attempt = 0; attempt < 60; attempt += 1) {
    if (!runningPid(name)) break;
    try {
      const response = await globalThis.fetch(url, { redirect: "manual", signal: globalThis.AbortSignal.timeout(2000) });
      await response.body?.cancel();
      if (response.ok) return;
    } catch {
      // The listener or the first Next.js build can still be starting.
    }
    await delay(250);
  }
  throw new Error(`${name} did not become ready at ${url}. See ${directory}/${name}.log`);
}

function signalGroup(pid, signal) {
  try {
    process.kill(-pid, signal);
    return true;
  } catch (error) {
    if (error.code !== "ESRCH") throw error;
    return false;
  }
}

async function stop(name) {
  const pid = runningPid(name);
  if (pid && signalGroup(pid, "SIGTERM")) {
    for (let attempt = 0; attempt < 20 && signalGroup(pid, 0); attempt += 1) {
      await delay(100);
    }
    signalGroup(pid, "SIGKILL");
  }
  rmSync(`${directory}/${name}.pid`, { force: true });
}

function stopDatabase() {
  const owned = readState("postgres.id");
  if (owned && owned === runningDatabase()) run("docker", ["compose", "stop", "postgres"]);
  rmSync(`${directory}/postgres.id`, { force: true });
}

async function up() {
  mkdirSync(directory, { recursive: true });
  const needServer = !runningPid("server");
  const needWeb = !runningPid("web");
  if (needServer) await checkFreePort(BATON_HOST, BATON_PORT);
  if (needWeb) await checkFreePort(webHost, BATON_WEB_PORT);
  const hadDatabase = Boolean(runningDatabase());
  const started = [];

  try {
    try {
      run("docker", ["compose", "up", "-d", "--wait", "postgres"]);
    } finally {
      const database = runningDatabase();
      if (!hadDatabase && database) writeFileSync(`${directory}/postgres.id`, `${database}\n`);
    }
    run(BATON_DEV_GO, ["run", "./cmd/migrate", "up"], { cwd: "server" });
    if (needServer) {
      run(BATON_DEV_GO, ["build", "-o", `../${directory}/server`, "./cmd/server"], { cwd: "server" });
      await launch("server", `./${directory}/server`, []);
      started.push("server");
    }
    await waitForHttp("server", `${BATON_API_URL}/health`);
    if (needWeb) {
      await launch("web", "pnpm", ["--filter", "@baton/web", "dev"]);
      started.push("web");
    }
    await waitForHttp("web", webUrl);
    console.log(`Server  ${BATON_API_URL}\nWeb     ${webUrl}`);
  } catch (error) {
    for (const name of started.reverse()) await stop(name);
    if (!hadDatabase) stopDatabase();
    throw error;
  }
}

try {
  switch (process.argv[2]) {
    case "up":
      await up();
      break;
    case "down":
      for (const name of [...services].reverse()) await stop(name);
      stopDatabase();
      break;
    case "status": {
      const dbPort = (BATON_DATABASE_URL && new URL(BATON_DATABASE_URL).port) || BATON_DB_PORT || 5433;
      console.log(`Postgres  ${runningDatabase() ? "running" : "stopped"}  port ${dbPort}`);
      console.log(`Server    ${runningPid("server") ? "running" : "stopped"}  ${BATON_API_URL}`);
      console.log(`Web       ${runningPid("web") ? "running" : "stopped"}  ${webUrl}`);
      break;
    }
    default:
      throw new Error("Expected up, down, or status");
  }
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
