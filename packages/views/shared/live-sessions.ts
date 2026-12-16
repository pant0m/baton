import {
  HocuspocusProvider,
  HocuspocusProviderWebsocket,
} from "@hocuspocus/provider";
import { Doc } from "yjs";
import {
  liveKey,
  onLivePurge,
  type LiveGrant,
  type LiveScope,
} from "./live-tickets";

export type LiveVisitor = {
  type: "agent" | "member";
  id: string;
  name: string;
  avatar?: string;
};
export type EnabledGrant = Extract<LiveGrant, { enabled: true }>;
export type GrantScope = {
  visibility: "workspace" | "private";
  owner_user_id?: string;
  project_id?: string;
};
export type LiveHandlers = {
  onAuthenticated?: () => void;
  onSynced?: (state: boolean) => void;
  onUnsyncedChanges?: (count: number) => void;
  onClose?: (event: { code: number; reason: string }) => void;
  onAuthenticationFailed?: (reason: string) => void;
  onAwarenessChange?: (visitors: LiveVisitor[]) => void;
  /** An in-place online token refresh adopted a new formation scope on the same epoch. */
  onScopeRenewed?: (scope: GrantScope) => void;
  /** The ticket could not be renewed for this epoch. */
  onRefused?: (reason: "archived" | "stale_epoch") => void;
};

/** How long a session stays connected after its view is left. */
export const WARM_MS = 60_000;
/** How many left sessions stay connected at once. */
export const WARM_MAX = 3;
/**
 * How often a left session checks it is still in sync. It publishes no
 * presence, and a socket that receives nothing for 30 seconds reconnects.
 */
export const WARM_PING_MS = 15_000;
/** How long a socket with no sessions stays open. It is silent, so this stays under those 30 seconds. */
export const SOCKET_IDLE_MS = 20_000;

/** Reasons after which a session cannot continue in its epoch. */
export const TERMINAL_REASONS = [
  "archived",
  "rejected",
  "ticket_expired",
  "stale_epoch",
  "visitor_limit",
  "workspace_limit",
  "document_limit",
];

export function isVisitor(value: unknown): value is LiveVisitor {
  return (
    typeof value === "object" &&
    value !== null &&
    "type" in value &&
    (value.type === "member" || value.type === "agent") &&
    "id" in value &&
    typeof value.id === "string" &&
    "name" in value &&
    typeof value.name === "string" &&
    (!("avatar" in value) || typeof value.avatar === "string")
  );
}

function liveVisitors(states: Iterable<Record<string, unknown>>): LiveVisitor[] {
  const visitors = new Map<string, LiveVisitor>();
  for (const state of states)
    if (isVisitor(state.user)) visitors.set(state.user.id, state.user);
  return [...visitors.values()];
}

function decodeTicketClaims(ticket: string): Record<string, unknown> | undefined {
  try {
    const payload = ticket
      .split(".")[0]!
      .replace(/-/g, "+")
      .replace(/_/g, "/");
    const claims: unknown = JSON.parse(
      new TextDecoder().decode(
        Uint8Array.from(atob(payload), (c) => c.charCodeAt(0)),
      ),
    );
    return typeof claims === "object" && claims !== null
      ? (claims as Record<string, unknown>)
      : undefined;
  } catch {
    return;
  }
}

function ticketIdentity(ticket: string): LiveVisitor | undefined {
  const claims = decodeTicketClaims(ticket);
  if (!isVisitor(claims)) return;
  return {
    type: claims.type,
    id: claims.id,
    name: claims.name,
    avatar: claims.avatar,
  };
}

export function extractGrantScope(grant: EnabledGrant): GrantScope | undefined {
  return grantScope(grant);
}

function grantScope(grant: EnabledGrant): GrantScope | undefined {
  if (grant.scope) return grant.scope;
  const raw = decodeTicketClaims(grant.ticket)?.scope;
  if (!raw || typeof raw !== "object") return undefined;
  const candidate = raw as Record<string, unknown>;
  if (candidate.visibility !== "workspace" && candidate.visibility !== "private") {
    return undefined;
  }
  return {
    visibility: candidate.visibility,
    ...(typeof candidate.owner_user_id === "string"
      ? { owner_user_id: candidate.owner_user_id }
      : {}),
    ...(typeof candidate.project_id === "string"
      ? { project_id: candidate.project_id }
      : {}),
  };
}

function sameGrantScope(a: GrantScope, b: GrantScope): boolean {
  return (
    a.visibility === b.visibility &&
    (a.owner_user_id ?? "") === (b.owner_user_id ?? "") &&
    (a.project_id ?? "") === (b.project_id ?? "")
  );
}

// Replaying incoming frames after ProseMirror consumes the final composition
// mutation also keeps Yjs relative positions meaningful across that edit.
class SessionProvider extends HocuspocusProvider {
  composing = () => false;
  queued: MessageEvent[] = [];
  override onMessage(event: MessageEvent) {
    if (this.composing()) this.queued.push(event);
    else {
      this.drain();
      super.onMessage(event);
    }
  }
  drain() {
    if (!this.composing())
      for (const event of this.queued.splice(0)) super.onMessage(event);
  }
}

type SharedSocket = {
  socket: HocuspocusProviderWebsocket;
  users: number;
  idle?: ReturnType<typeof setTimeout>;
};
const sockets = new Map<string, SharedSocket>();

function acquireSocket(url: string) {
  let shared = sockets.get(url);
  if (!shared) {
    shared = { socket: new HocuspocusProviderWebsocket({ url }), users: 0 };
    sockets.set(url, shared);
  }
  clearTimeout(shared.idle);
  shared.idle = undefined;
  shared.users++;
  return shared.socket;
}

function releaseSocket(url: string) {
  const shared = sockets.get(url);
  if (!shared) return;
  shared.users = Math.max(0, shared.users - 1);
  if (shared.users > 0) return;
  clearTimeout(shared.idle);
  shared.idle = setTimeout(() => {
    if (sockets.get(url) !== shared || shared.users > 0) return;
    sockets.delete(url);
    shared.socket.destroy();
  }, SOCKET_IDLE_MS);
}

export class LiveSession {
  readonly document = new Doc();
  readonly provider: SessionProvider;
  private handlers: LiveHandlers = {};
  bound = false;
  ended = false;
  identity?: LiveVisitor;
  lastUsed = 0;
  idle?: ReturnType<typeof setTimeout>;
  ping?: ReturnType<typeof setInterval>;
  private first = true;

  constructor(
    readonly scope: LiveScope,
    readonly url: string,
    public grant: EnabledGrant,
    public renew: () => Promise<LiveGrant>,
    readonly shared: boolean,
  ) {
    let currentScope = grantScope(grant);
    let renewSeq = 0;
    let appliedSeq = 0;
    const options = {
      name:
        (scope.kind === "doc" ? "" : scope.kind + "/") +
        scope.id +
        "/" +
        grant.epoch,
      document: this.document,
      token: async () => {
        const wasFirst = this.first;
        this.first = false;
        const seq = wasFirst ? 0 : ++renewSeq;
        const ticket = wasFirst ? this.grant : await this.renew();
        if (!wasFirst && seq < appliedSeq) {
          // Ignore an out-of-order stale renewal response after a newer one has already settled.
          return this.grant.ticket;
        }
        const renewedScope = ticket.enabled ? grantScope(ticket) : undefined;
        const scopeChanged =
          Boolean(currentScope && renewedScope) &&
          !sameGrantScope(currentScope!, renewedScope!);
        const canAdoptScopeInPlace =
          !wasFirst &&
          this.provider.isAuthenticated &&
          this.provider.synced &&
          this.provider.unsyncedChanges === 0;
        if (
          !ticket.enabled ||
          ticket.epoch !== this.grant.epoch ||
          (scopeChanged && !canAdoptScopeInPlace)
        ) {
          const reason = ticket.enabled ? "stale_epoch" : "archived";
          queueMicrotask(() => this.refuse(reason));
          throw new Error(reason);
        }
        appliedSeq = seq;
        if (renewedScope) currentScope = renewedScope;
        this.grant = ticket;
        // Awareness does not replace our own state with a same-clock echo.
        // Publish the local identity from the server-issued grant as well.
        this.identity = ticketIdentity(ticket.ticket) ?? this.identity;
        if (scopeChanged && renewedScope) {
          this.handlers.onScopeRenewed?.(renewedScope);
        }
        return ticket.ticket;
      },
      onAuthenticated: () => {
        if (this.bound) this.announce();
        this.handlers.onAuthenticated?.();
      },
      onUnsyncedChanges: ({ number }: { number: number }) =>
        this.handlers.onUnsyncedChanges?.(number),
      onSynced: ({ state }: { state: boolean }) =>
        this.handlers.onSynced?.(state),
      onClose: ({ event }: { event: { code: number; reason: string } }) => {
        if (this.ended) return;
        if (this.handlers.onClose) this.handlers.onClose(event);
        else if (event.code === 1009 || TERMINAL_REASONS.includes(event.reason))
          this.destroy();
      },
      onAuthenticationFailed: ({ reason }: { reason: string }) => {
        if (this.handlers.onAuthenticationFailed)
          this.handlers.onAuthenticationFailed(reason);
        else this.destroy();
      },
      onAwarenessChange: ({ states }: { states: Record<string, unknown>[] }) =>
        this.handlers.onAwarenessChange?.(liveVisitors(states)),
    };
    this.provider = shared
      ? new SessionProvider({
          ...options,
          websocketProvider: acquireSocket(url),
        })
      : new SessionProvider({ ...options, url });
    if (shared) this.provider.attach();
  }

  get key() {
    return this.url + "\n" + liveKey(this.scope);
  }

  setHandlers(handlers: LiveHandlers) {
    this.handlers = handlers;
    // A stationary peer may already be present before the view attaches.
    handlers.onAwarenessChange?.(liveVisitors(this.provider.awareness?.getStates().values() ?? []));
  }

  /** Publishes our identity to the other people in the session. */
  announce() {
    const awareness = this.provider.awareness;
    if (!this.identity || this.ended || !awareness) return;
    // Leaving cleared the local state, and a field cannot be set on a cleared one.
    awareness.setLocalState({
      ...awareness.getLocalState(),
      user: this.identity,
    });
  }

  private refuse(reason: "archived" | "stale_epoch") {
    if (this.ended) return;
    if (this.handlers.onRefused) this.handlers.onRefused(reason);
    else this.destroy();
  }

  destroy() {
    if (this.ended) return;
    this.ended = true;
    clearTimeout(this.idle);
    clearInterval(this.ping);
    if (registry.get(this.key) === this) registry.delete(this.key);
    this.handlers = {};
    this.provider.destroy();
    this.document.destroy();
    if (this.shared) {
      dropQueuedFrames(sockets.get(this.url)?.socket, this.provider.effectiveName);
      releaseSocket(this.url);
    }
  }
}

/** The room name every Hocuspocus frame starts with (a lib0 varString). */
export function frameRoom(frame: Uint8Array): string | undefined {
  let length = 0,
    shift = 0,
    i = 0;
  for (; i < frame.length && i < 5; i++) {
    length += (frame[i]! & 0x7f) * 2 ** shift;
    shift += 7;
    if (frame[i]! < 0x80) break;
  }
  if (i >= frame.length || i + 1 + length > frame.length) return;
  return new TextDecoder().decode(frame.subarray(i + 1, i + 1 + length));
}

// A shared socket keeps frames sent while it is down and sends them after
// reconnecting. An ended session's edits must not reach a later session of
// the same room.
function dropQueuedFrames(
  socket: HocuspocusProviderWebsocket | undefined,
  room: string,
) {
  const queued = socket as unknown as { messageQueue?: unknown[] } | undefined;
  if (!Array.isArray(queued?.messageQueue)) return;
  queued.messageQueue = queued.messageQueue.filter(
    (frame) => !(frame instanceof Uint8Array) || frameRoom(frame) !== room,
  );
}

const registry = new Map<string, LiveSession>();

/**
 * Joins the session of a doc or issue description, reusing a connected
 * session left within the last minute when it is still in the same epoch.
 */
export function openLiveSession(options: {
  url: string;
  scope: LiveScope;
  grant: EnabledGrant;
  renew: () => Promise<LiveGrant>;
}): LiveSession {
  const key = options.url + "\n" + liveKey(options.scope);
  const warm = registry.get(key);
  if (warm && !warm.ended && !warm.bound) {
    const warmScope = grantScope(warm.grant);
    const nextScope = grantScope(options.grant);
    const sameWarmScope =
      !warmScope || !nextScope || sameGrantScope(warmScope, nextScope);
    if (warm.grant.epoch === options.grant.epoch && sameWarmScope) {
      clearTimeout(warm.idle);
      warm.idle = undefined;
      clearInterval(warm.ping);
      warm.ping = undefined;
      warm.renew = options.renew;
      warm.bound = true;
      if (warm.provider.isAuthenticated) warm.announce();
      return warm;
    }
    warm.destroy();
  }
  // A second view of a session already in use gets a connection of its own.
  const shared = !warm || warm.ended || !warm.bound;
  const session = new LiveSession(
    options.scope,
    options.url,
    options.grant,
    options.renew,
    shared,
  );
  session.bound = true;
  if (shared) registry.set(key, session);
  return session;
}

/** Leaves a session; a healthy one stays connected for a while. */
export function releaseLiveSession(session: LiveSession, keepWarm: boolean) {
  session.setHandlers({});
  session.bound = false;
  session.provider.composing = () => false;
  if (
    !keepWarm ||
    session.ended ||
    !session.shared ||
    !session.provider.synced ||
    session.provider.unsyncedChanges > 0
  ) {
    session.destroy();
    return;
  }
  session.provider.awareness?.setLocalState(null);
  session.lastUsed = Date.now();
  session.idle = setTimeout(() => session.destroy(), WARM_MS);
  session.ping = setInterval(() => session.provider.forceSync(), WARM_PING_MS);
  const warm = [...registry.values()]
    .filter((s) => !s.bound && !s.ended)
    .sort((a, b) => b.lastUsed - a.lastUsed);
  for (const stale of warm.slice(WARM_MAX)) stale.destroy();
}

export function purgeLiveSessions(match: (scope: LiveScope) => boolean) {
  let purged = false;
  for (const session of [...registry.values()])
    if (!session.bound && match(session.scope)) {
      session.destroy();
      purged = true;
    }
  return purged;
}

/** Reasons that count every connected session, left ones included. */
export const LIMIT_REASONS = ["visitor_limit", "workspace_limit"];

/**
 * Frees the slots of left sessions after the service refused a join for a
 * limit. Returns whether a retry may now succeed.
 */
export function yieldWarmSessions(reason: string) {
  return LIMIT_REASONS.includes(reason) && purgeLiveSessions(() => true);
}

onLivePurge(purgeLiveSessions);

/** Opens the endpoint's shared socket ahead of a join. */
export function warmLiveSocket(url: string) {
  acquireSocket(url);
  releaseSocket(url);
}

/** For tests. */
export function liveSessionCount() {
  return { sessions: registry.size, sockets: sockets.size };
}
