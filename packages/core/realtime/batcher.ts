import type { RealtimeEvent, RealtimeTimers } from "./socket";

export function createRealtimeBatcher({
  apply, delayMs = 100, timers = globalThis,
}: {
  apply: (events: readonly RealtimeEvent[]) => void;
  delayMs?: number;
  timers?: RealtimeTimers;
}): { push(event: RealtimeEvent): void; flush(): void; dispose(): void } {
  let pending: RealtimeEvent[] = [];
  let timer: ReturnType<RealtimeTimers["setTimeout"]> | undefined;
  let disposed = false;

  function takePending() {
    if (timer !== undefined) timers.clearTimeout(timer);
    timer = undefined;
    const events = pending;
    pending = [];
    return events;
  }

  function flush() {
    const events = takePending();
    if (events.length > 0) apply(events);
  }

  return {
    push(event) {
      if (disposed) return;
      pending.push(event);
      timer ??= timers.setTimeout(() => {
        timer = undefined;
        flush();
      }, delayMs);
    },
    flush,
    dispose() {
      disposed = true;
      takePending();
    },
  };
}
