#!/usr/bin/env node
// A deterministic stand-in for the Codex CLI. It speaks only the exec surface Baton uses:
// `--version`, `login status`, and `exec [resume <id>] --json ... -` with the prompt on stdin.
import { readFileSync } from "node:fs";
import process from "node:process";
import {
  assertRunEnvAndNoTokenLeak, assertScrubbedDaemonEnv, draftRequest, emitEvent as emit, fail, parseOptions, requireIssue,
  triggeringComments, waitForRelease,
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
const issue = requireIssue(prompt);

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
