import { execFile } from "node:child_process";
import { homedir } from "node:os";
import { delimiter, join } from "node:path";

const START_MARKER = "__BATON_PATH_START__";
const END_MARKER = "__BATON_PATH_END__";

let cachedPathPromise: Promise<string> | null = null;

function standardToolDirs(platform: NodeJS.Platform, home: string): string[] {
  if (platform === "win32") {
    return [];
  }
  return [
    "/opt/homebrew/bin",
    "/opt/homebrew/sbin",
    "/usr/local/bin",
    join(home, ".local", "bin"),
    join(home, ".cargo", "bin"),
    "/usr/bin",
    "/bin",
    "/usr/sbin",
    "/sbin",
  ];
}

export function mergePathEntries(entries: readonly string[], pathDelimiter = delimiter): string {
  const seen = new Set<string>();
  const ordered: string[] = [];
  for (const raw of entries) {
    for (const segment of raw.split(pathDelimiter)) {
      const trimmed = segment.trim();
      if (!trimmed || seen.has(trimmed)) continue;
      seen.add(trimmed);
      ordered.push(trimmed);
    }
  }
  return ordered.join(pathDelimiter);
}

function probeLoginShellPath(timeoutMs = 3000): Promise<string | null> {
  if (process.platform !== "darwin" && process.platform !== "linux") {
    return Promise.resolve(null);
  }
  const shell = process.env.SHELL || "/bin/zsh";
  const command = `printf "${START_MARKER}%s${END_MARKER}" "$PATH"`;

  return new Promise((resolvePath) => {
    execFile(
      shell,
      ["-ilc", command],
      {
        timeout: timeoutMs,
        maxBuffer: 1024 * 1024,
        env: { ...process.env },
      },
      (err, stdout) => {
        if (err || typeof stdout !== "string") {
          resolvePath(null);
          return;
        }
        const startIdx = stdout.indexOf(START_MARKER);
        const endIdx = stdout.indexOf(END_MARKER, startIdx + START_MARKER.length);
        if (startIdx === -1 || endIdx === -1) {
          resolvePath(null);
          return;
        }
        resolvePath(stdout.slice(startIdx + START_MARKER.length, endIdx));
      },
    );
  });
}

export async function resolveLoginShellPath(): Promise<string> {
  if (!cachedPathPromise) {
    cachedPathPromise = (async () => {
      const shellPath = await probeLoginShellPath();
      const home = homedir();
      return mergePathEntries([
        shellPath ?? "",
        process.env.PATH ?? "",
        ...standardToolDirs(process.platform, home),
      ]);
    })();
  }
  return cachedPathPromise;
}

export async function buildChildProcessEnv(
  extra: Record<string, string> = {},
): Promise<NodeJS.ProcessEnv> {
  const resolvedPath = await resolveLoginShellPath();
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    PATH: resolvedPath,
    ...extra,
  };
  delete env.BATON_RUN_TOKEN;
  return env;
}
