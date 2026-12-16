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

export interface BridgeServerOptions {
  targetServerUrl: string;
  staticDir: string;
  devRendererUrl?: string | null;
  rejectUnauthorized?: boolean;
  requestTimeoutMs?: number;
  probeTimeoutMs?: number;
  onAuthContext?: (context: BridgeAuthContext) => void;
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

function parseCookieHeader(header: string | undefined): Map<string, string> {
  const result = new Map<string, string>();
  if (!header) return result;
  for (const part of header.split(";")) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const eqIndex = trimmed.indexOf("=");
    if (eqIndex <= 0) continue;
    const key = trimmed.slice(0, eqIndex).trim();
    const value = trimmed.slice(eqIndex + 1).trim();
    result.set(key, value);
  }
  return result;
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
  private readonly onAuthContext?: (context: BridgeAuthContext) => void;
  private readonly onAuthInvalidated?: (serverUrl: string) => void;
  private server: Server | null = null;
  private readonly sockets = new Set<Socket>();
  private port = 0;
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

  private updateAuthContext(next: BridgeAuthContext): void {
    if (
      next.sessionCookie === this.authContext.sessionCookie &&
      next.csrfCookie === this.authContext.csrfCookie &&
      next.workspaceId === this.authContext.workspaceId
    ) {
      return;
    }
    this.authContext = { ...next };
    this.onAuthContext?.({ ...this.authContext });
  }

  private captureRequestAuth(req: IncomingMessage, parsedUrl: URL): void {
    const cookies = parseCookieHeader(req.headers.cookie);
    const reqSession = cookies.get("baton_session");
    const reqCsrf = cookies.get("baton_csrf");
    const headerWorkspaceId = headerSingleValue(req.headers["x-workspace-id"]);
    const queryWorkspaceId = parsedUrl.searchParams.get("workspace_id")?.trim() || null;

    this.updateAuthContext({
      sessionCookie: reqSession ? reqSession : this.authContext.sessionCookie,
      csrfCookie: reqCsrf ? reqCsrf : this.authContext.csrfCookie,
      workspaceId: headerWorkspaceId ?? queryWorkspaceId ?? this.authContext.workspaceId,
    });
  }

  private invalidateAuth(serverUrl: string): void {
    this.updateAuthContext({
      sessionCookie: null,
      csrfCookie: null,
      workspaceId: null,
    });
    this.onAuthInvalidated?.(serverUrl);
  }

  private captureResponseAuth(
    serverUrl: string,
    pathname: string,
    statusCode: number,
    setCookies: readonly string[],
  ): void {
    if (serverUrl !== this.targetServerUrl) return;

    if (pathname === "/api/auth/logout" || statusCode === 401) {
      this.invalidateAuth(serverUrl);
      return;
    }

    let nextSession = this.authContext.sessionCookie;
    let nextCsrf = this.authContext.csrfCookie;
    let sessionCleared = false;

    for (const raw of setCookies) {
      const parsed = parseSetCookiePair(raw);
      if (!parsed) continue;
      if (parsed.name === "baton_session") {
        if (parsed.cleared) {
          nextSession = null;
          sessionCleared = true;
        } else {
          nextSession = parsed.value;
        }
      } else if (parsed.name === "baton_csrf") {
        nextCsrf = parsed.cleared ? null : parsed.value;
      }
    }

    if (sessionCleared) {
      this.invalidateAuth(serverUrl);
      return;
    }

    this.updateAuthContext({
      sessionCookie: nextSession,
      csrfCookie: nextCsrf,
      workspaceId: this.authContext.workspaceId,
    });
  }

  private handleHttpRequest(req: IncomingMessage, res: ServerResponse): void {
    const parsedUrl = new URL(req.url || "/", "http://127.0.0.1");

    if (isApiOrHealthPath(parsedUrl.pathname)) {
      this.captureRequestAuth(req, parsedUrl);
      this.proxyHttp(req, res, this.targetServerUrl, parsedUrl.pathname, true);
      return;
    }

    if (this.devRendererUrl) {
      this.proxyHttp(req, res, this.devRendererUrl, parsedUrl.pathname, false);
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
  ): void {
    const upstreamUrl = buildUpstreamUrl(baseUrl, req.url || "/");
    const isHttps = upstreamUrl.protocol === "https:";
    const requestFn = isHttps ? httpsRequest : httpRequest;

    const headers: IncomingHttpHeaders = { ...req.headers };
    headers.host = upstreamUrl.host;
    delete headers["x-forwarded-host"];
    if (isApiProxy) {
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

        if (isApiProxy) {
          this.captureResponseAuth(baseUrl, pathname, statusCode, setCookieList);
        }

        if (setCookieList.length > 0) {
          responseHeaders["set-cookie"] = setCookieList.map(rewriteSetCookie);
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
    if (isRealtime) {
      this.captureRequestAuth(req, parsedUrl);
      baseUrl = this.targetServerUrl;
    } else if (this.devRendererUrl) {
      baseUrl = this.devRendererUrl;
    }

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
          responseLines.push(`${headerName}: ${rewriteSetCookie(headerValue)}`);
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
      if (isRealtime && baseUrl === this.targetServerUrl && statusCode === 401) {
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
