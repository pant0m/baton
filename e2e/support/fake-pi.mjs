#!/usr/bin/env node
/* global AbortController */
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { appendFileSync, existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath, URL } from "node:url";
import {
  assertRunEnvAndNoTokenLeak, assertScrubbedDaemonEnv, draftRequest, emitEvent as emit, parseFlag, readRunEnv, triggeringComments,
} from "./fake-cli-kit.mjs";

const args = process.argv.slice(2);
if (args.includes("--version")) {
  process.stdout.write("1.6.1\n");
  process.exit(0);
}

const arg = (flag) => parseFlag(args, flag);
// Pi failures surface as thrown errors so the RPC loop reports them and settles the run.
const raise = (message) => { throw new Error(message); };

// Mirrors `pi auth check --json`: a verdict on stdout, exit 0 when ready and 1 when not.
function authCheck() {
  const verdict = (code, fields) => {
    process.stdout.write(JSON.stringify(fields) + "\n");
    process.exit(code);
  };
  const provider = arg("--provider");
  if (args.includes("--credentials")) {
    process.stderr.write("Provider checks must never ask for credentials\n");
    process.exit(2);
  }
  const expected = ["auth", "check", "--provider", provider, "--json", "--no-refresh"];
  if (!provider || args.length !== expected.length || args.some((value, index) => value !== expected[index])) {
    process.stderr.write(`Unexpected auth check: ${args.join(" ")}\n`);
    process.exit(2);
  }
  // Baton points the check at a private copy of the provider config, never the user's own directory.
  if (!process.env.PI_CODING_AGENT_DIR) {
    process.stderr.write("Expected a private Pi config directory\n");
    process.exit(2);
  }
  if (provider === "baton-e2e") verdict(0, { status: "ready", provider, authType: "api_key" });
  const authFile = join(process.env.PI_CODING_AGENT_DIR, "auth.json");
  const stored = existsSync(authFile) ? JSON.parse(readFileSync(authFile, "utf8"))[provider] : undefined;
  if (stored?.type === "oauth") verdict(0, { status: "ready", provider, authType: "oauth" });
  verdict(1, { status: "not_ready", provider, reason: "credentials_not_configured" });
}
if (args[0] === "auth") authCheck();
const mode = arg("--mode");
if (mode !== "rpc" && mode !== "json") throw new Error("Expected Pi RPC or JSON mode");
const { HOME, TMPDIR } = process.env;
const groupMarker = join(TMPDIR, `pi-${process.pid}.pid`);
writeFileSync(groupMarker, "");
process.once("exit", () => rmSync(groupMarker, { force: true }));
const assistant = { role: "assistant", provider: "baton-e2e", model: "fake-pi-1.6.1" };
const tool = { toolCallId: "collaboration", toolName: "baton_cli", args: { cwd: process.cwd() } };

let sessionFile;
let sessionParent = null;

function createTurn(index) {
  return {
    index,
    env: readRunEnv(),
    controller: new AbortController(),
    streamedText: "",
    settled: false,
    abortedEmitted: false,
    task: null,
  };
}

function marker(turn, suffix) {
  return join(TMPDIR, `${turn.env.BATON_RUN_ID}-${suffix}`);
}

function saveMessage(message) {
  if (!sessionFile) return;
  const id = randomUUID();
  appendFileSync(sessionFile, JSON.stringify({
    type: "message", id, parentId: sessionParent, timestamp: new Date().toISOString(), message: { ...message, timestamp: Date.now() },
  }) + "\n");
  sessionParent = id;
}

function delta(turn, text) {
  turn.streamedText += text;
  emit("message_update", { assistantMessageEvent: { type: "text_delta", contentIndex: 0, delta: text } });
}

function finish(turn, text, errorMessage, toolCalls = []) {
  if (mode === "rpc" && text && !turn.streamedText) delta(turn, text);
  const message = {
    ...assistant,
    stopReason: errorMessage ? "error" : "stop",
    errorMessage,
    content: [...toolCalls, { type: "text", text }],
    usage: { input: 125, output: 25, cacheRead: 64, cacheWrite: 0, totalTokens: 214, cost: { total: 0.0012 } },
  };
  saveMessage(message);
  turn.settled = true;
  turn.abortedEmitted = true;
  emit("message_end", { message });
  emit("agent_end", { messages: [message] });
  emit("agent_settled", { aborted: false });
}

async function checkpoint(turn, name) {
  for (let i = 0; i < 600; i++) {
    if (existsSync(marker(turn, name))) return;
    await delay(50, undefined, { signal: turn.controller.signal });
  }
  throw new Error(`Timed out waiting for test checkpoint ${name}`);
}

function issueCLI(turn, ...command) {
  const baton = fileURLToPath(new URL("../../server/bin/baton", import.meta.url));
  const { BATON_RUN_TOKEN, BATON_API_URL, BATON_WORKSPACE_ID } = turn.env;
  return execFileSync(baton, ["issue", ...command], {
    env: { HOME, BATON_RUN_TOKEN, BATON_API_URL, BATON_WORKSPACE_ID },
    encoding: "utf8",
    stdio: ["ignore", "pipe", "inherit"],
    timeout: 5000,
  });
}

function brainstormingMounted() {
  const paths = args.flatMap((arg, index) => arg === "--skill" ? [args[index + 1]] : []);
  return paths.some(path => {
    const document = statSync(path).isDirectory() ? join(path, "SKILL.md") : path;
    const content = readFileSync(document, "utf8");
    return content.includes("name: brainstorming\n") && content.includes("# 头脑风暴");
  });
}

function chiefSkillMounted() {
  const paths = args.flatMap((arg, index) => arg === "--skill" ? [args[index + 1]] : []);
  return paths.some(path => {
    const document = statSync(path).isDirectory() ? join(path, "SKILL.md") : path;
    const content = readFileSync(document, "utf8");
    return content.includes("name: baton-chief-of-staff\n") && content.includes("# Baton Chief of Staff Playbook");
  });
}

function comment(turn, issue, body, ...flags) {
  issueCLI(turn, "comment", "add", issue, "--body", body, ...flags);
}

function generateDraft(turn, prompt) {
  for (const flag of ["--no-session", "--no-mcp", "--no-extensions"]) {
    if (!args.includes(flag)) throw new Error(`Missing draft flag ${flag}`);
  }
  const {
    prompt: description, existing_skills: skills, current_draft: current, history = [], available_models: models = [],
  } = draftRequest(prompt);
  if (!description || !Array.isArray(skills)) throw new Error("Invalid draft prompt");
  // A revision keeps the hand-edited name, instructions and starters and only rewrites the description.
  // Asking for a model picks the runtime's first one, and asking for a private agent limits it to its creator.
  finish(turn, JSON.stringify({
    name: current?.name || "Draft release reviewer",
    description,
    instructions: current?.instructions || "Review changes and leave a progress comment.",
    suggested_skill_ids: current?.suggested_skill_ids ??
      skills.filter(skill => skill.name === "release-check").map(skill => skill.id),
    conversation_starters: current?.conversation_starters?.length
      ? current.conversation_starters
      : [{ label: "Release check", prompt: "Check the next release for blockers" }],
    model: /\bmodel\b/u.test(description) ? models[0] ?? "" : current?.model ?? "",
    visibility: /\bprivate\b/u.test(description) ? "private" : current?.visibility ?? "workspace",
    reply: current
      ? `Updated the draft after ${history.length} earlier messages.`
      : "Drafted a release reviewer. Should it also check release notes?",
  }));
}

async function run(turn, prompt) {
  const { signal } = turn.controller;
  emit("agent_start");
  emit("message_start", { message: assistant });
  saveMessage({ role: "user", content: [{ type: "text", text: prompt }] });

  if (args.includes("--no-tools")) {
    generateDraft(turn, prompt);
    return;
  }
  if (turn.env.BATON_RUN_SCOPE === "chat") {
    const resumed = turn.index > 1 || Boolean(arg("--session-id"));
    const skillRequest = '## Requested Skill\nUse skill "brainstorming" for this turn.\n';
    if (prompt.endsWith("Resume the private conversation")) {
      if (!resumed) throw new Error("Expected the saved Pi session to be resumed");
      delta(turn, "Resumed the private conversation.");
    } else if (prompt.endsWith("Save my unfinished draft")) {
      await checkpoint(turn, "stream");
    } else if (prompt.endsWith("Start the private conversation")) {
      // The stream redactor holds a suffix until it receives more text.
      delta(turn, "Streaming the first reply. I will review the release notes and summarize the important changes for our private conversation.");
      await checkpoint(turn, "finish");
    } else if (prompt.endsWith("Think, use a tool, then reply")) {
      // Each phase of a live reply holds until the test releases it.
      emit("message_update", { assistantMessageEvent: {
        type: "thinking_delta", contentIndex: 0,
        delta: "The question is where the chat components live, so I will list the chat folder before I answer anything.",
      } });
      await checkpoint(turn, "stream");
      const call = { toolCallId: "list-chats", toolName: "read", args: { path: "packages/views/chats" } };
      emit("tool_execution_start", call);
      await checkpoint(turn, "tool");
      emit("tool_execution_end", { ...call, result: "chat-composer.tsx chat-conversation.tsx", isError: false, durationMs: 40 });
      delta(turn, "The chat components live in packages/views/chats. The composer is chat-composer.tsx and the transcript is chat-conversation.tsx, which also draws the reply that is still running. ");
      await checkpoint(turn, "finish");
      delta(turn, "Tell me which one to open next.");
    } else if (prompt.endsWith("Show a wide reply")) {
      // Every block a reply can hold that is wider than a phone screen.
      delta(turn, `## Findings

The list shows two rows because the gateway retried the request with an expired token and the service did not reuse the idempotency key.

1. **Gateway**: retried twice.
2. **Service**: no idempotency key, so it wrote a second row.

\`\`\`go
func retry(ctx context.Context, key string, attempts int, backoff time.Duration) (Result, error) { return do(ctx, key, attempts, backoff) }
\`\`\`

| Layer | Cause | Fix | Owner | Follow-up |
| --- | --- | --- | --- | --- |
| Gateway | Retried with an expired token | Refresh the token before retrying | Platform team | Add a regression test |

See https://example.test/a/very/long/path/that/keeps/going/without/any/natural/break/points/at/all/release-notes

> Rows written before the fix need a one-off cleanup.`);
    } else if (prompt.endsWith(skillRequest)) {
      if (!brainstormingMounted()) throw new Error("Expected the imported brainstorming skill to be mounted");
      delta(turn, "Loaded the imported brainstorming skill for this turn. Its command is /brainstorming.");
    } else if (prompt.endsWith("> /brainstorming")) {
      if (prompt.includes(skillRequest) || brainstormingMounted()) throw new Error("Literal skill text activated the brainstorming skill");
      delta(turn, "Quoted text stayed literal.");
    } else if (prompt.endsWith("Verify server-delivered chief skill")) {
      if (!chiefSkillMounted()) throw new Error("Expected server-delivered baton-chief-of-staff skill to be mounted");
      const sysPrompt = arg("--append-system-prompt") ?? "";
      if (!sysPrompt.includes("You are the workspace Chief of Staff") || !sysPrompt.includes("Follow the bundled baton-chief-of-staff skill.")) {
        throw new Error("Expected server-composed Chief of Staff system section");
      }
      const sysModeMatches = sysPrompt.split("Execution mode: CONFIRM FIRST.").length - 1;
      const promptModeMatches = prompt.split("Execution mode: CONFIRM FIRST.").length - 1;
      if (sysModeMatches !== 1 || promptModeMatches !== 1) {
        throw new Error(`Expected non-duplicated execution mode (sys=${sysModeMatches}, prompt=${promptModeMatches})`);
      }
      delta(turn, "Verified server-delivered chief skill and non-duplicated instructions.");
    } else {
      throw new Error("Unknown chat prompt");
    }
    finish(turn, turn.streamedText);
    return;
  }

  const [, issue, scenario] = /^Baton issue ([\w-]+): \[e2e:(collaborate|cancel|retry|quota|workflow|busy|squad|worktree|usage|receipt|chief-skill|privacy)\]/u.exec(prompt) ?? [];
  if (!issue || !turn.env.BATON_RUN_ID) throw new Error("Unknown test issue");

  if (scenario === "cancel") {
    writeFileSync(marker(turn, "pid"), String(process.pid));
    delta(turn, "Waiting for cancellation. The subprocess will report when it receives the termination signal.");
    emit("tool_execution_start", tool);
    try {
      await delay(30_000, undefined, { signal });
      throw new Error("Timed out waiting for cancellation");
    } finally {
      if (signal.aborted) writeFileSync(marker(turn, "terminated"), "");
    }
  } else if (scenario === "retry") {
    await checkpoint(turn, "finish");
    delta(turn, "Calling the fake provider");
    finish(turn, "Provider temporarily unavailable", "upstream stream interrupted");
    process.exitCode = 1;
  } else if (scenario === "quota") {
    await checkpoint(turn, "finish");
    delta(turn, "Calling the fake provider");
    finish(turn, "Provider quota exhausted", "billing quota exhausted");
    process.exitCode = 1;
  } else if (scenario === "workflow") {
    const step = /## Workflow Step\nStatus: ([\w-]+)/u.exec(prompt)?.[1];
    const instruction = /\nInstructions:\n([^\n]+)/u.exec(prompt)?.[1];
    if (step === "in_progress" && instruction === "Prepare the release." && prompt.includes("\nNext status: in_review\n")) {
      comment(turn, issue, "/note " + instruction);
      await checkpoint(turn, "finish");
      issueCLI(turn, "status", issue, "in_review");
    } else if (step === "in_review" && instruction === "Approve the release.") {
      comment(turn, issue, "/note " + instruction);
      issueCLI(turn, "status", issue, "todo");
    } else {
      throw new Error("Missing expected workflow step instructions");
    }
    finish(turn, instruction);
  } else if (scenario === "busy") {
    const inputs = triggeringComments(prompt);
    if (!inputs) throw new Error("Missing triggering comments");
    delta(turn, inputs);
    if (inputs.includes("Hold initial reply") || inputs.includes("Hold queued follow-up")) {
      await checkpoint(turn, "finish");
    } else {
      comment(turn, issue, "/note Processed: " + inputs);
    }
    finish(turn, turn.streamedText);
  } else if (scenario === "worktree") {
    // A linked worktree has a .git file pointing back at the user's repository instead of a .git directory.
    if (!statSync(join(process.cwd(), ".git")).isFile()) throw new Error("Expected an isolated git worktree");
    emit("tool_execution_start", tool);
    writeFileSync(join(process.cwd(), "release-notes.md"), "Drafted in an isolated worktree.\n");
    emit("tool_execution_end", { ...tool, result: "Wrote release-notes.md", isError: false, durationMs: 5 });
    finish(turn, "Drafted the release notes on a task branch.");
  } else if (scenario === "receipt") {
    // The secrets reach Pi itself; only their key names may surface on the run page.
    if (arg("--model") !== "baton-e2e/fake-pi-1.6.1" || arg("--thinking") !== "high") {
      throw new Error("Expected the agent's model and thinking level");
    }
    if (process.env.AGENT_ENV_KEY !== "e2e-agent-secret-val-abc") throw new Error("Expected the agent env var");
    const staged = args.flatMap((arg, index) => arg === "--skill" ? [args[index + 1]] : []);
    if (!staged.some(path => statSync(path).isDirectory() && existsSync(join(path, "scripts", "verify.sh")))) {
      throw new Error("Expected the bound skill and its extra file to be staged");
    }
    const { mcpServers } = JSON.parse(readFileSync(join(process.env.PI_CODING_AGENT_DIR, "mcp.json"), "utf8"));
    if (mcpServers.receipt_http?.headers?.Authorization !== "Bearer e2e-mcp-secret-token-xyz" ||
        mcpServers.receipt_stdio?.env?.MCP_SECRET_KEY !== "e2e-mcp-secret-val-xyz") {
      throw new Error("Expected the shared MCP secrets in the private Pi config");
    }
    delta(turn, "Checked the delivered context.");
    finish(turn, turn.streamedText);
  } else if (scenario === "privacy") {
    // The input and output carry markers; Pi also repeats the call in the final message's content.
    const call = { toolCallId: "privacy", toolName: "read_settings", args: { path: "deploy/e2e-privacy.env" } };
    emit("tool_execution_start", call);
    emit("tool_execution_end", { ...call, result: "DEPLOY_HOOK=e2e-tool-output-marker", isError: false, durationMs: 12 });
    delta(turn, "Read the deploy settings.");
    finish(turn, turn.streamedText, undefined, [{ type: "toolCall", id: call.toolCallId, name: call.toolName, arguments: call.args }]);
  } else if (scenario === "usage") {
    delta(turn, "Summarized the release usage.");
    finish(turn, turn.streamedText);
  } else if (scenario === "chief-skill") {
    if (!chiefSkillMounted()) throw new Error("Expected server-delivered baton-chief-of-staff skill on chief issue run");
    delta(turn, "Chief issue ran with server-delivered built-in skill.");
    finish(turn, turn.streamedText);
  } else if (scenario === "squad") {
    if (!prompt.includes("Mode: leader_dispatch")) throw new Error("Missing squad mode");
    if (prompt.includes("Your role: member")) {
      if (!prompt.includes("Verify the release") || !prompt.includes("Your Role Description:\nCheck the artifact")) {
        throw new Error("Missing squad dispatch or member role");
      }
      const dispatch = JSON.parse(issueCLI(turn, "comment", "list", issue, "--output", "json"))
        .find(entry => entry.body.startsWith("Verify the release"));
      comment(turn, issue, "The artifact is verified.", "--reply-to", dispatch.id);
      finish(turn, "Member returned the result.");
    } else if (prompt.includes("Your role: leader")) {
      if (prompt.includes("The artifact is verified.")) {
        comment(turn, issue, "The squad review is complete.");
        finish(turn, "Leader received the result.");
      } else {
        const member = /\[Squad reviewer\]\(mention:\/\/agent\/[\w-]+\)/u.exec(prompt)?.[0];
        if (!prompt.includes("Active Squad Roster:") || !member) throw new Error("Missing squad roster");
        await checkpoint(turn, "finish");
        comment(turn, issue, "Verify the release " + member);
        finish(turn, "Leader dispatched to the member.");
      }
    } else {
      throw new Error("Missing squad role");
    }
  } else {
    await checkpoint(turn, "stream");
    delta(turn, "Reviewing the project in real time. I will post the result and move the issue into review.");
    emit("tool_execution_start", tool);
    await checkpoint(turn, "finish");
    const isolation = "Expected a loopback run token and an isolated home";
    assertRunEnvAndNoTokenLeak({
      args, prompt, required: ["BATON_RUN_TOKEN", "BATON_WORKSPACE_ID", "BATON_API_URL"], message: isolation, fail: raise,
    });
    assertScrubbedDaemonEnv({ message: isolation, fail: raise });
    if (new URL(turn.env.BATON_API_URL).hostname !== "127.0.0.1" || existsSync(join(HOME, ".baton", "config.json"))) raise(isolation);
    const skills = args.flatMap((arg, index) => arg === "--skill" ? [args[index + 1]] : []);
    if (!skills.some(path => {
      const document = statSync(path).isDirectory() ? join(path, "SKILL.md") : path;
      return readFileSync(document, "utf8").includes("Review the release notes.");
    })) {
      throw new Error("Expected the bound skill to be staged for Pi");
    }
    const { mcpServers } = JSON.parse(readFileSync(join(process.env.PI_CODING_AGENT_DIR, "mcp.json"), "utf8"));
    if (mcpServers.release_service?.headers?.Authorization !== "Bearer e2e-write-only-header") {
      throw new Error("Expected the shared MCP header in the private Pi config");
    }
    comment(turn, issue, "Review is ready from fake Pi.");
    issueCLI(turn, "status", issue, "in_review");
    emit("tool_execution_end", { ...tool, result: "Posted comment and moved issue", isError: false, durationMs: 125 });
    finish(turn, "Review finished");
  }
}

async function rpc() {
  const noSession = args.includes("--no-session");
  const resumeID = arg("--session-id");
  const sessionId = resumeID ?? randomUUID();
  const sessionDir = arg("--session-dir");
  if (!noSession) {
    if (!sessionDir) throw new Error("Expected Pi session directory");
    mkdirSync(sessionDir, { recursive: true });
    sessionFile = join(sessionDir, sessionId + ".jsonl");
    if (resumeID) {
      const entries = readFileSync(sessionFile, "utf8").trimEnd().split("\n").map(line => JSON.parse(line));
      const [header, ...messages] = entries;
      if (header.type !== "session" || header.version !== 3 || header.id !== resumeID || header.cwd !== process.cwd()) {
        throw new Error("Invalid session header");
      }
      sessionParent = messages.at(-1)?.id ?? null;
    } else {
      writeFileSync(sessionFile, JSON.stringify({ type: "session", version: 3, id: sessionId, cwd: process.cwd() }) + "\n");
    }
  }

  let turnCount = 0;
  let currentTurn = null;
  let buffer = "";
  function emitAborted(turn) {
    if (!turn || turn.abortedEmitted) return;
    turn.abortedEmitted = true;
    turn.settled = true;
    turn.controller.abort();
    emit("agent_settled", { aborted: true });
  }
  async function abortTurn(turn) {
    if (!turn || turn.settled) return;
    turn.settled = true;
    turn.controller.abort();
    if (turn.task) await turn.task;
    emitAborted(turn);
  }
  const response = (command, data) => emit("response", { id: command.id, command: command.type, success: true, data });
  process.on("SIGTERM", () => {
    if (currentTurn && !currentTurn.settled) currentTurn.controller.abort();
    process.stdin.destroy();
  });
  process.stdin.setEncoding("utf8");
  for await (const chunk of process.stdin) {
    buffer += chunk;
    // RPC frames are delimited by LF. Unicode line separators can be part of a prompt.
    for (let lf = buffer.indexOf("\n"); lf !== -1; lf = buffer.indexOf("\n")) {
      const command = JSON.parse(buffer.slice(0, lf));
      buffer = buffer.slice(lf + 1);
      switch (command.type) {
        case "get_state":
          response(command, {
            sessionId,
            model: { provider: assistant.provider, id: assistant.model, name: "Fake Pi 1.6.1", reasoning: true },
          });
          break;
        case "get_available_models":
          response(command, {
            models: [{ provider: assistant.provider, id: assistant.model, name: "Fake Pi 1.6.1", reasoning: true }],
          });
          break;
        case "prompt": {
          if (noSession) throw new Error("Session-less RPC is only for model discovery");
          if (currentTurn && !currentTurn.settled) throw new Error("Expected previous turn to settle before next prompt");
          if (currentTurn?.task) await currentTurn.task;
          turnCount += 1;
          const turn = createTurn(turnCount);
          currentTurn = turn;
          response(command, { disposition: "started" });
          turn.task = run(turn, command.message).catch(error => {
            if (error.name === "AbortError" && turn.controller.signal.aborted) return;
            process.stderr.write(String(error.stack ?? error) + "\n");
            process.exitCode = 1;
            emitAborted(turn);
          }).finally(() => { turn.settled = true; });
          break;
        }
        case "steer":
          if (!currentTurn || currentTurn.settled) throw new Error("Steer received outside a turn");
          response(command, { disposition: "queued" });
          saveMessage({ role: "user", content: [{ type: "text", text: command.message }] });
          delta(currentTurn, "\nSteered: " + command.message);
          if (currentTurn.env.BATON_RUN_SCOPE === "chat") {
            delta(currentTurn, "\nI will incorporate these details into the review and summarize the remaining questions.");
          }
          break;
        case "clear_queue":
          response(command);
          break;
        case "abort":
          response(command);
          await abortTurn(currentTurn);
          break;
        default:
          throw new Error("Unknown RPC command " + command.type);
      }
    }
  }
  if (currentTurn && !currentTurn.settled) {
    await abortTurn(currentTurn);
  } else if (currentTurn?.task) {
    await currentTurn.task;
  }
}

if (mode === "rpc") {
  await rpc();
} else {
  const turn = createTurn(1);
  process.once("SIGTERM", () => turn.controller.abort());
  emit("session", { id: turn.env.BATON_RUN_ID ?? "fake-draft" });
  try {
    await run(turn, readFileSync(0, "utf8"));
  } catch (error) {
    if (error.name !== "AbortError" || !turn.controller.signal.aborted) throw error;
    emit("agent_settled", { aborted: true });
  }
}
