// Shared plumbing for the deterministic fake agent CLIs (fake-pi, fake-claude, fake-codex, fake-grok).
// Each fake keeps its own engine's flags and output format; this module holds what every one of them checks
// the same way: the scrubbed daemon environment, the run environment and run token secrecy, signed comment
// write-back through the real Baton CLI, and the test-controlled hold and release markers.
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";
import { setInterval } from "node:timers";
import { setTimeout as delay } from "node:timers/promises";

/** @typedef {(message: string) => never} Fail */

/**
 * Reports a contract violation on stderr and exits with status 2, which Baton records as a failed run.
 * @type {Fail}
 */
export function fail(message) {
  process.stderr.write(message + "\n");
  process.exit(2);
}

/**
 * The value after `name`, or undefined when the flag is absent.
 * @param {readonly string[]} args
 * @param {string} name
 * @returns {string | undefined}
 */
export function parseFlag(args, name) {
  const index = args.indexOf(name);
  return index === -1 ? undefined : args[index + 1];
}

/**
 * Parses a strict flag list: every argument must be a known switch, a valued flag, or a repeated valued flag.
 * @param {readonly string[]} args
 * @param {{ engine: string, switches: Iterable<string>, valued: Iterable<string>, repeated?: Iterable<string>, fail?: Fail }} spec
 * @returns {{ options: Record<string, string | true>, repeated: Record<string, string[]> }}
 */
export function parseOptions(args, { engine, switches, valued, repeated = [], fail: report = fail }) {
  const switchSet = new Set(switches);
  const valuedSet = new Set(valued);
  /** @type {Record<string, string[]>} */
  const lists = Object.fromEntries([...repeated].map(flag => [flag, []]));
  /** @type {Record<string, string | true>} */
  const options = {};
  for (let i = 0; i < args.length; i++) {
    const flag = args[i];
    if (switchSet.has(flag)) {
      options[flag] = true;
    } else if (flag in lists || valuedSet.has(flag)) {
      if (i + 1 >= args.length) report(`Missing value for ${flag}`);
      const value = args[++i];
      if (flag in lists) lists[flag].push(value);
      else options[flag] = value;
    } else {
      report(`Unexpected ${engine} argument: ${flag}`);
    }
  }
  return { options, repeated: lists };
}

/**
 * Writes one JSON record per line, the framing every engine stream uses.
 * @param {unknown} record
 */
export function emitJSON(record) {
  process.stdout.write(JSON.stringify(record) + "\n");
}

/**
 * Writes a `{ type, ...fields }` record.
 * @param {string} type
 * @param {Record<string, unknown>} [fields]
 */
export function emitEvent(type, fields = {}) {
  emitJSON({ type, ...fields });
}

/**
 * Fails when the daemon's own credentials leaked into the agent child environment.
 * @param {{ message?: string, fail?: Fail }} [options]
 */
export function assertScrubbedDaemonEnv({ message = "Daemon credentials must not reach the agent CLI", fail: report = fail } = {}) {
  if (process.env.BATON_TOKEN || process.env.BATON_HOME) report(message);
}

/**
 * Reads the active run environment: when BATON_RUN_ENV_FILE is set (warm-pooled runs
 * rotate credentials per turn through this file), overlays it on top of process.env.
 * @returns {Record<string, string | undefined>}
 */
export function readRunEnv() {
  const path = process.env.BATON_RUN_ENV_FILE;
  if (!path) return process.env;
  /** @type {Record<string, string | undefined>} */
  const env = { ...process.env };
  const raw = readFileSync(path, "utf8");
  for (const line of raw.split("\n")) {
    const trimmed = line.replace(/\r$/u, "");
    if (!trimmed) continue;
    const eq = trimmed.indexOf("=");
    if (eq <= 0) continue;
    env[trimmed.slice(0, eq)] = trimmed.slice(eq + 1);
  }
  return env;
}

/**
 * Verifies the per-run environment Baton hands an agent, and that the run token was passed only through the
 * environment: it must never appear in the command line or the prompt.
 * @param {{ args: readonly string[], prompt: string, required?: readonly string[], message?: string, fail?: Fail }} options
 * @returns {Record<string, string>} the required variables
 */
export function assertRunEnvAndNoTokenLeak({
  args, prompt, required = ["BATON_CLI", "BATON_RUN_TOKEN", "BATON_RUN_ID"],
  message = "Expected the Baton run environment", fail: report = fail,
}) {
  const env = readRunEnv();
  /** @type {Record<string, string>} */
  const values = {};
  for (const name of new Set([...required, "BATON_RUN_TOKEN"])) {
    const value = env[name];
    if (!value) report(message);
    values[name] = value;
  }
  const token = values.BATON_RUN_TOKEN;
  if (args.some(arg => arg.includes(token)) || prompt.includes(token)) report("Run token exposed");
  return values;
}

/**
 * The issue identifier from a Baton run prompt.
 * @param {string} prompt
 * @param {Fail} [report]
 * @returns {string}
 */
export function requireIssue(prompt, report = fail) {
  const issue = /Baton issue ([\w-]+):/u.exec(prompt)?.[1];
  if (!issue) report("Expected a Baton issue prompt");
  return issue;
}

/**
 * The triggering comments section of a run prompt, if any.
 * @param {string} prompt
 * @returns {string | undefined}
 */
export function triggeringComments(prompt) {
  return prompt.split("\n## Triggering Comments\n")[1];
}

/**
 * The JSON request on the last line of an agent draft prompt.
 * @param {string} prompt
 */
export function draftRequest(prompt) {
  return JSON.parse(prompt.slice(prompt.lastIndexOf("\n") + 1));
}

/**
 * Posts a comment with the real Baton CLI, reading the body from stdin, so the server checks the run token
 * and signs the comment.
 * @param {string} issueIdentifier
 * @param {string} body
 * @param {{ fail?: Fail }} [options]
 */
export function postIssueComment(issueIdentifier, body, { fail: report = fail } = {}) {
  const cli = process.env.BATON_CLI;
  if (!cli) report("Expected the Baton run environment");
  const comment = spawnSync(cli, ["issue", "comment", "add", issueIdentifier, "-"], {
    input: body, stdio: ["pipe", "ignore", "ignore"], timeout: 5000,
  });
  if (comment.status !== 0) report("Baton comment write-back failed");
}

/**
 * Parks the process until SIGTERM. The test sees `<prefix>-<runId>-ready` once the run is held and
 * `<prefix>-<runId>-cancelled` after the signal; `<prefix>-<pid>.pid` lets teardown find a stray process.
 * @param {{ prefix: string, runId: string, onCancel?: () => void }} options
 */
export function holdUntilTerm({ prefix, runId, onCancel }) {
  const directory = process.env.TMPDIR ?? "";
  const marker = join(directory, `${prefix}-${runId}`);
  const pidFile = join(directory, `${prefix}-${process.pid}.pid`);
  process.on("SIGTERM", () => {
    rmSync(pidFile, { force: true });
    writeFileSync(marker + "-cancelled", "");
    onCancel?.();
    process.exit(0);
  });
  writeFileSync(pidFile, "");
  writeFileSync(marker + "-ready", "");
  setInterval(() => {}, 1000);
}

/**
 * Waits for the test to write `<runId>-finish`, calling `tick` (which should settle within ~50 ms) meanwhile.
 * @param {string} runId
 * @param {() => Promise<unknown>} [tick]
 */
export async function waitForRelease(runId, tick = () => delay(50)) {
  const release = join(process.env.TMPDIR ?? "", `${runId}-finish`);
  for (let waited = 0; !existsSync(release); waited++) {
    if (waited > 600) fail("Timed out waiting for the test to release the run");
    await tick();
  }
}
