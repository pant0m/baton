import { execFileSync } from "node:child_process";
import console from "node:console";
import { chmodSync, copyFileSync, existsSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const desktopRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const repoRoot = resolve(desktopRoot, "..", "..");
const serverDir = join(repoRoot, "server");

function mapElectronPlatform(platform) {
  if (platform === "darwin" || platform === "mac") {
    return { ebOs: "mac", goos: "darwin", ext: "" };
  }
  if (platform === "win32" || platform === "win" || platform === "windows") {
    return { ebOs: "win", goos: "windows", ext: ".exe" };
  }
  return { ebOs: "linux", goos: "linux", ext: "" };
}

function mapElectronArch(arch) {
  // electron-builder Arch enum: ia32 = 0, x64 = 1, armv7l = 2, arm64 = 3, universal = 4
  if (arch === 3 || arch === "arm64") {
    return { ebArch: "arm64", goarch: "arm64" };
  }
  return { ebArch: "x64", goarch: "amd64" };
}

function resolveGoEnv() {
  const goBin = process.env.GO || "go";
  const env = { ...process.env, CGO_ENABLED: "0" };
  try {
    execFileSync(goBin, ["mod", "verify"], { cwd: serverDir, stdio: "ignore", env });
  } catch {
    env.GOMODCACHE = join(tmpdir(), "baton-gomodcache");
  }
  return { goBin, env };
}

export function stageSidecarForTarget(platformInput, archInput) {
  const { ebOs, goos, ext } = mapElectronPlatform(platformInput);
  const { ebArch, goarch } = mapElectronArch(archInput);

  const distCandidate = join(serverDir, "bin", "dist", `baton-${goos}-${goarch}${ext}`);
  const hostCandidate =
    goos === mapElectronPlatform(process.platform).goos &&
    goarch === mapElectronArch(process.arch).goarch
      ? join(serverDir, "bin", `baton${ext}`)
      : null;

  const targetDir = join(desktopRoot, "sidecar-bin", `${ebOs}-${ebArch}`);
  const fallbackDir = join(desktopRoot, "sidecar-bin");
  mkdirSync(targetDir, { recursive: true });
  mkdirSync(fallbackDir, { recursive: true });

  const stagedPath = join(targetDir, `baton${ext}`);
  const defaultStagedPath = join(fallbackDir, `baton${ext}`);

  if (existsSync(distCandidate)) {
    copyFileSync(distCandidate, stagedPath);
  } else if (hostCandidate && existsSync(hostCandidate)) {
    copyFileSync(hostCandidate, stagedPath);
  } else {
    const version = (process.env.VERSION || "0.1.0").trim().replace(/^[vV]/u, "");
    const ldflags = `-s -w -X baton/server/internal/buildinfo.Version=${version}`;
    const { goBin, env } = resolveGoEnv();
    console.log(`Building sidecar baton (${goos}/${goarch}) for desktop packaging...`);
    execFileSync(
      goBin,
      ["build", "-trimpath", "-ldflags", ldflags, "-o", stagedPath, "./cmd/baton"],
      {
        cwd: serverDir,
        stdio: "inherit",
        env: { ...env, GOOS: goos, GOARCH: goarch },
      },
    );
  }

  if (process.platform !== "win32") {
    chmodSync(stagedPath, 0o755);
  }
  copyFileSync(stagedPath, defaultStagedPath);
  if (process.platform !== "win32") {
    chmodSync(defaultStagedPath, 0o755);
  }
  return stagedPath;
}

export default async function beforePack(context) {
  stageSidecarForTarget(context.electronPlatformName, context.arch);
}

const currentFile = fileURLToPath(import.meta.url);
if (process.argv[1] && resolve(process.argv[1]) === currentFile) {
  const platformArg = process.argv[2] || process.platform;
  const archArg = process.argv[3] || process.arch;
  stageSidecarForTarget(platformArg, archArg);
}
