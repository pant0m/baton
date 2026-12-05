import { afterEach, beforeEach, expect, test, vi } from "vitest";

type Options = {
  name: string;
  websocketProvider?: MockSocket;
  url?: string;
  token: () => Promise<string>;
  onClose?: (payload: { event: { code: number; reason: string } }) => void;
};
class MockSocket {
  destroyed = false;
  messageQueue: unknown[] = [];
  constructor(readonly options: { url: string }) {
    created.sockets.push(this);
  }
  destroy() {
    this.destroyed = true;
  }
}
class MockProvider {
  synced = true;
  unsyncedChanges = 0;
  isAuthenticated = true;
  attached = false;
  destroyed = false;
  awareness = { setLocalState: vi.fn(), getLocalState: () => null };
  forceSync = vi.fn();
  constructor(readonly options: Options) {
    created.providers.push(this);
  }
  attach() {
    this.attached = true;
  }
  setAwarenessField() {}
  onMessage() {}
  destroy() {
    this.destroyed = true;
  }
}
const created = { sockets: [] as MockSocket[], providers: [] as MockProvider[] };
vi.mock("@hocuspocus/provider", () => ({
  HocuspocusProvider: MockProvider,
  HocuspocusProviderWebsocket: MockSocket,
}));

const url = "ws://localhost/api/collab";
const grant = (epoch = "epoch-1") => ({
  enabled: true as const,
  epoch,
  ticket: "e30.sig",
  expires_at: Math.floor(Date.now() / 1000) + 300,
});
const scope = (id: string, workspaceId = "ws-1") => ({
  workspaceId,
  kind: "doc" as const,
  id,
});
const renew = async () => grant();

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetModules();
  created.sockets.length = 0;
  created.providers.length = 0;
});
afterEach(() => {
  vi.useRealTimers();
});

test("every session shares one socket per endpoint and a left one is reused in its epoch", async () => {
  const { openLiveSession, releaseLiveSession } = await import("./live-sessions");
  const a = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  const b = openLiveSession({ url, scope: scope("b"), grant: grant(), renew });
  expect(created.sockets).toHaveLength(1);
  expect(created.providers.every((p) => p.attached && p.options.websocketProvider === created.sockets[0])).toBe(true);
  expect(created.providers.map((p) => p.options.name)).toEqual(["a/epoch-1", "b/epoch-1"]);

  releaseLiveSession(a, true);
  expect(a.ended).toBe(false);
  expect(created.providers[0]!.awareness.setLocalState).toHaveBeenCalledWith(null);
  const again = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  expect(again).toBe(a);
  expect(created.providers).toHaveLength(2);
  releaseLiveSession(b, false);
  expect(b.ended).toBe(true);
});

test("a new epoch, unsynced edits or a terminal close end the left session", async () => {
  const { openLiveSession, releaseLiveSession } = await import("./live-sessions");
  const a = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  releaseLiveSession(a, true);
  const fresh = openLiveSession({ url, scope: scope("a"), grant: grant("epoch-2"), renew });
  expect(a.ended).toBe(true);
  expect(fresh).not.toBe(a);

  fresh.provider.unsyncedChanges = 1;
  releaseLiveSession(fresh, true);
  expect(fresh.ended).toBe(true);

  const c = openLiveSession({ url, scope: scope("c"), grant: grant(), renew });
  releaseLiveSession(c, true);
  created.providers.at(-1)!.options.onClose?.({ event: { code: 1000, reason: "rejected" } });
  expect(c.ended).toBe(true);
});

test("at most three left sessions stay warm, for a minute, then the socket closes", async () => {
  const { openLiveSession, releaseLiveSession, WARM_MS, SOCKET_IDLE_MS } = await import("./live-sessions");
  const sessions = ["a", "b", "c", "d"].map((id) => openLiveSession({ url, scope: scope(id), grant: grant(), renew }));
  for (const session of sessions) {
    releaseLiveSession(session, true);
    vi.advanceTimersByTime(10);
  }
  expect(sessions.map((s) => s.ended)).toEqual([true, false, false, false]);
  vi.advanceTimersByTime(WARM_MS);
  expect(sessions.every((s) => s.ended)).toBe(true);
  expect(created.sockets[0]!.destroyed).toBe(false);
  vi.advanceTimersByTime(SOCKET_IDLE_MS);
  expect(created.sockets[0]!.destroyed).toBe(true);
});

test("a left session keeps exchanging messages so its silent socket is not taken for dead", async () => {
  const { openLiveSession, releaseLiveSession, WARM_MS, WARM_PING_MS, SOCKET_IDLE_MS } = await import("./live-sessions");
  // The socket reconnects after 30 seconds without a message.
  expect(WARM_PING_MS).toBeLessThan(30_000);
  expect(SOCKET_IDLE_MS).toBeLessThan(30_000);
  const a = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  const ping = created.providers[0]!.forceSync;
  vi.advanceTimersByTime(WARM_PING_MS * 2);
  expect(ping).not.toHaveBeenCalled();

  releaseLiveSession(a, true);
  vi.advanceTimersByTime(WARM_PING_MS * 2);
  expect(ping).toHaveBeenCalledTimes(2);
  openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  vi.advanceTimersByTime(WARM_PING_MS * 2);
  expect(ping).toHaveBeenCalledTimes(2);

  releaseLiveSession(a, true);
  vi.advanceTimersByTime(WARM_MS + WARM_PING_MS * 2);
  expect(a.ended).toBe(true);
  expect(ping.mock.calls.length).toBeLessThanOrEqual(2 + WARM_MS / WARM_PING_MS);
});

test("purging drops prefetched tickets and left sessions but not open ones", async () => {
  const { openLiveSession, releaseLiveSession } = await import("./live-sessions");
  const { prefetchLiveTicket, purgeLive, takeLiveTicket } = await import("./live-tickets");
  const left = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  const open = openLiveSession({ url, scope: scope("b"), grant: grant(), renew });
  const other = openLiveSession({ url, scope: scope("c", "ws-2"), grant: grant(), renew });
  releaseLiveSession(left, true);
  releaseLiveSession(other, true);
  prefetchLiveTicket(scope("a"), async () => grant());
  await vi.advanceTimersByTimeAsync(0);
  purgeLive((s) => s.workspaceId === "ws-1");
  expect([left.ended, open.ended, other.ended]).toEqual([true, false, false]);
  expect(takeLiveTicket(scope("a"))).toBeUndefined();
});

test("a prefetched ticket is used once and only while far from expiry", async () => {
  const { prefetchLiveTicket, takeLiveTicket } = await import("./live-tickets");
  const request = vi.fn(async () => grant());
  prefetchLiveTicket(scope("a"), request);
  prefetchLiveTicket(scope("a"), request);
  expect(request).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(0);
  expect(takeLiveTicket(scope("a"))).toMatchObject({ epoch: "epoch-1" });
  expect(takeLiveTicket(scope("a"))).toBeUndefined();

  prefetchLiveTicket(scope("b"), async () => ({ ...grant(), expires_at: Math.floor(Date.now() / 1000) + 30 }));
  await vi.advanceTimersByTimeAsync(0);
  expect(takeLiveTicket(scope("b"))).toBeUndefined();
});

test("a limit refusal frees the slots of left sessions", async () => {
  const { openLiveSession, releaseLiveSession, yieldWarmSessions } = await import("./live-sessions");
  const left = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  const open = openLiveSession({ url, scope: scope("b"), grant: grant(), renew });
  releaseLiveSession(left, true);
  expect(yieldWarmSessions("rejected")).toBe(false);
  expect(left.ended).toBe(false);
  expect(yieldWarmSessions("visitor_limit")).toBe(true);
  expect([left.ended, open.ended]).toEqual([true, false]);
  expect(yieldWarmSessions("workspace_limit")).toBe(false);
});

test("an ended session's frames queued on a down socket are not sent later", async () => {
  const { openLiveSession, frameRoom } = await import("./live-sessions");
  const frame = (room: string) => new Uint8Array([room.length, ...new TextEncoder().encode(room), 0, 1]);
  expect(frameRoom(frame("a/epoch-1"))).toBe("a/epoch-1");
  const a = openLiveSession({ url, scope: scope("a"), grant: grant(), renew });
  openLiveSession({ url, scope: scope("b"), grant: grant(), renew });
  const socket = created.sockets[0]!;
  socket.messageQueue.push(frame("a/epoch-1"), frame("b/epoch-1"), "other");
  (a.provider as unknown as { effectiveName: string }).effectiveName = "a/epoch-1";
  a.destroy();
  expect(socket.messageQueue).toEqual([frame("b/epoch-1"), "other"]);
});
