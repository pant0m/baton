import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { mkdir, mkdtemp, readdir, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test, type Page } from "@playwright/test";
import { stopProcessGroup } from "./env";
import { serverUrl } from "./ports";
import { write } from "./work";

const baton = fileURLToPath(new URL("../../server/bin/baton", import.meta.url));
const fakePi = fileURLToPath(new URL("./fake-pi.mjs", import.meta.url));
const fakeClaude = fileURLToPath(new URL("./fake-claude.mjs", import.meta.url));
const fakeGrok = fileURLToPath(new URL("./fake-grok.mjs", import.meta.url));
const fakeCodex = fileURLToPath(new URL("./fake-codex.mjs", import.meta.url));
const fakePraisonAI = fileURLToPath(new URL("./fake-praisonai.mjs", import.meta.url));

export type TestDaemon = {
  runtimeId: string;
  machineName: string;
  projectDir: string;
  markers: string;
};

type RuntimeRow = { id: string; machine_name: string; online: boolean; cli_kind: string };
type Launch<T> = {
  machineName: string;
  piAuth?: object;
  env?: Record<string, string>;
  args: string[];
  // Returns the runtimes to yield once the daemon's registrations are online, or undefined to keep polling.
  ready: (runtimes: RuntimeRow[]) => T | undefined;
};

async function launchDaemon<T>(page: Page, workspaceId: string, launch: Launch<T>,
  use: (ready: T, dirs: { projectDir: string; markers: string }) => Promise<void>) {
  const { machineName, piAuth } = launch;
  const root = await mkdtemp(join(tmpdir(), "baton-e2e-daemon-"));
  const markers = join(root, "tmp");
  let daemon: ChildProcess | undefined;
  let logs = "";
  try {
    const home = join(root, "home");
    const batonHome = join(root, "baton");
    const dataDir = join(root, "data");
    const browseRoot = join(root, "browse");
    const projectDir = join(browseRoot, "example-project");
    await Promise.all([home, batonHome, dataDir, projectDir, markers].map(path => mkdir(path, { recursive: true })));
    if (piAuth) {
      // The daemon reads the machine's own Pi credentials from the default config directory.
      const piConfig = join(home, ".pi", "agent");
      await mkdir(piConfig, { recursive: true });
      await writeFile(join(piConfig, "auth.json"), JSON.stringify(piAuth), { mode: 0o600 });
    }

    const pat = await write(page, "POST", "/api/tokens", workspaceId, { name: machineName, expires_in_days: 30 });
    expect(pat.status()).toBe(201);
    const { token } = await pat.json() as { token: string };
    const env = {
      HOME: home, BATON_HOME: batonHome, TMPDIR: markers, PATH: `${dirname(process.execPath)}:/usr/bin:/bin`,
    };
    for (const [key, value] of [["server_url", serverUrl], ["workspace_id", workspaceId]] as const) {
      execFileSync(baton, ["config", "set", key, value], { env, timeout: 5000 });
    }

    const child = spawn(baton, [
      "daemon", "start", "--data-dir", dataDir, "--browse-root", browseRoot, "--machine-name", machineName, ...launch.args,
    ], { env: { ...launch.env, ...env, BATON_TOKEN: token }, cwd: root, detached: true, stdio: ["ignore", "ignore", "pipe"] });
    daemon = child;
    child.stderr.setEncoding("utf8").on("data", (chunk: string) => { logs += chunk; });
    let spawnError: Error | undefined;
    child.on("error", error => { spawnError = error; });

    let ready: T | undefined;
    let online: RuntimeRow[] = [];
    await expect.poll(async () => {
      if (spawnError || child.exitCode !== null || child.signalCode !== null) {
        throw spawnError ?? new Error("baton daemon exited before coming online");
      }
      const response = await page.request.get("/api/runtimes", { headers: { "X-Workspace-ID": workspaceId } });
      expect(response.status()).toBe(200);
      const { runtimes } = await response.json() as { runtimes: RuntimeRow[] };
      online = runtimes.filter(runtime => runtime.machine_name === machineName && runtime.online);
      ready = launch.ready(online);
      return ready !== undefined;
    }, { timeout: 15_000 }).toBe(true);
    // Registration marks a runtime online before the daemon's control socket connects, and
    // requests that reach the machine fail with runtime_offline until it does.
    await expect.poll(async () => {
      for (const runtime of online) {
        const probe = await write(page, "POST", `/api/runtimes/${runtime.id}/browse-dirs`, workspaceId, { path: "" });
        if (probe.status() === 409) return false;
      }
      return true;
    }, { timeout: 15_000 }).toBe(true);
    await use(ready!, { projectDir: await realpath(projectDir), markers });
  } catch (cause) {
    if (logs) await test.info().attach("daemon.log", { body: logs, contentType: "text/plain" });
    throw cause;
  } finally {
    try {
      await stopProcessGroup(daemon?.pid, 6000);
      // A fake CLI in its own process group can survive a forced daemon shutdown.
      const entries = await readdir(markers).catch(error => {
        if (error.code !== "ENOENT") throw error;
        return [];
      });
      await Promise.all(entries.flatMap(entry => {
        const pid = /^(?:pi|grok|praisonai)-([1-9]\d*)\.pid$/u.exec(entry)?.[1];
        return pid ? [stopProcessGroup(Number(pid))] : [];
      }));
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  }
}

export async function withDaemon(page: Page, workspaceId: string, use: (daemon: TestDaemon) => Promise<void>,
  { machineName = "Baton E2E workstation", piAuth }: { machineName?: string; piAuth?: object } = {}) {
  await launchDaemon(page, workspaceId, {
    machineName, piAuth, args: ["--pi-binary", fakePi, "--max-concurrency", "1"],
    ready: runtimes => runtimes[0]?.id,
  }, (runtimeId, dirs) => use({ runtimeId, machineName, ...dirs }));
}

export async function withGrokDaemon(page: Page, workspaceId: string, use: (daemon: TestDaemon) => Promise<void>) {
  const machineName = "Baton E2E Grok workstation";
  await launchDaemon(page, workspaceId, {
    machineName, args: ["--grok-binary", fakeGrok, "--clis", "grok"],
    ready: runtimes => runtimes.find(runtime => runtime.cli_kind === "grok")?.id,
  }, (runtimeId, dirs) => use({ runtimeId, machineName, ...dirs }));
}

export async function withPraisonAIDaemon(page: Page, workspaceId: string, use: (daemon: TestDaemon) => Promise<void>,
  { env }: { env?: Record<string, string> } = {}) {
  const machineName = "Baton E2E PraisonAI workstation";
  await launchDaemon(page, workspaceId, {
    machineName, env, args: ["--praisonai-binary", fakePraisonAI, "--clis", "praisonai"],
    ready: runtimes => runtimes.find(runtime => runtime.cli_kind === "praisonai")?.id,
  }, (runtimeId, dirs) => use({ runtimeId, machineName, ...dirs }));
}

export type CLIKind = "pi" | "claude" | "codex";

export type MultiCLITestDaemon = {
  runtimes: Record<CLIKind, string>;
  machineName: string;
  projectDir: string;
  markers: string;
};

const cliKinds: CLIKind[] = ["pi", "claude", "codex"];

// Starts one daemon that registers a runtime for each fake CLI (Pi, Claude Code and Codex) on the same machine.
export async function withMultiCLIDaemon(page: Page, workspaceId: string, use: (daemon: MultiCLITestDaemon) => Promise<void>,
  { machineName = "Baton E2E multi-CLI workstation", piAuth, env }: {
    machineName?: string; piAuth?: object; env?: Record<string, string>;
  } = {}) {
  await launchDaemon(page, workspaceId, {
    machineName, piAuth, env,
    args: [
      "--pi-binary", fakePi, "--claude-binary", fakeClaude, "--codex-binary", fakeCodex,
      "--clis", cliKinds.join(","), "--max-concurrency", "2",
    ],
    ready: runtimes => {
      const ids = Object.fromEntries(cliKinds.map(kind => [kind, runtimes.find(runtime => runtime.cli_kind === kind)?.id]));
      return cliKinds.every(kind => ids[kind]) ? ids as Record<CLIKind, string> : undefined;
    },
  }, (runtimes, dirs) => use({ runtimes, machineName, ...dirs }));
}

export function releasePi(daemon: TestDaemon, runId: string, checkpoint: "stream" | "tool" | "finish") {
  return writeFile(join(daemon.markers, `${runId}-${checkpoint}`), "");
}
