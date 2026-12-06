#!/usr/bin/env node
// A deterministic stand-in for the Codex CLI commands Baton uses.
import { spawnSync } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { URL } from "node:url";
import {
  assertRunEnvAndNoTokenLeak, assertScrubbedDaemonEnv, draftRequest, emitEvent as emit, fail, parseOptions, postIssueComment,
  requireIssue, triggeringComments, waitForRelease,
} from "./fake-cli-kit.mjs";

const args = process.argv.slice(2);

if (args.length === 1 && args[0] === "--version") {
  process.stdout.write("codex-cli 0.171.0\n");
  process.exit(0);
}
if (args.length === 2 && args[0] === "login" && args[1] === "status") {
  process.stdout.write("Logged in using ChatGPT\n");
  process.exit(0);
}
if (args.length === 2 && args[0] === "debug" && args[1] === "models") {
  process.stdout.write(readFileSync(new URL("../../server/pkg/agent/codex/testdata/models.json", import.meta.url), "utf8"));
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

const { options, repeated: { "-c": overrides } } = parseOptions(rest, {
  engine: "Codex",
  switches: ["--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "--ephemeral"],
  valued: ["-C", "-m", "-s"],
  repeated: ["-c"],
});
if (!options["--json"] || !options["--skip-git-repo-check"]) fail("Expected JSONL output outside a git check");
if (resumeId && options["-C"]) fail("Resumed sessions keep their original working directory");

const prompt = readFileSync(0, "utf8");
const model = options["-m"] ?? "gpt-5.3-codex";
const threadId = resumeId ?? `codex-thread-${process.env.BATON_RUN_ID ?? "draft"}`;

if (options["--ephemeral"]) {
  // Draft generation: a read-only, ephemeral turn whose final message is the draft object.
  if (options["-s"] !== "read-only") fail("Expected a read-only draft sandbox");
  const { prompt: description, existing_skills: skills } = draftRequest(prompt);
  if (!description || !Array.isArray(skills)) fail("Invalid draft prompt");
  const draft = { name: "Draft Codex reviewer", description, instructions: "Review changes.", suggested_skill_ids: [] };
  emit("thread.started", { thread_id: threadId });
  emit("turn.started");
  emit("item.completed", { item: { id: "item_0", type: "agent_message", text: JSON.stringify(draft) } });
  emit("turn.completed", { usage: { input_tokens: 80, cached_input_tokens: 0, output_tokens: 20 } });
  process.exit(0);
}

if (!options["--dangerously-bypass-approvals-and-sandbox"]) fail("Expected an unsandboxed agent run");
const { BATON_RUN_ID } = assertRunEnvAndNoTokenLeak({
  args, prompt, required: ["BATON_RUN_ID", "BATON_RUN_TOKEN", "BATON_API_URL", "BATON_WORKSPACE_ID"],
});
assertScrubbedDaemonEnv();

if (process.env.BATON_RUN_SCOPE === "chat") {
  const resumed = Boolean(resumeId);
  const hasDelta = prompt.includes("## Intervening Conversation Delta");
  const hasFullHistory = prompt.includes("Conversation history:");
  const chatReply = `Codex chat reply [session=${threadId}, resumed=${resumed}, delta=${hasDelta}, full_history=${hasFullHistory}]`;
  emit("thread.started", { thread_id: threadId });
  emit("turn.started");
  emit("item.completed", { item: { id: "item_chat_0", type: "agent_message", text: chatReply } });
  emit("turn.completed", { usage: { input_tokens: 110, cached_input_tokens: resumed ? 80 : 0, output_tokens: 28 } });
  process.exit(0);
}

const isFollowUpReview = prompt.includes("Plugin lifecycle gate audit required");
const isFollowUpRepair = prompt.includes("Pre-completion verification failed");
const issue = (isFollowUpReview || isFollowUpRepair) ? "FOLLOWUP" : requireIssue(prompt);

const peerAskMatch = /\[e2e:peer-ask:([^\]]+)\]/u.exec(prompt);
if (prompt.includes("## Peer Reply Received")) {
  postIssueComment(issue, `Codex completed delivery using peer reply [resumed=${Boolean(resumeId)}, session=${threadId}]`);
} else if (peerAskMatch && !resumeId) {
  const res = spawnSync(process.env.BATON_CLI, [
    "peer", "ask", issue, "--to", peerAskMatch[1],
    "--body", "Should ledger settlement_id use UUIDv7 or monotonic bigint?",
  ], { stdio: ["ignore", "pipe", "pipe"], timeout: 8000, encoding: "utf8" });
  if (res.status !== 0) fail(`baton peer ask failed (${res.status}): ${res.stderr || res.stdout}`);
} else if (prompt.includes("## Milestone Checkpoint Handoff")) {
  postIssueComment(issue, `Codex completed Stage 2 after checkpoint handoff [resumed=${Boolean(resumeId)}, session=${threadId}]`);
} else if (prompt.includes("[e2e:checkpoint-continue]")) {
  const res = spawnSync(process.env.BATON_CLI, [
    "issue", "checkpoint", issue,
    "--body", "Completed Stage 1 schema migration; next leg: Stage 2 backfill",
    "--continue=true", "--fresh-session=true",
  ], { stdio: ["ignore", "pipe", "pipe"], timeout: 8000, encoding: "utf8" });
  if (res.status !== 0) fail(`baton issue checkpoint failed (${res.status}): ${res.stderr || res.stdout}`);
}

if (prompt.includes("[e2e:plugin-hooks-secret]") && !isFollowUpReview && !isFollowUpRepair) {
  const fakeSecret = "sk-" + "ant-api03-secret-token-should-be-redacted-1234567890abcdef";
  writeFileSync(
    join(process.cwd(), "leaked.go"),
    `package demo\n\nconst DemoToken = "${fakeSecret}"\n`,
  );
  writeFileSync(join(process.cwd(), "status.txt"), "fixed\n");
  writeFileSync(join(process.cwd(), "audit.txt"), "audited\n");
} else if (prompt.includes("[e2e:plugin-hooks]") && !isFollowUpReview && !isFollowUpRepair) {
  if (!prompt.includes("## Plugin Harness Gates")) fail("Expected Plugin Harness Gates in Codex prompt");
  if (!prompt.includes("[PreComplete]") || !prompt.includes("[Stop]")) {
    fail("Expected BOTH PreComplete and Stop plugin gates in non-native Codex prompt");
  }
  // Write a real clean code change plus a broken status.txt so the PreComplete plugin script triggers a real repair turn!
  writeFileSync(
    join(process.cwd(), "feature.go"),
    "package demo\n\n// Answer computes the release verification value.\nfunc Answer() int {\n\treturn 42\n}\n",
  );
  writeFileSync(join(process.cwd(), "status.txt"), "broken\n");
} else if (prompt.includes("[e2e:checked-close]")) {
  writeFileSync(join(process.cwd(), "verified.txt"), "verified\n");
  const res = spawnSync(process.env.BATON_CLI, ["issue", "status", issue, "done"], {
    stdio: ["ignore", "pipe", "pipe"], timeout: 8000, encoding: "utf8",
  });
  if (res.status !== 0) fail(`baton issue status done failed (${res.status}): ${res.stderr || res.stdout}`);
  if (!res.stdout.includes("in_progress") || !res.stdout.includes("passed machine checks") || !res.stdout.includes("Finish this run")) {
    fail(`Expected pending completion guidance from baton issue status, got: ${res.stdout}`);
  }
} else if (isFollowUpReview) {
  writeFileSync(join(process.cwd(), "audit.txt"), "audited\n");
} else if (isFollowUpRepair) {
  writeFileSync(join(process.cwd(), "status.txt"), "fixed\n");
}

const effort = /^model_reasoning_effort="(\w+)"$/u.exec(overrides.find(value => value.startsWith("model_reasoning_effort=")) ?? "")?.[1]
  ?? "default";
const instructed = /<agent_instructions>\n[^\n]+/u.test(prompt);
const reply = `Codex reviewed ${issue} with ${model} at ${effort} effort` +
  `${instructed ? " following the agent instructions" : ""}.`;
const command = { id: "item_0", type: "command_execution", command: `baton issue view ${issue}` };

emit("thread.started", { thread_id: threadId });
emit("turn.started");
if (triggeringComments(prompt)?.includes("Hold engine reply")) {
  // Stays inside its turn until the test writes the release marker. Nothing reads stdin again.
  await waitForRelease(BATON_RUN_ID);
}
emit("item.started", { item: { ...command, aggregated_output: "", exit_code: null, status: "in_progress" } });
emit("item.completed", { item: { ...command, aggregated_output: `Viewed ${issue}\n`, exit_code: 0, status: "completed" } });
emit("item.completed", { item: { id: "item_1", type: "agent_message", text: reply } });
emit("turn.completed", { usage: { input_tokens: 150, cached_input_tokens: 40, output_tokens: 35 } });
