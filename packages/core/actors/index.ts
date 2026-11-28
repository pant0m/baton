/**
 * Actor keys encode an actor reference as `"<kind>:<id>"`, the form used by `<select>` option values, issue list
 * filters (`assignee`, `creator`), and roster sets. This module is the only place that knows the separator.
 */
export const ACTOR_KINDS = ["member", "agent", "squad"] as const;
export type ActorKind = (typeof ACTOR_KINDS)[number];
export type ActorKey<K extends string = ActorKind> = `${K}:${string}`;
export type ActorRef<K extends string = ActorKind> = { type: K; id: string };

const SEPARATOR = ":";

export function encodeActorKey<const K extends string>(type: K, id: string): ActorKey<K> {
  return `${type}${SEPARATOR}${id}`;
}

/** Encodes an optional actor, returning `""` (the empty option value) when there is no actor or no ID. */
export function actorKeyOf(actor: { type: string; id: string | null } | null | undefined): string {
  return actor?.id ? encodeActorKey(actor.type, actor.id) : "";
}

/**
 * Decodes an actor key, accepting only the given kinds. Returns `null` for empty, malformed, or other-kind keys.
 * The ID keeps any further separators, so `"agent:a:b"` decodes to the agent `"a:b"`.
 */
export function decodeActorKey<const K extends ActorKind = ActorKind>(
  value: string,
  kinds: readonly K[] = ACTOR_KINDS as unknown as readonly K[],
): ActorRef<K> | null {
  const separator = value.indexOf(SEPARATOR);
  if (separator === -1) return null;
  const type = value.slice(0, separator);
  const id = value.slice(separator + 1);
  return id && (kinds as readonly string[]).includes(type) ? { type: type as K, id } : null;
}

/** Whether a key names an actor of the given kind, such as a squad assignee filter. */
export function isActorKeyOfKind(value: string | undefined, kind: ActorKind): boolean {
  return value !== undefined && decodeActorKey(value, [kind]) !== null;
}
