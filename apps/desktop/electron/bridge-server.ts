import { createReadStream, existsSync, statSync } from "node:fs";
import {
  createServer,
  request as httpRequest,
  type IncomingHttpHeaders,
  type IncomingMessage,
  type Server,
  type ServerResponse,
} from "node:http";
import { request as httpsRequest } from "node:https";
import type { Socket } from "node:net";
import { extname, join, resolve, sep } from "node:path";
import type { Duplex } from "node:stream";
import { URL } from "node:url";
import type { BridgeAuthContext } from "./types.ts";

const MIME_TYPES: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".cjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".webp": "image/webp",
  ".gif": "image/gif",
  ".ico": "image/x-icon",
  ".woff": "font/woff",
  ".woff2": "font/woff2",
  ".ttf": "font/ttf",
  ".txt": "text/plain; charset=utf-8",
  ".map": "application/json; charset=utf-8",
};

const DEFAULT_REQUEST_TIMEOUT_MS = 30_000;
const DEFAULT_PROBE_TIMEOUT_MS = 4_000;
const DEFAULT_UPGRADE_TIMEOUT_MS = 10_000;
const MAX_TRACKED_COOKIE_OWNERS = 512;

const AUTH_COOKIE_NAMES = new Set(["baton_session", "baton_csrf", "baton_oauth_state"]);

interface SavedServerCookies {
  session?: string;
  csrf?: string;
  oauthState?: string;
}

interface IsolatedCookieResult {
  cookieHeader: string | undefined;
  sessionCookie: string | null;
  csrfCookie: string | null;
  oauthStateCookie: string | null;
  hadForeignCookies: boolean;
  foreignCsrfValues: Set<string>;
  restoredCookies: SavedServerCookies | null;
  purgeBrowserAuthCookies: boolean;
}

export interface BridgeServerOptions {
  targetServerUrl: string;
  staticDir: string;
  devRendererUrl?: string | null;
  rejectUnauthorized?: boolean;
  requestTimeoutMs?: number;
  probeTimeoutMs?: number;
  onAuthContext?: (context: BridgeAuthContext, serverUrl: string) => void;
  onAuthInvalidated?: (serverUrl: string) => void;
}

export function normalizeServerUrl(raw: string): string {
  const trimmed = raw.trim();
  const parsed = new URL(trimmed);
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error(`Unsupported server protocol: ${parsed.protocol}`);
  }
  parsed.hash = "";
  parsed.search = "";
  return parsed.toString().replace(/\/+$/u, "");
}

export function rewriteSetCookie(rawCookie: string): string {
  const parts = rawCookie.split(";");
  const [nameValue, ...attrs] = parts;
  if (!nameValue) return rawCookie;

  const kept: string[] = [];
  for (const attr of attrs) {
    const trimmed = attr.trim();
    if (!trimmed) continue;
    const lower = trimmed.toLowerCase();
    if (lower === "secure") continue;
    if (lower.startsWith("domain=")) continue;
    if (lower === "samesite=none") {
      kept.push(" SameSite=Lax");
      continue;
    }
    kept.push(` ${trimmed}`);
  }
  return [nameValue.trim(), ...kept].join(";");
}

function parseCookieEntries(header: string | undefined): Array<{ name: string; value: string }> {
  const result: Array<{ name: string; value: string }> = [];
  if (!header) return result;
  for (const part of header.split(";")) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const eqIndex = trimmed.indexOf("=");
    if (eqIndex <= 0) continue;
    const name = trimmed.slice(0, eqIndex).trim();
    const value = trimmed.slice(eqIndex + 1).trim();
    result.push({ name, value });
  }
  return result;
}

function serializeCookieEntries(entries: readonly { name: string; value: string }[]): string | undefined {
  if (entries.length === 0) return undefined;
  return entries.map((entry) => `${entry.name}=${entry.value}`).join("; ");
}

function buildCookiePurgeHeaders(excludeNames?: ReadonlySet<string>): string[] {
  const out: string[] = [];
  if (!excludeNames?.has("baton_session")) {
    out.push("baton_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax");
  }
  if (!excludeNames?.has("baton_csrf")) {
    out.push("baton_csrf=; Path=/; Max-Age=0; SameSite=Lax");
  }
  if (!excludeNames?.has("baton_oauth_state")) {
    out.push("baton_oauth_state=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax");
  }
  return out;
}

function buildCookieRestoreHeaders(saved: SavedServerCookies): string[] {
  const out: string[] = [];
  if (saved.session) {
    out.push(`baton_session=${saved.session}; Path=/; HttpOnly; SameSite=Lax`);
  }
  if (saved.csrf) {
    out.push(`baton_csrf=${saved.csrf}; Path=/; SameSite=Lax`);
  }
  if (saved.oauthState) {
    out.push(`baton_oauth_state=${saved.oauthState}; Path=/; HttpOnly; SameSite=Lax`);
  }
  return out;
}

function parseSetCookiePair(rawCookie: string): { name: string; value: string; cleared: boolean } | null {
  const segments = rawCookie.split(";");
  const first = segments[0]?.trim();
  if (!first) return null;
  const eqIndex = first.indexOf("=");
  if (eqIndex <= 0) return null;
  const name = first.slice(0, eqIndex).trim();
  const value = first.slice(eqIndex + 1).trim();

  let expired = value.length === 0;
  for (const attr of segments.slice(1)) {
    const lower = attr.trim().toLowerCase();
    if (lower.startsWith("max-age=")) {
      const maxAge = Number(lower.slice("max-age=".length));
      if (Number.isFinite(maxAge) && maxAge <= 0) {
        expired = true;
      }
    }
  }
  return { name, value, cleared: expired };
}

function buildUpstreamUrl(baseServerUrl: string, requestUrl: string): URL {
  const base = new URL(baseServerUrl);
  const incoming = new URL(requestUrl || "/", "http://127.0.0.1");
  const basePath = base.pathname.replace(/\/+$/u, "");
  const combinedPath = `${basePath}${incoming.pathname}` || "/";
  const target = new URL(base.origin);
  target.pathname = combinedPath;
  target.search = incoming.search;
  return target;
}

function isApiOrHealthPath(pathname: string): boolean {
  return pathname === "/health" || pathname === "/api" || pathname.startsWith("/api/");
}

function isFastProbePath(pathname: string): boolean {
  return pathname === "/health" || pathname === "/api/me" || pathname === "/api/auth/providers";
}

function isNonSession401Path(pathname: string): boolean {
  return (
    pathname === "/health" ||
    pathname === "/api/auth/providers" ||
    pathname === "/api/auth/send-code" ||
    pathname === "/api/auth/verify-code" ||
    pathname === "/api/auth/cli-remote" ||
    pathname === "/api/auth/cli-remote/exchange" ||
    pathname.startsWith("/api/auth/oauth/") ||
    pathname === "/api/mcp/oauth/callback" ||
    pathname.startsWith("/api/hooks/inbound/") ||
    pathname.startsWith("/api/vcs/webhooks/") ||
    pathname.startsWith("/api/webhooks/autopilots/") ||
    pathname.startsWith("/api/im/inbound/")
  );
}

function isAuthEstablishPath(pathname: string): boolean {
  return (
    pathname === "/api/auth/verify-code" ||
    (pathname.startsWith("/api/auth/oauth/") && pathname.endsWith("/callback"))
  );
}

function headerSingleValue(value: string | string[] | undefined): string | null {
  if (typeof value === "string") {
    const trimmed = value.trim();
    return trimmed.length > 0 ? trimmed : null;
  }
  if (Array.isArray(value) && value.length > 0) {
    const first = value[0]?.trim() ?? "";
    return first.length > 0 ? first : null;
  }
  return null;
}

export class BridgeServer {
  private targetServerUrl: string;
  private readonly staticDir: string;
  private readonly devRendererUrl: string | null;
  private readonly rejectUnauthorized: boolean;
  private readonly requestTimeoutMs: number;
  private readonly probeTimeoutMs: number;
  private readonly onAuthContext?: (context: BridgeAuthContext, serverUrl: string) => void;
  private readonly onAuthInvalidated?: (serverUrl: string) => void;
  private server: Server | null = null;
  private readonly sockets = new Set<Socket>();
  private port = 0;
  private serverEpoch = 0;
  private loginEpoch = 0;
  private requestSeq = 0;
  private lastSessionEstablishSeq = 0;
  private lastLogoutSeq = 0;
  private lastRenewalSeq = 0;
  private pendingServerCookieRestore = false;
  private readonly currentEpochSessions = new Set<string>();
  private readonly cookieOwners = new Map<string, string>();
  private readonly serverCookies = new Map<string, SavedServerCookies>();
  private authContext: BridgeAuthContext = {
    sessionCookie: null,
    csrfCookie: null,
    workspaceId: null,
  };

  constructor(options: BridgeServerOptions) {
    this.targetServerUrl = normalizeServerUrl(options.targetServerUrl);
    this.staticDir = resolve(options.staticDir);
    this.devRendererUrl = options.devRendererUrl ? normalizeServerUrl(options.devRendererUrl) : null;
    this.rejectUnauthorized = options.rejectUnauthorized ?? true;
    this.requestTimeoutMs = options.requestTimeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS;
    this.probeTimeoutMs = options.probeTimeoutMs ?? DEFAULT_PROBE_TIMEOUT_MS;
    this.onAuthContext = options.onAuthContext;
    this.onAuthInvalidated = options.onAuthInvalidated;
  }

  get origin(): string {
    if (!this.port) {
      throw new Error("BridgeServer has not been started");
    }
    return `http://127.0.0.1:${this.port}`;
  }

  get targetUrl(): string {
    return this.targetServerUrl;
  }

  get currentAuthContext(): BridgeAuthContext {
    return { ...this.authContext };
  }

  setServerUrl(nextUrl: string): string {
    const normalized = normalizeServerUrl(nextUrl);
    if (normalized !== this.targetServerUrl) {
      this.targetServerUrl = normalized;
      this.serverEpoch += 1;
      this.loginEpoch += 1;
      this.lastSessionEstablishSeq = 0;
      this.lastLogoutSeq = 0;
      this.lastRenewalSeq = 0;
      this.pendingServerCookieRestore = true;
      this.currentEpochSessions.clear();
      this.updateAuthContext({
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });
    }
    return this.targetServerUrl;
  }

  async start(): Promise<string> {
    if (this.server) return this.origin;

    const server = createServer((req, res) => {
      this.handleHttpRequest(req, res);
    });

    server.on("connection", (socket) => {
      this.sockets.add(socket);
      socket.on("close", () => {
        this.sockets.delete(socket);
      });
    });

    server.on("upgrade", (req, socket, head) => {
      this.handleUpgrade(req, socket, head);
    });

    await new Promise<void>((resolveListen, rejectListen) => {
      server.once("error", rejectListen);
      server.listen(0, "127.0.0.1", () => {
        server.off("error", rejectListen);
        resolveListen();
      });
    });

    const address = server.address();
    if (!address || typeof address === "string") {
      server.close();
      throw new Error("Failed to resolve BridgeServer loopback port");
    }

    this.server = server;
    this.port = address.port;
    return this.origin;
  }

  async stop(): Promise<void> {
    const server = this.server;
    if (!server) return;
    this.server = null;
    this.port = 0;

    for (const socket of this.sockets) {
      socket.destroy();
    }
    this.sockets.clear();

    await new Promise<void>((resolveClose) => {
      server.close(() => resolveClose());
    });
  }

  private recordCookieOwner(name: string, value: string, serverUrl: string): void {
    if (!value || !AUTH_COOKIE_NAMES.has(name)) return;
    const key = `${name}:${value}`;
    if (this.cookieOwners.has(key)) {
      this.cookieOwners.delete(key);
    } else if (this.cookieOwners.size >= MAX_TRACKED_COOKIE_OWNERS) {
      const oldestKey = this.cookieOwners.keys().next().value;
      if (oldestKey !== undefined) {
        this.cookieOwners.delete(oldestKey);
      }
    }
    this.cookieOwners.set(key, serverUrl);
  }

  private saveServerAuthCookies(
    serverUrl: string,
    session: string | null,
    csrf: string | null,
    oauthState?: string | null,
  ): void {
    const existing = this.serverCookies.get(serverUrl);
    const next: SavedServerCookies = {};
    const nextSession = session ?? existing?.session;
    const nextCsrf = csrf ?? (session && session !== existing?.session ? undefined : existing?.csrf);
    const nextOauthState = oauthState === undefined ? existing?.oauthState : (oauthState ?? undefined);
    if (!nextSession && !nextCsrf && !nextOauthState) {
      this.serverCookies.delete(serverUrl);
      return;
    }
    if (nextSession) {
      next.session = nextSession;
      this.recordCookieOwner("baton_session", nextSession, serverUrl);
    }
    if (nextCsrf) {
      next.csrf = nextCsrf;
      this.recordCookieOwner("baton_csrf", nextCsrf, serverUrl);
    }
    if (nextOauthState) {
      next.oauthState = nextOauthState;
      this.recordCookieOwner("baton_oauth_state", nextOauthState, serverUrl);
    }
    this.serverCookies.set(serverUrl, next);
  }

  /**
   * Isolates Baton auth cookies per target server on the shared loopback origin:
   * foreign-server cookies are stripped before forwarding upstream, and if the
   * current target server has a saved session from earlier in this bridge process
   * it is restored transparently until the browser sends the target server's own cookies.
   */
  private isolateRequestCookies(rawCookieHeader: string | undefined, targetServerUrl: string): IsolatedCookieResult {
    const entries = parseCookieEntries(rawCookieHeader);
    const kept: Array<{ name: string; value: string }> = [];
    const foreignCsrfValues = new Set<string>();
    let hadForeignCookies = false;
    let sessionCookie: string | null = null;
    let csrfCookie: string | null = null;
    let oauthStateCookie: string | null = null;

    for (const entry of entries) {
      if (AUTH_COOKIE_NAMES.has(entry.name) && entry.value.length > 0) {
        const owner = this.cookieOwners.get(`${entry.name}:${entry.value}`);
        if (owner !== undefined && owner !== targetServerUrl) {
          hadForeignCookies = true;
          if (entry.name === "baton_csrf") {
            foreignCsrfValues.add(entry.value);
          }
          continue;
        }
        this.recordCookieOwner(entry.name, entry.value, targetServerUrl);
        if (entry.name === "baton_session") {
          sessionCookie = entry.value;
        } else if (entry.name === "baton_csrf") {
          csrfCookie = entry.value;
        } else if (entry.name === "baton_oauth_state") {
          oauthStateCookie = entry.value;
        }
      }
      kept.push(entry);
    }

    let restoredCookies: SavedServerCookies | null = null;
    let purgeBrowserAuthCookies = false;

    if (!sessionCookie && (hadForeignCookies || this.pendingServerCookieRestore)) {
      const saved = this.serverCookies.get(targetServerUrl);
      if (saved?.session || saved?.oauthState) {
        restoredCookies = { ...saved };
        if (saved.session) {
          sessionCookie = saved.session;
          kept.push({ name: "baton_session", value: saved.session });
        }
        if (!csrfCookie && saved.csrf) {
          csrfCookie = saved.csrf;
          kept.push({ name: "baton_csrf", value: saved.csrf });
        }
        if (!oauthStateCookie && saved.oauthState) {
          oauthStateCookie = saved.oauthState;
          kept.push({ name: "baton_oauth_state", value: saved.oauthState });
        }
        // Keep pendingServerCookieRestore true until the browser actually sends a request
        // carrying targetServerUrl's own session cookie (covers concurrent /health + /api/me
        // and WebSocket-first switches before any HTTP Set-Cookie sync).
      } else if (hadForeignCookies) {
        purgeBrowserAuthCookies = true;
      }
    } else if (sessionCookie) {
      this.pendingServerCookieRestore = false;
    }

    return {
      cookieHeader: serializeCookieEntries(kept),
      sessionCookie,
      csrfCookie,
      oauthStateCookie,
      hadForeignCookies,
      foreignCsrfValues,
      restoredCookies,
      purgeBrowserAuthCookies,
    };
  }

  private isForeignCsrfHeader(csrfValue: string, targetServerUrl: string, isolated: IsolatedCookieResult): boolean {
    if (isolated.foreignCsrfValues.has(csrfValue)) return true;
    const owner = this.cookieOwners.get(`baton_csrf:${csrfValue}`);
    return owner !== undefined && owner !== targetServerUrl;
  }

  private updateAuthContext(next: BridgeAuthContext, serverUrl = this.targetServerUrl): void {
    if (
      next.sessionCookie === this.authContext.sessionCookie &&
      next.csrfCookie === this.authContext.csrfCookie &&
      next.workspaceId === this.authContext.workspaceId
    ) {
      return;
    }
    this.authContext = { ...next };
    this.onAuthContext?.({ ...this.authContext }, serverUrl);
  }

  private captureRequestAuth(
    req: IncomingMessage,
    parsedUrl: URL,
    isolated: IsolatedCookieResult,
    targetServerUrl: string,
  ): void {
    const reqSession = isolated.sessionCookie;
    const reqCsrf = isolated.csrfCookie;
    const headerWorkspaceId = headerSingleValue(req.headers["x-workspace-id"]);
    const queryWorkspaceId = parsedUrl.searchParams.get("workspace_id")?.trim() || null;
    const reqWorkspaceId = headerWorkspaceId ?? queryWorkspaceId;

    if (isolated.oauthStateCookie) {
      this.saveServerAuthCookies(targetServerUrl, null, null, isolated.oauthStateCookie);
    }

    if (reqSession && reqSession !== this.authContext.sessionCookie) {
      if (this.currentEpochSessions.has(reqSession)) {
        // An in-flight request still carrying a pre-renewal session from the same loginEpoch:
        // do not regress sessionCookie, serverCookies, or bump loginEpoch.
        this.updateAuthContext(
          {
            sessionCookie: this.authContext.sessionCookie,
            csrfCookie: reqCsrf ?? this.authContext.csrfCookie,
            workspaceId: reqWorkspaceId ?? this.authContext.workspaceId,
          },
          targetServerUrl,
        );
        return;
      }
      // A brand-new session cookie starts a new login epoch and must not inherit the prior CSRF or workspace.
      this.loginEpoch += 1;
      this.lastRenewalSeq = 0;
      this.currentEpochSessions.clear();
      this.currentEpochSessions.add(reqSession);
      this.saveServerAuthCookies(targetServerUrl, reqSession, reqCsrf);
      this.updateAuthContext(
        {
          sessionCookie: reqSession,
          csrfCookie: reqCsrf,
          workspaceId: reqWorkspaceId,
        },
        targetServerUrl,
      );
      return;
    }

    if (reqSession) {
      this.currentEpochSessions.add(reqSession);
      this.saveServerAuthCookies(targetServerUrl, reqSession, reqCsrf);
    }

    this.updateAuthContext(
      {
        sessionCookie: this.authContext.sessionCookie,
        csrfCookie: reqCsrf ?? this.authContext.csrfCookie,
        workspaceId: reqWorkspaceId ?? this.authContext.workspaceId,
      },
      targetServerUrl,
    );
  }

  private invalidateAuth(serverUrl: string): void {
    this.serverCookies.delete(serverUrl);
    if (serverUrl === this.targetServerUrl) {
      this.loginEpoch += 1;
      this.lastRenewalSeq = 0;
      this.pendingServerCookieRestore = false;
      this.currentEpochSessions.clear();
      this.updateAuthContext({
        sessionCookie: null,
        csrfCookie: null,
        workspaceId: null,
      });
    }
    this.onAuthInvalidated?.(serverUrl);
  }

  /**
   * Processes auth-related response headers and status codes. Returns whether
   * upstream Set-Cookie headers should be forwarded and whether the response
   * invalidated the session.
   */
  private captureResponseAuth(
    serverUrl: string,
    pathname: string,
    statusCode: number,
    setCookies: readonly string[],
    reqSeq: number,
    reqServerEpoch: number,
    reqLoginEpoch: number,
  ): { forwardSetCookies: boolean; invalidated: boolean; upstreamCookieNames: ReadonlySet<string> } {
    const upstreamCookieNames = new Set<string>();
    for (const raw of setCookies) {
      const parsed = parseSetCookiePair(raw);
      if (parsed) {
        upstreamCookieNames.add(parsed.name);
      }
    }

    if (reqServerEpoch !== this.serverEpoch || serverUrl !== this.targetServerUrl) {
      return { forwardSetCookies: false, invalidated: false, upstreamCookieNames };
    }

    const authEstablish = isAuthEstablishPath(pathname) && statusCode >= 200 && statusCode < 400;
    if (authEstablish) {
      if (reqSeq <= this.lastSessionEstablishSeq || reqSeq <= this.lastLogoutSeq) {
        return { forwardSetCookies: false, invalidated: false, upstreamCookieNames };
      }
    } else if (reqLoginEpoch !== this.loginEpoch) {
      return { forwardSetCookies: false, invalidated: false, upstreamCookieNames };
    }

    if (pathname === "/api/auth/logout") {
      if ((statusCode >= 200 && statusCode < 400) || statusCode === 401) {
        this.lastLogoutSeq = Math.max(this.lastLogoutSeq, reqSeq);
        this.invalidateAuth(serverUrl);
        return { forwardSetCookies: true, invalidated: true, upstreamCookieNames };
      }
    } else if (statusCode === 401 && !isNonSession401Path(pathname)) {
      this.invalidateAuth(serverUrl);
      return { forwardSetCookies: true, invalidated: true, upstreamCookieNames };
    }

    let sawNewSession = false;
    let nextSession = this.authContext.sessionCookie;
    let sawCsrf = false;
    let nextCsrf = this.authContext.csrfCookie;
    let sessionCleared = false;

    for (const raw of setCookies) {
      const parsed = parseSetCookiePair(raw);
      if (!parsed) continue;
      if (parsed.name === "baton_session") {
        if (parsed.cleared) {
          nextSession = null;
          sessionCleared = true;
          sawNewSession = false;
        } else {
          nextSession = parsed.value;
          sessionCleared = false;
          sawNewSession = true;
        }
      } else if (parsed.name === "baton_csrf") {
        sawCsrf = true;
        nextCsrf = parsed.cleared ? null : parsed.value;
      } else if (parsed.name === "baton_oauth_state") {
        if (parsed.cleared) {
          this.saveServerAuthCookies(serverUrl, null, null, null);
        } else {
          this.saveServerAuthCookies(serverUrl, null, null, parsed.value);
        }
      }
    }

    if (sessionCleared) {
      this.lastLogoutSeq = Math.max(this.lastLogoutSeq, reqSeq);
      this.invalidateAuth(serverUrl);
      return { forwardSetCookies: true, invalidated: true, upstreamCookieNames };
    }

    if (sawNewSession && nextSession) {
      const effectiveCsrf = sawCsrf ? nextCsrf : null;
      if (authEstablish) {
        this.lastSessionEstablishSeq = reqSeq;
        this.lastRenewalSeq = 0;
        this.loginEpoch += 1;
        this.pendingServerCookieRestore = false;
        this.currentEpochSessions.clear();
        this.currentEpochSessions.add(nextSession);
        const retainedOauthState = upstreamCookieNames.has("baton_oauth_state")
          ? this.serverCookies.get(serverUrl)?.oauthState
          : undefined;
        this.serverCookies.delete(serverUrl);
        this.saveServerAuthCookies(serverUrl, nextSession, effectiveCsrf, retainedOauthState ?? null);
        this.updateAuthContext({
          sessionCookie: nextSession,
          csrfCookie: effectiveCsrf,
          workspaceId: null,
        });
        return { forwardSetCookies: true, invalidated: false, upstreamCookieNames };
      }

      // Same-account sliding session renewal: preserve loginEpoch so a concurrent logout still succeeds,
      // while rejecting out-of-order older renewals.
      if (reqSeq <= this.lastRenewalSeq) {
        return { forwardSetCookies: false, invalidated: false, upstreamCookieNames };
      }
      this.lastRenewalSeq = reqSeq;
      this.currentEpochSessions.add(nextSession);
      const retainedOauthState = this.serverCookies.get(serverUrl)?.oauthState;
      this.serverCookies.delete(serverUrl);
      this.saveServerAuthCookies(serverUrl, nextSession, effectiveCsrf, retainedOauthState ?? null);
      this.updateAuthContext({
        sessionCookie: nextSession,
        csrfCookie: effectiveCsrf,
        workspaceId: this.authContext.workspaceId,
      });
      return { forwardSetCookies: true, invalidated: false, upstreamCookieNames };
    }

    if (sawCsrf) {
      if (nextCsrf) {
        this.saveServerAuthCookies(serverUrl, this.authContext.sessionCookie, nextCsrf);
      } else {
        const existing = this.serverCookies.get(serverUrl);
        if (existing) {
          delete existing.csrf;
        }
      }
      this.updateAuthContext({
        sessionCookie: this.authContext.sessionCookie,
        csrfCookie: nextCsrf,
        workspaceId: this.authContext.workspaceId,
      });
    }

    return { forwardSetCookies: true, invalidated: false, upstreamCookieNames };
  }

  private handleHttpRequest(req: IncomingMessage, res: ServerResponse): void {
    const parsedUrl = new URL(req.url || "/", "http://127.0.0.1");

    if (isApiOrHealthPath(parsedUrl.pathname)) {
      const targetUrl = this.targetServerUrl;
      const isolated = this.isolateRequestCookies(req.headers.cookie, targetUrl);
      this.captureRequestAuth(req, parsedUrl, isolated, targetUrl);
      this.proxyHttp(req, res, targetUrl, parsedUrl.pathname, true, isolated);
      return;
    }

    if (this.devRendererUrl) {
      this.proxyHttp(req, res, this.devRendererUrl, parsedUrl.pathname, false, null);
      return;
    }

    this.serveStatic(req, res, parsedUrl.pathname);
  }

  private proxyHttp(
    req: IncomingMessage,
    res: ServerResponse,
    baseUrl: string,
    pathname: string,
    isApiProxy: boolean,
    isolated: IsolatedCookieResult | null,
  ): void {
    const reqSeq = ++this.requestSeq;
    const reqServerEpoch = this.serverEpoch;
    const reqLoginEpoch = this.loginEpoch;
    const upstreamUrl = buildUpstreamUrl(baseUrl, req.url || "/");
    const isHttps = upstreamUrl.protocol === "https:";
    const requestFn = isHttps ? httpsRequest : httpRequest;

    const headers: IncomingHttpHeaders = { ...req.headers };
    headers.host = upstreamUrl.host;
    delete headers["x-forwarded-host"];
    if (isApiProxy) {
      if (isolated) {
        if (isolated.cookieHeader !== undefined) {
          headers.cookie = isolated.cookieHeader;
        } else {
          delete headers.cookie;
        }
        const incomingCsrf = headerSingleValue(headers["x-csrf-token"]);
        if (incomingCsrf && this.isForeignCsrfHeader(incomingCsrf, baseUrl, isolated)) {
          if (isolated.restoredCookies?.csrf) {
            headers["x-csrf-token"] = isolated.restoredCookies.csrf;
          } else {
            delete headers["x-csrf-token"];
          }
        }
      }
      if (headers.origin) {
        headers.origin = upstreamUrl.origin;
      }
      if (headers.referer) {
        headers.referer = `${upstreamUrl.origin}/`;
      }
    }

    let timedOut = false;
    const timeoutMs = isApiProxy && isFastProbePath(pathname) ? this.probeTimeoutMs : this.requestTimeoutMs;

    const upstreamReq = requestFn(
      upstreamUrl,
      {
        method: req.method ?? "GET",
        headers,
        ...(isHttps ? { rejectUnauthorized: this.rejectUnauthorized } : {}),
      },
      (upstreamRes) => {
        // Clear response-header timeout once upstream starts replying so long streams complete cleanly.
        upstreamReq.setTimeout(0);
        const statusCode = upstreamRes.statusCode ?? 502;
        const responseHeaders: Record<string, string | string[]> = {};

        for (const [key, value] of Object.entries(upstreamRes.headers)) {
          if (value === undefined) continue;
          if (key.toLowerCase() === "set-cookie") continue;
          responseHeaders[key] = value;
        }

        const rawSetCookie = upstreamRes.headers["set-cookie"];
        const setCookieList = Array.isArray(rawSetCookie)
          ? rawSetCookie
          : typeof rawSetCookie === "string"
            ? [rawSetCookie]
            : [];

        const outgoingSetCookies: string[] = [];
        if (isApiProxy) {
          const outcome = this.captureResponseAuth(
            baseUrl,
            pathname,
            statusCode,
            setCookieList,
            reqSeq,
            reqServerEpoch,
            reqLoginEpoch,
          );
          if (outcome.forwardSetCookies && setCookieList.length > 0) {
            outgoingSetCookies.push(...setCookieList.map(rewriteSetCookie));
          }
          if (outcome.forwardSetCookies && reqServerEpoch === this.serverEpoch && isolated) {
            if (isolated.restoredCookies && !outcome.invalidated) {
              const currentSaved = this.serverCookies.get(baseUrl);
              const toRestore: SavedServerCookies = {};
              if (
                isolated.restoredCookies.session &&
                !outcome.upstreamCookieNames.has("baton_session") &&
                currentSaved?.session === isolated.restoredCookies.session
              ) {
                toRestore.session = isolated.restoredCookies.session;
              }
              if (
                isolated.restoredCookies.csrf &&
                !outcome.upstreamCookieNames.has("baton_csrf") &&
                currentSaved?.csrf === isolated.restoredCookies.csrf
              ) {
                toRestore.csrf = isolated.restoredCookies.csrf;
              }
              if (
                isolated.restoredCookies.oauthState &&
                !outcome.upstreamCookieNames.has("baton_oauth_state") &&
                currentSaved?.oauthState === isolated.restoredCookies.oauthState
              ) {
                toRestore.oauthState = isolated.restoredCookies.oauthState;
              }
              outgoingSetCookies.push(...buildCookieRestoreHeaders(toRestore));
            } else if (isolated.purgeBrowserAuthCookies || (isolated.restoredCookies && outcome.invalidated)) {
              outgoingSetCookies.push(...buildCookiePurgeHeaders(outcome.upstreamCookieNames));
            }
          }
        } else if (setCookieList.length > 0) {
          outgoingSetCookies.push(...setCookieList.map(rewriteSetCookie));
        }

        if (outgoingSetCookies.length > 0) {
          responseHeaders["set-cookie"] = outgoingSetCookies;
        }

        res.writeHead(statusCode, responseHeaders);
        upstreamRes.pipe(res);
      },
    );

    upstreamReq.setTimeout(timeoutMs, () => {
      timedOut = true;
      upstreamReq.destroy(new Error(`Upstream request timed out after ${timeoutMs}ms`));
    });

    upstreamReq.on("error", (err) => {
      if (!res.headersSent) {
        const status = timedOut ? 504 : 502;
        const code = timedOut ? "gateway_timeout" : "bad_gateway";
        const body = JSON.stringify({
          error: {
            code,
            message: `Cannot reach Baton server (${baseUrl}): ${err.message}`,
          },
        });
        res.writeHead(status, {
          "content-type": "application/json; charset=utf-8",
          "content-length": Buffer.byteLength(body),
        });
        res.end(body);
      } else {
        res.destroy();
      }
    });

    req.on("error", () => {
      upstreamReq.destroy();
    });

    req.pipe(upstreamReq);
  }

  private serveStatic(req: IncomingMessage, res: ServerResponse, pathname: string): void {
    const method = req.method ?? "GET";
    if (method !== "GET" && method !== "HEAD") {
      res.writeHead(405, { "content-type": "text/plain; charset=utf-8" });
      res.end("Method Not Allowed");
      return;
    }

    let decodedPath: string;
    try {
      decodedPath = decodeURIComponent(pathname);
    } catch {
      res.writeHead(400, { "content-type": "text/plain; charset=utf-8" });
      res.end("Bad Request");
      return;
    }

    const normalizedRel = decodedPath.replace(/^\/+/u, "");
    const candidate = resolve(this.staticDir, normalizedRel);
    const insideStaticRoot =
      candidate === this.staticDir || candidate.startsWith(`${this.staticDir}${sep}`);

    if (!insideStaticRoot) {
      res.writeHead(403, { "content-type": "text/plain; charset=utf-8" });
      res.end("Forbidden");
      return;
    }

    if (existsSync(candidate)) {
      const stats = statSync(candidate);
      if (stats.isFile()) {
        this.streamFile(candidate, method, res);
        return;
      }
    }

    if (pathname.startsWith("/assets/")) {
      res.writeHead(404, { "content-type": "text/plain; charset=utf-8" });
      res.end("Not Found");
      return;
    }

    const indexHtml = join(this.staticDir, "index.html");
    if (!existsSync(indexHtml)) {
      res.writeHead(404, { "content-type": "text/plain; charset=utf-8" });
      res.end("Renderer bundle missing");
      return;
    }

    this.streamFile(indexHtml, method, res);
  }

  private streamFile(filePath: string, method: string, res: ServerResponse): void {
    const ext = extname(filePath).toLowerCase();
    const contentType = MIME_TYPES[ext] ?? "application/octet-stream";
    const stats = statSync(filePath);
    res.writeHead(200, {
      "content-type": contentType,
      "content-length": stats.size,
      "cache-control": ext === ".html" ? "no-cache" : "public, max-age=31536000, immutable",
    });
    if (method === "HEAD") {
      res.end();
      return;
    }
    const stream = createReadStream(filePath);
    stream.on("error", () => {
      if (!res.headersSent) {
        res.writeHead(500);
      }
      res.end();
    });
    stream.pipe(res);
  }

  private handleUpgrade(req: IncomingMessage, clientSocket: Duplex, head: Buffer): void {
    const parsedUrl = new URL(req.url || "/", "http://127.0.0.1");
    const isRealtime = parsedUrl.pathname === "/api/realtime" || parsedUrl.pathname.startsWith("/api/");

    let baseUrl: string | null = null;
    let isolated: IsolatedCookieResult | null = null;
    if (isRealtime) {
      baseUrl = this.targetServerUrl;
      isolated = this.isolateRequestCookies(req.headers.cookie, baseUrl);
      this.captureRequestAuth(req, parsedUrl, isolated, baseUrl);
    } else if (this.devRendererUrl) {
      baseUrl = this.devRendererUrl;
    }
    const reqServerEpoch = this.serverEpoch;
    const reqLoginEpoch = this.loginEpoch;

    if (!baseUrl) {
      clientSocket.on("error", () => {});
      clientSocket.end("HTTP/1.1 404 Not Found\r\nConnection: close\r\n\r\n");
      return;
    }

    const upstreamUrl = buildUpstreamUrl(baseUrl, req.url || "/");
    const isHttps = upstreamUrl.protocol === "https:";
    const requestFn = isHttps ? httpsRequest : httpRequest;

    const headers: IncomingHttpHeaders = { ...req.headers };
    headers.host = upstreamUrl.host;
    headers.origin = upstreamUrl.origin;
    delete headers["x-forwarded-host"];
    if (isRealtime && isolated) {
      if (isolated.cookieHeader !== undefined) {
        headers.cookie = isolated.cookieHeader;
      } else {
        delete headers.cookie;
      }
      const incomingCsrf = headerSingleValue(headers["x-csrf-token"]);
      if (incomingCsrf && this.isForeignCsrfHeader(incomingCsrf, baseUrl, isolated)) {
        if (isolated.restoredCookies?.csrf) {
          headers["x-csrf-token"] = isolated.restoredCookies.csrf;
        } else {
          delete headers["x-csrf-token"];
        }
      }
    }

    clientSocket.on("error", () => {
      upstreamReq.destroy();
    });

    const upstreamReq = requestFn(upstreamUrl, {
      method: "GET",
      headers,
      ...(isHttps ? { rejectUnauthorized: this.rejectUnauthorized } : {}),
    });

    upstreamReq.setTimeout(DEFAULT_UPGRADE_TIMEOUT_MS, () => {
      upstreamReq.destroy(new Error("WebSocket upgrade timed out"));
    });

    upstreamReq.on("upgrade", (upstreamRes, upstreamSocket, upstreamHead) => {
      upstreamReq.setTimeout(0);
      if (isRealtime && reqServerEpoch !== this.serverEpoch) {
        upstreamSocket.destroy();
        if (clientSocket.writable) {
          clientSocket.end("HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\n\r\n");
        } else {
          clientSocket.destroy();
        }
        return;
      }

      const staleAuthEpoch = isRealtime && reqLoginEpoch !== this.loginEpoch;
      this.sockets.add(upstreamSocket);
      upstreamSocket.on("close", () => {
        this.sockets.delete(upstreamSocket);
        clientSocket.destroy();
      });
      upstreamSocket.on("error", () => {
        clientSocket.destroy();
      });
      clientSocket.on("close", () => {
        upstreamSocket.destroy();
      });
      clientSocket.on("error", () => {
        upstreamSocket.destroy();
      });

      if ("setNoDelay" in upstreamSocket && typeof upstreamSocket.setNoDelay === "function") {
        upstreamSocket.setNoDelay(true);
      }
      if ("setNoDelay" in clientSocket && typeof clientSocket.setNoDelay === "function") {
        clientSocket.setNoDelay(true);
      }

      const statusMessage = upstreamRes.statusMessage || "Switching Protocols";
      const responseLines = [`HTTP/1.1 101 ${statusMessage}`];
      for (let i = 0; i < upstreamRes.rawHeaders.length; i += 2) {
        const headerName = upstreamRes.rawHeaders[i];
        const headerValue = upstreamRes.rawHeaders[i + 1];
        if (!headerName || headerValue === undefined) continue;
        if (headerName.toLowerCase() === "set-cookie") {
          if (!staleAuthEpoch) {
            responseLines.push(`${headerName}: ${rewriteSetCookie(headerValue)}`);
          }
        } else {
          responseLines.push(`${headerName}: ${headerValue}`);
        }
      }
      responseLines.push("", "");
      clientSocket.write(responseLines.join("\r\n"));

      if (head.length > 0) {
        upstreamSocket.write(head);
      }
      if (upstreamHead.length > 0) {
        clientSocket.write(upstreamHead);
      }

      upstreamSocket.pipe(clientSocket);
      clientSocket.pipe(upstreamSocket);
    });

    upstreamReq.on("response", (upstreamRes) => {
      const statusCode = upstreamRes.statusCode ?? 502;
      const statusMessage = upstreamRes.statusMessage ?? "Bad Gateway";
      if (
        isRealtime &&
        reqServerEpoch === this.serverEpoch &&
        reqLoginEpoch === this.loginEpoch &&
        baseUrl === this.targetServerUrl &&
        statusCode === 401
      ) {
        this.invalidateAuth(baseUrl);
      }
      upstreamRes.resume();
      if (clientSocket.writable) {
        clientSocket.end(`HTTP/1.1 ${statusCode} ${statusMessage}\r\nConnection: close\r\n\r\n`);
      } else {
        clientSocket.destroy();
      }
    });

    upstreamReq.on("error", () => {
      if (clientSocket.writable) {
        clientSocket.end("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n");
      } else {
        clientSocket.destroy();
      }
    });

    upstreamReq.end();
  }
}
