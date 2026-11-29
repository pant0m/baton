#!/usr/bin/env node
import { readFileSync } from "node:fs";
import process from "node:process";
import {
  assertRunEnvAndNoTokenLeak, assertScrubbedDaemonEnv, draftRequest, emitEvent as emit, fail, holdUntilTerm,
  parseOptions, postIssueComment, requireIssue,
} from "./fake-cli-kit.mjs";

const args = process.argv.slice(2);
const defaultModel = "ollama/qwen2.5-coder:7b";

if (args.length === 1 && args[0] === "--version") {
  process.stdout.write("praisonai-code 0.4.12\n");
  process.exit(0);
}

if (args[0] !== "run") {
  fail(`Unexpected PraisonAI command: ${args.join(" ")}`);
}

let rest = args.slice(1);
if (rest.at(-1) !== "-") {
  fail("Expected the prompt on stdin");
}
rest = rest.slice(0, -1);

const { options } = parseOptions(rest, {
  engine: "PraisonAI",
  switches: ["--no-tools", "--verbose"],
  valued: ["--output", "--session", "--model", "--mcp-config"],
});

if (options["--output"] !== "stream-json") {
  fail("Expected PraisonAI stream-json output");
}

assertScrubbedDaemonEnv();
const prompt = readFileSync(0, "utf8");
const model = typeof options["--model"] === "string"
  ? options["--model"]
  : (process.env.PRAISONAI_MODEL || defaultModel);

if (options["--no-tools"]) {
  const { prompt: description, existing_skills: skills } = draftRequest(prompt);
  if (!description || !Array.isArray(skills)) fail("Invalid draft prompt");
  emit("session", { session_id: "praisonai-draft" });
  emit("assistant", {
    text: JSON.stringify({
      name: "PraisonAI reviewer",
      description,
      instructions: "Review changes locally.",
      suggested_skill_ids: [],
    }),
  });
  emit("end", { session_id: "praisonai-draft" });
  process.exit(0);
}

const { BATON_RUN_ID } = assertRunEnvAndNoTokenLeak({
  args, prompt, required: ["BATON_CLI", "BATON_RUN_TOKEN", "BATON_RUN_ID", "TMPDIR"],
});
if (typeof options["--mcp-config"] === "string") {
  JSON.parse(readFileSync(options["--mcp-config"], "utf8"));
}
const issue = requireIssue(prompt);
const sessionId = typeof options["--session"] === "string"
  ? options["--session"]
  : `praisonai-session-${BATON_RUN_ID}`;

emit("session", { session_id: sessionId });
emit("future_cli_event", { detail: "PraisonAI adapter preserves unfamiliar events." });
emit("thinking", { text: `Planning offline run for ${issue}` });
const callId = "comment-call";
emit("tool_call", {
  call_id: callId,
  name: "run_shell",
  args: { command: `baton issue comment add ${issue} -` },
});
emit("tool_update", { call_id: callId, name: "run_shell", output: "in_progress" });

if (prompt.includes("Hold this PraisonAI run")) {
  holdUntilTerm({ prefix: "praisonai", runId: BATON_RUN_ID });
} else {
  const body = `PraisonAI delivered ${issue}.`;
  postIssueComment(issue, body);
  emit("tool_result", { call_id: callId, name: "run_shell", output: body, is_error: false });
  emit("text_delta", { delta: "PraisonAI completed " });
  emit("text_delta", { delta: `${issue}.` });
  emit("usage", {
    provider: model.includes("/") ? model.split("/")[0] : "ollama",
    model,
    input_tokens: 18,
    output_tokens: 7,
    cache_read_tokens: 3,
  });
  emit("end", { session_id: sessionId });
}
