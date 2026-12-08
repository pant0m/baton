// Fast checks for the fake agent CLIs and their shared kit, without a server or daemon:
//   node --test e2e/support/fake-cli-kit.smoke.mjs
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import process from "node:process";
import { setTimeout as delay } from "node:timers/promises";
import { after, test } from "node:test";
import { fileURLToPath, URL } from "node:url";
import { assertRunEnvAndNoTokenLeak, parseFlag, parseOptions, triggeringComments } from "./fake-cli-kit.mjs";

const fake = name => fileURLToPath(new URL(`./fake-${name}.mjs`, import.meta.url));
const scratch = mkdtempSync(join(tmpdir(), "baton-fake-cli-"));
after(() => rmSync(scratch, { recursive: true, force: true }));

const token = "run-token-secret-123";
const runEnv = {
  BATON_CLI: process.platform === "win32" ? "cmd" : "/usr/bin/true", BATON_RUN_TOKEN: token, BATON_RUN_ID: "run-1",
  BATON_API_URL: "http://127.0.0.1:1", BATON_WORKSPACE_ID: "workspace", TMPDIR: scratch,
};
const draftPrompt = "Write an agent.\n" + JSON.stringify({ prompt: "Reviews releases", existing_skills: [] });
const raise = message => { throw new Error(message); };

function run(name, args, { input = "", env = {} } = {}) {
  const result = spawnSync(process.execPath, [fake(name), ...args], {
    input, encoding: "utf8", timeout: 10_000, cwd: scratch,
    env: { PATH: process.env.PATH, HOME: scratch, TMPDIR: scratch, ...env },
  });
  return { ...result, records: result.stdout.split("\n").filter(Boolean).map(line => JSON.parse(line)) };
}

function runText(name, args, options) {
  const result = spawnSync(process.execPath, [fake(name), ...args], {
    encoding: "utf8", timeout: 10_000, cwd: scratch, ...options,
  });
  assert.equal(result.status, 0, result.stderr);
  return result.stdout;
}

test("every fake CLI answers --version", () => {
  assert.equal(runText("pi", ["--version"]), "1.6.1\n");
  assert.equal(runText("claude", ["--version"]), "2.1.332 (Claude Code)\n");
  assert.equal(runText("codex", ["--version"]), "codex-cli 0.171.0\n");
  assert.equal(runText("grok", ["--version"]), "grok 1.0.92\n");
  assert.equal(runText("praisonai", ["--version"]), "praisonai-code 0.4.12\n");
});

test("probe commands keep their engine formats", () => {
  assert.equal(runText("codex", ["login", "status"]), "Logged in using ChatGPT\n");
  assert.equal(JSON.parse(runText("claude", ["auth", "status"])).loggedIn, true);
  assert.match(runText("grok", ["models"]), /Default model: grok-4\.7-build-fast/u);
  const pi = run("pi", ["auth", "check", "--provider", "baton-e2e", "--json", "--no-refresh"], {
    env: { PI_CODING_AGENT_DIR: scratch },
  });
  assert.equal(pi.status, 0, pi.stderr);
  assert.deepEqual(pi.records, [{ status: "ready", provider: "baton-e2e", authType: "api_key" }]);
});

test("draft modes return the draft object", () => {
  const codex = run("codex", ["exec", "--json", "--skip-git-repo-check", "--ephemeral", "-s", "read-only", "-"],
    { input: draftPrompt });
  assert.equal(codex.status, 0, codex.stderr);
  assert.equal(JSON.parse(codex.records.find(record => record.type === "item.completed").item.text).description,
    "Reviews releases");

  const claude = run("claude", ["-p", "--output-format", "json", "--no-session-persistence", "--tools", ""],
    { input: draftPrompt });
  assert.equal(claude.status, 0, claude.stderr);
  assert.equal(JSON.parse(claude.records[0].result).name, "Draft Claude Code reviewer");

  const promptFile = join(scratch, "draft.txt");
  writeFileSync(promptFile, draftPrompt);
  const grok = run("grok", ["--output-format", "streaming-json", "--no-memory", "--cwd", scratch,
    "--prompt-file", promptFile, "--permission-mode", "dontAsk"]);
  assert.equal(grok.status, 0, grok.stderr);
  assert.equal(JSON.parse(grok.records[0].data).description, "Reviews releases");

  const praisonai = run("praisonai", ["run", "--output", "stream-json", "--no-tools", "-"], { input: draftPrompt });
  assert.equal(praisonai.status, 0, praisonai.stderr);
  assert.equal(JSON.parse(praisonai.records.find(record => record.type === "assistant").text).description, "Reviews releases");
});

const codexRun = ["exec", "--json", "--skip-git-repo-check", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-test",
  "-c", 'model_reasoning_effort="high"', "-"];

test("agent runs stream their engine records", () => {
  const codex = run("codex", codexRun, { input: "Baton issue BAT-1: review", env: runEnv });
  assert.equal(codex.status, 0, codex.stderr);
  assert.equal(codex.records.at(-2).item.text, "Codex reviewed BAT-1 with gpt-test at high effort.");

  const claude = run("claude", ["-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions",
    "--add-dir", scratch], { input: "Baton issue BAT-2: review", env: runEnv });
  assert.equal(claude.status, 0, claude.stderr);
  assert.equal(claude.records.at(-1).result, "Claude Code reviewed BAT-2 with claude-sonnet-4-6 at default effort.");

  const promptFile = join(scratch, "run.txt");
  writeFileSync(promptFile, "Baton issue BAT-3: deliver");
  const grok = run("grok", ["--output-format", "streaming-json", "--no-memory", "--cwd", scratch, "--prompt-file", promptFile,
    "--permission-mode", "bypassPermissions"], { env: runEnv });
  assert.equal(grok.status, 0, grok.stderr);
  assert.deepEqual(grok.records.at(-1), {
    type: "end", stopReason: "end_turn", sessionId: "grok-session-run-1",
    modelUsage: { "grok-4.7-build-fast": { inputTokens: 10, outputTokens: 6, cacheReadInputTokens: 4 } },
  });

  const praisonai = run("praisonai", ["run", "--output", "stream-json", "--model", "ollama/llama3.2", "-"], {
    input: "Baton issue BAT-5: deliver", env: runEnv,
  });
  assert.equal(praisonai.status, 0, praisonai.stderr);
  assert.deepEqual(praisonai.records.at(-1), { type: "end", session_id: "praisonai-session-run-1" });
});

test("fakes reject a leaked run token and leaked daemon credentials", () => {
  const leaked = run("codex", codexRun, { input: `Baton issue BAT-1: use ${token}`, env: runEnv });
  assert.equal(leaked.status, 2);
  assert.equal(leaked.stderr, "Run token exposed\n");

  const daemon = run("claude", ["-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions"],
    { input: "Baton issue BAT-2: review", env: { ...runEnv, BATON_TOKEN: "daemon" } });
  assert.equal(daemon.status, 2);
  assert.equal(daemon.stderr, "Daemon credentials must not reach the agent CLI\n");

  const promptFile = join(scratch, "leak.txt");
  writeFileSync(promptFile, "Baton issue BAT-3: deliver");
  const grok = run("grok", ["--output-format", "streaming-json", "--no-memory", "--cwd", scratch, "--prompt-file", promptFile,
    "--permission-mode", "bypassPermissions", "--model", token], { env: runEnv });
  assert.equal(grok.status, 2);
  assert.equal(grok.stderr, "Run token exposed\n");

  const praisonai = run("praisonai", ["run", "--output", "stream-json", "--model", token, "-"], {
    input: "Baton issue BAT-5: deliver", env: runEnv,
  });
  assert.equal(praisonai.status, 2);
  assert.equal(praisonai.stderr, "Run token exposed\n");
});

test("a held Grok run reports ready and cancelled markers around SIGTERM", async () => {
  const promptFile = join(scratch, "hold.txt");
  writeFileSync(promptFile, "Baton issue BAT-4: Hold this Grok run");
  const child = spawn(process.execPath, [fake("grok"), "--output-format", "streaming-json", "--no-memory", "--cwd", scratch,
    "--prompt-file", promptFile, "--permission-mode", "bypassPermissions"], {
    cwd: scratch, env: { PATH: process.env.PATH, HOME: scratch, ...runEnv, BATON_RUN_ID: "held" }, stdio: "ignore",
  });
  const exited = new Promise(resolve => child.once("exit", resolve));
  for (let i = 0; i < 200 && !existsSync(join(scratch, "grok-held-ready")); i++) await delay(25);
  assert.ok(existsSync(join(scratch, "grok-held-ready")));
  assert.ok(existsSync(join(scratch, `grok-${child.pid}.pid`)));
  child.kill("SIGTERM");
  assert.equal(await exited, 0);
  assert.ok(existsSync(join(scratch, "grok-held-cancelled")));
  assert.ok(!readdirSync(scratch).includes(`grok-${child.pid}.pid`));

  const praisonChild = spawn(process.execPath, [fake("praisonai"), "run", "--output", "stream-json", "-"], {
    cwd: scratch, env: { PATH: process.env.PATH, HOME: scratch, ...runEnv, BATON_RUN_ID: "pheld" },
    stdio: ["pipe", "ignore", "ignore"],
  });
  praisonChild.stdin.end("Baton issue BAT-6: Hold this PraisonAI run");
  const praisonExited = new Promise(resolve => praisonChild.once("exit", resolve));
  for (let i = 0; i < 200 && !existsSync(join(scratch, "praisonai-pheld-ready")); i++) await delay(25);
  assert.ok(existsSync(join(scratch, "praisonai-pheld-ready")));
  assert.ok(existsSync(join(scratch, `praisonai-${praisonChild.pid}.pid`)));
  praisonChild.kill("SIGTERM");
  assert.equal(await praisonExited, 0);
  assert.ok(existsSync(join(scratch, "praisonai-pheld-cancelled")));
  assert.ok(!readdirSync(scratch).includes(`praisonai-${praisonChild.pid}.pid`));
});

test("kit helpers parse flags and guard the run environment", () => {
  assert.equal(parseFlag(["--model", "m", "--cwd"], "--model"), "m");
  assert.equal(parseFlag(["--cwd"], "--cwd"), undefined);
  assert.equal(parseFlag([], "--model"), undefined);
  assert.deepEqual(parseOptions(["-p", "--add-dir", "a", "--model", "m", "--add-dir", "b"], {
    engine: "Test", switches: ["-p"], valued: ["--model"], repeated: ["--add-dir"], fail: raise,
  }), { options: { "-p": true, "--model": "m" }, repeated: { "--add-dir": ["a", "b"] } });
  assert.throws(() => parseOptions(["--bogus"], { engine: "Test", switches: [], valued: [], fail: raise }),
    /Unexpected Test argument: --bogus/u);
  assert.throws(() => parseOptions(["--model"], { engine: "Test", switches: [], valued: ["--model"], fail: raise }),
    /Missing value for --model/u);
  assert.equal(triggeringComments("Intro\n## Triggering Comments\nHold engine reply"), "Hold engine reply");
  assert.equal(triggeringComments("No comments"), undefined);

  const saved = { ...process.env };
  try {
    Object.assign(process.env, runEnv);
    assert.deepEqual(assertRunEnvAndNoTokenLeak({ args: ["--x"], prompt: "safe", fail: raise }), {
      BATON_CLI: runEnv.BATON_CLI, BATON_RUN_TOKEN: token, BATON_RUN_ID: "run-1",
    });
    assert.throws(() => assertRunEnvAndNoTokenLeak({ args: [`--t=${token}`], prompt: "", fail: raise }), /Run token exposed/u);
    delete process.env.BATON_CLI;
    assert.throws(() => assertRunEnvAndNoTokenLeak({ args: [], prompt: "", fail: raise }), /Expected the Baton run environment/u);
    const envFile = join(scratch, "warm-run.env");
    writeFileSync(envFile, `BATON_CLI=${runEnv.BATON_CLI}\nBATON_RUN_TOKEN=rotated-secret-456\nBATON_RUN_ID=run-2\n`);
    delete process.env.BATON_RUN_TOKEN;
    delete process.env.BATON_RUN_ID;
    process.env.BATON_RUN_ENV_FILE = envFile;
    assert.deepEqual(assertRunEnvAndNoTokenLeak({ args: ["--x"], prompt: "safe", fail: raise }), {
      BATON_CLI: runEnv.BATON_CLI, BATON_RUN_TOKEN: "rotated-secret-456", BATON_RUN_ID: "run-2",
    });
  } finally {
    for (const key of Object.keys(process.env)) if (!(key in saved)) delete process.env[key];
    Object.assign(process.env, saved);
  }
});

test("fake-pi handles multi-turn warm RPC with rotated BATON_RUN_ENV_FILE", async () => {
  const sessionDir = join(scratch, "pi-warm-sessions");
  const envFile = join(scratch, "pi-warm-run.env");
  writeFileSync(envFile, "BATON_RUN_ID=pi-warm-1\nBATON_RUN_TOKEN=tok-1\nBATON_API_URL=http://127.0.0.1:1\nBATON_WORKSPACE_ID=ws-1\nBATON_RUN_SCOPE=chat\n");
  writeFileSync(join(scratch, "pi-warm-1-finish"), "");

  const child = spawn(process.execPath, [fake("pi"), "--mode", "rpc", "--session-dir", sessionDir], {
    cwd: scratch,
    env: { PATH: process.env.PATH, HOME: scratch, TMPDIR: scratch, BATON_RUN_ENV_FILE: envFile, BATON_RUN_SCOPE: "chat" },
    stdio: ["pipe", "pipe", "pipe"],
  });
  let stderr = "";
  child.stderr.setEncoding("utf8").on("data", chunk => { stderr += chunk; });
  const lines = [];
  let buf = "";
  child.stdout.setEncoding("utf8").on("data", chunk => {
    buf += chunk;
    for (let lf = buf.indexOf("\n"); lf !== -1; lf = buf.indexOf("\n")) {
      lines.push(JSON.parse(buf.slice(0, lf)));
      buf = buf.slice(lf + 1);
    }
  });
  const waitSettledCount = async count => {
    for (let i = 0; i < 200; i++) {
      if (lines.filter(item => item.type === "agent_settled").length >= count) return;
      await delay(25);
    }
    throw new Error(`timed out waiting for ${count} settled turns; stderr=${stderr}`);
  };

  child.stdin.write(JSON.stringify({ id: "init-state", type: "get_state" }) + "\n");
  child.stdin.write(JSON.stringify({ id: "prompt-1", type: "prompt", message: "Start the private conversation" }) + "\n");
  await waitSettledCount(1);

  writeFileSync(envFile, "BATON_RUN_ID=pi-warm-2\nBATON_RUN_TOKEN=tok-2\nBATON_API_URL=http://127.0.0.1:1\nBATON_WORKSPACE_ID=ws-1\nBATON_RUN_SCOPE=chat\n");
  child.stdin.write(JSON.stringify({ id: "init-state-2", type: "get_state" }) + "\n");
  child.stdin.write(JSON.stringify({ id: "prompt-2", type: "prompt", message: "Resume the private conversation" }) + "\n");
  await waitSettledCount(2);

  const exited = new Promise(resolve => child.once("exit", resolve));
  child.stdin.end();
  assert.equal(await exited, 0, stderr);
  const messages = lines.filter(item => item.type === "message_end").map(item => item.message.content.at(-1).text);
  assert.equal(messages.length, 2);
  assert.match(messages[0], /Streaming the first reply\./u);
  assert.equal(messages[1], "Resumed the private conversation.");
  assert.ok(!readdirSync(scratch).includes(`pi-${child.pid}.pid`));
});
