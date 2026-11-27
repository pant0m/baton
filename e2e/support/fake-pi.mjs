#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { clearInterval, setInterval } from "node:timers";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath, URL } from "node:url";

const args = process.argv.slice(2);
if (args.includes("--version")) {
  process.stdout.write("1.6.1\n");
  process.exit(0);
}

if (!args.includes("--mode") || args[args.indexOf("--mode") + 1] !== "json") throw new Error("Expected Pi JSON mode");
const { HOME, TMPDIR, BATON_RUN_ID, BATON_RUN_TOKEN, BATON_API_URL, BATON_WORKSPACE_ID } = process.env;
const marker = (suffix) => join(TMPDIR, `${BATON_RUN_ID}-${suffix}`);
const groupMarker = join(TMPDIR, `pi-${process.pid}.pid`);
writeFileSync(groupMarker, "");
process.once("exit", () => rmSync(groupMarker, { force: true }));
const prompt = readFileSync(0, "utf8");
const assistant = { role: "assistant", provider: "baton-e2e", model: "fake-pi-1.6.1" };
const tool = { toolCallId: "collaboration", toolName: "baton_cli", args: { cwd: process.cwd() } };

function emit(type, fields = {}) {
  process.stdout.write(JSON.stringify({ type, ...fields }) + "\n");
}

function delta(text) {
  emit("message_update", { assistantMessageEvent: { type: "text_delta", contentIndex: 0, delta: text } });
}

function finish(text, errorMessage) {
  const message = {
    ...assistant,
    stopReason: errorMessage ? "error" : "stop",
    errorMessage,
    content: [{ type: "text", text }],
    usage: { input: 125, output: 25, cacheRead: 64, cacheWrite: 0, totalTokens: 214, cost: { total: 0.0012 } },
  };
  emit("message_end", { message });
  emit("agent_end", { messages: [message] });
  emit("agent_settled", { aborted: false });
}

async function checkpoint(name) {
  for (let i = 0; i < 600; i++) {
    if (existsSync(marker(name))) return;
    await delay(50);
  }
  throw new Error(`Timed out waiting for test checkpoint ${name}`);
}

emit("session", { id: BATON_RUN_ID ?? "fake-draft" });
emit("message_start", { message: assistant });

if (args.includes("--no-tools")) {
  for (const flag of ["--no-session", "--no-mcp", "--no-extensions"]) {
    if (!args.includes(flag)) throw new Error(`Missing draft flag ${flag}`);
  }
  const { prompt: description, existing_skills: skills } = JSON.parse(prompt.slice(prompt.lastIndexOf("\n") + 1));
  if (!description || !Array.isArray(skills)) throw new Error("Invalid draft prompt");
  finish(JSON.stringify({
    name: "Draft release reviewer",
    description,
    instructions: "Review changes and leave a progress comment.",
    suggested_skill_ids: skills.filter(skill => skill.name === "release-check").map(skill => skill.id),
  }));
} else {
  const [, issue, scenario] = /^Baton issue ([\w-]+): \[e2e:(collaborate|cancel|retry)\]/u.exec(prompt) ?? [];
  if (!issue || !BATON_RUN_ID) throw new Error("Unknown test issue");

  if (scenario === "cancel") {
    const keepAlive = setInterval(() => {}, 1000);
    const terminated = new Promise(resolve => process.once("SIGTERM", resolve));
    writeFileSync(marker("pid"), String(process.pid));
    delta("Waiting for cancellation. The subprocess will report when it receives the termination signal.");
    emit("tool_execution_start", tool);
    await terminated;
    clearInterval(keepAlive);
    writeFileSync(marker("terminated"), "");
    emit("agent_settled", { aborted: true });
  } else if (scenario === "retry") {
    await checkpoint("finish");
    delta("Calling the fake provider");
    finish("Provider temporarily unavailable", "rate limit 429");
    process.exitCode = 1;
  } else {
    await checkpoint("stream");
    delta("Reviewing the project in real time. I will post the result and move the issue into review.");
    emit("tool_execution_start", tool);
    await checkpoint("finish");
    if (!BATON_RUN_TOKEN || !BATON_WORKSPACE_ID || new URL(BATON_API_URL).hostname !== "127.0.0.1" ||
        existsSync(join(HOME, ".baton", "config.json")) || process.env.BATON_HOME || process.env.BATON_TOKEN) {
      throw new Error("Expected a loopback run token and an isolated home");
    }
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
    const baton = fileURLToPath(new URL("../../server/bin/baton", import.meta.url));
    for (const command of [
      ["comment", "add", issue, "--body", "Review is ready from fake Pi."],
      ["status", issue, "in_review"],
    ]) {
      execFileSync(baton, ["issue", ...command], {
        env: { HOME, BATON_RUN_TOKEN, BATON_API_URL, BATON_WORKSPACE_ID },
        stdio: ["ignore", "ignore", "inherit"],
        timeout: 5000,
      });
    }
    emit("tool_execution_end", { ...tool, result: "Posted comment and moved issue", isError: false, durationMs: 125 });
    finish("Review finished");
  }
}
