import { createHmac } from "node:crypto";
import { mkdirSync, mkdtempSync, readdirSync, rmSync, unlinkSync, writeFileSync } from "node:fs";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  HocuspocusProvider,
  HocuspocusProviderWebsocket,
} from "@hocuspocus/provider";
import { afterEach, expect, test, vi } from "vitest";
import * as Y from "yjs";
import { patch } from "./body";

// Allow POSIX directory fsync calls inside live.ts to execute in Vitest on Windows NTFS too.
vi.mock("node:fs", async (importOriginal) => {
  const actual = await importOriginal<typeof import("node:fs")>();
  return {
    ...actual,
    openSync: ((path, flags, mode) => {
      if (actual.existsSync(path) && actual.statSync(path).isDirectory()) {
        return -1;
      }
      return actual.openSync(path, flags, mode);
    }) as typeof actual.openSync,
    fsyncSync: ((fd) => {
      if (fd === -1) return;
      actual.fsyncSync(fd);
    }) as typeof actual.fsyncSync,
    closeSync: ((fd) => {
      if (fd === -1) return;
      actual.closeSync(fd);
    }) as typeof actual.closeSync,
  };
});

const tempDirs: string[] = [];

function createStateDir() {
  const dir = mkdtempSync(join(tmpdir(), "baton-strict-flush-"));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop();
    if (dir) rmSync(dir, { recursive: true, force: true });
  }
});

function makeTicket(overrides: Partial<{
  workspace: string;
  doc: string;
  epoch: string;
  id: string;
  scope: { visibility: "workspace" | "private"; project_id?: string; owner_user_id?: string };
}> = {}) {
  return {
    workspace: overrides.workspace ?? "11111111-1111-4111-8111-111111111111",
    doc: overrides.doc ?? "22222222-2222-4222-8222-222222222222",
    epoch: overrides.epoch ?? "33333333-3333-4333-8333-333333333333",
    id: overrides.id ?? "44444444-4444-4444-8444-444444444444",
    type: "member" as const,
    name: "Alice",
    avatar: "",
    exp: Math.floor(Date.now() / 1000) + 300,
    token: "signed.token",
    ...(overrides.scope ? { scope: overrides.scope } : {}),
  };
}

function makePeerUpdate(baseDoc: Y.Doc, nextMarkdown: string) {
  const peer = new Y.Doc();
  try {
    Y.applyUpdate(peer, Y.encodeStateAsUpdate(baseDoc));
    const vec = Y.encodeStateVector(baseDoc);
    patch(peer, nextMarkdown);
    return Y.encodeStateAsUpdate(peer, vec);
  } finally {
    peer.destroy();
  }
}

test("strict flush rejects after a permanent 400 or 403 refusal, ignores historical recovery archives, and handles sealAndApply outcomes", async () => {
  const stateDir = createStateDir();
  vi.stubEnv("BATON_COLLAB_STATE_DIR", stateDir);
  vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://127.0.0.1:18080");
  vi.stubEnv("BATON_COLLAB_SECRET", "test-only-secret-at-least-32-bytes");
  vi.resetModules();
  const { Live, hasActiveEpochJournal } = await import("./live");

  const doc = new Y.Doc();
  patch(doc, "initial paragraph");
  const ticket = makeTicket();

  try {
    const live = new Live(doc, ticket, {
      content: "initial paragraph",
      revision: 1,
      epoch: ticket.epoch,
      state: Buffer.from(Y.encodeStateAsUpdate(doc)).toString("base64"),
      state_revision: 1,
      scope: { visibility: "private", owner_user_id: ticket.id },
    });

    const internals = live as unknown as {
      contributors: Map<string, { actor: { id: string; type: "member" }; order: number }>;
      version: number;
    };
    internals.version = 1;
    internals.contributors.set(ticket.id, {
      actor: { id: ticket.id, type: "member" },
      order: 1,
    });

    const fetchMock = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(Response.json({ epoch: ticket.epoch, revision: 1 }))
      .mockResolvedValueOnce(new Response("invalid ticket", { status: 403 }))
      .mockResolvedValueOnce(Response.json({ epoch: ticket.epoch, revision: 1 }))
      .mockResolvedValueOnce(
        Response.json({ error: { code: "validation" } }, { status: 400 }),
      )
      .mockResolvedValueOnce(Response.json({ epoch: ticket.epoch, revision: 1 }))
      .mockResolvedValueOnce(
        Response.json({ revision: 2, content: "initial paragraph" }),
      );
    vi.stubGlobal("fetch", fetchMock);

    // 1) First flush triggers save -> 403 permanent refusal sets this.refused = true.
    await expect(live.flush(true, false)).rejects.toThrow("rejected");
    expect(internals.contributors.size).toBe(1);

    // Non-strict background flush stays quiet while refused so it does not hammer Go.
    await expect(live.flush(false, false)).resolves.toBeUndefined();
    expect(fetchMock).toHaveBeenCalledTimes(2);

    // A subsequent strict flush MUST reject while refused dirty edits remain!
    await expect(live.flush(true, true)).rejects.toThrow("refused");

    // 2) Same guarantee after a 400 permanent refusal once reopened!
    live.reopen();
    await expect(live.flush(true, false)).rejects.toThrow("rejected");
    await expect(live.flush(true, true)).rejects.toThrow("refused");

    // 3) Historical archives in recovery/ do NOT permanently block visibility changes
    // once the active journal has been persisted and cleared!
    const recoveryDir = join(stateDir, "recovery");
    mkdirSync(recoveryDir, { recursive: true });
    const stem = `${ticket.workspace}_${ticket.doc}_${ticket.epoch}`;
    const activeJournal = join(stateDir, `${stem}.json`);
    const archivedJournal = join(recoveryDir, `${stem}_historical.json`);
    writeFileSync(activeJournal, "{}\n");
    writeFileSync(archivedJournal, "{}\n");
    expect(hasActiveEpochJournal(ticket.workspace, ticket.doc, ticket.epoch)).toBe(true);

    unlinkSync(activeJournal);
    expect(hasActiveEpochJournal(ticket.workspace, ticket.doc, ticket.epoch)).toBe(false);

    live.reopen();
    await expect(live.flush(true, true)).resolves.toBeUndefined();

    // 4) Idempotent no_change outcome unseals cleanly without retiring the live room!
    const conn = {
      context: { socket: { ticket } },
    } as Parameters<(typeof live)["acceptUpdate"]>[1];
    fetchMock.mockResolvedValueOnce(Response.json({ epoch: ticket.epoch, revision: 2 }));
    const idempotentOutcome = await live.sealAndApply(
      async () => "no_change",
      async () => true,
    );
    expect(idempotentOutcome).toBe("no_change");
    expect(live.isRetired).toBe(false);
    expect(live.acceptUpdate(makePeerUpdate(doc, "after idempotent visibility"), conn)).toBe(true);

    // 5) Uncertain commit timeout that Go /settle proves did NOT rotate epoch unseals safely!
    fetchMock
      .mockResolvedValueOnce(Response.json({ epoch: ticket.epoch, revision: 2 }))
      .mockResolvedValueOnce(Response.json({ revision: 3, content: "after idempotent visibility" }));
    await expect(
      live.sealAndApply(
        async () => {
          throw new Error("commit timeout");
        },
        async () => true,
      ),
    ).rejects.toThrow("commit timeout");
    expect(live.isRetired).toBe(false);
    expect(live.acceptUpdate(makePeerUpdate(doc, "after verified non-commit timeout"), conn)).toBe(true);

    // 6) Uncertain commit timeout where Go /settle reports epoch rotated (or is unreachable) FAILS CLOSED!
    fetchMock
      .mockResolvedValueOnce(Response.json({ epoch: ticket.epoch, revision: 3 }))
      .mockResolvedValueOnce(Response.json({ revision: 4, content: "after verified non-commit timeout" }));
    await expect(
      live.sealAndApply(
        async () => {
          // Concurrent edits during commit are rejected while sealed
          expect(() =>
            live.acceptUpdate(makePeerUpdate(doc, "blocked during commit"), conn),
          ).toThrow("stale_epoch");
          throw new Error("uncertain timeout");
        },
        async () => false,
      ),
    ).rejects.toThrow("uncertain timeout");
    expect(live.isRetired).toBe(true);
    expect(() =>
      live.acceptUpdate(makePeerUpdate(doc, "blocked after fail-closed timeout"), conn),
    ).toThrow("stale_epoch");
  } finally {
    doc.destroy();
  }
});

test("concurrent retryOffline + strict retryPending propagates permanent failure to strict waiter and preserves private formation scope in recovery archive", async () => {
  const stateDir = createStateDir();
  vi.stubEnv("BATON_COLLAB_STATE_DIR", stateDir);
  vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://127.0.0.1:18080");
  vi.stubEnv("BATON_COLLAB_SECRET", "test-only-secret-at-least-32-bytes");
  vi.resetModules();
  const { Live, retryOffline, retryPending, recoverDraft, recoverDraftEntry } =
    await import("./live");

  const doc = new Y.Doc();
  patch(doc, "private base");
  const ticket = makeTicket({
    doc: "55555555-5555-4555-8555-555555555555",
    epoch: "66666666-6666-4666-8666-666666666666",
  });

  try {
    const live = new Live(doc, ticket, {
      content: "private base",
      revision: 1,
      epoch: ticket.epoch,
      state: Buffer.from(Y.encodeStateAsUpdate(doc)).toString("base64"),
      state_revision: 1,
      scope: { visibility: "private", owner_user_id: ticket.id },
    });

    const conn = {
      context: { socket: { ticket } },
    } as Parameters<(typeof live)["acceptUpdate"]>[1];
    live.acceptUpdate(makePeerUpdate(doc, "private unsaved secret paragraph"), conn);

    // Retire the room before flushing so `pending` holds the unpersisted private journal on disk.
    await live.retire();

    // Release gate so background retryOffline() starts `entry.attempt` FIRST, and strict retryPending()
    // joins the exact same in-flight `entry.attempt` before the 403 save response resolves!
    let releaseSave!: () => void;
    const saveStarted = new Promise<void>((resolve) => {
      const fetchMock = vi.fn<typeof globalThis.fetch>(async (input) => {
        const u = String(input);
        if (u.endsWith("/recover")) {
          return Response.json({
            content: "private base",
            revision: 1,
            epoch: ticket.epoch,
            state: null,
            state_revision: 1,
            scope: { visibility: "private", owner_user_id: ticket.id },
          });
        }
        if (u.endsWith("/save")) {
          resolve();
          await new Promise<void>((r) => {
            releaseSave = r;
          });
          return new Response("invalid ticket", { status: 403 });
        }
        throw new Error("unexpected fetch " + u);
      });
      vi.stubGlobal("fetch", fetchMock);
    });

    const backgroundPromise = retryOffline();
    await saveStarted;
    const strictPromise = retryPending(ticket.workspace, ticket.doc, false, true);
    releaseSave();

    // Background retryOffline swallows permanent 403 after archiving, whereas strict waiter MUST reject!
    await expect(backgroundPromise).resolves.toBeUndefined();
    await expect(strictPromise).rejects.toThrow("rejected");

    // The archived recovery draft preserved its original `private` formation scope and owner!
    const listed = JSON.parse(recoverDraft(ticket.workspace, ticket.doc, null)!) as Array<{
      id: string;
      epoch: string;
      scope?: { visibility: string; owner_user_id?: string };
    }>;
    expect(listed).toHaveLength(1);
    expect(listed[0]!.scope).toEqual({
      visibility: "private",
      owner_user_id: ticket.id,
    });

    const single = recoverDraftEntry(ticket.workspace, ticket.doc, listed[0]!.id);
    expect(single).toEqual({
      content: "private unsaved secret paragraph",
      scope: {
        visibility: "private",
        owner_user_id: ticket.id,
      },
    });
  } finally {
    doc.destroy();
  }
});

function signTestTicket(
  claims: {
    workspace: string;
    doc: string;
    epoch: string;
    id: string;
    type: "member";
    name: string;
    avatar: string;
    exp: number;
    scope?: {
      visibility: "workspace" | "private";
      project_id?: string;
      owner_user_id?: string;
    };
  },
  secret: string,
) {
  const payload = Buffer.from(JSON.stringify(claims)).toString("base64url");
  const sig = createHmac("sha256", secret).update(payload).digest("base64url");
  return `${payload}.${sig}`;
}

async function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = createServer();
    srv.listen(0, "127.0.0.1", () => {
      const port = (srv.address() as AddressInfo).port;
      srv.close((err) => (err ? reject(err) : resolve(port)));
    });
  });
}

test("main.ts integration: overlapping seals, delayed old load vs active room, and live edits during idempotent commits", async () => {
  const stateDir = createStateDir();
  const secret = "test-only-secret-at-least-32-bytes";
  const sidecarPort = await getFreePort();

  const wsId = "11111111-1111-4111-8111-111111111111";
  const docId = "77777777-7777-4777-8777-777777777777";
  const loadingEpoch = "88888888-8888-4888-8888-888888888888";
  const activeEpoch = "99999999-9999-4999-8999-999999999999";
  const staleLateEpoch = "12121212-1212-4212-8212-121212121212";
  const memberId = "44444444-4444-4444-8444-444444444444";

  const opConflictFirst = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1";
  const opRotateSecond = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2";
  const opIdem = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
  const opRealRotate = "cccccccc-cccc-4ccc-8ccc-cccccccccccc";

  let releaseLoad: (() => void) | undefined;
  let notifyLoadEntered!: () => void;
  const loadEntered = new Promise<void>((r) => {
    notifyLoadEntered = r;
  });

  let releaseStaleLateLoad: (() => void) | undefined;
  let notifyStaleLateLoadEntered!: () => void;
  const staleLateLoadEntered = new Promise<void>((r) => {
    notifyStaleLateLoadEntered = r;
  });

  let releaseIdemCommit: (() => void) | undefined;
  let notifyIdemCommitEntered!: () => void;
  const idemCommitEntered = new Promise<void>((r) => {
    notifyIdemCommitEntered = r;
  });

  let currentMockEpoch = loadingEpoch;
  let savedMarkdowns: string[] = [];

  const mockGo = createServer((req: IncomingMessage, res: ServerResponse) => {
    const u = new URL(req.url!, "http://127.0.0.1");
    if (u.pathname.endsWith("/load")) {
      const authTicket = req.headers["x-baton-ticket"];
      const ticketPayload =
        typeof authTicket === "string"
          ? (JSON.parse(
              Buffer.from(authTicket.split(".")[0]!, "base64url").toString(),
            ) as { epoch: string })
          : { epoch: currentMockEpoch };
      if (ticketPayload.epoch === loadingEpoch && !releaseLoad) {
        notifyLoadEntered();
        void new Promise<void>((r) => {
          releaseLoad = r;
        }).then(() => {
          res.writeHead(200, { "Content-Type": "application/json" }).end(
            JSON.stringify({
              content: "hello",
              revision: 1,
              state: null,
              state_revision: 1,
              epoch: loadingEpoch,
              scope: { visibility: "private", owner_user_id: memberId },
            }),
          );
        });
        return;
      }
      if (ticketPayload.epoch === staleLateEpoch) {
        notifyStaleLateLoadEntered();
        void new Promise<void>((r) => {
          releaseStaleLateLoad = r;
        }).then(() => {
          res.writeHead(200, { "Content-Type": "application/json" }).end(
            JSON.stringify({
              content: "hello",
              revision: 1,
              state: null,
              state_revision: 1,
              epoch: staleLateEpoch,
              scope: { visibility: "workspace" },
            }),
          );
        });
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          content: "hello",
          revision: 2,
          state: null,
          state_revision: 2,
          epoch: currentMockEpoch,
          scope: { visibility: "workspace" },
        }),
      );
      return;
    }
    if (u.pathname.endsWith("/head") || u.pathname.endsWith("/check") || u.pathname.endsWith("/recover")) {
      res.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          content: "hello",
          epoch: currentMockEpoch,
          revision: 2,
          state: null,
          state_revision: 2,
          archived: false,
          scope: { visibility: "workspace" },
        }),
      );
      return;
    }
    if (u.pathname.startsWith("/internal/commits/")) {
      const op = u.pathname.slice("/internal/commits/".length);
      if (op === opConflictFirst) {
        // First overlapping strict request fails with 409 AND releases the paused `/load`
        // WHILE the second overlapping strict request (`opRotateSecond`) is still queued/running!
        if (releaseLoad) {
          const resume = releaseLoad;
          releaseLoad = undefined;
          resume();
        }
        res.writeHead(409).end();
        return;
      }
      if (op === opRotateSecond) {
        currentMockEpoch = activeEpoch;
        setTimeout(() => {
          res.writeHead(204, { "X-Baton-Epoch-Rotated": "1" }).end();
        }, 40);
        return;
      }
      if (op === opIdem) {
        notifyIdemCommitEntered();
        void new Promise<void>((r) => {
          releaseIdemCommit = r;
        }).then(() => {
          res.writeHead(204, { "X-Baton-Epoch-Rotated": "0" }).end();
        });
        return;
      }
      if (op === opRealRotate) {
        currentMockEpoch = "dddddddd-dddd-4ddd-8ddd-dddddddddddd";
        res.writeHead(204, { "X-Baton-Epoch-Rotated": "1" }).end();
        return;
      }
    }
    if (u.pathname.endsWith("/save")) {
      const chunks: Buffer[] = [];
      req.on("data", (c: Buffer) => chunks.push(c));
      req.on("end", () => {
        const parsed = JSON.parse(Buffer.concat(chunks).toString("utf8")) as {
          content: string;
        };
        savedMarkdowns.push(parsed.content);
        res.writeHead(200, { "Content-Type": "application/json" }).end(
          JSON.stringify({ revision: 3, content: parsed.content }),
        );
      });
      return;
    }
    res.writeHead(200, { "Content-Type": "application/json" }).end(
      JSON.stringify({ revision: 3, content: "hello" }),
    );
  });
  await new Promise<void>((r) => mockGo.listen(0, "127.0.0.1", r));
  const goPort = (mockGo.address() as AddressInfo).port;

  vi.stubEnv("BATON_COLLAB_STATE_DIR", stateDir);
  vi.stubEnv("BATON_COLLAB_INTERNAL_URL", `http://127.0.0.1:${goPort}`);
  vi.stubEnv("BATON_COLLAB_SECRET", secret);
  vi.stubEnv("BATON_COLLAB_PORT", String(sidecarPort));
  vi.resetModules();
  await import("./main");

  const sidecarBase = `http://127.0.0.1:${sidecarPort}`;
  for (let i = 0; i < 40; i++) {
    try {
      const probe = await fetch(`${sidecarBase}/internal/flush`, {
        method: "POST",
        headers: { "X-Collab-Secret": secret },
      });
      if (probe.status === 204) break;
    } catch {
      await new Promise((r) => setTimeout(r, 25));
    }
  }

  const WsImpl = (await import("ws")).default;
  let sockSeq = 0;
  class ProxiedWebSocket extends WsImpl {
    constructor(address: string | URL, protocols?: string | string[]) {
      super(address, protocols, {
        headers: { "X-Baton-Socket": `sock-test-${++sockSeq}` },
      });
    }
  }
  vi.stubGlobal("WebSocket", ProxiedWebSocket);

  const socketsToClose: HocuspocusProviderWebsocket[] = [];
  const providersToClose: HocuspocusProvider[] = [];

  try {
    // 1) Overlapping strict requests (`opConflictFirst` returning 409 while `opRotateSecond` rotates epoch)
    // MUST keep `loadingEpoch` sealed until BOTH strict requests finish so the resumed `/load` cannot join or write a journal!
    const loadingToken = signTestTicket(
      {
        workspace: wsId,
        doc: docId,
        epoch: loadingEpoch,
        id: memberId,
        type: "member",
        name: "Alice",
        avatar: "",
        exp: Math.floor(Date.now() / 1000) + 300,
      },
      secret,
    );
    let loadingCloseReason = "";
    let loadingSynced = false;
    const ws1 = new HocuspocusProviderWebsocket({
      url: `ws://127.0.0.1:${sidecarPort}/api/collab`,
      maxAttempts: 1,
      WebSocketPolyfill: ProxiedWebSocket as unknown as typeof WebSocket,
    });
    socketsToClose.push(ws1);
    const p1 = new HocuspocusProvider({
      websocketProvider: ws1,
      name: `${docId}/${loadingEpoch}`,
      document: new Y.Doc(),
      token: loadingToken,
      onSynced: ({ state }) => {
        if (state) loadingSynced = true;
      },
      onClose: ({ event }) => {
        if (event.reason) loadingCloseReason = event.reason;
      },
      onAuthenticationFailed: ({ reason }) => {
        loadingCloseReason = reason;
      },
    });
    p1.attach();
    providersToClose.push(p1);

    await loadEntered;

    const [res1, res2] = await Promise.all([
      fetch(
        `${sidecarBase}/internal/apply/${opConflictFirst}?workspace=${wsId}&id=${docId}&epoch=${loadingEpoch}&strict=1`,
        { method: "POST", headers: { "X-Collab-Secret": secret } },
      ),
      fetch(
        `${sidecarBase}/internal/apply/${opRotateSecond}?workspace=${wsId}&id=${docId}&epoch=${loadingEpoch}&strict=1`,
        { method: "POST", headers: { "X-Collab-Secret": secret } },
      ),
    ]);
    expect(res1.status).toBe(204);
    expect(res2.status).toBe(204);

    for (let i = 0; i < 30 && !loadingCloseReason; i++) {
      await new Promise((r) => setTimeout(r, 25));
    }
    expect(loadingSynced).toBe(false);
    expect(loadingCloseReason).toBe("stale_epoch");
    expect(readdirSync(stateDir).filter((f) => f.endsWith(".json"))).toEqual([]);

    // 2) Start an old handshake on `staleLateEpoch` BEFORE `activeEpoch` joins, pause it in `/load`,
    // connect `activeEpoch`, and then release `staleLateEpoch`'s `/load`:
    // `staleLateEpoch` MUST fail with `stale_epoch` WITHOUT retiring the active `activeEpoch` room!
    const staleLateToken = signTestTicket(
      {
        workspace: wsId,
        doc: docId,
        epoch: staleLateEpoch,
        id: memberId,
        type: "member",
        name: "Alice",
        avatar: "",
        exp: Math.floor(Date.now() / 1000) + 300,
      },
      secret,
    );
    let staleLateReason = "";
    const wsStale = new HocuspocusProviderWebsocket({
      url: `ws://127.0.0.1:${sidecarPort}/api/collab`,
      maxAttempts: 1,
      WebSocketPolyfill: ProxiedWebSocket as unknown as typeof WebSocket,
    });
    socketsToClose.push(wsStale);
    const pStale = new HocuspocusProvider({
      websocketProvider: wsStale,
      name: `${docId}/${staleLateEpoch}`,
      document: new Y.Doc(),
      token: staleLateToken,
      onClose: ({ event }) => {
        if (event.reason) staleLateReason = event.reason;
      },
      onAuthenticationFailed: ({ reason }) => {
        staleLateReason = reason;
      },
    });
    pStale.attach();
    providersToClose.push(pStale);
    await staleLateLoadEntered;

    const projB = "bbbbbbbb-1111-4111-8111-111111111111";
    const projC = "cccccccc-2222-4222-8222-222222222222";
    const makeScopedActiveToken = (scope: {
      visibility: "workspace";
      project_id?: string;
    }) =>
      signTestTicket(
        {
          workspace: wsId,
          doc: docId,
          epoch: activeEpoch,
          id: memberId,
          type: "member",
          name: "Alice",
          avatar: "",
          exp: Math.floor(Date.now() / 1000) + 300,
          scope,
        },
        secret,
      );
    let tokenCallCount = 0;
    let notifyTokenBEntered!: () => void;
    const tokenBEntered = new Promise<void>((r) => {
      notifyTokenBEntered = r;
    });
    let releaseTokenB!: () => void;
    const tokenBGate = new Promise<void>((r) => {
      releaseTokenB = r;
    });
    let activeClosedReason = "";
    let syncedOnce!: () => void;
    const syncedPromise = new Promise<void>((r) => {
      syncedOnce = r;
    });
    const ws2 = new HocuspocusProviderWebsocket({
      url: `ws://127.0.0.1:${sidecarPort}/api/collab`,
      maxAttempts: 1,
      WebSocketPolyfill: ProxiedWebSocket as unknown as typeof WebSocket,
    });
    socketsToClose.push(ws2);
    const p2 = new HocuspocusProvider({
      websocketProvider: ws2,
      name: `${docId}/${activeEpoch}`,
      document: new Y.Doc(),
      token: async () => {
        tokenCallCount++;
        if (tokenCallCount === 1) {
          return makeScopedActiveToken({ visibility: "workspace" });
        }
        if (tokenCallCount === 2) {
          notifyTokenBEntered();
          await tokenBGate;
          return makeScopedActiveToken({
            visibility: "workspace",
            project_id: projB,
          });
        }
        return makeScopedActiveToken({
          visibility: "workspace",
          project_id: projC,
        });
      },
      onSynced: ({ state }) => {
        if (state) syncedOnce();
      },
      onClose: ({ event }) => {
        activeClosedReason = event.reason;
      },
    });
    p2.attach();
    providersToClose.push(p2);
    await syncedPromise;

    // Release delayed old `/load` AFTER `activeEpoch` room is already live!
    releaseStaleLateLoad?.();
    for (let i = 0; i < 30 && !staleLateReason; i++) {
      await new Promise((r) => setTimeout(r, 25));
    }
    expect(staleLateReason).toBe("stale_epoch");
    expect(activeClosedReason).toBe("");

    // 3) Send a real Yjs edit on `p2` WHILE an idempotent visibility commit (`opIdem`, X-Baton-Epoch-Rotated: 0)
    // is in flight! The connection MUST NOT drop with stale_epoch and the edit MUST sync and flush cleanly!
    savedMarkdowns = [];
    const idemPromise = fetch(
      `${sidecarBase}/internal/apply/${opIdem}?workspace=${wsId}&id=${docId}&epoch=${activeEpoch}&strict=1`,
      {
        method: "POST",
        headers: { "X-Collab-Secret": secret },
      },
    );
    await idemCommitEntered;

    const firstBlock = p2.document.getXmlFragment("body").get(0) as Y.XmlElement;
    const textNode = firstBlock.get(0) as Y.XmlText;
    textNode.insert(0, "typed during idempotent commit ");
    await new Promise((r) => setTimeout(r, 30));

    releaseIdemCommit?.();
    const idemRes = await idemPromise;
    expect(idemRes.status).toBe(204);

    for (let i = 0; i < 40 && p2.unsyncedChanges > 0; i++) {
      await new Promise((r) => setTimeout(r, 25));
    }
    expect(activeClosedReason).toBe("");
    expect(p2.unsyncedChanges).toBe(0);

    const flushAfterIdem = await fetch(
      `${sidecarBase}/internal/flush?workspace=${wsId}&id=${docId}&epoch=${activeEpoch}&strict=1`,
      { method: "POST", headers: { "X-Collab-Secret": secret } },
    );
    expect(flushAfterIdem.status).toBe(204);
    expect(savedMarkdowns.at(-1)).toBe("typed during idempotent commit hello");

    // 3b) Consecutive A -> B -> C scope moves while B's token renewal is delayed in flight!
    // Even when C completes while B is delayed AND B arrives out-of-order afterwards, `slot.ticket` MUST end on C
    // (never clobbered back to stale B), and subsequent live edits on `p2` MUST succeed under C's scope!
    const scopeBPromise = fetch(
      `${sidecarBase}/internal/scope?workspace=${wsId}&id=${docId}&epoch=${activeEpoch}`,
      {
        method: "POST",
        headers: {
          "X-Collab-Secret": secret,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({
          revision: 4,
          content: "typed during idempotent commit hello",
          scope: { visibility: "workspace", project_id: projB },
        }),
      },
    );
    await tokenBEntered;

    const scopeCPromise = fetch(
      `${sidecarBase}/internal/scope?workspace=${wsId}&id=${docId}&epoch=${activeEpoch}`,
      {
        method: "POST",
        headers: {
          "X-Collab-Secret": secret,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({
          revision: 5,
          content: "typed during idempotent commit hello",
          scope: { visibility: "workspace", project_id: projC },
        }),
      },
    );
    const scopeCRes = await scopeCPromise;
    expect(scopeCRes.status).toBe(204);

    // Now release the delayed Project B token AFTER Project C already settled, and wait for B's `onTokenSync` roundtrip!
    releaseTokenB();
    const scopeBRes = await scopeBPromise;
    expect(scopeBRes.status).toBe(204);
    await new Promise((r) => setTimeout(r, 40));
    expect(tokenCallCount).toBe(3);

    textNode.insert(0, "in-C ");
    for (let i = 0; i < 40 && p2.unsyncedChanges > 0; i++) {
      await new Promise((r) => setTimeout(r, 25));
    }
    expect(activeClosedReason).toBe("");
    expect(p2.unsyncedChanges).toBe(0);

    // 4) Actual rotation (`X-Baton-Epoch-Rotated: 1`) closes `activeEpoch` with `stale_epoch`!
    const rotRes = await fetch(
      `${sidecarBase}/internal/apply/${opRealRotate}?workspace=${wsId}&id=${docId}&epoch=${activeEpoch}&strict=1`,
      {
        method: "POST",
        headers: { "X-Collab-Secret": secret },
      },
    );
    expect(rotRes.status).toBe(204);
    for (let i = 0; i < 30 && !activeClosedReason; i++) {
      await new Promise((r) => setTimeout(r, 25));
    }
    expect(activeClosedReason).toBe("stale_epoch");
  } finally {
    for (const p of providersToClose) p.destroy();
    for (const s of socketsToClose) s.destroy();
    await new Promise<void>((r) => mockGo.close(() => r()));
  }
});

test("project scope changes quarantine offline old-project drafts without auto-saving and record new project scope on subsequent room drafts", async () => {
  const stateDir = createStateDir();
  vi.stubEnv("BATON_COLLAB_STATE_DIR", stateDir);
  vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://127.0.0.1:18080");
  vi.stubEnv("BATON_COLLAB_SECRET", "test-only-secret-at-least-32-bytes");
  vi.resetModules();
  const { Live, retryPending, recoverDraftEntry } = await import("./live");

  const projectId = "abababab-abab-4bab-8bab-abababababab";

  // Scenario A: Offline journal formed inside `projectId` MUST NOT auto-save into workspace root after doc moves out of `projectId`!
  const docA = new Y.Doc();
  patch(docA, "initial project text");
  const ticketA = makeTicket({
    doc: "31313131-3131-4131-8131-313131313131",
    epoch: "41414141-4141-4141-8141-414141414141",
  });
  try {
    const liveA = new Live(docA, ticketA, {
      content: "initial project text",
      revision: 1,
      epoch: ticketA.epoch,
      state: Buffer.from(Y.encodeStateAsUpdate(docA)).toString("base64"),
      state_revision: 1,
      scope: { visibility: "workspace", project_id: projectId },
    });
    const connA = {
      context: { socket: { ticket: ticketA } },
    } as Parameters<(typeof liveA)["acceptUpdate"]>[1];
    liveA.acceptUpdate(makePeerUpdate(docA, "project-only draft"), connA);
    await liveA.retire();

    const savedPayloads: Array<{ content: string; revision: number }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof globalThis.fetch>(async (input, init) => {
        const u = String(input);
        if (u.endsWith("/recover")) {
          // Document moved out of `projectId` to workspace root at revision 2 (same epoch)!
          return Response.json({
            content: "initial project text",
            revision: 2,
            epoch: ticketA.epoch,
            state: null,
            state_revision: 1,
            scope: { visibility: "workspace" },
          });
        }
        if (u.endsWith("/save")) {
          const parsed = JSON.parse(String(init?.body ?? "{}")) as {
            content: string;
            revision: number;
          };
          savedPayloads.push({ content: parsed.content, revision: parsed.revision });
          return Response.json({ revision: 3, content: parsed.content });
        }
        throw new Error("unexpected fetch " + u);
      }),
    );

    await expect(retryPending(ticketA.workspace, ticketA.doc, false, true)).resolves.toBe(true);
    expect(savedPayloads).toEqual([]);
    const archivedA = recoverDraftEntry(ticketA.workspace, ticketA.doc, ticketA.epoch);
    expect(archivedA).toEqual({
      content: "project-only draft",
      scope: { visibility: "workspace", project_id: projectId },
    });
  } finally {
    docA.destroy();
  }

  // Scenario B: Workspace document moves INTO `projectId`; delayed pre-move tickets are rejected with
  // `stale_epoch` while refreshed post-move tickets succeed and record `{ visibility: "workspace", project_id: projectId }`!
  const docB = new Y.Doc();
  patch(docB, "workspace root body");
  const ticketB = makeTicket({
    doc: "51515151-5151-4151-8151-515151515151",
    epoch: "61616161-6161-4161-8161-616161616161",
    scope: { visibility: "workspace" },
  });
  try {
    const liveB = new Live(docB, ticketB, {
      content: "workspace root body",
      revision: 1,
      epoch: ticketB.epoch,
      state: Buffer.from(Y.encodeStateAsUpdate(docB)).toString("base64"),
      state_revision: 1,
      scope: { visibility: "workspace" },
    });
    const delayedPreMoveIntoProject = makePeerUpdate(docB, "delayed pre-move workspace edit");
    await expect(
      liveB.adoptScope(
        { visibility: "workspace", project_id: projectId },
        2,
        "workspace root body",
      ),
    ).resolves.toBe(true);

    const staleConnB = {
      context: { socket: { ticket: ticketB } },
    } as Parameters<(typeof liveB)["acceptUpdate"]>[1];
    expect(() => liveB.acceptUpdate(delayedPreMoveIntoProject, staleConnB)).toThrow("stale_epoch");

    const refreshedTicketB = makeTicket({
      doc: ticketB.doc,
      epoch: ticketB.epoch,
      scope: { visibility: "workspace", project_id: projectId },
    });
    const refreshedConnB = {
      context: { socket: { ticket: refreshedTicketB } },
    } as Parameters<(typeof liveB)["acceptUpdate"]>[1];
    liveB.acceptUpdate(makePeerUpdate(docB, "draft inside project"), refreshedConnB);

    const activeB = recoverDraftEntry(ticketB.workspace, ticketB.doc, ticketB.epoch);
    expect(activeB).toEqual({
      content: "draft inside project",
      scope: { visibility: "workspace", project_id: projectId },
    });
  } finally {
    docB.destroy();
  }

  // Scenario C: Document inside `projectId` moves OUT to workspace root; a delayed pre-move Yjs update
  // formed under the old project ticket MUST be rejected with `stale_epoch` and MUST NOT leak via `flush()`!
  const docC = new Y.Doc();
  patch(docC, "restricted project body");
  const ticketC = makeTicket({
    doc: "71717171-7171-4171-8171-717171717171",
    epoch: "81818181-8181-4181-8181-818181818181",
    scope: { visibility: "workspace", project_id: projectId },
  });
  try {
    const liveC = new Live(docC, ticketC, {
      content: "restricted project body",
      revision: 1,
      epoch: ticketC.epoch,
      state: Buffer.from(Y.encodeStateAsUpdate(docC)).toString("base64"),
      state_revision: 1,
      scope: { visibility: "workspace", project_id: projectId },
    });
    const delayedProjectSecret = makePeerUpdate(docC, "secret edit typed before moving out");
    await expect(
      liveC.adoptScope({ visibility: "workspace" }, 2, "restricted project body"),
    ).resolves.toBe(true);

    const oldProjectConn = {
      context: { socket: { ticket: ticketC } },
    } as Parameters<(typeof liveC)["acceptUpdate"]>[1];
    expect(() => liveC.acceptUpdate(delayedProjectSecret, oldProjectConn)).toThrow("stale_epoch");

    const flushSaveCalls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof globalThis.fetch>(async (input) => {
        flushSaveCalls.push(String(input));
        return Response.json({ revision: 3, content: "" });
      }),
    );
    await liveC.flush();
    expect(flushSaveCalls).toEqual([]);
    expect(recoverDraftEntry(ticketC.workspace, ticketC.doc, ticketC.epoch)).toBeNull();
  } finally {
    docC.destroy();
  }

  // Scenario D: Out-of-order / stale `adoptScope` (revision 2 arriving after room already reached revision 4 in `projectId`
  // with unsaved contributors) MUST return `false` without reverting `this.scope`, `this.revision`, or wiping `contributors`!
  const docD = new Y.Doc();
  patch(docD, "project rev 4 body");
  const ticketD = makeTicket({
    doc: "91919191-9191-4191-8191-919191919191",
    epoch: "a1a1a1a1-a1a1-41a1-81a1-a1a1a1a1a1a1",
    scope: { visibility: "workspace", project_id: projectId },
  });
  try {
    const liveD = new Live(docD, ticketD, {
      content: "project rev 4 body",
      revision: 4,
      epoch: ticketD.epoch,
      state: Buffer.from(Y.encodeStateAsUpdate(docD)).toString("base64"),
      state_revision: 4,
      scope: { visibility: "workspace", project_id: projectId },
    });
    const connD = {
      context: { socket: { ticket: ticketD } },
    } as Parameters<(typeof liveD)["acceptUpdate"]>[1];
    liveD.acceptUpdate(makePeerUpdate(docD, "project rev 4 live edit"), connD);

    await expect(
      liveD.adoptScope({ visibility: "workspace" }, 2, "stale workspace body"),
    ).resolves.toBe(false);

    const internalsD = liveD as unknown as {
      revision: number;
      contributors: Map<string, unknown>;
    };
    expect(internalsD.revision).toBe(4);
    expect(internalsD.contributors.size).toBe(1);
    expect(recoverDraftEntry(ticketD.workspace, ticketD.doc, ticketD.epoch)).toEqual({
      content: "project rev 4 live edit",
      scope: { visibility: "workspace", project_id: projectId },
    });
  } finally {
    docD.destroy();
  }

  // Scenario E: Pre-upgrade legacy journal WITHOUT `scope` key on disk MUST be conservatively quarantined
  // (0 `/save` calls) even when `/recover` returns the migration default `scope_changed_revision: 0` (covering documents
  // that moved projects or had their project deleted BEFORE migration 116)!
  const legacyPreMoveDoc = new Y.Doc();
  patch(legacyPreMoveDoc, "legacy project draft before migration");
  const legacyPreMoveTicket = makeTicket({
    doc: "b1b1b1b1-b1b1-41b1-81b1-b1b1b1b1b1b1",
    epoch: "c1c1c1c1-c1c1-41c1-81c1-c1c1c1c1c1c1",
  });
  const legacySameRevDeletedProjDoc = new Y.Doc();
  patch(legacySameRevDeletedProjDoc, "legacy draft before pre-migration project delete");
  const legacySameRevTicket = makeTicket({
    doc: "d1d1d1d1-d1d1-41d1-81d1-d1d1d1d1d1d1",
    epoch: "e1e1e1e1-e1e1-41e1-81e1-e1e1e1e1e1e1",
  });
  try {
    writeFileSync(
      join(
        stateDir,
        `${legacyPreMoveTicket.workspace}_${legacyPreMoveTicket.doc}_${legacyPreMoveTicket.epoch}.json`,
      ),
      JSON.stringify({
        base: "initial project text",
        revision: 1,
        state: Buffer.from(Y.encodeStateAsUpdate(legacyPreMoveDoc)).toString("base64"),
        writers: { 0: { id: legacyPreMoveTicket.id, type: "member" } },
        contributors: [{ id: legacyPreMoveTicket.id, type: "member" }],
        ticket: legacyPreMoveTicket,
      }),
    );
    writeFileSync(
      join(
        stateDir,
        `${legacySameRevTicket.workspace}_${legacySameRevTicket.doc}_${legacySameRevTicket.epoch}.json`,
      ),
      JSON.stringify({
        base: "older project text",
        revision: 2,
        state: Buffer.from(Y.encodeStateAsUpdate(legacySameRevDeletedProjDoc)).toString("base64"),
        writers: { 0: { id: legacySameRevTicket.id, type: "member" } },
        contributors: [{ id: legacySameRevTicket.id, type: "member" }],
        ticket: legacySameRevTicket,
      }),
    );

    const legacySaves: Array<{ url: string; content: string }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof globalThis.fetch>(async (input, init) => {
        const u = String(input);
        if (u.includes(legacyPreMoveTicket.doc) && u.endsWith("/recover")) {
          // Pre-migration project move -> migration 116 defaulted `scope_changed_revision: 0`!
          return Response.json({
            content: "post-move workspace text",
            revision: 2,
            epoch: legacyPreMoveTicket.epoch,
            state: null,
            state_revision: 1,
            scope: { visibility: "workspace" },
            scope_changed_revision: 0,
          });
        }
        if (u.includes(legacySameRevTicket.doc) && u.endsWith("/recover")) {
          // Pre-migration project delete (kept revision 2 and migration defaulted `scope_changed_revision: 0`)!
          return Response.json({
            content: "older project text",
            revision: 2,
            epoch: legacySameRevTicket.epoch,
            state: null,
            state_revision: 2,
            scope: { visibility: "workspace" },
            scope_changed_revision: 0,
          });
        }
        if (u.endsWith("/save")) {
          const parsed = JSON.parse(String(init?.body ?? "{}")) as { content: string };
          legacySaves.push({ url: u, content: parsed.content });
          return Response.json({ revision: 3, content: parsed.content });
        }
        throw new Error("unexpected fetch " + u);
      }),
    );

    vi.resetModules();
    const reloaded = await import("./live");
    await reloaded.restorePending();

    expect(legacySaves).toEqual([]);
    expect(
      reloaded.recoverDraftEntry(
        legacyPreMoveTicket.workspace,
        legacyPreMoveTicket.doc,
        legacyPreMoveTicket.epoch,
      ),
    ).toEqual({
      content: "legacy project draft before migration",
      scope: undefined,
    });
    expect(
      reloaded.recoverDraftEntry(
        legacySameRevTicket.workspace,
        legacySameRevTicket.doc,
        legacySameRevTicket.epoch,
      ),
    ).toEqual({
      content: "legacy draft before pre-migration project delete",
      scope: undefined,
    });

    // Scenario F:
    // 1) Same-scope `adoptScope` with higher `revision` and concurrent unsaved live edits MUST three-way merge
    //    the committed REST content instead of overwriting it!
    // 2) `reconcile()` adopting a new scope invokes `onScopeChanged` so connected peers refresh tokens immediately!
    const docF = new Y.Doc();
    patch(docF, "first paragraph\n\nunchanged middle\n\nthird paragraph");
    const ticketF = makeTicket({
      doc: "f1f1f1f1-f1f1-41f1-81f1-f1f1f1f1f1f1",
      epoch: "f2f2f2f2-f2f2-42f2-82f2-f2f2f2f2f2f2",
      scope: { visibility: "workspace", project_id: projectId },
    });
    const observedScopeChanges: Array<{ visibility: string; project_id?: string }> = [];
    try {
      const liveF = new reloaded.Live(
        docF,
        ticketF,
        {
          content: "first paragraph\n\nunchanged middle\n\nthird paragraph",
          revision: 1,
          epoch: ticketF.epoch,
          state: Buffer.from(Y.encodeStateAsUpdate(docF)).toString("base64"),
          state_revision: 1,
          scope: { visibility: "workspace", project_id: projectId },
        },
        undefined,
        (nextScope) => {
          observedScopeChanges.push(nextScope);
        },
      );
      const connF = {
        context: { socket: { ticket: ticketF } },
      } as Parameters<(typeof liveF)["acceptUpdate"]>[1];
      liveF.acceptUpdate(
        makePeerUpdate(docF, "first paragraph\n\nunchanged middle\n\nthird paragraph edited live"),
        connF,
      );

      // Same-scope REST commit updated first paragraph at revision 2!
      await expect(
        liveF.adoptScope(
          { visibility: "workspace", project_id: projectId },
          2,
          "first paragraph from REST\n\nunchanged middle\n\nthird paragraph",
        ),
      ).resolves.toBe(false);

      const mergedSaves: Array<{ revision: number; content: string }> = [];
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof globalThis.fetch>(async (input, init) => {
          const u = String(input);
          if (u.endsWith("/save")) {
            const parsed = JSON.parse(String(init?.body ?? "{}")) as {
              revision: number;
              content: string;
            };
            mergedSaves.push({ revision: parsed.revision, content: parsed.content });
            return Response.json({ revision: 3, content: parsed.content });
          }
          if (u.endsWith("/head")) {
            return Response.json({ epoch: ticketF.epoch, revision: 4 });
          }
          if (u.endsWith("/recover")) {
            return Response.json({
              content: "first paragraph from REST\n\nunchanged middle\n\nthird paragraph edited live",
              revision: 4,
              epoch: ticketF.epoch,
              state: null,
              state_revision: 3,
              scope: { visibility: "workspace" },
              scope_changed_revision: 4,
            });
          }
          throw new Error("unexpected fetch " + u);
        }),
      );

      await liveF.flush();
      expect(mergedSaves).toEqual([
        {
          revision: 2,
          content: "first paragraph from REST\n\nunchanged middle\n\nthird paragraph edited live",
        },
      ]);

      // Now trigger `checkRemote()` (`reconcile()`) which observes scope moving out of `projectId` at revision 4:
      // `onScopeChanged` MUST fire with `{ visibility: "workspace" }`!
      await liveF.checkRemote();
      expect(observedScopeChanges).toEqual([{ visibility: "workspace" }]);
      expect(liveF.currentScope).toEqual({ visibility: "workspace" });

      // Scenario G: Incrementally journaled edit accepted in `projectId` right before project deletion
      // detaches the document (`adoptScope` to workspace root) MUST preserve `contributors` & `scope` in the recovery archive!
      const ownerUserId = "99999999-9999-4999-8999-999999999999";
      const editorAliceId = "88888888-8888-4888-8888-888888888888";
      const docG = new Y.Doc();
      patch(docG, "project doc before delete");
      const aliceTicketG = makeTicket({
        doc: "a7a7a7a7-a7a7-47a7-87a7-a7a7a7a7a7a7",
        epoch: "b7b7b7b7-b7b7-47b7-87b7-b7b7b7b7b7b7",
        id: editorAliceId,
        scope: {
          visibility: "workspace",
          owner_user_id: ownerUserId,
          project_id: projectId,
        },
      });
      try {
        const liveG = new reloaded.Live(docG, aliceTicketG, {
          content: "project doc before delete",
          revision: 1,
          epoch: aliceTicketG.epoch,
          state: Buffer.from(Y.encodeStateAsUpdate(docG)).toString("base64"),
          state_revision: 1,
          scope: {
            visibility: "workspace",
            owner_user_id: ownerUserId,
            project_id: projectId,
          },
        });
        const connG = {
          context: { socket: { ticket: aliceTicketG } },
        } as Parameters<(typeof liveG)["acceptUpdate"]>[1];
        // Accepted edit writes incremental row via `journalInput` while initial header still had `contributors: []`!
        liveG.acceptUpdate(
          makePeerUpdate(docG, "alice unsaved edit before project delete"),
          connG,
        );

        // Project is deleted: room adopts detached workspace-root scope at revision 2, archiving Alice's draft!
        await expect(
          liveG.adoptScope(
            { visibility: "workspace", owner_user_id: ownerUserId },
            2,
            "project doc before delete",
          ),
        ).resolves.toBe(true);

        const detailG = reloaded.recoverDraftDetail(
          aliceTicketG.workspace,
          aliceTicketG.doc,
          aliceTicketG.epoch,
        );
        expect(detailG).toEqual({
          content: "alice unsaved edit before project delete",
          scope: {
            visibility: "workspace",
            owner_user_id: ownerUserId,
            project_id: projectId,
          },
          contributors: [editorAliceId],
        });

        const listG = JSON.parse(
          reloaded.recoverDraft(aliceTicketG.workspace, aliceTicketG.doc, null)!,
        ) as Array<{
          epoch: string;
          scope?: unknown;
          contributors?: string[];
        }>;
        expect(listG).toHaveLength(1);
        expect(listG[0]?.epoch).toBe(aliceTicketG.epoch);
        expect(listG[0]?.contributors).toEqual([editorAliceId]);
      } finally {
        docG.destroy();
      }
    } finally {
      docF.destroy();
    }
  } finally {
    legacyPreMoveDoc.destroy();
    legacySameRevDeletedProjDoc.destroy();
  }
});
