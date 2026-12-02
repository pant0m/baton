import { afterAll, afterEach, beforeAll, describe, expect, test } from "vitest";
import { spawn, type ChildProcess } from "node:child_process";
import { once } from "node:events";
import { createHmac } from "node:crypto";
import {
  HocuspocusProvider,
  type onCloseParameters,
} from "@hocuspocus/provider";
import * as Y from "yjs";
import { markdown } from "../src/body";

const api = process.env.LIVE_API,
  workspace = process.env.LIVE_WS!,
  pat = process.env.LIVE_PAT!,
  other = process.env.LIVE_OTHER!;
const clients = new Set<HocuspocusProvider>();
let sidecar: ChildProcess;
const delay = (ms: number) => new Promise((r) => setTimeout(r, ms));
async function eventually(check: () => boolean | Promise<boolean>) {
  for (let i = 0; i < 120; i++) {
    if (await check()) return;
    await delay(40);
  }
  throw new Error("condition timed out");
}
async function apiCall(
  method: string,
  path: string,
  body?: unknown,
  token = pat,
  status = 200,
) {
  const response = await fetch(api + path, {
    method,
    headers: {
      "X-Workspace-ID": workspace,
      Authorization: "Bearer " + token,
      "Content-Type": "application/json",
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const raw = await response.text();
  if (response.status !== status)
    throw new Error(
      method +
        " " +
        path +
        " expected " +
        status +
        " got " +
        response.status +
        " " +
        raw.slice(0, 150),
    );
  return raw ? JSON.parse(raw) : null;
}
const create = async (content = "first\n\nsecond\n\nlast") =>
  (await apiCall("POST", "/api/docs", { title: "Live", content }, pat, 201))
    .id as string;
const ticket = (id: string, token = pat) =>
  apiCall("POST", "/api/docs/" + id + "/collab-ticket", {}, token);
async function connect(
  id: string,
  member = pat,
  transform?: (value: string) => string,
  name?: string,
  refuse?: string,
) {
  const grant = await ticket(id, member);
  let failure = "";
  const p = new HocuspocusProvider({
    url: api!.replace("http", "ws") + "/api/collab",
    name: name ?? id + "/" + grant.epoch,
    token: transform
      ? transform(grant.ticket)
      : async () => (await ticket(id, member)).ticket,
    onAuthenticationFailed: ({ reason }) => {
      failure = reason;
    },
  });
  clients.add(p);
  await eventually(() => p.synced || Boolean(failure));
  if (refuse) expect(failure).toBe(refuse);
  else expect(failure).toBe("");
  return p;
}
function text(p: HocuspocusProvider, i: number) {
  const block = p.document.getXmlFragment("body").get(i) as Y.XmlElement;
  return block.get(0) as Y.XmlText;
}
function drop(p: HocuspocusProvider) {
  p.destroy();
  p.document.destroy();
  clients.delete(p);
}
function resign(
  token: string,
  changes: Record<string, unknown>,
  secret = process.env.BATON_COLLAB_SECRET!,
) {
  const t = JSON.parse(
    Buffer.from(token.split(".")[0]!, "base64url").toString(),
  );
  const payload = Buffer.from(JSON.stringify({ ...t, ...changes })).toString(
    "base64url",
  );
  return (
    payload +
    "." +
    createHmac("sha256", secret).update(payload).digest("base64url")
  );
}
async function start() {
  sidecar = spawn(process.execPath, ["dist/collab.cjs"], {
    stdio: "inherit",
    env: {
      ...process.env,
      BATON_COLLAB_MAX_CONNECTIONS: "2",
      BATON_COLLAB_MAX_DOCS: "1",
    },
  });
  await eventually(async () => {
    try {
      return (await fetch(process.env.BATON_COLLAB_URL!)).status === 403;
    } catch {
      return false;
    }
  });
}
async function stop(signal: NodeJS.Signals) {
  if (sidecar?.exitCode !== null || sidecar.signalCode) return;
  const exited = once(sidecar, "exit");
  sidecar.kill(signal);
  await exited;
}

describe.skipIf(!api)("live Go and Node processes", () => {
  beforeAll(async () => {
    await start();
    await eventually(async () => {
      try {
        return (await fetch(api + "/health")).ok;
      } catch {
        return false;
      }
    });
  });
  afterEach(async () => {
    for (const p of clients) drop(p);
    await delay(200);
  });
  afterAll(async () => {
    await stop("SIGTERM");
  });
  test("simultaneous paragraph and character edits converge and persist", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    text(a, 0).insert(1, "A");
    text(b, 1).insert(1, "B");
    text(a, 2).insert(1, "C");
    text(b, 2).insert(1, "D");
    await eventually(
      () =>
        markdown(a.document) === markdown(b.document) &&
        ["A", "B", "C", "D"].every((s) => markdown(a.document).includes(s)),
    );
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      markdown(a.document),
    );
  });
  test("agent patch preserves block identity and follows typing in its own revision", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    const first = a.document.getXmlFragment("body").get(0);
    text(a, 0).insert(0, "typing ");
    await eventually(() => markdown(b.document).startsWith("typing"));
    const updated = await apiCall(
      "POST",
      "/api/docs/" + id + "/edit",
      { old: "last", new: "agent" },
      process.env.LIVE_AGENT!,
    );
    expect(updated.revision).toBe(3);
    await eventually(() => markdown(a.document).endsWith("agent"));
    expect(a.document.getXmlFragment("body").get(0)).toBe(first);
    expect(
      (await apiCall("GET", "/api/docs/" + id + "/revisions/2")).content,
    ).toBe("typing first\n\nsecond\n\nlast");
  });
  test("block authors and contributors match separate writers", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    text(a, 0).insert(0, "A");
    text(b, 1).insert(0, "B");
    await eventually(
      () =>
        markdown(a.document) === markdown(b.document) &&
        markdown(a.document).includes("B"),
    );
    const d = await apiCall("GET", "/api/docs/" + id);
    expect(d.block_authors[0].id).not.toBe(d.block_authors[1].id);
    expect(d.block_authors[1].id).toBe(process.env.LIVE_OTHER_ID);
    const history = await apiCall("GET", "/api/docs/" + id + "/revisions");
    expect(
      history.revisions[0].contributors.map((x: { id: string }) => x.id).sort(),
    ).toEqual(
      d.block_authors
        .slice(0, 2)
        .map((x: { id: string }) => x.id)
        .sort(),
    );
  });
  test("SIGKILL and direct API write recover pending edits exactly once", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    text(a, 0).insert(0, "saved ");
    await eventually(() => markdown(b.document).includes("saved"));
    await apiCall("GET", "/api/docs/" + id);
    text(b, 1).insert(0, "pending ");
    await eventually(() => markdown(a.document).includes("pending"));
    await stop("SIGKILL");
    drop(a);
    drop(b);
    const direct = await apiCall("POST", "/api/docs/" + id + "/edit", {
      old: "last",
      new: "direct",
    });
    expect(direct.content).not.toContain("pending");
    await start();
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      "saved first\n\npending second\n\ndirect",
    );
    const c = await connect(id);
    expect(markdown(c.document)).toBe(
      "saved first\n\npending second\n\ndirect",
    );
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      markdown(c.document),
    );
  });
  test("stale epoch is refused and a fresh document synchronizes once", async () => {
    const id = await create(),
      old = await connect(id);
    const oldName = old.configuration.name;
    let reason = "";
    old.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    expect(
      (await fetch(process.env.LIVE_RESET + "?id=" + id, { method: "POST" }))
        .status,
    ).toBe(204);
    const fresh = await connect(id, other);
    await eventually(() => reason === "stale_epoch");
    drop(old);
    drop(fresh);
    await connect(id, pat, undefined, oldName, "stale_epoch");
    const a = await connect(id);
    expect(markdown(a.document)).toBe("first\n\nsecond\n\nlast");
  });
  test("bad signature, wrong document and expired ticket are refused", async () => {
    const id = await create();
    for (const [reason, transform] of [
      ["rejected", (v: string) => resign(v, {}, "wrong-secret")],
      ["rejected", (v: string) => resign(v, { doc: crypto.randomUUID() })],
      ["ticket_expired", (v: string) => resign(v, { exp: 0 })],
    ] as const) {
      drop(await connect(id, pat, transform, undefined, reason));
    }
  });
  test("unrenewable ticket disconnects at expiry", async () => {
    const id = await create(),
      a = await connect(id, pat, (v) =>
        resign(v, { exp: Math.floor(Date.now() / 1000) + 2 }),
      );
    let reason = "";
    a.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    await eventually(() => reason === "ticket_expired");
  });
  test("presence identity comes from the ticket", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    b.setAwarenessField("user", {
      name: "wrong",
      avatar: "wrong",
      id: "wrong",
    });
    await eventually(
      () =>
        a.awareness?.getStates().get(b.document.clientID)?.user?.id ===
        process.env.LIVE_OTHER_ID,
    );
    const visible = a.awareness!.getStates().get(b.document.clientID)!.user;
    expect(visible.name).not.toBe("wrong");
    expect(visible.avatar).not.toBe("wrong");
  });
  test("private project denies ticket to a workspace outsider", async () => {
    const project = await apiCall(
      "POST",
      "/api/projects",
      { name: "Private ticket", visibility: "private" },
      pat,
      201,
    );
    const d = await apiCall(
      "POST",
      "/api/docs",
      { title: "Private", project_id: project.id },
      pat,
      201,
    );
    expect((await ticket(d.id)).enabled).toBe(true);
    await apiCall(
      "POST",
      "/api/docs/" + d.id + "/collab-ticket",
      {},
      other,
      404,
    );
  });
  test("private listener authenticates and public listener has no internal routes", async () => {
    const path = "/internal/docs/" + (await create()) + "/load";
    expect(
      (
        await fetch(process.env.BATON_COLLAB_INTERNAL_URL + path, {
          method: "POST",
        })
      ).status,
    ).toBe(403);
    expect(
      (
        await fetch(api + path, {
          method: "POST",
          headers: { "X-Collab-Secret": process.env.BATON_COLLAB_SECRET! },
        })
      ).status,
    ).toBe(404);
  });
  test("doc get flushes pending typing and stale restore refuses", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    text(a, 0).insert(0, "new ");
    await eventually(() => markdown(b.document).startsWith("new"));
    const doc = await apiCall("GET", "/api/docs/" + id);
    expect(doc.content).toBe(markdown(a.document));
    const error = await apiCall(
      "POST",
      "/api/docs/" + id + "/rollback",
      { expected_revision: 1, target_revision: 1 },
      pat,
      409,
    );
    expect(error.error.code).toBe("revision_conflict");
  });
  test("size, visitor and workspace limits are distinguishable", async () => {
    expect((await ticket(process.env.LIVE_LARGE!)).enabled).toBe(false);
    const id = await create();
    await connect(id);
    await connect(id);
    await connect(id, pat, undefined, undefined, "visitor_limit");
    await connect(
      await create(),
      other,
      undefined,
      undefined,
      "workspace_limit",
    );
  });
  test("opening without editing creates no revision", async () => {
    const id = await create(),
      a = await connect(id);
    drop(a);
    expect((await apiCall("GET", "/api/docs/" + id)).revision).toBe(1);
  });
  test("removed member loses presence and access", async () => {
    const id = await create(),
      a = await connect(id, other);
    const owner = await connect(id);
    text(a, 0).insert(0, "before removal ");
    await eventually(() =>
      markdown(owner.document).startsWith("before removal "),
    );
    let reason = "";
    a.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    await apiCall(
      "DELETE",
      "/api/members/" + process.env.LIVE_OTHER_ID,
      undefined,
      pat,
      204,
    );
    await eventually(() => reason === "rejected");
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      markdown(owner.document),
    );
    await apiCall("POST", "/api/docs/" + id + "/collab-ticket", {}, other, 403);
  });
});
