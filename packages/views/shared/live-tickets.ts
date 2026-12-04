import type { ApiClient } from "@baton/core";

/** What a live session edits: a doc body or an issue description. */
export type LiveKind = "doc" | "issue";
export type LiveScope = { workspaceId: string; kind: LiveKind; id: string };
export type LiveGrant = Awaited<ReturnType<ApiClient["docCollabTicket"]>>;

/** A prefetched answer is used to open a session only while this fresh. */
const TICKET_MAX_AGE_MS = 30_000;
/** A ticket this close to expiry is not used for a new join. */
const TICKET_MARGIN_MS = 60_000;

type Entry = { at: number; promise: Promise<LiveGrant>; value?: LiveGrant };
const tickets = new Map<string, Entry>();
export const liveKey = (scope: LiveScope) =>
  scope.workspaceId + "\n" + scope.kind + "\n" + scope.id;

export function liveTicketUsable(grant: LiveGrant, now = Date.now()) {
  return !grant.enabled || grant.expires_at * 1000 - now > TICKET_MARGIN_MS;
}

/** Fetches a ticket ahead of opening, e.g. on hover, unless one is on its way. */
export function prefetchLiveTicket(
  scope: LiveScope,
  request: () => Promise<LiveGrant>,
): void {
  const key = liveKey(scope);
  const cached = tickets.get(key);
  if (cached && Date.now() - cached.at < TICKET_MAX_AGE_MS) return;
  const entry: Entry = { at: Date.now(), promise: request() };
  tickets.set(key, entry);
  entry.promise.then(
    (value) => {
      entry.value = value;
    },
    () => {
      if (tickets.get(key) === entry) tickets.delete(key);
    },
  );
  setTimeout(() => {
    if (tickets.get(key) === entry) tickets.delete(key);
  }, TICKET_MAX_AGE_MS);
}

/** Takes a prefetched ticket once; a session moves on from its grant. */
export function takeLiveTicket(scope: LiveScope): LiveGrant | undefined {
  const key = liveKey(scope);
  const entry = tickets.get(key);
  tickets.delete(key);
  if (!entry?.value || Date.now() - entry.at >= TICKET_MAX_AGE_MS) return;
  return liveTicketUsable(entry.value) ? entry.value : undefined;
}

type Purge = (match: (scope: LiveScope) => boolean) => void;
const purgers = new Set<Purge>();

/** The session registry is loaded on demand and registers itself here. */
export function onLivePurge(purge: Purge): () => void {
  purgers.add(purge);
  return () => purgers.delete(purge);
}

/** Drops prefetched tickets and warm sessions, for deletes, workspace switches and sign-out. */
export function purgeLive(match: (scope: LiveScope) => boolean = () => true) {
  for (const key of [...tickets.keys()]) {
    const [workspaceId, kind, id] = key.split("\n") as [string, LiveKind, string];
    if (match({ workspaceId, kind, id })) tickets.delete(key);
  }
  for (const purge of purgers) purge(match);
}
