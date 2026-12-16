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
  private workspaceOwnerSession: string | null = null;
  private verifiedTokenSessionKey: string | null = null;
  private verifiedSessionWorkspaces: { key: string; workspaceIds: string[] } | null = null;
  private stateRevision = 0;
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
      this.verifiedSessionWorkspaces = null;
      this.workspaceOwnerSession = null;
      this.authContext = {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: nextWorkspaceId ?? null,
      };
    } else if (nextWorkspaceId !== undefined) {
      this.workspaceOwnerSession = nextWorkspaceId ? this.authContext.sessionCookie : null;
      this.authContext = {
        ...this.authContext,
        workspaceId: nextWorkspaceId,
      };
    }

    this.stateRevision += 1;
    this.retryAttempt = 0;
    await this.enqueueReconcile(false);
    return this.getState();
  }

  async setAuthContext(next: BridgeAuthContext, serverUrl?: string): Promise<void> {
    if (serverUrl !== undefined && normalizeServerUrl(serverUrl) !== this.config.serverUrl) {
      // Ignore auth context emitted for a server this supervisor is no longer targeting
      // so a server switch window can never leak one server's session cookie to another.
      return;
    }

    if (next.sessionCookie === null) {
      const changed =
        this.authContext.sessionCookie !== null ||
        this.authContext.csrfCookie !== next.csrfCookie ||
        this.authContext.workspaceId !== next.workspaceId;
      if (!changed) {
        return;
      }
      // Clearing authContext (for example during a server switch) must not delete
      // persisted tokens or workspace preferences; explicit invalidation goes through invalidateAuth.
      this.stateRevision += 1;
      this.verifiedTokenSessionKey = null;
      this.verifiedSessionWorkspaces = null;
      this.workspaceOwnerSession = null;
      this.authContext = {
        sessionCookie: null,
        csrfCookie: next.csrfCookie,
        workspaceId: next.workspaceId,
      };
      await this.enqueueReconcile(false);
      return;
    }

    const sessionChanged = next.sessionCookie !== this.authContext.sessionCookie;
    let effectiveWorkspaceId: string | null;
    let nextWorkspaceOwner: string | null;

    if (next.workspaceId !== null) {
      effectiveWorkspaceId = next.workspaceId;
      nextWorkspaceOwner = next.sessionCookie;
    } else if (!sessionChanged) {
      effectiveWorkspaceId = this.authContext.workspaceId;
      nextWorkspaceOwner = this.workspaceOwnerSession;
    } else {
      // Session cookie changed without a workspace header (e.g., cold start or same-account
      // sliding renewal on /api/me after a server switch): keep the prior workspaceId as an
      // unconfirmed candidate until reconcile verifies the cached PAT & membership via /api/me,
      // clearing it on account mismatch or missing cached PAT.
      effectiveWorkspaceId = this.authContext.workspaceId;
      nextWorkspaceOwner = null;
    }

    if (
      !sessionChanged &&
      next.csrfCookie === this.authContext.csrfCookie &&
      effectiveWorkspaceId === this.authContext.workspaceId &&
      nextWorkspaceOwner === this.workspaceOwnerSession
    ) {
      return;
    }

    this.stateRevision += 1;
    if (sessionChanged) {
      this.retryAttempt = 0;
      this.verifiedSessionWorkspaces = null;
    }
    this.workspaceOwnerSession = nextWorkspaceOwner;
    this.authContext = {
      sessionCookie: next.sessionCookie,
      csrfCookie: next.csrfCookie,
      workspaceId: effectiveWorkspaceId,
    };

    // Defer onWorkspaceDiscovered until reconcile confirms workspaceId belongs to next.sessionCookie via /api/me.
    await this.enqueueReconcile(false);
  }

  async invalidateAuth(serverUrl?: string): Promise<void> {
    const targetUrl = serverUrl ? normalizeServerUrl(serverUrl) : this.config.serverUrl;
    if (targetUrl === this.config.serverUrl) {
      this.stateRevision += 1;
      this.verifiedTokenSessionKey = null;
      this.verifiedSessionWorkspaces = null;
      this.workspaceOwnerSession = null;
      this.authContext = {
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      };
      this.retryAttempt = 0;
    }

    await this.secretStore.deleteToken(targetUrl);
    this.onWorkspaceCleared?.(targetUrl);

    if (targetUrl !== this.config.serverUrl) {
      return;
    }

    await this.enqueueReconcile(false);
  }

  async restart(): Promise<DesktopDaemonState> {
    this.retryAttempt = 0;
    await this.enqueueReconcile(true);
    return this.getState();
  }

  async stop(): Promise<void> {
    this.disposed = true;
    this.stateRevision += 1;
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

  private desiredFingerprint(cfg: DaemonSupervisorConfig, token: string, binaryPath: string): string {
    // The embedded daemon runs with --all-workspaces and automatically discovers
    // and reconciles every workspace on this account, so switching workspaces in
    // the UI must not kill and restart the daemon (or disrupt in-flight runs).
    return JSON.stringify({
      serverUrl: cfg.serverUrl,
      machineName: cfg.machineName,
      browseRoot: cfg.browseRoot,
      maxConcurrency: cfg.maxConcurrency,
      binaryPath,
      token,
    });
  }

  private tokenSessionKey(serverUrl: string, token: string, sessionCookie: string): string {
    return JSON.stringify([serverUrl, token, sessionCookie]);
  }

  private sessionIdentityKey(serverUrl: string, sessionCookie: string): string {
    return JSON.stringify([serverUrl, sessionCookie]);
  }

  private async fetchMeIdentity(
    serverUrl: string,
    headers: Record<string, string>,
  ): Promise<
    | { status: "ok"; userId: string; workspaceIds: string[] }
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
      const rawWorkspaces: unknown = Reflect.get(payload, "workspaces");
      if (!Array.isArray(rawWorkspaces)) {
        return { status: "indeterminate" };
      }
      const workspaceIds: string[] = [];
      for (const item of rawWorkspaces) {
        if (typeof item === "object" && item !== null) {
          const wsId: unknown = Reflect.get(item, "id");
          if (typeof wsId === "string" && wsId.trim().length > 0) {
            workspaceIds.push(wsId.trim());
          }
        }
      }
      return { status: "ok", userId: userId.trim(), workspaceIds };
    } catch {
      return { status: "indeterminate" };
    }
  }

  private async verifyTokenMatchesSession(
    serverUrl: string,
    token: string,
    sessionCookie: string,
  ): Promise<
    | { kind: "match"; workspaceIds: string[] }
    | { kind: "mismatch"; workspaceIds: string[] }
    | { kind: "token_unauthorized"; workspaceIds: string[] }
    | { kind: "session_unauthorized" }
    | { kind: "indeterminate" }
  > {
    const [tokenResult, sessionResult] = await Promise.all([
      this.fetchMeIdentity(serverUrl, { Authorization: `Bearer ${token}` }),
      this.fetchMeIdentity(serverUrl, { Cookie: `baton_session=${sessionCookie}` }),
    ]);

    if (sessionResult.status === "unauthorized") {
      return { kind: "session_unauthorized" };
    }
    if (sessionResult.status !== "ok") {
      // Never accept an unverified session or unknown workspace membership even if the old PAT returned 401.
      return { kind: "indeterminate" };
    }
    if (tokenResult.status === "unauthorized") {
      return {
        kind: "token_unauthorized",
        workspaceIds: sessionResult.workspaceIds,
      };
    }
    if (tokenResult.status === "ok") {
      return tokenResult.userId === sessionResult.userId
        ? { kind: "match", workspaceIds: sessionResult.workspaceIds }
        : { kind: "mismatch", workspaceIds: sessionResult.workspaceIds };
    }
    return { kind: "indeterminate" };
  }

  private async reconcile(forceRestart: boolean): Promise<void> {
    if (this.disposed) return;
    this.clearRetryTimer();

    const rev = this.stateRevision;
    const cfg: DaemonSupervisorConfig = { ...this.config };
    const sessionCookie = this.authContext.sessionCookie;
    const csrfCookie = this.authContext.csrfCookie;
    let workspaceId = this.authContext.workspaceId;
    let workspaceOwnedBySession = sessionCookie !== null && this.workspaceOwnerSession === sessionCookie;
    const isStale = (): boolean => this.disposed || this.stateRevision !== rev;

    if (!cfg.daemonEnabled) {
      await this.stopChildProcess();
      if (isStale()) return;
      this.setInternalState({ status: "stopped", pid: null, error: null });
      return;
    }

    let token = await this.secretStore.getToken(cfg.serverUrl);
    if (isStale()) return;

    const sessionKey = sessionCookie ? this.sessionIdentityKey(cfg.serverUrl, sessionCookie) : null;
    let verifiedWorkspaceIdsThisPass: string[] | undefined =
      sessionKey && this.verifiedSessionWorkspaces?.key === sessionKey
        ? this.verifiedSessionWorkspaces.workspaceIds
        : undefined;

    if (token && sessionCookie) {
      const verificationKey = this.tokenSessionKey(cfg.serverUrl, token, sessionCookie);
      if (this.verifiedTokenSessionKey !== verificationKey) {
        const verdict = await this.verifyTokenMatchesSession(cfg.serverUrl, token, sessionCookie);
        if (isStale()) return;

        if (verdict.kind === "match") {
          this.verifiedTokenSessionKey = verificationKey;
          if (sessionKey) {
            this.verifiedSessionWorkspaces = { key: sessionKey, workspaceIds: verdict.workspaceIds };
            verifiedWorkspaceIdsThisPass = verdict.workspaceIds;
          }
          if (workspaceId && !verdict.workspaceIds.includes(workspaceId)) {
            workspaceId = null;
            workspaceOwnedBySession = false;
            this.workspaceOwnerSession = null;
            this.authContext = { ...this.authContext, workspaceId: null };
            this.onWorkspaceCleared?.(cfg.serverUrl);
          } else if (workspaceId) {
            this.workspaceOwnerSession = sessionCookie;
            workspaceOwnedBySession = true;
          }
        } else if (verdict.kind === "indeterminate") {
          // Do not run an unverified cached PAT under a potentially different session;
          // pause the old daemon, keep the cached PAT, and retry verification with backoff.
          await this.stopChildProcess();
          if (isStale()) return;
          this.setInternalState({
            status: "error",
            pid: null,
            error: "Could not verify desktop session identity against the server.",
          });
          this.scheduleRetry();
          return;
        } else if (verdict.kind === "session_unauthorized") {
          await this.secretStore.deleteToken(cfg.serverUrl);
          if (isStale()) return;
          this.verifiedTokenSessionKey = null;
          this.verifiedSessionWorkspaces = null;
          this.workspaceOwnerSession = null;
          this.onWorkspaceCleared?.(cfg.serverUrl);
          this.authContext = {
            sessionCookie: null,
            csrfCookie: null,
            workspaceId: null,
          };
          await this.stopChildProcess();
          if (isStale()) return;
          this.setInternalState({ status: "waiting_auth", pid: null, error: null });
          return;
        } else if (verdict.kind === "mismatch" || verdict.kind === "token_unauthorized") {
          // Cached PAT belongs to a previous account or was revoked; drop it so we re-mint for the active session.
          await this.secretStore.deleteToken(cfg.serverUrl);
          if (isStale()) return;
          this.verifiedTokenSessionKey = null;
          token = null;
          if (sessionKey) {
            this.verifiedSessionWorkspaces = { key: sessionKey, workspaceIds: verdict.workspaceIds };
            verifiedWorkspaceIdsThisPass = verdict.workspaceIds;
          }

          const workspaceNotAllowed =
            workspaceId !== null && !verdict.workspaceIds.includes(workspaceId);
          if (verdict.kind === "mismatch") {
            if (!workspaceOwnedBySession || workspaceNotAllowed) {
              workspaceId = null;
              workspaceOwnedBySession = false;
              this.workspaceOwnerSession = null;
              this.authContext = { ...this.authContext, workspaceId: null };
              this.onWorkspaceCleared?.(cfg.serverUrl);
            }
          } else if (workspaceNotAllowed) {
            workspaceId = null;
            workspaceOwnedBySession = false;
            this.workspaceOwnerSession = null;
            this.authContext = { ...this.authContext, workspaceId: null };
            this.onWorkspaceCleared?.(cfg.serverUrl);
          }
        }
      }
    }

    if (!token && sessionCookie && workspaceId && !workspaceOwnedBySession) {
      // Without a matching cached PAT, never reuse a persisted initialWorkspaceId from a prior session.
      workspaceId = null;
      this.workspaceOwnerSession = null;
      this.authContext = { ...this.authContext, workspaceId: null };
    }

    // Before persisting a discovered workspace, minting a PAT, or spawning the daemon,
    // verify that workspaceId actually belongs to the active browser session via /api/me.
    if (sessionCookie && sessionKey && workspaceId) {
      const needsMembershipRefresh =
        verifiedWorkspaceIdsThisPass === undefined ||
        !verifiedWorkspaceIdsThisPass.includes(workspaceId);
      if (needsMembershipRefresh) {
        const sessionIdentity = await this.fetchMeIdentity(cfg.serverUrl, {
          Cookie: `baton_session=${sessionCookie}`,
        });
        if (isStale()) return;

        if (sessionIdentity.status === "unauthorized") {
          await this.secretStore.deleteToken(cfg.serverUrl);
          if (isStale()) return;
          this.verifiedTokenSessionKey = null;
          this.verifiedSessionWorkspaces = null;
          this.workspaceOwnerSession = null;
          this.onWorkspaceCleared?.(cfg.serverUrl);
          this.authContext = {
            sessionCookie: null,
            csrfCookie: null,
            workspaceId: null,
          };
          await this.stopChildProcess();
          if (isStale()) return;
          this.setInternalState({ status: "waiting_auth", pid: null, error: null });
          return;
        }
        if (sessionIdentity.status === "indeterminate") {
          await this.stopChildProcess();
          if (isStale()) return;
          this.setInternalState({
            status: "error",
            pid: null,
            error: "Could not verify desktop session identity against the server.",
          });
          this.scheduleRetry();
          return;
        }

        this.verifiedSessionWorkspaces = {
          key: sessionKey,
          workspaceIds: sessionIdentity.workspaceIds,
        };
        verifiedWorkspaceIdsThisPass = sessionIdentity.workspaceIds;
      }

      if (!verifiedWorkspaceIdsThisPass?.includes(workspaceId)) {
        workspaceId = null;
        this.workspaceOwnerSession = null;
        this.authContext = { ...this.authContext, workspaceId: null };
        this.onWorkspaceCleared?.(cfg.serverUrl);
      } else {
        this.workspaceOwnerSession = sessionCookie;
        this.onWorkspaceDiscovered?.(cfg.serverUrl, workspaceId);
      }
    }

    if (!workspaceId) {
      await this.stopChildProcess();
      if (isStale()) return;
      this.setInternalState({ status: "waiting_auth", pid: null, error: null });
      return;
    }

    if (!token) {
      if (!sessionCookie || !csrfCookie) {
        await this.stopChildProcess();
        if (isStale()) return;
        this.setInternalState({ status: "waiting_auth", pid: null, error: null });
        return;
      }

      await this.stopChildProcess();
      if (isStale()) return;
      this.setInternalState({ status: "starting", pid: null, error: null });

      try {
        token = await this.mintDesktopToken(cfg.serverUrl, sessionCookie, csrfCookie);
        if (isStale()) return;
        await this.secretStore.setToken(cfg.serverUrl, token);
        if (isStale()) return;
        this.verifiedTokenSessionKey = this.tokenSessionKey(cfg.serverUrl, token, sessionCookie);
      } catch (err) {
        if (isStale()) return;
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
      if (isStale()) return;
      this.setInternalState({
        status: "error",
        pid: null,
        binaryPath: null,
        error: "Built-in baton executable not found. Run `make cli` or reinstall Baton Desktop.",
      });
      return;
    }

    const fingerprint = this.desiredFingerprint(cfg, token, binaryPath);
    if (!forceRestart && this.child && this.activeFingerprint === fingerprint) {
      return;
    }

    await this.stopChildProcess();
    if (isStale()) return;

    await this.launchDaemonProcess(cfg, rev, binaryPath, token, workspaceId, fingerprint);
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
    cfg: DaemonSupervisorConfig,
    rev: number,
    binaryPath: string,
    token: string,
    workspaceId: string,
    fingerprint: string,
  ): Promise<void> {
    if (this.disposed || this.stateRevision !== rev) return;

    const cliHome = join(this.stateRootDir, "cli-home");
    const daemonDir = this.daemonDataDir();
    mkdirSync(cliHome, { recursive: true, mode: 0o700 });
    mkdirSync(daemonDir, { recursive: true, mode: 0o700 });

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
    if (this.disposed || this.stateRevision !== rev) return;

    writePrivateJson(join(cliHome, "config.json"), {
      server_url: cfg.serverUrl,
      app_url: cfg.serverUrl,
      token,
      workspace_id: workspaceId,
      all_workspaces: true,
      auto_update: false,
    });

    const args = [
      "daemon",
      "start",
      "--data-dir",
      daemonDir,
      "--machine-name",
      cfg.machineName,
      "--browse-root",
      cfg.browseRoot,
      "--max-concurrency",
      String(cfg.maxConcurrency),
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
        if (this.config.serverUrl === cfg.serverUrl) {
          this.verifiedTokenSessionKey = null;
        }
        void Promise.resolve(this.secretStore.deleteToken(cfg.serverUrl)).finally(() => {
          if (!this.disposed && this.config.serverUrl === cfg.serverUrl) {
            void this.enqueueReconcile(false);
          }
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
