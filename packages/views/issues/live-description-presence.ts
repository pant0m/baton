import { useSyncExternalStore } from "react";
import type { LiveVisitor } from "../shared/live-sessions";

// Who is in each issue's description session. The editor and the header chip
// sit far apart in the issue page, and presence changes with every cursor move,
// so the chip subscribes to this small store instead of rerendering the page.
const visitors = new Map<string, readonly LiveVisitor[]>();
const listeners = new Set<() => void>();
const none: readonly LiveVisitor[] = [];

export function setLiveDescriptionVisitors(issueId: string, next: readonly LiveVisitor[] | undefined) {
  if (next?.length) visitors.set(issueId, next);
  else if (!visitors.delete(issueId)) return;
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function useLiveDescriptionVisitors(issueId: string): readonly LiveVisitor[] {
  return useSyncExternalStore(subscribe, () => visitors.get(issueId) ?? none, () => none);
}
