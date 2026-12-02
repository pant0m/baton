#!/usr/bin/env node
// Cross-compiles Baton executables (baton CLI/daemon, baton-server, baton-migrate)
// across all supported OS/CPU targets, populates server/bin/dist/ for /api/cli/binary,
// creates per-platform release archives under dist/release/, and writes SHA256SUMS.

import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const serverDir = join(rootDir, "server");
const cliDistDir = join(serverDir, "bin", "dist");
const releaseDir = join(rootDir, "dist", "release");

const goBin = process.env.GO || "go";
const rawVersion = (process.env.VERSION || "0.1.0").trim().replace(/^[vV]/, "");
let commit = (process.env.COMMIT || "").trim();
if (!commit) {
  try {
    commit = execFileSync("git", ["rev-parse", "--short", "HEAD"], { cwd: rootDir, encoding: "utf8" }).trim();
  } catch {
    commit = "";
  }
}

const ldflags = [
  "-s -w",
  `-X baton/server/internal/buildinfo.Version=${rawVersion}`,
  commit ? `-X baton/server/internal/buildinfo.Commit=${commit}` : "",
].filter(Boolean).join(" ");

const targets = [
  { goos: "darwin", goarch: "arm64" },
  { goos: "darwin", goarch: "amd64" },
  { goos: "linux", goarch: "amd64" },
  { goos: "linux", goarch: "arm64" },
  { goos: "windows", goarch: "amd64" },
  { goos: "windows", goarch: "arm64" },
];

const binaries = [
  { name: "baton", pkg: "./cmd/baton" },
  { name: "baton-server", pkg: "./cmd/server" },
  { name: "baton-migrate", pkg: "./cmd/migrate" },
];

function sha256File(filePath) {
  const hash = createHash("sha256");
  hash.update(readFileSync(filePath));
  return hash.digest("hex");
}

function resolveGoEnv() {
  const env = { ...process.env, CGO_ENABLED: "0" };
  try {
    execFileSync(goBin, ["mod", "verify"], { cwd: serverDir, stdio: "ignore", env });
  } catch {
    env.GOMODCACHE = join(tmpdir(), "baton-gomodcache");
  }
  return env;
}

rmSync(releaseDir, { recursive: true, force: true });
mkdirSync(releaseDir, { recursive: true });
mkdirSync(cliDistDir, { recursive: true });

const baseEnv = resolveGoEnv();
const checksumEntries = [];
const cliChecksumEntries = [];
execFileSync("pnpm", ["--filter", "@baton/collab", "build"], { cwd: rootDir, stdio: "inherit" });
const collabAsset = join(releaseDir, "baton-collab.cjs");
copyFileSync(join(rootDir, "apps/collab/dist/collab.cjs"), collabAsset);
checksumEntries.push(`${sha256File(collabAsset)}  baton-collab.cjs`);

for (const { goos, goarch } of targets) {
  const ext = goos === "windows" ? ".exe" : "";
  const bundleBase = `baton-${rawVersion}-${goos}-${goarch}`;
  const stageRoot = join(releaseDir, ".stage");
  const bundleDir = join(stageRoot, bundleBase);
  rmSync(stageRoot, { recursive: true, force: true });
  mkdirSync(bundleDir, { recursive: true });

  console.log(`Building ${goos}/${goarch} (v${rawVersion}${commit ? ` @ ${commit}` : ""})...`);
  for (const bin of binaries) {
    const outFile = join(bundleDir, `${bin.name}${ext}`);
    execFileSync(
      goBin,
      ["build", "-trimpath", "-ldflags", ldflags, "-o", outFile, bin.pkg],
      {
        cwd: serverDir,
        stdio: "inherit",
        env: { ...baseEnv, GOOS: goos, GOARCH: goarch },
      },
    );
  }

  // Copy standalone CLI/daemon binary for both GitHub Releases and /api/cli/binary.
  const cliAssetName = `baton-${goos}-${goarch}${ext}`;
  const cliReleasePath = join(releaseDir, cliAssetName);
  const cliDistPath = join(cliDistDir, cliAssetName);
  copyFileSync(join(bundleDir, `baton${ext}`), cliReleasePath);
  copyFileSync(cliReleasePath, cliDistPath);
  const cliSum = sha256File(cliReleasePath);
  checksumEntries.push(`${cliSum}  ${cliAssetName}`);
  cliChecksumEntries.push(`${cliSum}  ${cliAssetName}`);

  for (const docFile of ["LICENSE", "README.md", "README.zh-CN.md"]) {
    const src = join(rootDir, docFile);
    if (existsSync(src)) {
      copyFileSync(src, join(bundleDir, docFile));
    }
  }

  const archiveName = goos === "windows" ? `${bundleBase}.zip` : `${bundleBase}.tar.gz`;
  const archivePath = join(releaseDir, archiveName);
  if (goos === "windows" && hasCommand("zip")) {
    execFileSync("zip", ["-rq", archivePath, bundleBase], { cwd: stageRoot, stdio: "inherit" });
  } else if (goos === "windows") {
    // BSD/GNU tar with --format=zip creates standard .zip archives when zip CLI is absent.
    execFileSync("tar", ["-a", "-cf", archivePath, bundleBase], { cwd: stageRoot, stdio: "inherit" });
  } else {
    execFileSync("tar", ["-czf", archivePath, bundleBase], { cwd: stageRoot, stdio: "inherit" });
  }
  checksumEntries.push(`${sha256File(archivePath)}  ${archiveName}`);
  rmSync(stageRoot, { recursive: true, force: true });
}

writeFileSync(join(releaseDir, "SHA256SUMS"), `${checksumEntries.join("\n")}\n`);
writeFileSync(join(cliDistDir, "SHA256SUMS"), `${cliChecksumEntries.join("\n")}\n`);
console.log(`Release artifacts written to ${releaseDir} (${checksumEntries.length} verified files).`);

function hasCommand(cmd) {
  try {
    execFileSync("sh", ["-c", `command -v ${cmd} >/dev/null 2>&1`], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}
