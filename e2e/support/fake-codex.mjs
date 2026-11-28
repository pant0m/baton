#!/usr/bin/env node
// A deterministic stand-in for the Codex CLI. It speaks only the exec surface Baton uses:
// `--version`, `login status`, and `exec [resume <id>] --json ... -` with the prompt on stdin.
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { setTimeout as delay } from "node:timers/promises";

const args = process.argv.slice(2);

function fail(message) {
  process.stderr.write(message + "\n");
  process.exit(2);
}

function emit(type, fields = {}) {
  process.stdout.write(JSON.stringify({ type, ...fields }) + "\n");
}

if (args.length === 1 && args[0] === "--version") {
  process.stdout.write("codex-cli 0.171.0\n");
  process.exit(0);
}
if (args.length === 2 && args[0] === "login" && args[1] === "status") {
  process.stdout.write("Logged in using ChatGPT\n");
  process.exit(0);
}
if (args[0] !== "exec") fail(`Unexpected Codex command: ${args.join(" ")}`);

let rest = args.slice(1);
let resumeId;
if (rest[0] === "resume") {
  resumeId = rest[1];
  if (!resumeId || resumeId.startsWith("-")) fail("Expected a session to resume");
  rest = rest.slice(2);
}
if (rest.at(-1) !== "-") fail("Expected the prompt on stdin");
rest = rest.slice(0, -1);

const valued = new Set(["-C", "-m", "-s"]);
const switches = new Set(["--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "--ephemeral"]);
const options = {};
const overrides = [];
for (let i = 0; i < rest.length; i++) {
  const flag = rest[i];
  if (switches.has(flag)) {
    options[flag] = true;
  } else if (flag === "-c" || valued.has(flag)) {
    if (i + 1 >= rest.length) fail(`Missing value for ${flag}`);
    const value = rest[++i];
    if (flag === "-c") overrides.push(value);
    else options[flag] = value;
  } else {
    fail(`Unexpected Codex argument: ${flag}`);
  }
}
if (!options["--json"] || !options["--skip-git-repo-check"]) fail("Expected JSONL output outside a git check");
if (resumeId && options["-C"]) fail("Resumed sessions keep their original working directory");

const prompt = readFileSync(0, "utf8");
const model = options["-m"] ?? "gpt-5.3-codex";
const threadId = resumeId ?? `codex-thread-${process.env.BATON_RUN_ID ?? "draft"}`;

if (options["--ephemeral"]) {
  // Draft generation: a read-only, ephemeral turn whose final message is the draft object.
  if (options["-s"] !== "read-only") fail("Expected a read-only draft sandbox");
  const { prompt: description, existing_skills: skills } = JSON.parse(prompt.slice(prompt.lastIndexOf("\n") + 1));
  if (!description || !Array.isArray(skills)) fail("Invalid draft prompt");
  const draft = { name: "Draft Codex reviewer", description, instructions: "Review changes.", suggested_skill_ids: [] };
  emit("thread.started", { thread_id: threadId });
  emit("turn.started");
  emit("item.completed", { item: { id: "item_0", type: "agent_message", text: JSON.stringify(draft) } });
  emit("turn.completed", { usage: { input_tokens: 80, cached_input_tokens: 0, output_tokens: 20 } });
  process.exit(0);
}

if (!options["--dangerously-bypass-approvals-and-sandbox"]) fail("Expected an unsandboxed agent run");
const { BATON_RUN_ID, BATON_RUN_TOKEN, BATON_API_URL, BATON_WORKSPACE_ID } = process.env;
if (!BATON_RUN_ID || !BATON_RUN_TOKEN || !BATON_API_URL || !BATON_WORKSPACE_ID) fail("Expected the Baton run environment");
if (process.env.BATON_HOME || process.env.BATON_TOKEN) fail("Daemon credentials must not reach the agent CLI");
const issue = /Baton issue ([\w-]+):/u.exec(prompt)?.[1];
if (!issue) fail("Expected a Baton issue prompt");

const effort = /^model_reasoning_effort="(\w+)"$/u.exec(overrides.find(value => value.startsWith("model_reasoning_effort=")) ?? "")?.[1]
  ?? "default";
const instructed = /<agent_instructions>\n[^\n]+/u.test(prompt);
const reply = `Codex reviewed ${issue} with ${model} at ${effort} effort` +
  `${instructed ? " following the agent instructions" : ""}.`;
const command = { id: "item_0", type: "command_execution", command: `baton issue view ${issue}` };

emit("thread.started", { thread_id: threadId });
emit("turn.started");
if (prompt.split("\n## Triggering Comments\n")[1]?.includes("Hold engine reply")) {
  // Stays inside its turn until the test writes the release marker. Nothing reads stdin again.
  const release = join(process.env.TMPDIR ?? "", `${BATON_RUN_ID}-finish`);
  for (let waited = 0; !existsSync(release); waited++) {
    if (waited > 600) fail("Timed out waiting for the test to release the run");
    await delay(50);
  }
}
emit("item.started", { item: { ...command, aggregated_output: "", exit_code: null, status: "in_progress" } });
emit("item.completed", { item: { ...command, aggregated_output: `Viewed ${issue}\n`, exit_code: 0, status: "completed" } });
emit("item.completed", { item: { id: "item_1", type: "agent_message", text: reply } });
emit("turn.completed", { usage: { input_tokens: 150, cached_input_tokens: 40, output_tokens: 35 } });
