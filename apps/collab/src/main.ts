import { createServer } from "node:http";
import { timingSafeEqual } from "node:crypto";
import {
  Hocuspocus,
  type Connection,
  type Document,
} from "@hocuspocus/server";
import { WebSocketServer } from "ws";
import {
  Live,
  internal,
  restorePending,
  retryOffline,
  recoverDraft,
  retryPending,
  type Snapshot,
} from "./live";
import { cursorState, showAgent } from "./presence";
import {
  reject,
  resourceKey,
  roomName,
  verify,
  type Kind,
  type Ticket,
} from "./ticket";

const secret = process.env.BATON_COLLAB_SECRET;
if (!process.env.BATON_COLLAB_INTERNAL_URL) process.exit(0);
if (!secret || Buffer.byteLength(secret) < 32) {
  console.error(
    "Live editing disabled: set BATON_COLLAB_SECRET to at least 32 bytes (openssl rand -hex 32)",
  );
  process.exit(0);
}
const visitorMax = Number(process.env.BATON_COLLAB_MAX_CONNECTIONS || 8);
const workspaceMax = Number(process.env.BATON_COLLAB_MAX_DOCS || 128);
if (![visitorMax, workspaceMax].every((n) => Number.isSafeInteger(n) && n > 0))
  throw new Error("invalid collaboration limits");

// One browser connection carries several rooms. Each room has its own slot
// and ticket; the link is shared by all rooms of one connection.
type Link = { proxyId?: string; closed?: boolean; slots: Set<Slot> };
type Session = { link: Link; socket: Slot; snapshot?: Snapshot };
type Slot = {
  proxyId?: string;
  ticket?: Ticket;
  closed?: boolean;
  connection?: Connection<Session>;
  renew?: NodeJS.Timeout;
  expiry?: NodeJS.Timeout;
  clientId?: number;
};
const slots = new Set<Slot>();
const lives = new Map<string, Live>();
const documentLives = new WeakMap<Document, Live>();
const unloading = new Map<string, Live>();
function clear(slot: Slot) {
  clearTimeout(slot.renew);
  clearTimeout(slot.expiry);
  slots.delete(slot);
  delete slot.clientId;
}
function schedule(slot: Slot, t: Ticket) {
  clearTimeout(slot.renew);
  clearTimeout(slot.expiry);
  slot.ticket = t;
  const remaining = t.exp * 1000 - Date.now();
  slot.renew = setTimeout(
    () => slot.connection?.requestToken(),
    Math.max(10, remaining - 60000),
  );
  slot.expiry = setTimeout(
    () => slot.connection?.close({ code: 4401, reason: "ticket_expired" }),
    Math.max(1, remaining),
  );
}
const engine = new Hocuspocus<Session>({
  debounce: 5000,
  maxDebounce: 30000,
  async onAuthenticate({ documentName, token, context }) {
    const ticket = verify(token, documentName, secret);
    const link = context.link;
    if (!link.proxyId || link.closed) reject("rejected");
    const slot: Slot = { proxyId: link.proxyId };
    context.socket = slot;
    link.slots.add(slot);
    const active = [...slots].map((s) => s.ticket!);
    if (active.filter((t) => t.id === ticket.id).length >= visitorMax)
      reject("visitor_limit", 4429);
    const names = new Set(
      active
        .filter((t) => t.workspace === ticket.workspace)
        .map((t) => resourceKey(t)),
    );
    for (const live of lives.values())
      if (live.workspace === ticket.workspace) names.add(live.key);
    if (!names.has(resourceKey(ticket)) && names.size >= workspaceMax)
      reject("workspace_limit", 4429);
    slot.ticket = ticket;
    slots.add(slot);
    try {
      await engine.unloadingDocuments.get(documentName);
      let snapshot: Snapshot = await (
        await internal(ticket, "load", undefined, slot.proxyId)
      ).json();
      if (snapshot.epoch !== ticket.epoch) reject("stale_epoch", 4409);
      if (Buffer.byteLength(snapshot.content) > 2 << 20)
        reject("document_limit", 4429);
      for (const [key, active] of lives) {
        if (
          key !== documentName &&
          active.key === resourceKey(ticket) &&
          active.workspace === ticket.workspace
        ) {
          await retireEpoch(key, active);
        }
      }
      if (await retryPending(ticket.workspace, resourceKey(ticket))) {
        snapshot = await (
          await internal(ticket, "load", undefined, slot.proxyId)
        ).json();
        if (snapshot.epoch !== ticket.epoch) reject("stale_epoch", 4409);
      }
      const live = lives.get(documentName);
      if (live) {
        live.reopen();
        await live.checkRemote();
      }
      return { snapshot };
    } catch (error) {
      clear(slot);
      link.slots.delete(slot);
      delete slot.ticket;
      const doc = engine.documents.get(documentName);
      if (doc && engine.shouldUnloadDocument(doc))
        void engine.unloadDocument(doc);
      throw error;
    }
  },
  async onLoadDocument({ documentName, document, context }) {
    try {
      const live = new Live(
        document,
        context.socket.ticket!,
        context.snapshot!,
        (reason, code) => {
          for (const connection of document.getConnections())
            connection.close({ reason, code });
        },
      );
      await live.flush();
      documentLives.set(document, live);
      lives.set(documentName, live);
    } catch (error) {
      clear(context.socket);
      delete context.socket.ticket;
      throw error;
    }
  },
  async connected({ connection, context }) {
    delete context.snapshot;
    context.socket.connection = connection;
    schedule(context.socket, context.socket.ticket!);
  },
  async onTokenSync({ context, documentName, token }) {
    const slot = context.socket;
    const current = slot.ticket;
    if (!current) reject("rejected");
    const t = verify(token, documentName, secret);
    if (t.id !== current.id || t.workspace !== current.workspace)
      reject("rejected");
    const snapshot: { epoch: string } = await (
      await internal(t, "check", undefined, slot.proxyId)
    ).json();
    if (snapshot.epoch !== t.epoch) reject("stale_epoch", 4409);
    if (t.exp > current.exp) schedule(slot, t);
  },
  async beforeHandleMessage({ context }) {
    if (context.socket.closed || !context.socket.ticket) reject("rejected");
    if (context.socket.ticket.exp * 1000 <= Date.now())
      reject("ticket_expired", 4401);
  },
  async beforeSync({ type, payload, connection, document }) {
    if ((type === 1 || type === 2) && !connection.readOnly) {
      const live = documentLives.get(document);
      if (!live) reject("stale_epoch", 4409);
      // An empty Yjs v1 update contains zero structs and an empty delete set.
      // Fresh clients send this as sync step 2 regardless of document size.
      if (payload.length === 2 && payload[0] === 0 && payload[1] === 0) return;
      live.acceptUpdate(payload, connection);
    }
  },
  async beforeHandleAwareness({ states, removedClients, context, document }) {
    if (!context) return;
    const slot = context.socket;
    const t = slot.ticket!;
    for (const [id, value] of states) {
      if (
        slot.clientId === undefined &&
        id !== document.clientID &&
        !document.awareness.getStates().has(id)
      )
        slot.clientId = id;
      if (id !== slot.clientId) {
        states.delete(id);
        continue;
      }
      const state = {
        cursor: cursorState(value.cursor),
        user: { id: t.id, type: t.type, name: t.name, avatar: t.avatar },
      };
      if (Buffer.byteLength(JSON.stringify(state)) <= 2048)
        states.set(id, state);
      else states.delete(id);
    }
    for (const id of removedClients)
      if (id !== slot.clientId) removedClients.delete(id);
  },
  async onStoreDocument({ document }) {
    await documentLives.get(document)?.flush();
  },
  async beforeUnloadDocument({ documentName, document }) {
    const live = documentLives.get(document);
    await live?.flush();
    for (const s of slots) {
      if (
        !s.closed &&
        !s.connection &&
        s.ticket &&
        roomName(s.ticket) === documentName
      )
        throw new Error("active_slot");
    }
    if (live) unloading.set(documentName, live);
  },
  async afterUnloadDocument({ documentName }) {
    const live = unloading.get(documentName);
    unloading.delete(documentName);
    await live?.retire();
    if (live && lives.get(documentName) === live) {
      lives.delete(documentName);
    }
  },
  async onDisconnect({ context }) {
    if (!context.socket) return;
    clear(context.socket);
    context.link.slots.delete(context.socket);
    delete context.socket.ticket;
  },
});

async function retireEpoch(name: string, live: Live) {
  const retiring = live.retire();
  const doc = engine.documents.get(name);
  for (const connection of doc?.getConnections() ?? [])
    connection.close({ code: 4409, reason: "stale_epoch" });
  await retiring;
  if (lives.get(name) === live) lives.delete(name);
  if (doc && engine.shouldUnloadDocument(doc)) await engine.unloadDocument(doc);
}

// A direct API commit can succeed while the reverse control path is down.
let polling = false;
const poll = setInterval(async () => {
  if (polling) return;
  polling = true;
  try {
    await retryOffline();
    for (const [name, live] of lives) {
      try {
        await live.checkRemote();
        const doc = engine.documents.get(name);
        if (doc && engine.shouldUnloadDocument(doc))
          await engine.unloadDocument(doc);
      } catch (error) {
        if (error instanceof Error && error.message === "stale_epoch") {
          await retireEpoch(name, live);
        }
      }
    }
  } finally {
    polling = false;
  }
}, 30000);
poll.unref();

async function commitWrite(operation: string) {
  const reply = await fetch(
    new URL(
      "/internal/commits/" + operation,
      process.env.BATON_COLLAB_INTERNAL_URL,
    ),
    {
      method: "POST",
      redirect: "error",
      headers: { "X-Collab-Secret": secret! },
      signal: AbortSignal.timeout(4500),
    },
  );
  if (reply.status === 409) return false;
  if (reply.status !== 204) throw new Error("document commit unavailable");
  return true;
}
const server = createServer(async (req, res) => {
  res.setHeader("X-Baton-Collab", "1");
  const received = Buffer.from(String(req.headers["x-collab-secret"] || ""));
  const expected = Buffer.from(secret);
  if (
    req.method !== "POST" ||
    received.length !== expected.length ||
    !timingSafeEqual(received, expected)
  ) {
    res.writeHead(403).end();
    return;
  }
  try {
    const url = new URL(req.url!, "http://localhost");
    const workspace = url.searchParams.get("workspace"),
      id = url.searchParams.get("id");
    const kind: Kind =
      url.searchParams.get("kind") === "issue" ? "issue" : "doc";
    if (url.pathname === "/internal/draft") {
      const epoch = url.searchParams.get("epoch");
      if (
        ![workspace, id, ...(epoch ? [epoch] : [])].every(
          (v) => v && /^[a-f0-9-]{36}$/.test(v),
        )
      ) {
        res.writeHead(400).end();
        return;
      }
      const draft = recoverDraft(
        workspace!,
        resourceKey({ kind, doc: id! }),
        epoch,
      );
      res
        .writeHead(draft === null ? 404 : 200, {
          "Content-Type": "text/plain; charset=utf-8",
        })
        .end(draft);
      return;
    }
    if (
      url.pathname === "/internal/flush" ||
      /^\/internal\/apply\/[0-9a-f-]{36}$/.test(url.pathname)
    ) {
      const operation = url.pathname.startsWith("/internal/apply/")
        ? url.pathname.slice("/internal/apply/".length)
        : null;
      const name = roomName({
        kind,
        doc: id ?? "",
        epoch: url.searchParams.get("epoch") ?? "",
      });
      const live = lives.get(name);
      if (live && live.workspace === workspace) {
        const agent = url.searchParams.get("agent");
        const doc = engine.documents.get(name);
        if (agent && doc) {
          showAgent(doc.awareness, {
            id: agent,
            type: "agent",
            name: url.searchParams.get("name") ?? "",
            avatar: url.searchParams.get("avatar") ?? "",
          });
        }
        if (operation) await live.apply(() => commitWrite(operation));
        else await live.flush(true);
      } else if (workspace && id) {
        await retryPending(workspace, resourceKey({ kind, doc: id }));
        if (operation) await commitWrite(operation);
      }
    } else {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(204).end();
  } catch {
    res.writeHead(503).end();
  }
});
const sockets = new WebSocketServer({
  noServer: true,
  maxPayload: 8 << 20,
  perMessageDeflate: false,
});
server.on("upgrade", (req, socket, head) => {
  if (req.url !== "/api/collab") {
    socket.destroy();
    return;
  }
  sockets.handleUpgrade(req, socket, head, (ws) => {
    const link: Link = {
      proxyId: req.headers["x-baton-socket"] as string,
      slots: new Set(),
    };
    const conn = engine.handleConnection(
      ws,
      new Request("http://localhost/api/collab"),
      { link } as Session,
    );
    ws.on("message", (data) =>
      conn.handleMessage(
        Buffer.isBuffer(data) ? data : Buffer.from(data as ArrayBuffer),
      ),
    );
    ws.on("close", () => {
      link.closed = true;
      for (const slot of link.slots) {
        slot.closed = true;
        clear(slot);
      }
      conn.handleClose();
    });
    ws.on("error", () => {
      // ws has already started the protocol close on frame errors. An
      // immediate terminate can discard its 1009 frame in the Go proxy.
      if (ws.readyState === ws.OPEN) ws.terminate();
    });
  });
});
void restorePending().then(() =>
  server.listen(
    Number(process.env.BATON_COLLAB_PORT || 8081),
    process.env.BATON_COLLAB_HOST || "127.0.0.1",
  ),
);
async function stop() {
  clearInterval(poll);
  server.close();
  const draining = [...engine.documents.values()].flatMap((doc) =>
    doc
      .getConnections()
      .map((connection) => connection.waitForPendingMessages()),
  );
  for (const ws of sockets.clients) ws.close(1001, "shutdown");
  try {
    await Promise.all(draining);
    await Promise.all([...lives.values()].map((live) => live.flush()));
    process.exit(0);
  } catch {
    process.exit(1);
  }
}
process.once("SIGTERM", stop);
process.once("SIGINT", stop);
