#!/usr/bin/env node
import { Buffer } from "node:buffer";
import { readFileSync, realpathSync } from "node:fs";
import process from "node:process";
import {
  assertRunEnvAndNoTokenLeak, assertScrubbedDaemonEnv, draftRequest, emitEvent as emit, fail, holdUntilTerm, parseFlag,
  postIssueComment, requireIssue,
} from "./fake-cli-kit.mjs";

const args = process.argv.slice(2);
const model = "grok-4.7-build-fast";
const listed = [model, "grok-4.7"];

if (args[0] === "--version") {
  process.stdout.write("grok 1.0.92\n");
  process.exit(0);
}
if (args[0] === "models") {
  process.stdout.write(`You are logged in with grok.com.\n\nDefault model: ${model}\n\nAvailable models:\n  * ${model} (default)\n  - grok-4.7\n`);
  process.exit(0);
}

const flag = name => parseFlag(args, name);
if (flag("--output-format") !== "streaming-json" || !args.includes("--no-memory") ||
  !flag("--cwd") || realpathSync(flag("--cwd")) !== process.cwd() || args.includes("-p") || !flag("--prompt-file")) {
  fail("Expected a Grok headless prompt file");
}
assertScrubbedDaemonEnv({ message: "Expected a scrubbed environment" });
const prompt = readFileSync(flag("--prompt-file"), "utf8");
if (flag("--permission-mode") === "dontAsk") {
  const { prompt: description } = draftRequest(prompt);
  emit("text", { data: JSON.stringify({
    name: "Grok reviewer", description, instructions: "Review changes.", suggested_skill_ids: [],
  }) });
  emit("end", { stopReason: "end_turn" });
  process.exit(0);
}

if (flag("--permission-mode") !== "bypassPermissions") fail("Expected the Baton run environment");
const { BATON_RUN_ID } = assertRunEnvAndNoTokenLeak({
  args, prompt, required: ["BATON_CLI", "BATON_RUN_TOKEN", "BATON_RUN_ID", "TMPDIR"],
});
// After the leak check: a leaked token in --model must be reported as a leak.
// Baton checks the model against the list above before it starts a run.
if (flag("--model") !== undefined && !listed.includes(flag("--model"))) fail("Grok started with a model it does not list");
const issue = requireIssue(prompt);

emit("available_commands", { tools: ["run_terminal_command"], commands: [] });
emit("future_cli_event", { detail: "Grok adapter preserves unfamiliar events." });
const toolCallId = "comment-call";
emit("tool_call", { toolCallId, toolName: "run_terminal_command", status: "pending", rawInput: {
  command: `baton issue comment add ${issue} -`,
} });
emit("tool_call_update", { toolCallId, status: "in_progress" });

if (prompt.includes("Hold this Grok run")) {
  holdUntilTerm({ prefix: "grok", runId: BATON_RUN_ID });
} else {
  const body = `Grok delivered ${issue}.`;
  postIssueComment(issue, body);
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
