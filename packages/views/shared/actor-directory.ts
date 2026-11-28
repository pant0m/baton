import type { Member } from "@baton/core";

type KeyOf<T> = (item: T) => string;

// Query results are immutable arrays that keep their identity until refetched, so each list is indexed once per key
// function and the index is dropped together with the list.
const indexes = new WeakMap<readonly object[], Map<KeyOf<never>, ReadonlyMap<string, unknown>>>();

/** A Map index of `items` by `keyOf`; the first item wins on duplicate keys, matching `Array.prototype.find`. */
export function indexBy<T extends object>(items: readonly T[], keyOf: KeyOf<T>): ReadonlyMap<string, T> {
  let byKey = indexes.get(items);
  if (!byKey) indexes.set(items, byKey = new Map());
  const cached = byKey.get(keyOf as KeyOf<never>);
  if (cached) return cached as ReadonlyMap<string, T>;
  const index = new Map<string, T>();
  for (const item of items) {
    const key = keyOf(item);
    if (!index.has(key)) index.set(key, item);
  }
  byKey.set(keyOf as KeyOf<never>, index);
  return index;
}

const entityId = (item: { id: string }) => item.id;
const memberUserId = (member: Member) => member.userId;

/** Looks up an agent, squad, runtime or other entity by its `id`. */
export function findById<T extends { id: string }>(items: readonly T[] | undefined, id: string | null | undefined): T | undefined {
  return items && id != null ? indexBy<T>(items, entityId).get(id) : undefined;
}

export function findMember(members: readonly Member[] | undefined, userId: string | null | undefined): Member | undefined {
  return members && userId != null ? indexBy(members, memberUserId).get(userId) : undefined;
}
