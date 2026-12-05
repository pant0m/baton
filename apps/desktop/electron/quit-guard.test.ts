import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, describe, it } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { createMemorySecretStore, DaemonSupervisor } from "./daemon-supervisor.ts";
import {
  activeRunsQuitDialog, createQuitGuard, resolveQuitDialogLocale, STOP_RUNS_RESPONSE, type QuitGuardOptions,
} from "./quit-guard.ts";

function quitEvent() {
  return {
    prevented: 0,
    preventDefault() {
      this.prevented += 1;
    },
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const settle = () => delay(0);

function harness(activeRuns: number, overrides: Partial<QuitGuardOptions> = {}) {
  const calls = { confirm: [] as number[], shutdown: 0, exit: 0, cancel: 0 };
  const guard = createQuitGuard({
    activeRunCount: () => activeRuns,
    confirmStopRuns: async (count) => {
      calls.confirm.push(count);
      return false;
    },
    shutdown: async () => {
      calls.shutdown += 1;
    },
    exit: () => {
      calls.exit += 1;
    },
    onCancel: () => {
      calls.cancel += 1;
    },
    ...overrides,
  });
  return { guard, calls };
}

describe("quit guard", () => {
  it("quits without asking when no runs are active", async () => {
    const { guard, calls } = harness(0);
    const event = quitEvent();
    guard.handleBeforeQuit(event);
    assert.equal(event.prevented, 1, "the quit waits for services to stop");
    await settle();
    assert.deepEqual(calls, { confirm: [], shutdown: 1, exit: 1, cancel: 0 });

    const late = quitEvent();
    guard.handleBeforeQuit(late);
    assert.equal(late.prevented, 0);
    assert.equal(calls.shutdown, 1);
  });

  it("keeps the app running when the user cancels, and asks again on the next quit", async () => {
    const { guard, calls } = harness(3);
    const first = quitEvent();
    guard.handleBeforeQuit(first);
    assert.equal(first.prevented, 1);
    await settle();
    assert.deepEqual(calls, { confirm: [3], shutdown: 0, exit: 0, cancel: 1 });

    const second = quitEvent();
    guard.handleBeforeQuit(second);
    assert.equal(second.prevented, 1);
    await settle();
    assert.deepEqual(calls, { confirm: [3, 3], shutdown: 0, exit: 0, cancel: 2 });
  });

  it("stops services and exits once the user confirms", async () => {
    const answer = deferred<boolean>();
    const shutdown = deferred<void>();
    const { guard, calls } = harness(2, {
      confirmStopRuns: (count) => {
        calls.confirm.push(count);
        return answer.promise;
      },
      shutdown: () => {
        calls.shutdown += 1;
        return shutdown.promise;
      },
    });
    guard.handleBeforeQuit(quitEvent());
    const whileAsking = quitEvent();
    guard.handleBeforeQuit(whileAsking);
    assert.equal(whileAsking.prevented, 1, "a second quit while the dialog is open is held");
    assert.deepEqual(calls.confirm, [2], "only one dialog opens");

    answer.resolve(true);
    await settle();
    assert.equal(calls.shutdown, 1);
    assert.equal(calls.exit, 0, "the app exits only after services stopped");
    shutdown.resolve();
    await settle();
    assert.deepEqual(calls, { confirm: [2], shutdown: 1, exit: 1, cancel: 0 });
  });

  it("keeps the app running when the dialog fails", async () => {
    const { guard, calls } = harness(1, { confirmStopRuns: () => Promise.reject(new Error("no display")) });
    guard.handleBeforeQuit(quitEvent());
    await settle();
    assert.deepEqual(calls, { confirm: [], shutdown: 0, exit: 0, cancel: 1 });
  });

  it("lets an update install quit without asking", async () => {
    const { guard, calls } = harness(4);
    guard.allowQuit();
    const event = quitEvent();
    guard.handleBeforeQuit(event);
    assert.equal(event.prevented, 0);
    await settle();
    assert.deepEqual(calls, { confirm: [], shutdown: 0, exit: 0, cancel: 0 });
  });
});

describe("quit dialog", () => {
  it("uses English only for English system languages", () => {
    assert.equal(resolveQuitDialogLocale(["en-US", "zh-Hans-CN"]), "en");
    assert.equal(resolveQuitDialogLocale(["EN"]), "en");
    assert.equal(resolveQuitDialogLocale(["zh-Hans-CN", "en-US"]), "zh-CN");
    assert.equal(resolveQuitDialogLocale(["fr-FR"]), "zh-CN");
    assert.equal(resolveQuitDialogLocale([]), "zh-CN");
  });

  it("names the run count and defaults to cancelling", () => {
    const chinese = activeRunsQuitDialog("zh-CN", 3);
    assert.equal(chinese.message, "本机有 3 个智能体运行正在进行。");
    assert.deepEqual(chinese.buttons, ["取消", "停止运行并退出"]);
    assert.equal(activeRunsQuitDialog("en", 1).message, "1 agent run is in progress on this machine.");
    const english = activeRunsQuitDialog("en", 2);
    assert.equal(english.message, "2 agent runs are in progress on this machine.");
    assert.deepEqual(english.buttons, ["Cancel", "Stop runs and quit"]);
    for (const options of [chinese, english]) {
      assert.equal(options.type, "warning");
      assert.equal(options.defaultId, 0);
      assert.equal(options.cancelId, 0);
      assert.equal(options.buttons?.[STOP_RUNS_RESPONSE], options === chinese ? "停止运行并退出" : "Stop runs and quit");
    }
  });
});

describe("quit guard with the daemon supervisor", () => {
  const tempDirs: string[] = [];

  after(() => {
    for (const dir of tempDirs) {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("reads the live daemon's runs, then stops the daemon and exits after confirmation", async () => {
    const workDir = mkdtempSync(join(tmpdir(), "baton-quit-guard-test-"));
    tempDirs.push(workDir);
    const stopMarker = join(workDir, "stopped");
    const fakeBin = join(workDir, "fake-baton");
    // A fake daemon on the current Node binary that reports two runs, so tests never touch real CLIs.
    writeFileSync(
      fakeBin,
      [
        `#!${process.execPath}`,
        'import { writeFileSync } from "node:fs";',
        'import { join } from "node:path";',
        'const dataDir = process.argv[process.argv.indexOf("--data-dir") + 1];',
        'writeFileSync(join(dataDir, "run-activity.json"), JSON.stringify({ pid: process.pid, active_runs: 2, updated_at: new Date().toISOString() }));',
        `process.on("SIGTERM", () => { writeFileSync(${JSON.stringify(stopMarker)}, "SIGTERM"); process.exit(0); });`,
        "setInterval(() => {}, 1000);",
      ].join("\n"),
      { mode: 0o755 },
    );
    chmodSync(fakeBin, 0o755);

    const serverUrl = "http://127.0.0.1:9";
    const secretStore = createMemorySecretStore();
    secretStore.setToken(serverUrl, "bat_0123456789abcdef0123456789abcdef01234567");
    const supervisor = new DaemonSupervisor({
      stateRootDir: join(workDir, "state"),
      initialConfig: { serverUrl, daemonEnabled: true, machineName: "test-mac", browseRoot: workDir, maxConcurrency: 2 },
      initialWorkspaceId: "ws-alpha",
      secretStore,
      binaryPath: fakeBin,
      stopTimeoutMs: 2000,
      resolveEnv: async (extra) => ({ ...process.env, ...extra }),
    });

    try {
      assert.equal(supervisor.getActiveRunCount(), 0, "no daemon runs before it starts");
      await supervisor.start();
      const deadline = Date.now() + 4000;
      while (supervisor.getActiveRunCount() !== 2) {
        assert.ok(Date.now() < deadline, "the supervisor never saw the daemon's runs");
        await delay(25);
      }

      const exited = deferred<void>();
      const asked: number[] = [];
      const guard = createQuitGuard({
        activeRunCount: () => supervisor.getActiveRunCount(),
        confirmStopRuns: async (count) => {
          asked.push(count);
          return true;
        },
        shutdown: () => supervisor.stop(),
        exit: () => exited.resolve(),
        onCancel: () => assert.fail("the quit was confirmed"),
      });
      guard.handleBeforeQuit(quitEvent());
      await exited.promise;

      assert.deepEqual(asked, [2]);
      assert.equal(readFileSync(stopMarker, "utf8"), "SIGTERM");
      assert.equal(supervisor.getState().status, "stopped");
      assert.equal(supervisor.getActiveRunCount(), 0);
    } finally {
      await supervisor.stop();
    }
  });
});
