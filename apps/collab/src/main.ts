import { createServer } from "node:http";
import { timingSafeEqual } from "node:crypto";
import {
  Hocuspocus,
  IncomingMessage,
  MessageType,
  type Connection,
} from "@hocuspocus/server";
import { WebSocketServer } from "ws";
import {
  Live,
  internal,
  restorePending,
  retryPending,
  type Snapshot,
} from "./live";
import { showAgent } from "./presence";
import { reject, verify, type Ticket } from "./ticket";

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

type Session = { ticket: Ticket; socket: Slot; snapshot?: Snapshot };
type Slot = {
  ticket?: Ticket;
  closed?: boolean;
  connection?: Connection<Session>;
  renew?: NodeJS.Timeout;
  expiry?: NodeJS.Timeout;
  clientId?: number;
  blocked?: boolean;
  generation?: number;
};
const slots = new Set<Slot>();
const lives = new Map<string, Live>();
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
// The private HTTP response remains open across the Go permission transaction.
// Overlapping mutations hold independent leases. Closing the response releases
// the lease even if Go exits without sending a final notification.
const barriers = new Map<string, Set<Promise<void>>>();
async function withAccess(slot: Slot, grant: Ticket, use: () => void) {
  const workspace = grant.workspace;
  for (;;) {
    const before = barriers.get(workspace);
    if (before?.size) {
      await Promise.all(before);
      continue;
    }
    const generation = slot.generation;
    await checkAccess(slot);
    if (generation !== slot.generation || barriers.has(workspace)) continue;
    const current = slot.ticket;
    if (
      !current ||
      slot.closed ||
      slot.blocked ||
      current.doc !== grant.doc ||
      current.epoch !== grant.epoch ||
      current.workspace !== grant.workspace ||
      current.id !== grant.id
    )
      reject("rejected");
    if (current.exp * 1000 <= Date.now()) reject("ticket_expired", 4401);
    use();
    return;
  }
}
async function checkAccess(slot: Slot) {
  const ticket = slot.ticket;
  if (!ticket || slot.closed || slot.blocked) reject("rejected");
  if (ticket.exp * 1000 <= Date.now()) reject("ticket_expired", 4401);
  const head: { epoch: string } = await (
    await internal(ticket, "check")
  ).json();
  if (head.epoch !== ticket.epoch) reject("stale_epoch", 4409);
  if (slot.closed || slot.blocked || !slot.ticket) reject("rejected");
}
function closeDenied(slot: Slot, error: unknown) {
  slot.blocked = true;
  const reason =
    error instanceof Error &&
    ["stale_epoch", "ticket_expired"].includes(error.message)
      ? error.message
      : "rejected";
  slot.connection?.close({ code: 4403, reason });
}
async function recheckSlots(workspace?: string | null, doc?: string | null) {
  await Promise.all(
    [...slots]
      .filter(
        (slot) =>
          (!workspace || slot.ticket?.workspace === workspace) &&
          (!doc || slot.ticket?.doc === doc),
      )
      .map(async (slot) => {
        try {
          await checkAccess(slot);
          const viewer = slot.ticket!;
          lives.get(viewer.doc + "/" + viewer.epoch)?.useViewer(viewer.id);
        } catch (error) {
          closeDenied(slot, error);
        }
      }),
  );
}
const engine = new Hocuspocus<Session>({
  debounce: 5000,
  maxDebounce: 30000,
  async onAuthenticate({ documentName, token, context }) {
    const ticket = verify(token, documentName, secret);
    const slot = context.socket;
    if (slot.ticket || slot.closed) reject("rejected");
    const active = [...slots].map((s) => s.ticket!);
    if (active.filter((t) => t.id === ticket.id).length >= visitorMax)
      reject("visitor_limit", 4429);
    const names = new Set(
      active.filter((t) => t.workspace === ticket.workspace).map((t) => t.doc),
    );
    for (const live of lives.values())
      if (live.workspace === ticket.workspace) names.add(live.id);
    if (!names.has(ticket.doc) && names.size >= workspaceMax)
      reject("workspace_limit", 4429);
    slot.ticket = ticket;
    slots.add(slot);
    try {
      let snapshot: Snapshot = await (await internal(ticket, "load")).json();
      if (snapshot.epoch !== ticket.epoch) reject("stale_epoch", 4409);
      if (Buffer.byteLength(snapshot.content) > 2 << 20)
        reject("document_limit", 4429);
      for (const [key, active] of lives) {
        if (
          key !== documentName &&
          active.id === ticket.doc &&
          active.workspace === ticket.workspace
        ) {
          await retireEpoch(key, active);
        }
      }
      if (await retryPending(ticket.workspace, ticket.doc, ticket.id)) {
        snapshot = await (await internal(ticket, "load")).json();
        if (snapshot.epoch !== ticket.epoch) reject("stale_epoch", 4409);
      }
      const live = lives.get(documentName);
      if (live) {
        live.useViewer(ticket.id);
        await live.checkRemote();
      }
      return { ticket, snapshot };
    } catch (error) {
      clear(slot);
      delete slot.ticket;
      throw error;
    }
  },
  async onLoadDocument({ documentName, document, context }) {
    try {
      const live = new Live(
        document,
        context.ticket,
        context.snapshot!,
        (reason, code) => {
          for (const connection of document.getConnections())
            connection.close({ reason, code });
        },
      );
      await live.flush();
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
    if (context.socket.blocked) {
      closeDenied(context.socket, new Error("rejected"));
      return;
    }
    schedule(context.socket, context.ticket);
  },
  async onTokenSync({ context, documentName, token }) {
    const t = verify(token, documentName, secret);
    if (t.id !== context.ticket.id || t.workspace !== context.ticket.workspace)
      reject("rejected");
    const snapshot: { epoch: string } = await (
      await internal(t, "check")
    ).json();
    if (snapshot.epoch !== t.epoch) reject("stale_epoch", 4409);
    if (t.exp > context.socket.ticket!.exp) schedule(context.socket, t);
    context.ticket = t;
    return { ticket: t };
  },
  async beforeHandleMessage({ context }) {
    if (context.socket.blocked || !context.socket.ticket) reject("rejected");
    if (context.socket.ticket.exp * 1000 <= Date.now())
      reject("ticket_expired", 4401);
  },
  async beforeSync({ type, payload, connection, documentName }) {
    if ((type === 1 || type === 2) && !connection.readOnly) {
      const live = lives.get(documentName);
      if (!live) reject("stale_epoch", 4409);
      // An empty Yjs v1 update contains zero structs and an empty delete set.
      // Fresh clients send this as sync step 2 regardless of document size.
      if (payload.length === 2 && payload[0] === 0 && payload[1] === 0) {
        await checkAccess(connection.context.socket);
        return;
      }
      const release = await live.holdInput(connection.context.ticket);
      let dirty = false;
      try {
        await withAccess(
          connection.context.socket,
          connection.context.ticket,
          () => {
            dirty = live.acceptUpdate(payload, connection, release);
          },
        );
      } finally {
        if (!dirty) release();
      }
    }
  },
  async beforeHandleAwareness({ states, removedClients, context, document }) {
    if (!context) return;
    const slot = context.socket;
    await checkAccess(slot);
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
      states.set(id, {
        cursor: value.cursor ?? null,
        user: { id: t.id, type: t.type, name: t.name, avatar: t.avatar },
      });
    }
    for (const id of removedClients)
      if (id !== slot.clientId) removedClients.delete(id);
  },
  async onStoreDocument({ documentName }) {
    await lives.get(documentName)?.flush();
  },
  async beforeUnloadDocument({ documentName }) {
    await lives.get(documentName)?.flush();
  },
  async afterUnloadDocument({ documentName }) {
    lives.delete(documentName);
  },
  async onDisconnect({ context }) {
    clear(context.socket);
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
    await recheckSlots();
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
    if (url.pathname === "/internal/recheck") {
      await recheckSlots(workspace, url.searchParams.get("doc"));
    } else if (url.pathname === "/internal/drain" && workspace) {
      const active = barriers.get(workspace) ?? new Set<Promise<void>>();
      let release!: () => void;
      const promise = new Promise<void>((resolve) => {
        release = resolve;
      });
      active.add(promise);
      barriers.set(workspace, active);
      for (const slot of slots) {
        if (slot.ticket?.workspace === workspace)
          slot.generation = (slot.generation ?? 0) + 1;
      }
      res.once("close", () => {
        active.delete(promise);
        if (!active.size) barriers.delete(workspace);
        release();
      });
      await Promise.all(
        [...lives.values()]
          .filter((live) => live.workspace === workspace)
          .map((live) => live.flush()),
      );
      res.writeHead(200);
      res.flushHeaders();
      return;
    } else if (
      url.pathname === "/internal/flush" ||
      /^\/internal\/apply\/[0-9a-f-]{36}$/.test(url.pathname)
    ) {
      const operation = url.pathname.startsWith("/internal/apply/")
        ? url.pathname.slice("/internal/apply/".length)
        : null;
      const name = id + "/" + url.searchParams.get("epoch");
      const live = lives.get(name);
      if (live && live.workspace === workspace) {
        const viewer = url.searchParams.get("viewer");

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
        if (operation) await live.apply(viewer, () => commitWrite(operation));
        else {
          if (viewer) live.useViewer(viewer);
          await live.flush(true);
        }
      } else if (workspace && id) {
        await retryPending(workspace, id, url.searchParams.get("viewer"));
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
    const slot: Slot = {};
    // Hocuspocus also broadcasts during load, API reconciliation and awareness
    // changes. Authorize at the transport boundary, preserving frame order.
    let outbound = Promise.resolve();
    let queuedBytes = 0;
    const conn = engine.handleConnection(
      {
        get readyState() {
          return ws.readyState;
        },
        close(code, reason) {
          ws.close(code, reason);
        },
        send(data) {
          if (!(data instanceof Uint8Array))
            throw new Error("expected binary collaboration frame");
          const frame = new IncomingMessage(data);
          frame.readVarString();
          const type = frame.readVarUint();
          if (type === MessageType.Auth || type === MessageType.CLOSE) {
            if (ws.readyState === ws.OPEN) ws.send(data);
            return;
          }
          const grant = slot.ticket;
          if (!grant || slot.closed || slot.blocked) return;
          queuedBytes += data.byteLength;
          if (queuedBytes > 16 << 20) {
            ws.close(1013);
            return;
          }
          outbound = outbound.then(async () => {
            try {
              await withAccess(slot, grant, () => {
                if (ws.readyState === ws.OPEN) ws.send(data);
              });
            } catch (error) {
              closeDenied(slot, error);
            } finally {
              queuedBytes -= data.byteLength;
            }
          });
        },
      },
      new Request("http://localhost/api/collab"),
      { socket: slot } as Session,
    );
    ws.on("message", (data) =>
      conn.handleMessage(
        Buffer.isBuffer(data) ? data : Buffer.from(data as ArrayBuffer),
      ),
    );
    ws.on("close", () => {
      slot.closed = true;
      clear(slot);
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
