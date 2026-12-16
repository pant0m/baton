import { createHmac, timingSafeEqual } from "node:crypto";
export type Actor = { type: "member" | "agent"; id: string };
export type Kind = "doc" | "issue";
export type TicketScope = {
  visibility: "workspace" | "private";
  owner_user_id?: string;
  project_id?: string;
};
export type Ticket = Actor & {
  token?: string;
  /** Absent on doc tickets. */
  kind?: Kind;
  /** The id of the doc or issue the ticket admits. */
  doc: string;
  workspace: string;
  epoch: string;
  name: string;
  avatar: string;
  exp: number;
  scope?: TicketScope;
};

export const kindOf = (t: { kind?: Kind }): Kind => t.kind ?? "doc";
/** Identifies one document across epochs, for journals and limits. */
export const resourceKey = (t: { kind?: Kind; doc: string }) =>
  kindOf(t) === "doc" ? t.doc : kindOf(t) + "-" + t.doc;
/** The Hocuspocus document name. Doc rooms keep their original form. */
export const roomName = (t: { kind?: Kind; doc: string; epoch: string }) =>
  (kindOf(t) === "doc" ? "" : kindOf(t) + "/") + t.doc + "/" + t.epoch;

export function reject(reason: string, code = 4403): never {
  throw Object.assign(new Error(reason), { reason, code });
}
const uuid = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/;
export function verify(token: string, name: string, secret: string): Ticket {
  const [payload, sig, extra] = token.split(".");
  if (!payload || !sig || extra !== undefined) reject("rejected");
  const expected = createHmac("sha256", secret).update(payload).digest();
  const actual = Buffer.from(sig, "base64url");
  if (actual.length !== expected.length || !timingSafeEqual(expected, actual))
    reject("rejected");
  const t: Ticket = JSON.parse(Buffer.from(payload, "base64url").toString());
  if (
    !uuid.test(t.workspace) ||
    !uuid.test(t.doc) ||
    !uuid.test(t.epoch) ||
    !uuid.test(t.id) ||
    t.id === "00000000-0000-0000-0000-000000000000" ||
    t.type !== "member" ||
    (t.kind !== undefined && t.kind !== "issue")
  )
    reject("rejected");
  if (
    t.scope !== undefined &&
    (typeof t.scope !== "object" ||
      t.scope === null ||
      (t.scope.visibility !== "workspace" && t.scope.visibility !== "private") ||
      (t.scope.owner_user_id !== undefined && !uuid.test(t.scope.owner_user_id)) ||
      (t.scope.project_id !== undefined && !uuid.test(t.scope.project_id)))
  )
    reject("rejected");
  if (!Number.isFinite(t.exp) || t.exp * 1000 <= Date.now())
    reject("ticket_expired", 4401);
  const kind = name.startsWith("issue/") ? "issue" : "doc";
  const [doc, epoch] = name.slice(kind === "doc" ? 0 : 6).split("/");
  if (doc !== t.doc || kind !== kindOf(t)) reject("rejected");
  if (epoch !== t.epoch || name !== roomName(t)) reject("stale_epoch", 4409);
  return { ...t, token };
}
