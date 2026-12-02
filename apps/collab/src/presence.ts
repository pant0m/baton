import * as Y from "yjs";
import {
  Awareness,
  applyAwarenessUpdate,
  encodeAwarenessUpdate,
} from "y-protocols/awareness";

type Agent = { id: string; type: "agent"; name: string; avatar: string };
type Entry = { source: Awareness; timeout?: NodeJS.Timeout };
const rooms = new WeakMap<Awareness, Map<string, Entry>>();

export function showAgent(target: Awareness, user: Agent) {
  let entries = rooms.get(target);
  if (!entries) {
    const room = new Map<string, Entry>();
    rooms.set(target, room);
    target.once("destroy", () => {
      for (const entry of room.values()) {
        clearTimeout(entry.timeout);
        entry.source.doc.destroy();
      }
      room.clear();
    });
    entries = room;
  }
  const entry = entries.get(user.id) ?? { source: new Awareness(new Y.Doc()) };
  entries.set(user.id, entry);
  const publish = () =>
    applyAwarenessUpdate(
      target,
      encodeAwarenessUpdate(entry.source, [entry.source.clientID]),
      null,
    );
  entry.source.setLocalState({ user });
  publish();
  clearTimeout(entry.timeout);
  entry.timeout = setTimeout(() => {
    entry.source.setLocalState(null);
    publish();
    entries.delete(user.id);
    entry.source.doc.destroy();
  }, 3000);
}

function position(value: unknown) {
  if (!value || typeof value !== "object") return null;
  const p = value as Record<string, unknown>;
  const itemId = (value: unknown) => {
    if (!value || typeof value !== "object") return null;
    const { client, clock } = value as { client: number; clock: number };
    return [client, clock].every(
      (n) => Number.isInteger(n) && n >= 0 && n <= 0xffffffff,
    )
      ? { client, clock }
      : null;
  };
  const type = itemId(p.type),
    item = itemId(p.item);
  if (!type && p.tname !== "body") return null;
  return {
    type,
    tname: type ? null : "body",
    item,
    assoc: typeof p.assoc === "number" ? Math.sign(p.assoc) : 0,
  };
}

export function cursorState(value: unknown) {
  if (!value || typeof value !== "object") return null;
  const cursor = value as Record<string, unknown>;
  const anchor = position(cursor.anchor),
    head = position(cursor.head);
  return anchor && head ? { anchor, head } : null;
}
