#!/usr/bin/env node
import { Buffer } from "node:buffer";
import { spawnSync } from "node:child_process";
import { readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { setInterval } from "node:timers";

const args = process.argv.slice(2);
const model = "grok-4.7-build-fast";

function emit(type, fields = {}) {
  process.stdout.write(JSON.stringify({ type, ...fields }) + "\n");
}

function fail(message) {
  process.stderr.write(message + "\n");
  process.exit(2);
}

if (args[0] === "--version") {
  process.stdout.write("grok 1.0.92\n");
  process.exit(0);
}
if (args[0] === "models") {
  process.stdout.write(`You are logged in with grok.com.\n\nDefault model: ${model}\n\nAvailable models:\n  * ${model} (default)\n  - grok-4.7\n`);
  process.exit(0);
}

const flag = name => args.includes(name) ? args[args.indexOf(name) + 1] : undefined;
if (flag("--output-format") !== "streaming-json" || !args.includes("--no-memory") ||
  !flag("--cwd") || realpathSync(flag("--cwd")) !== process.cwd() || args.includes("-p") || !flag("--prompt-file")) {
  fail("Expected a Grok headless prompt file");
}
if (process.env.BATON_TOKEN || process.env.BATON_HOME) fail("Expected a scrubbed environment");
const prompt = readFileSync(flag("--prompt-file"), "utf8");
if (flag("--permission-mode") === "dontAsk") {
  const { prompt: description } = JSON.parse(prompt.slice(prompt.lastIndexOf("\n") + 1));
  emit("text", { data: JSON.stringify({
    name: "Grok reviewer", description, instructions: "Review changes.", suggested_skill_ids: [],
  }) });
  emit("end", { stopReason: "end_turn" });
  process.exit(0);
}

const { BATON_CLI, BATON_RUN_TOKEN, BATON_RUN_ID, TMPDIR } = process.env;
if (!BATON_CLI || !BATON_RUN_TOKEN || !BATON_RUN_ID || !TMPDIR || flag("--permission-mode") !== "bypassPermissions") {
  fail("Expected the Baton run environment");
}
if (args.some(arg => arg.includes(BATON_RUN_TOKEN)) || prompt.includes(BATON_RUN_TOKEN)) fail("Run token exposed");
const issue = /Baton issue ([\w-]+):/u.exec(prompt)?.[1];
if (!issue) fail("Expected a Baton issue prompt");

emit("available_commands", { tools: ["run_terminal_command"], commands: [] });
emit("future_cli_event", { detail: "Grok adapter preserves unfamiliar events." });
const toolCallId = "comment-call";
emit("tool_call", { toolCallId, toolName: "run_terminal_command", status: "pending", rawInput: {
  command: `baton issue comment add ${issue} -`,
} });
emit("tool_call_update", { toolCallId, status: "in_progress" });

if (prompt.includes("Hold this Grok run")) {
  const marker = join(TMPDIR, `grok-${BATON_RUN_ID}`);
  const pidFile = join(TMPDIR, `grok-${process.pid}.pid`);
  process.on("SIGTERM", () => {
    rmSync(pidFile, { force: true });
    writeFileSync(marker + "-cancelled", "");
    process.exit(0);
  });
  writeFileSync(pidFile, "");
  writeFileSync(marker + "-ready", "");
  setInterval(() => {}, 1000);
} else {
  const body = `Grok delivered ${issue}.`;
  // Use the real Baton CLI so the server checks the run token and signs the comment.
  const comment = spawnSync(BATON_CLI, ["issue", "comment", "add", issue, "-"], {
    input: body, stdio: ["pipe", "ignore", "ignore"], timeout: 5000,
  });
  if (comment.status !== 0) fail("Baton comment write-back failed");
  emit("tool_call_update", {
    toolCallId, status: "completed",
    content: [{ type: "content", content: { type: "text", text: body } }],
    rawOutput: { type: "Bash", output: [...Buffer.from(body)], exit_code: 0 },
  });
  emit("text", { data: "Grok completed " });
  emit("text", { data: issue + "." });
  emit("end", {
    stopReason: "end_turn",
    sessionId: flag("--resume") ?? `grok-session-${BATON_RUN_ID}`,
    modelUsage: { [flag("--model") ?? model]: { inputTokens: 10, outputTokens: 6, cacheReadInputTokens: 4 } },
  });
}
