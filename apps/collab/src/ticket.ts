import { createHmac, timingSafeEqual } from "node:crypto";
export type Actor = { type: "member" | "agent"; id: string };
export type Ticket = Actor & {
  token?: string;
  doc: string;
  workspace: string;
  epoch: string;
  name: string;
  avatar: string;
  exp: number;
};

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
    t.type !== "member"
  )
    reject("rejected");
  if (!Number.isFinite(t.exp) || t.exp * 1000 <= Date.now())
    reject("ticket_expired", 4401);
  const [doc, epoch] = name.split("/");
  if (doc !== t.doc) reject("rejected");
  if (epoch !== t.epoch || name !== doc + "/" + epoch)
    reject("stale_epoch", 4409);
  return { ...t, token };
}
