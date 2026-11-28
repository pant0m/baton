#!/usr/bin/env node
// A deterministic stand-in for the Claude Code CLI. It speaks only the print-mode surface Baton uses:
// `--version`, `auth status`, and `-p --output-format stream-json|json` with the prompt on stdin, either
// as plain text or, with `--input-format stream-json`, as a stream of user messages that stays open.
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";

const args = process.argv.slice(2);

function fail(message) {
  process.stderr.write(message + "\n");
  process.exit(2);
}

function emit(record) {
  process.stdout.write(JSON.stringify(record) + "\n");
}

if (args.length === 1 && args[0] === "--version") {
  process.stdout.write("2.1.332 (Claude Code)\n");
  process.exit(0);
}
if (args.length === 2 && args[0] === "auth" && args[1] === "status") {
  emit({
    loggedIn: true, authMethod: "claude.ai", subscriptionType: "max", planTier: "max_20x",
    loginExpiresAt: "2026-12-31T00:00:00Z",
  });
  process.exit(0);
}

const valued = new Set([
  "--output-format", "--input-format", "--permission-mode", "--effort", "--model", "--append-system-prompt", "--resume",
  "--mcp-config", "--tools",
]);
const switches = new Set(["-p", "--verbose", "--no-session-persistence", "--replay-user-messages"]);
const options = {};
const addDirs = [];
for (let i = 0; i < args.length; i++) {
  const flag = args[i];
  if (switches.has(flag)) {
    options[flag] = true;
  } else if (flag === "--add-dir" || valued.has(flag)) {
    if (i + 1 >= args.length) fail(`Missing value for ${flag}`);
    const value = args[++i];
    if (flag === "--add-dir") addDirs.push(value);
    else options[flag] = value;
  } else {
    fail(`Unexpected Claude Code argument: ${flag}`);
  }
}
if (!options["-p"]) fail("Expected print mode (-p)");

const streaming = options["--input-format"] === "stream-json";
if (options["--input-format"] && !streaming) fail("Unexpected input format");
if (streaming !== Boolean(options["--replay-user-messages"])) fail("Expected stream input together with replayed user messages");
const stdinLines = streaming ? createInterface({ input: process.stdin })[Symbol.asyncIterator]() : null;

// Resolves with the next stdin message, or null once Baton closes the stream.
async function nextMessage() {
  for (;;) {
    const { value, done } = await stdinLines.next();
    if (done) return null;
    if (value.trim()) return JSON.parse(value);
  }
}

function messageText(message) {
  return message.message.content.map(block => block.text ?? "").join("");
}

const opening = streaming ? await nextMessage() : null;
if (streaming && (opening?.type !== "user" || !opening.uuid)) fail("Expected the prompt as a user message with an ID");
// The read for whatever Baton writes next; null when stdin is plain text or already closed.
let pending = streaming ? nextMessage() : null;
const prompt = opening ? messageText(opening) : readFileSync(0, "utf8");
const model = options["--model"] ?? "claude-sonnet-4-6";

if (options["--output-format"] === "json") {
  // Draft generation: a single JSON result whose text is the draft object.
  if (streaming || !options["--no-session-persistence"] || options["--tools"] !== "") fail("Expected a tool-less, session-less draft");
  const { prompt: description, existing_skills: skills } = JSON.parse(prompt.slice(prompt.lastIndexOf("\n") + 1));
  if (!description || !Array.isArray(skills)) fail("Invalid draft prompt");
  const draft = { name: "Draft Claude Code reviewer", description, instructions: "Review changes.", suggested_skill_ids: [] };
  emit({ type: "result", subtype: "success", is_error: false, session_id: "claude-draft", result: JSON.stringify(draft) });
  process.exit(0);
}

if (options["--output-format"] !== "stream-json" || !options["--verbose"] || options["--permission-mode"] !== "bypassPermissions") {
  fail("Expected streaming print mode with bypassed permissions");
}
const { BATON_RUN_ID, BATON_RUN_TOKEN, BATON_API_URL, BATON_WORKSPACE_ID } = process.env;
if (!BATON_RUN_ID || !BATON_RUN_TOKEN || !BATON_API_URL || !BATON_WORKSPACE_ID) fail("Expected the Baton run environment");
if (process.env.BATON_HOME || process.env.BATON_TOKEN) fail("Daemon credentials must not reach the agent CLI");
const issue = /Baton issue ([\w-]+):/u.exec(prompt)?.[1];
if (!issue) fail("Expected a Baton issue prompt");
if (options["--mcp-config"]) JSON.parse(readFileSync(options["--mcp-config"], "utf8"));

const sessionId = options["--resume"] ?? `claude-session-${BATON_RUN_ID}`;
const effort = options["--effort"] ?? "default";
const instructed = Boolean(options["--append-system-prompt"]?.trim());
const reply = `Claude Code reviewed ${issue} with ${model} at ${effort} effort` +
  `${instructed ? " following the agent instructions" : ""}.`;
const toolId = "toolu_fake_claude_1";
const usage = { input_tokens: 120, output_tokens: 30, cache_read_input_tokens: 50, cache_creation_input_tokens: 0 };

// The real CLI replays a stdin message, under its own ID, when it takes the message into a turn.
function replay(message) {
  emit({ type: "user", uuid: message.uuid, session_id: sessionId, isReplay: true, message: message.message });
}

function say(text) {
  emit({ type: "assistant", session_id: sessionId, message: { model, content: [{ type: "text", text }] } });
}

function declineWithdrawal(request) {
  emit({ type: "control_response", response: { subtype: "success", request_id: request.request_id, response: { cancelled: false } } });
}

emit({ type: "system", subtype: "init", session_id: sessionId, model, cwd: process.cwd(), tools: ["Bash"] });
if (opening) replay(opening);

if (prompt.split("\n## Triggering Comments\n")[1]?.includes("Hold engine reply")) {
  // Stays inside its turn until the test writes the release marker, taking in input sent meanwhile.
  const release = join(process.env.TMPDIR ?? "", `${BATON_RUN_ID}-finish`);
  const idle = Symbol("idle");
  say("Holding the reply.");
  for (let waited = 0; !existsSync(release); waited++) {
    if (waited > 600) fail("Timed out waiting for the test to release the run");
    const next = pending ? await Promise.race([pending, delay(50, idle)]) : await delay(50, idle);
    if (next === idle) continue;
    pending = next ? nextMessage() : null;
    if (next?.type === "control_request") declineWithdrawal(next);
    else if (next?.type === "user" && next.uuid) {
      replay(next);
      say(`Steered: ${messageText(next)}`);
    }
  }
}
emit({
  type: "assistant", session_id: sessionId,
  message: { model, content: [{ type: "tool_use", id: toolId, name: "Bash", input: { command: `baton issue view ${issue}` } }] },
});
emit({
  type: "user", session_id: sessionId,
  message: { content: [{ type: "tool_result", tool_use_id: toolId, is_error: false, content: [{ type: "text", text: `Viewed ${issue}` }] }] },
});
emit({ type: "assistant", session_id: sessionId, message: { model, content: [{ type: "text", text: reply }], usage } });
emit({
  type: "result", subtype: "success", is_error: false, session_id: sessionId, result: reply, num_turns: 2,
  usage, total_cost_usd: 0.0021,
});

// Input that arrives after the turn has ended gets a turn of its own, as it does in the real CLI.
for (let next = await pending; next; next = await nextMessage()) {
  if (next.type === "control_request") {
    declineWithdrawal(next);
  } else if (next.type === "user" && next.uuid) {
    replay(next);
    const followUp = `Claude Code also handled: ${messageText(next)}`;
    say(followUp);
    emit({ type: "result", subtype: "success", is_error: false, session_id: sessionId, result: followUp, num_turns: 1, total_cost_usd: 0.0021 });
  }
}
