import { spawn, type ChildProcess } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { hostname as osHostname } from "node:os";
import { dirname, join, resolve } from "node:path";
import { normalizeServerUrl } from "./bridge-server.ts";
import { clampConcurrency } from "./desktop-config.ts";
import { buildChildProcessEnv } from "./shell-env.ts";
import type { BridgeAuthContext, DesktopDaemonState, DesktopDaemonStatus } from "./types.ts";

const MAX_LOG_LINES = 200;
const TOKEN_REDACT_REGEX = /\bbat_[0-9a-f]{40}\b/gi;
const EXIT_AUTH_CODE = 3;
// Written by `baton daemon` into its data directory whenever its number of claimed runs changes.
const RUN_ACTIVITY_FILE = "run-activity.json";

export interface SecretStore {
  getToken(serverUrl: string): Promise<string | null> | string | null;
  setToken(serverUrl: string, token: string): Promise<void> | void;
  deleteToken(serverUrl: string): Promise<void> | void;
}

export function createMemorySecretStore(): SecretStore {
  const map = new Map<string, string>();
  return {
    getToken(serverUrl) {
      return map.get(normalizeServerUrl(serverUrl)) ?? null;
    },
    setToken(serverUrl, token) {
      map.set(normalizeServerUrl(serverUrl), token);
    },
    deleteToken(serverUrl) {
      map.delete(normalizeServerUrl(serverUrl));
    },
  };
}

export interface DaemonSupervisorConfig {
  serverUrl: string;
  daemonEnabled: boolean;
  machineName: string;
  browseRoot: string;
  maxConcurrency: number;
}

export interface DaemonSupervisorOptions {
  stateRootDir: string;
  initialConfig: DaemonSupervisorConfig;
  initialWorkspaceId?: string | null;
  secretStore: SecretStore;
  isPackaged?: boolean;
  resourcesPath?: string;
  binaryPath?: string;
  hostname?: string;
  retryBaseMs?: number;
  retryMaxMs?: number;
  stopTimeoutMs?: number;
  resolveEnv?: (extra: Record<string, string>) => Promise<NodeJS.ProcessEnv>;
  onStateChange?: (state: DesktopDaemonState) => void;
  onWorkspaceDiscovered?: (serverUrl: string, workspaceId: string) => void;
  onWorkspaceCleared?: (serverUrl: string) => void;
}

export function redactDaemonLogLine(line: string): string {
  return line.replace(TOKEN_REDACT_REGEX, "bat_[REDACTED]");
}

/**
 * The runs a daemon process reports in its run activity file. A missing or unreadable file, or one written by
 * another process, counts as no runs: the daemon rewrites the file atomically, so only a stale file fails these checks.
 */
export function readActiveRunCount(filePath: string, pid: number): number {
  let report: unknown;
  try {
    report = JSON.parse(readFileSync(filePath, "utf8"));
  } catch {
    return 0;
  }
  if (typeof report !== "object" || report === null || Reflect.get(report, "pid") !== pid) return 0;
  const activeRuns = Reflect.get(report, "active_runs");
  return typeof activeRuns === "number" && Number.isInteger(activeRuns) && activeRuns > 0 ? activeRuns : 0;
}

function goPlatformName(platform: NodeJS.Platform): string {
  if (platform === "win32") return "windows";
  return platform;
}

function goArchName(arch: string): string {
  if (arch === "x64") return "amd64";
  return arch;
}

export function resolveBatonBinary(options: {
  explicitPath?: string;
  isPackaged?: boolean;
  resourcesPath?: string;
  platform?: NodeJS.Platform;
  arch?: string;
}): string | null {
  const platform = options.platform ?? process.platform;
  const arch = options.arch ?? process.arch;
  const ext = platform === "win32" ? ".exe" : "";

  if (options.explicitPath) {
    return existsSync(options.explicitPath) ? options.explicitPath : null;
  }

  const resourcesRoot =
    options.resourcesPath ??
    (typeof process.resourcesPath === "string" ? process.resourcesPath : undefined);

  if (options.isPackaged && resourcesRoot) {
    const packagedBin = join(resourcesRoot, "bin", `baton${ext}`);
    return existsSync(packagedBin) ? packagedBin : null;
  }

  const repoRoot = resolve(import.meta.dirname, "..", "..", "..");
  const goos = goPlatformName(platform);
  const goarch = goArchName(arch);
  const candidates = [
    ...(resourcesRoot ? [join(resourcesRoot, "bin", `baton${ext}`)] : []),
    join(repoRoot, "server", "bin", `baton${ext}`),
    join(repoRoot, "server", "bin", "dist", `baton-${goos}-${goarch}${ext}`),
    join(repoRoot, "apps", "desktop", "sidecar-bin", `baton${ext}`),
  ];

  for (const candidate of candidates) {
    if (existsSync(candidate)) {
      return candidate;
    }
  }
  return null;
}

function writePrivateJson(filePath: string, payload: unknown): void {
  const dir = dirname(filePath);
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const encoded = `${JSON.stringify(payload, null, 2)}\n`;
  writeFileSync(filePath, encoded, { mode: 0o600 });
  if (process.platform !== "win32") {
    try {
      chmodSync(filePath, 0o600);
    } catch {
      // Ignore chmod errors on non-POSIX filesystems.
    }
  }
}

export class DaemonSupervisor {
  private readonly stateRootDir: string;
  private readonly secretStore: SecretStore;
  private readonly isPackaged: boolean;
  private readonly resourcesPath?: string;
  private readonly explicitBinaryPath?: string;
  private readonly hostLabel: string;
  private readonly retryBaseMs: number;
  private readonly retryMaxMs: number;
  private readonly stopTimeoutMs: number;
  private readonly resolveEnv: (extra: Record<string, string>) => Promise<NodeJS.ProcessEnv>;
  private readonly onStateChange?: (state: DesktopDaemonState) => void;
  private readonly onWorkspaceDiscovered?: (serverUrl: string, workspaceId: string) => void;
  private readonly onWorkspaceCleared?: (serverUrl: string) => void;

  private config: DaemonSupervisorConfig;
  private authContext: BridgeAuthContext;
  private verifiedTokenSessionKey: string | null = null;
  private status: DesktopDaemonStatus = "stopped";
  private pid: number | null = null;
  private binaryPath: string | null = null;
  private errorMessage: string | null = null;
  private readonly logs: string[] = [];

  private child: ChildProcess | null = null;
  private activeFingerprint: string | null = null;
  private stoppingChild = false;
  private disposed = false;
  private retryAttempt = 0;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private reconcileQueue: Promise<void> = Promise.resolve();

  constructor(options: DaemonSupervisorOptions) {
    this.stateRootDir = resolve(options.stateRootDir);
    this.secretStore = options.secretStore;
    this.isPackaged = options.isPackaged ?? false;
    this.resourcesPath = options.resourcesPath;
    this.explicitBinaryPath = options.binaryPath;
    this.hostLabel = (options.hostname || osHostname() || "desktop").trim();
    this.retryBaseMs = options.retryBaseMs ?? 1500;
    this.retryMaxMs = options.retryMaxMs ?? 30_000;
    this.stopTimeoutMs = options.stopTimeoutMs ?? 4000;
    this.resolveEnv = options.resolveEnv ?? buildChildProcessEnv;
    this.onStateChange = options.onStateChange;
    this.onWorkspaceDiscovered = options.onWorkspaceDiscovered;
    this.onWorkspaceCleared = options.onWorkspaceCleared;

    this.config = {
      ...options.initialConfig,
      serverUrl: normalizeServerUrl(options.initialConfig.serverUrl),
      maxConcurrency: clampConcurrency(options.initialConfig.maxConcurrency),
    };
    this.authContext = {
      sessionCookie: null,
      csrfCookie: null,
      workspaceId: options.initialWorkspaceId ?? null,
    };
    this.binaryPath = resolveBatonBinary({
      explicitPath: this.explicitBinaryPath,
      isPackaged: this.isPackaged,
      resourcesPath: this.resourcesPath,
    });
  }

  getState(): DesktopDaemonState {
    return {
      enabled: this.config.daemonEnabled,
      status: this.status,
      pid: this.pid,
      machineName: this.config.machineName,
      browseRoot: this.config.browseRoot,
      maxConcurrency: this.config.maxConcurrency,
      workspaceId: this.authContext.workspaceId,
      binaryPath: this.binaryPath,
      error: this.errorMessage,
      logs: [...this.logs],
    };
  }

  /** The runs the supervised daemon is executing; 0 unless it is running. */
  getActiveRunCount(): number {
    const pid = this.child?.pid;
    if (this.status !== "running" || pid === undefined) return 0;
    return readActiveRunCount(join(this.daemonDataDir(), RUN_ACTIVITY_FILE), pid);
  }

  async start(): Promise<DesktopDaemonState> {
    await this.enqueueReconcile(false);
    return this.getState();
  }

  async updateConfig(
    patch: Partial<DaemonSupervisorConfig>,
    nextWorkspaceId?: string | null,
  ): Promise<DesktopDaemonState> {
    const nextServerUrl = patch.serverUrl
      ? normalizeServerUrl(patch.serverUrl)
      : this.config.serverUrl;
    const serverChanged = nextServerUrl !== this.config.serverUrl;

    this.config = {
      serverUrl: nextServerUrl,
      daemonEnabled: patch.daemonEnabled ?? this.config.daemonEnabled,
      machineName: patch.machineName?.trim() || this.config.machineName,
      browseRoot: patch.browseRoot?.trim() || this.config.browseRoot,
      maxConcurrency:
        patch.maxConcurrency !== undefined
          ? clampConcurrency(patch.maxConcurrency)
          : this.config.maxConcurrency,
    };

    if (serverChanged) {
      this.verifiedTokenSessionKey = null;
      this.authContext = {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: nextWorkspaceId ?? null,
      };
    } else if (nextWorkspaceId !== undefined) {
      this.authContext = {
        ...this.authContext,
        workspaceId: nextWorkspaceId,
      };
    }

    this.retryAttempt = 0;
    await this.enqueueReconcile(false);
    return this.getState();
  }

  async setAuthContext(next: BridgeAuthContext): Promise<void> {
    const mergedWorkspaceId = next.workspaceId ?? this.authContext.workspaceId;
    const sessionCleared =
      next.sessionCookie === null &&
      next.csrfCookie === null &&
      next.workspaceId === null &&
      (this.authContext.sessionCookie !== null || this.authContext.csrfCookie !== null);

    const effectiveWorkspaceId = sessionCleared ? null : mergedWorkspaceId;
    if (
      next.sessionCookie === this.authContext.sessionCookie &&
      next.csrfCookie === this.authContext.csrfCookie &&
      effectiveWorkspaceId === this.authContext.workspaceId
    ) {
      return;
    }

    this.authContext = {
      sessionCookie: next.sessionCookie,
      csrfCookie: next.csrfCookie,
      workspaceId: effectiveWorkspaceId,
    };

    if (sessionCleared) {
      this.verifiedTokenSessionKey = null;
      await this.secretStore.deleteToken(this.config.serverUrl);
      this.onWorkspaceCleared?.(this.config.serverUrl);
    } else if (effectiveWorkspaceId) {
      this.onWorkspaceDiscovered?.(this.config.serverUrl, effectiveWorkspaceId);
    }

    await this.enqueueReconcile(false);
  }

  async invalidateAuth(serverUrl?: string): Promise<void> {
    const targetUrl = serverUrl ? normalizeServerUrl(serverUrl) : this.config.serverUrl;
    await this.secretStore.deleteToken(targetUrl);
    this.onWorkspaceCleared?.(targetUrl);

    if (targetUrl !== this.config.serverUrl) {
      return;
    }

    this.verifiedTokenSessionKey = null;
    this.authContext = {
      sessionCookie: null,
      csrfCookie: null,
      workspaceId: null,
    };
    this.retryAttempt = 0;
    await this.enqueueReconcile(false);
  }

  async restart(): Promise<DesktopDaemonState> {
    this.retryAttempt = 0;
    await this.enqueueReconcile(true);
    return this.getState();
  }

  async stop(): Promise<void> {
    this.disposed = true;
    this.clearRetryTimer();
    await this.reconcileQueue.catch(() => {});
    await this.stopChildProcess();
    this.setInternalState({ status: "stopped", pid: null, error: null });
  }

  private daemonDataDir(): string {
    return join(this.stateRootDir, "daemon-data");
  }

  private clearRetryTimer(): void {
    if (this.retryTimer) {
      clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
  }

  private appendLogChunk(raw: string): void {
    const lines = raw.split(/\r?\n/u);
    let changed = false;
    for (const line of lines) {
      const trimmed = line.trimEnd();
      if (!trimmed) continue;
      this.logs.push(redactDaemonLogLine(trimmed));
      if (this.logs.length > MAX_LOG_LINES) {
        this.logs.splice(0, this.logs.length - MAX_LOG_LINES);
      }
      changed = true;
    }
    if (changed) {
      this.emitState();
    }
  }

  private setInternalState(update: {
    status?: DesktopDaemonStatus;
    pid?: number | null;
    binaryPath?: string | null;
    error?: string | null;
  }): void {
    if (update.status !== undefined) this.status = update.status;
    if (update.pid !== undefined) this.pid = update.pid;
    if (update.binaryPath !== undefined) this.binaryPath = update.binaryPath;
    if (update.error !== undefined) this.errorMessage = update.error;
    this.emitState();
  }

  private emitState(): void {
    this.onStateChange?.(this.getState());
  }

  private enqueueReconcile(forceRestart: boolean): Promise<void> {
    this.reconcileQueue = this.reconcileQueue
      .catch(() => {})
      .then(() => this.reconcile(forceRestart));
    return this.reconcileQueue;
  }

  private desiredFingerprint(token: string, binaryPath: string): string {
    // The embedded daemon runs with --all-workspaces and automatically discovers
    // and reconciles every workspace on this account, so switching workspaces in
    // the UI must not kill and restart the daemon (or disrupt in-flight runs).
    return JSON.stringify({
      serverUrl: this.config.serverUrl,
      machineName: this.config.machineName,
      browseRoot: this.config.browseRoot,
      maxConcurrency: this.config.maxConcurrency,
      binaryPath,
      token,
    });
  }

  private tokenSessionKey(serverUrl: string, token: string, sessionCookie: string): string {
    return JSON.stringify([serverUrl, token, sessionCookie]);
  }

  private async fetchMeUserId(
    serverUrl: string,
    headers: Record<string, string>,
  ): Promise<
    | { status: "ok"; userId: string }
    | { status: "unauthorized" }
    | { status: "indeterminate" }
  > {
    try {
      const response = await fetch(`${serverUrl}/api/me`, {
        method: "GET",
        headers,
        signal: AbortSignal.timeout(10_000),
      });
      if (response.status === 401 || response.status === 403) {
        return { status: "unauthorized" };
      }
      if (!response.ok) {
        return { status: "indeterminate" };
      }
      const payload: unknown = await response.json();
      if (typeof payload !== "object" || payload === null) {
        return { status: "indeterminate" };
      }
      const user: unknown = Reflect.get(payload, "user");
      if (typeof user !== "object" || user === null) {
        return { status: "indeterminate" };
      }
      const userId: unknown = Reflect.get(user, "id");
      if (typeof userId !== "string" || userId.trim().length === 0) {
        return { status: "indeterminate" };
      }
      return { status: "ok", userId: userId.trim() };
    } catch {
      return { status: "indeterminate" };
    }
  }

  private async verifyTokenMatchesSession(
    serverUrl: string,
    token: string,
    sessionCookie: string,
  ): Promise<"match" | "mismatch" | "token_unauthorized" | "session_unauthorized" | "indeterminate"> {
    const [tokenResult, sessionResult] = await Promise.all([
      this.fetchMeUserId(serverUrl, { Authorization: `Bearer ${token}` }),
      this.fetchMeUserId(serverUrl, { Cookie: `baton_session=${sessionCookie}` }),
    ]);

    if (sessionResult.status === "unauthorized") {
      return "session_unauthorized";
    }
    if (tokenResult.status === "unauthorized") {
      return "token_unauthorized";
    }
    if (tokenResult.status === "ok" && sessionResult.status === "ok") {
      return tokenResult.userId === sessionResult.userId ? "match" : "mismatch";
    }
    return "indeterminate";
  }

  private async reconcile(forceRestart: boolean): Promise<void> {
    if (this.disposed) return;
    this.clearRetryTimer();

    if (!this.config.daemonEnabled) {
      await this.stopChildProcess();
      this.setInternalState({ status: "stopped", pid: null, error: null });
      return;
    }

    const serverUrl = this.config.serverUrl;
    const sessionCookie = this.authContext.sessionCookie;
    const csrfCookie = this.authContext.csrfCookie;
    const workspaceId = this.authContext.workspaceId;
    if (!workspaceId) {
      await this.stopChildProcess();
      this.setInternalState({ status: "waiting_auth", pid: null, error: null });
      return;
    }

    let token = await this.secretStore.getToken(serverUrl);
    if (token && sessionCookie) {
      const verificationKey = this.tokenSessionKey(serverUrl, token, sessionCookie);
      if (this.verifiedTokenSessionKey !== verificationKey) {
        const verdict = await this.verifyTokenMatchesSession(serverUrl, token, sessionCookie);
        if (
          this.disposed ||
          this.config.serverUrl !== serverUrl ||
          this.authContext.sessionCookie !== sessionCookie
        ) {
          return;
        }
        if (verdict === "match") {
          this.verifiedTokenSessionKey = verificationKey;
        } else if (verdict === "session_unauthorized") {
          await this.secretStore.deleteToken(serverUrl);
          this.verifiedTokenSessionKey = null;
          this.onWorkspaceCleared?.(serverUrl);
          this.authContext = {
            sessionCookie: null,
            csrfCookie: null,
            workspaceId: null,
          };
          await this.stopChildProcess();
          this.setInternalState({ status: "waiting_auth", pid: null, error: null });
          return;
        } else if (verdict === "mismatch" || verdict === "token_unauthorized") {
          // Cached PAT belongs to a previous account or was revoked; drop it so we re-mint for the active session.
          await this.secretStore.deleteToken(serverUrl);
          this.verifiedTokenSessionKey = null;
          token = null;
        }
      }
    }

    if (!token) {
      if (!sessionCookie || !csrfCookie) {
        await this.stopChildProcess();
        this.setInternalState({ status: "waiting_auth", pid: null, error: null });
        return;
      }

      await this.stopChildProcess();
      if (this.disposed || this.config.serverUrl !== serverUrl) return;
      this.setInternalState({ status: "starting", pid: null, error: null });

      try {
        token = await this.mintDesktopToken(serverUrl, sessionCookie, csrfCookie);
        if (
          this.disposed ||
          this.config.serverUrl !== serverUrl ||
          this.authContext.sessionCookie !== sessionCookie
        ) {
          return;
        }
        await this.secretStore.setToken(serverUrl, token);
        this.verifiedTokenSessionKey = this.tokenSessionKey(serverUrl, token, sessionCookie);
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        if (err instanceof AuthRejectedError) {
          this.authContext = {
            ...this.authContext,
            sessionCookie: null,
            csrfCookie: null,
          };
          this.setInternalState({ status: "waiting_auth", pid: null, error: null });
          return;
        }
        this.setInternalState({ status: "error", pid: null, error: message });
        this.scheduleRetry();
        return;
      }
    }

    const binaryPath = resolveBatonBinary({
      explicitPath: this.explicitBinaryPath,
      isPackaged: this.isPackaged,
      resourcesPath: this.resourcesPath,
    });
    this.binaryPath = binaryPath;

    if (!binaryPath) {
      await this.stopChildProcess();
      this.setInternalState({
        status: "error",
        pid: null,
        binaryPath: null,
        error: "Built-in baton executable not found. Run `make cli` or reinstall Baton Desktop.",
      });
      return;
    }

    const fingerprint = this.desiredFingerprint(token, binaryPath);
    if (!forceRestart && this.child && this.activeFingerprint === fingerprint) {
      return;
    }

    await this.stopChildProcess();
    if (this.disposed) return;

    await this.launchDaemonProcess(binaryPath, token, workspaceId, fingerprint);
  }

  private async mintDesktopToken(
    serverUrl: string,
    sessionCookie: string,
    csrfCookie: string,
  ): Promise<string> {
    const tokenName = `Baton Desktop (${this.hostLabel})`.slice(0, 80);
    const response = await fetch(`${serverUrl}/api/tokens`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Cookie: `baton_session=${sessionCookie}; baton_csrf=${csrfCookie}`,
        "X-CSRF-Token": csrfCookie,
      },
      body: JSON.stringify({
        name: tokenName,
        expires_in_days: 90,
      }),
      signal: AbortSignal.timeout(10_000),
    });

    if (response.status === 401 || response.status === 403) {
      throw new AuthRejectedError(`Session rejected (${response.status})`);
    }
    if (!response.ok) {
      throw new Error(`Failed to provision desktop token (HTTP ${response.status})`);
    }

    const payload: unknown = await response.json();
    if (typeof payload !== "object" || payload === null || !("token" in payload)) {
      throw new Error("Token endpoint returned an unexpected payload");
    }
    const tokenValue: unknown = Reflect.get(payload, "token");
    if (typeof tokenValue !== "string" || !tokenValue.startsWith("bat_")) {
      throw new Error("Token endpoint did not return a valid access token");
    }
    return tokenValue;
  }

  private async launchDaemonProcess(
    binaryPath: string,
    token: string,
    workspaceId: string,
    fingerprint: string,
  ): Promise<void> {
    const cliHome = join(this.stateRootDir, "cli-home");
    const daemonDir = this.daemonDataDir();
    mkdirSync(cliHome, { recursive: true, mode: 0o700 });
    mkdirSync(daemonDir, { recursive: true, mode: 0o700 });

    writePrivateJson(join(cliHome, "config.json"), {
      server_url: this.config.serverUrl,
      app_url: this.config.serverUrl,
      token,
      workspace_id: workspaceId,
      all_workspaces: true,
      auto_update: false,
    });

    this.setInternalState({
      status: "starting",
      pid: null,
      binaryPath,
      error: null,
    });

    const env = await this.resolveEnv({
      BATON_HOME: cliHome,
      BATON_AUTO_UPDATE: "0",
    });

    const args = [
      "daemon",
      "start",
      "--data-dir",
      daemonDir,
      "--machine-name",
      this.config.machineName,
      "--browse-root",
      this.config.browseRoot,
      "--max-concurrency",
      String(this.config.maxConcurrency),
      "--all-workspaces",
      "--auto-update=false",
    ];

    const child = spawn(binaryPath, args, {
      env,
      stdio: ["ignore", "pipe", "pipe"],
      windowsHide: true,
    });

    this.child = child;
    this.activeFingerprint = fingerprint;

    child.stdout?.setEncoding("utf8");
    child.stderr?.setEncoding("utf8");
    child.stdout?.on("data", (chunk: string) => {
      this.appendLogChunk(chunk);
    });
    child.stderr?.on("data", (chunk: string) => {
      this.appendLogChunk(chunk);
    });

    const spawnedAt = Date.now();

    child.once("spawn", () => {
      if (this.child !== child) return;
      this.setInternalState({
        status: "running",
        pid: child.pid ?? null,
        error: null,
      });
    });

    child.once("error", (err) => {
      if (this.child !== child) return;
      this.child = null;
      this.activeFingerprint = null;
      if (this.stoppingChild || this.disposed) return;
      this.setInternalState({
        status: "error",
        pid: null,
        error: err.message,
      });
      this.scheduleRetry();
    });

    child.once("exit", (code, signal) => {
      if (this.child !== child) return;
      this.child = null;
      this.activeFingerprint = null;
      if (this.stoppingChild || this.disposed) return;

      if (Date.now() - spawnedAt > 10_000) {
        this.retryAttempt = 0;
      }

      if (code === EXIT_AUTH_CODE) {
        this.verifiedTokenSessionKey = null;
        void Promise.resolve(this.secretStore.deleteToken(this.config.serverUrl)).finally(() => {
          void this.enqueueReconcile(false);
        });
        return;
      }

      const detail = signal ? `signal ${signal}` : `exit code ${code ?? "unknown"}`;
      this.setInternalState({
        status: "error",
        pid: null,
        error: `Daemon stopped unexpectedly (${detail})`,
      });
      this.scheduleRetry();
    });
  }

  private scheduleRetry(): void {
    if (this.disposed || !this.config.daemonEnabled) return;
    this.clearRetryTimer();
    const delayMs = Math.min(this.retryMaxMs, this.retryBaseMs * 2 ** this.retryAttempt);
    this.retryAttempt += 1;
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      void this.enqueueReconcile(false);
    }, delayMs);
  }

  private async stopChildProcess(): Promise<void> {
    const child = this.child;
    if (!child) return;

    this.stoppingChild = true;
    this.child = null;
    this.activeFingerprint = null;

    try {
      if (child.exitCode !== null || child.signalCode !== null) {
        return;
      }

      await new Promise<void>((resolveExit) => {
        const killTimer = setTimeout(() => {
          try {
            child.kill("SIGKILL");
          } catch {
            // Process may already have exited.
          }
        }, this.stopTimeoutMs);

        child.once("exit", () => {
          clearTimeout(killTimer);
          resolveExit();
        });

        try {
          child.kill("SIGTERM");
        } catch {
          clearTimeout(killTimer);
          resolveExit();
        }
      });
    } finally {
      this.stoppingChild = false;
      this.pid = null;
    }
  }
}

class AuthRejectedError extends Error {}
