import { z } from "zod";
import { actorSchema } from "../api/work-fields";

const eventSchema = z.object({
  type: z.string(),
  workspace_id: z.uuid(),
  actor: actorSchema.nullable(),
  payload: z.record(z.string(), z.unknown()),
});

export type RealtimeEvent = z.infer<typeof eventSchema>;
export type RealtimeStatus = "connecting" | "open" | "closed" | "reconnected" | "unauthorized";

export interface RealtimeWebSocket {
  onopen: ((event: Event) => void) | null;
  onclose: ((event: CloseEvent) => void) | null;
  onerror: ((event: Event) => void) | null;
  onmessage: ((event: MessageEvent) => void) | null;
  close(): void;
}

type Timer = ReturnType<typeof globalThis.setTimeout>;
export type RealtimeTimers = {
  setTimeout(callback: () => void, delay: number): Timer;
  clearTimeout(timer: Timer): void;
};

export type RealtimeSocketOptions = {
  url: string;
  WebSocketImpl?: new (url: string) => RealtimeWebSocket;
  onEvent: (event: RealtimeEvent) => void;
  onStatus: (status: RealtimeStatus) => void;
  timers?: RealtimeTimers;
  random?: () => number;
};

const initialDelay = 1000;
const maxDelay = 30_000;
const stableDuration = 30_000;
const silenceTimeout = 75_000;

export function createRealtimeSocket({
  url, WebSocketImpl = globalThis.WebSocket, onEvent, onStatus, timers = globalThis, random = Math.random,
}: RealtimeSocketOptions): { close(): void } {
  let socket: RealtimeWebSocket | undefined;
  let reconnectTimer: Timer | undefined;
  let stableTimer: Timer | undefined;
  let watchdogTimer: Timer | undefined;
  let delay = initialDelay;
  let opened = false;
  let stopped = false;
  let status: RealtimeStatus | undefined;

  function setStatus(next: RealtimeStatus) {
    if (status === next) return;
    status = next;
    onStatus(next);
  }

  function detach() {
    if (stableTimer !== undefined) timers.clearTimeout(stableTimer);
    stableTimer = undefined;
    if (watchdogTimer !== undefined) timers.clearTimeout(watchdogTimer);
    watchdogTimer = undefined;
    const previous = socket;
    socket = undefined;
    if (previous) previous.onopen = previous.onclose = previous.onerror = previous.onmessage = null;
    return previous;
  }

  function reconnect() {
    setStatus("closed");
    if (stopped) return;
    const jittered = Math.round(delay * (0.8 + 0.4 * random()));
    reconnectTimer = timers.setTimeout(() => {
      reconnectTimer = undefined;
      connect();
    }, Math.min(maxDelay, Math.max(initialDelay, jittered)));
    delay = Math.min(maxDelay, delay * 2);
  }

  function connect() {
    setStatus("connecting");
    if (stopped) return;
    if (!WebSocketImpl) {
      setStatus("closed");
      return;
    }

    let current: RealtimeWebSocket;
    try {
      current = new WebSocketImpl(url);
    } catch {
      reconnect();
      return;
    }
    socket = current;
    const disconnect = () => {
      if (socket !== current) return;
      detach()?.close();
      reconnect();
    };
    const armWatchdog = () => {
      if (watchdogTimer !== undefined) timers.clearTimeout(watchdogTimer);
      watchdogTimer = timers.setTimeout(disconnect, silenceTimeout);
    };
    current.onopen = () => {
      if (socket !== current) return;
      stableTimer = timers.setTimeout(() => {
        stableTimer = undefined;
        delay = initialDelay;
      }, stableDuration);
      armWatchdog();
      const next = opened ? "reconnected" : "open";
      opened = true;
      setStatus(next);
    };
    current.onclose = event => {
      if (socket !== current) return;
      detach();
      if (event.code === 4401) {
        stopped = true;
        setStatus("unauthorized");
        return;
      }
      reconnect();
    };
    current.onerror = disconnect;
    current.onmessage = ({ data }) => {
      if (socket !== current) return;
      if (watchdogTimer !== undefined) armWatchdog();
      if (typeof data !== "string") return;
      let json: unknown;
      try {
        json = JSON.parse(data);
      } catch {
        return;
      }
      const parsed = eventSchema.safeParse(json);
      if (parsed.success && parsed.data.type !== "ping") onEvent(parsed.data);
    };
  }

  connect();
  return {
    close() {
      if (stopped) return;
      stopped = true;
      if (reconnectTimer !== undefined) timers.clearTimeout(reconnectTimer);
      reconnectTimer = undefined;
      detach()?.close();
      setStatus("closed");
    },
  };
}
