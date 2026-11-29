#!/usr/bin/env node
// Self-update utility for self-hosted Baton deployments (`make update`).
// Checks the configured git remote for newer commits on the tracked branch (default: origin/main),
// fast-forwards cleanly, installs locked dependencies, runs PostgreSQL migrations, rebuilds
// multi-OS CLI binaries + Next.js web app, and restarts the local dev/self-hosted stack if running.

import { execFileSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const args = new Set(process.argv.slice(2));
const checkOnly = args.has("--check");
const remote = process.env.BATON_UPDATE_REMOTE || "origin";
const branch = process.env.BATON_UPDATE_BRANCH || "main";
const goBin = process.env.GO || "go";

function git(...gitArgs) {
  return execFileSync("git", gitArgs, { cwd: rootDir, encoding: "utf8" }).trim();
}

function run(cmd, cmdArgs) {
  execFileSync(cmd, cmdArgs, { cwd: rootDir, stdio: "inherit", env: { ...process.env, GO: goBin } });
}

let remoteURL = "";
try {
  remoteURL = git("remote", "get-url", remote);
} catch {
  console.error(`Remote "${remote}" is not configured. Add a git remote first (e.g. https://github.com/pant0m/baton.git).`);
  process.exit(1);
}

console.log(`Checking updates from ${remote}/${branch} (${remoteURL})...`);
run("git", ["fetch", "--tags", "--quiet", remote, branch]);

const localSHA = git("rev-parse", "HEAD");
const remoteSHA = git("rev-parse", `${remote}/${branch}`);

if (localSHA === remoteSHA) {
  console.log(`Baton is already up to date (${localSHA.slice(0, 7)}).`);
  process.exit(0);
}

const behindCount = Number.parseInt(git("rev-list", "--count", `HEAD..${remote}/${branch}`), 10);
if (!Number.isFinite(behindCount) || behindCount === 0) {
  console.log(`Local checkout (${localSHA.slice(0, 7)}) is ahead of ${remote}/${branch} (${remoteSHA.slice(0, 7)}); nothing to pull.`);
  process.exit(0);
}

console.log(`Update available: ${localSHA.slice(0, 7)} -> ${remoteSHA.slice(0, 7)} (${behindCount} new commit${behindCount === 1 ? "" : "s"}).`);
if (checkOnly) {
  process.exit(0);
}

const dirty = git("status", "--porcelain");
if (dirty) {
  console.error("Working tree has uncommitted changes; commit or stash them before running make update.");
  process.exit(1);
}

let wasRunning = false;
try {
  const statusOut = execFileSync("node", ["scripts/dev-stack.mjs", "status"], {
    cwd: rootDir,
    encoding: "utf8",
    env: { ...process.env, BATON_DEV_GO: goBin },
  });
  wasRunning = /Server\s+running/.test(statusOut) || /Web\s+running/.test(statusOut);
} catch {
  wasRunning = false;
}

run("git", ["merge", "--ff-only", `${remote}/${branch}`]);
run("pnpm", ["install", "--frozen-lockfile"]);
run("make", ["db-up"]);
run("make", ["migrate-up"]);
run("make", ["cli"]);
run("make", ["cli-dist"]);
run("pnpm", ["build"]);

if (wasRunning) {
  console.log("Restarting running Baton services...");
  run("make", ["down"]);
  run("make", ["up"]);
}

console.log(`Updated Baton to ${remoteSHA.slice(0, 7)}. Connected execution daemons with auto_update=true will automatically pick up the new CLI binary once idle.`);
