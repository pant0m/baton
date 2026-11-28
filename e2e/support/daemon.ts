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

export type TestDaemon = {
  runtimeId: string;
  machineName: string;
  projectDir: string;
  markers: string;
};

export async function withDaemon(page: Page, workspaceId: string, use: (daemon: TestDaemon) => Promise<void>,
  { machineName = "Baton E2E workstation", piAuth }: { machineName?: string; piAuth?: object } = {}) {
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
      "daemon", "start", "--data-dir", dataDir, "--browse-root", browseRoot,
      "--machine-name", machineName, "--pi-binary", fakePi, "--max-concurrency", "1",
    ], { env: { ...env, BATON_TOKEN: token }, cwd: root, detached: true, stdio: ["ignore", "ignore", "pipe"] });
    daemon = child;
    child.stderr.setEncoding("utf8").on("data", (chunk: string) => { logs += chunk; });
    let spawnError: Error | undefined;
    child.on("error", error => { spawnError = error; });

    let runtimeId = "";
    await expect.poll(async () => {
      if (spawnError || child.exitCode !== null || child.signalCode !== null) {
        throw spawnError ?? new Error("baton daemon exited before coming online");
      }
      const response = await page.request.get("/api/runtimes", { headers: { "X-Workspace-ID": workspaceId } });
      expect(response.status()).toBe(200);
      const { runtimes } = await response.json() as { runtimes: { id: string; machine_name: string; online: boolean }[] };
      runtimeId = runtimes.find(runtime => runtime.machine_name === machineName && runtime.online)?.id ?? "";
      return runtimeId;
    }, { timeout: 15_000 }).not.toBe("");
    await use({ runtimeId, machineName, projectDir: await realpath(projectDir), markers });
  } catch (cause) {
    if (logs) await test.info().attach("daemon.log", { body: logs, contentType: "text/plain" });
    throw cause;
  } finally {
    try {
      await stopProcessGroup(daemon?.pid, 6000);
      // Pi runs in a separate process group, which can survive a forced daemon shutdown.
      const entries = await readdir(markers).catch(error => {
        if (error.code !== "ENOENT") throw error;
        return [];
      });
      await Promise.all(entries.flatMap(entry => {
        const pid = /^pi-([1-9]\d*)\.pid$/u.exec(entry)?.[1];
        return pid ? [stopProcessGroup(Number(pid))] : [];
      }));
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  }
}

export function releasePi(daemon: TestDaemon, runId: string, checkpoint: "stream" | "finish") {
  return writeFile(join(daemon.markers, `${runId}-${checkpoint}`), "");
}
