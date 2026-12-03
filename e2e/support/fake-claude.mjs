#!/usr/bin/env node
// A deterministic stand-in for the Claude Code CLI. It speaks only the print-mode surface Baton uses:
// `--version`, `auth status`, and `-p --output-format stream-json|json` with the prompt on stdin, either
// as plain text or, with `--input-format stream-json`, as a stream of user messages that stays open.
import { spawnSync } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";
import {
  assertRunEnvAndNoTokenLeak, assertScrubbedDaemonEnv, draftRequest, emitJSON as emit, fail, parseOptions, requireIssue,
  triggeringComments, waitForRelease,
} from "./fake-cli-kit.mjs";

const args = process.argv.slice(2);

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

const { options, repeated } = parseOptions(args, {
  engine: "Claude Code",
  switches: ["-p", "--verbose", "--no-session-persistence", "--replay-user-messages"],
  valued: [
    "--output-format", "--input-format", "--permission-mode", "--effort", "--model", "--append-system-prompt", "--resume",
    "--mcp-config", "--tools",
  ],
  repeated: ["--add-dir", "--plugin-dir"],
});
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
  const { prompt: description, existing_skills: skills } = draftRequest(prompt);
  if (!description || !Array.isArray(skills)) fail("Invalid draft prompt");
  const draft = { name: "Draft Claude Code reviewer", description, instructions: "Review changes.", suggested_skill_ids: [] };
  emit({ type: "result", subtype: "success", is_error: false, session_id: "claude-draft", result: JSON.stringify(draft) });
  process.exit(0);
}

if (options["--output-format"] !== "stream-json" || !options["--verbose"] || options["--permission-mode"] !== "bypassPermissions") {
  fail("Expected streaming print mode with bypassed permissions");
}
const { BATON_RUN_ID } = assertRunEnvAndNoTokenLeak({
  args, prompt, required: ["BATON_RUN_ID", "BATON_RUN_TOKEN", "BATON_API_URL", "BATON_WORKSPACE_ID"],
});
assertScrubbedDaemonEnv();
if (options["--mcp-config"]) JSON.parse(readFileSync(options["--mcp-config"], "utf8"));

if (process.env.BATON_RUN_SCOPE === "chat" || process.env.BATON_RUN_SCOPE === "chat_issue_creation") {
  const sessionId = options["--resume"] ?? `claude-session-${BATON_RUN_ID}`;
  const resumed = Boolean(options["--resume"]);
  const hasDelta = prompt.includes("## Intervening Conversation Delta");
  const hasFullHistory = prompt.includes("Conversation history:");
  let chatReply = `Claude Code chat reply [session=${sessionId}, resumed=${resumed}, delta=${hasDelta}, full_history=${hasFullHistory}]`;
  if (process.env.BATON_RUN_SCOPE === "chat_issue_creation") {
    const request = { jsonrpc: "2.0", id: 1, method: "tools/call", params: {
      name: "baton_create_issue",
      arguments: { title: "Verify staging rollout", description: "Check the canary before promoting the release." },
    } };
    const result = spawnSync(process.env.BATON_CLI, ["mcp", "serve"], {
      input: JSON.stringify(request) + "\n", timeout: 8000, encoding: "utf8",
    });
    if (result.error || result.status !== 0) fail(`Create delegated issue failed: ${result.error || result.stderr || result.status}`);
    const reply = JSON.parse(result.stdout);
    if (reply.result?.isError !== false) fail(`Create delegated issue rejected: ${result.stdout.trim()}`);
    const { id, identifier } = JSON.parse(reply.result.content[0].text);
    chatReply = `Created [${identifier}](mention://issue/${id}).`;
  }
  const usage = { input_tokens: 115, output_tokens: 26, cache_read_input_tokens: resumed ? 75 : 0, cache_creation_input_tokens: 0 };
  emit({ type: "system", subtype: "init", session_id: sessionId, model, cwd: process.cwd(), tools: ["Bash"] });
  if (opening) {
    emit({ type: "user", uuid: opening.uuid, session_id: sessionId, isReplay: true, message: opening.message });
  }
  emit({ type: "assistant", session_id: sessionId, message: { model, content: [{ type: "text", text: chatReply }], usage } });
  emit({ type: "result", subtype: "success", is_error: false, session_id: sessionId, result: chatReply, num_turns: 1, usage, total_cost_usd: 0.0019 });
  for (let next = await pending; next; next = await nextMessage()) {
    if (next.type === "control_request") {
      emit({ type: "control_response", response: { subtype: "success", request_id: next.request_id, response: { cancelled: false } } });
    }
  }
  process.exit(0);
}

const isFollowUpReview = prompt.includes("Plugin lifecycle gate audit required");
const isFollowUpRepair = prompt.includes("Pre-completion verification failed");
const issue = (isFollowUpReview || isFollowUpRepair) ? "FOLLOWUP" : requireIssue(prompt);

if (prompt.includes("## Peer Question")) {
  const askId = /Ask ID:\s*([0-9a-f-]{36})/iu.exec(prompt)?.[1];
  if (!askId) fail("Expected Ask ID in Peer Question prompt");
  const res = spawnSync(process.env.BATON_CLI, [
    "peer", "reply", issue, askId,
    "--body", "Use UUIDv7 so shard keys remain k-sortable without central coordination.",
  ], { stdio: ["ignore", "pipe", "pipe"], timeout: 8000, encoding: "utf8" });
  if (res.status !== 0) fail(`baton peer reply failed (${res.status}): ${res.stderr || res.stdout}`);
}

const dependency = /^\[e2e:mcp-dependency\] ([\w-]+) ([\w-]+)$/mu.exec(prompt);
if (dependency) {
  const [, child, blocker] = dependency;
  const callMCP = (name, toolArgs) => {
    const request = { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: toolArgs } };
    const res = spawnSync(process.env.BATON_CLI, ["mcp", "serve"], {
      input: JSON.stringify(request) + "\n", timeout: 8000, encoding: "utf8",
    });
    if (res.error || res.status !== 0) fail(`${name} failed: ${res.error || res.stderr || res.status}`);
    const response = JSON.parse(res.stdout);
    if (response.id !== request.id || response.result?.isError !== false) {
      fail(`${name} failed: ${res.stdout.trim()}`);
    }
    return JSON.parse(response.result.content[0].text);
  };

  callMCP("baton_add_issue_dependency", { issue: child, blocker });
  const { waiting_on } = callMCP("baton_issue_dependencies", { issue: child });
  if (!waiting_on.some(row => row.identifier === blocker && row.state === "waiting")) {
    fail(`Expected ${child} to be waiting on ${blocker} in the MCP response`);
  }
}

if (prompt.includes("[e2e:plugin-hooks]") && !isFollowUpReview && !isFollowUpRepair) {
  const sys = typeof options["--append-system-prompt"] === "string" ? options["--append-system-prompt"] : "";
  if (!repeated["--plugin-dir"]?.length) fail("Expected --plugin-dir for Claude plugin run");
  if (!sys.includes("[PreComplete]")) fail("Expected PreComplete gate in Claude system prompt");
  if (sys.includes("[Stop]")) fail("Claude native-hooks engine must NOT duplicate Stop gate in system prompt");
  writeFileSync(join(process.cwd(), "status.txt"), "fixed\n");
  writeFileSync(join(process.cwd(), "audit.txt"), "audited\n");
} else if (isFollowUpReview) {
  writeFileSync(join(process.cwd(), "audit.txt"), "audited\n");
} else if (isFollowUpRepair) {
  writeFileSync(join(process.cwd(), "status.txt"), "fixed\n");
}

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

if (triggeringComments(prompt)?.includes("Hold engine reply")) {
  // Stays inside its turn until the test writes the release marker, taking in input sent meanwhile.
  const idle = Symbol("idle");
  say("Holding the reply.");
  await waitForRelease(BATON_RUN_ID, async () => {
    const next = pending ? await Promise.race([pending, delay(50, idle)]) : await delay(50, idle);
    if (next === idle) return;
    pending = next ? nextMessage() : null;
    if (next?.type === "control_request") declineWithdrawal(next);
    else if (next?.type === "user" && next.uuid) {
      replay(next);
      say(`Steered: ${messageText(next)}`);
    }
  });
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
