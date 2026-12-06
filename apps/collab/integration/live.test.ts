import { afterAll, afterEach, beforeAll, describe, expect, test } from "vitest";
import { spawn, type ChildProcess } from "node:child_process";
import { chmodSync, existsSync, readFileSync, readdirSync } from "node:fs";
import { once } from "node:events";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { createHmac } from "node:crypto";
import {
  HocuspocusProvider,
  HocuspocusProviderWebsocket,
  type onCloseParameters,
} from "@hocuspocus/provider";
import * as Y from "yjs";
import { markdown, patch } from "../src/body";

const api = process.env.LIVE_API,
  workspace = process.env.LIVE_WS!,
  pat = process.env.LIVE_PAT!,
  other = process.env.LIVE_OTHER!;
const clients = new Set<HocuspocusProvider>();
let sidecar: ChildProcess;
const delay = (ms: number) => new Promise((r) => setTimeout(r, ms));
async function eventually(
  check: () => boolean | Promise<boolean>,
  timeout = 4800,
) {
  const deadline = performance.now() + timeout;
  while (performance.now() < deadline) {
    if (await check()) return;
    await delay(40);
  }
  throw new Error("condition timed out");
}
async function apiCall(
  method: string,
  path: string,
  body?: unknown,
  token: string | null = pat,
  status = 200,
) {
  const response = await fetch(api + path, {
    method,
    headers: {
      "X-Workspace-ID": workspace,
      ...(token === null
        ? { Cookie: process.env.LIVE_COOKIE!, "X-CSRF-Token": process.env.LIVE_CSRF! }
        : { Authorization: "Bearer " + token }),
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
  await eventually(() => p.synced || Boolean(failure), 8000);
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
async function start(
  internalURL = process.env.BATON_COLLAB_INTERNAL_URL,
  limits: Record<string, string> = {},
) {
  sidecar = spawn(process.execPath, ["dist/collab.cjs"], {
    stdio: "inherit",
    env: {
      ...process.env,
      BATON_COLLAB_INTERNAL_URL: internalURL,
      BATON_COLLAB_MAX_CONNECTIONS: "2",
      BATON_COLLAB_MAX_DOCS: "1",
      ...limits,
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
  test("one connection carries several docs and archiving one leaves the other open", async () => {
    await stop("SIGTERM");
    await start(undefined, { BATON_COLLAB_MAX_DOCS: "4" });
    const socket = new HocuspocusProviderWebsocket({
      url: api!.replace("http", "ws") + "/api/collab",
    });
    try {
      const ids = [await create("alpha"), await create("beta")];
      const closed: string[] = [];
      const providers = await Promise.all(
        ids.map(async (id, index) => {
          const grant = await ticket(id);
          const p = new HocuspocusProvider({
            websocketProvider: socket,
            name: id + "/" + grant.epoch,
            token: async () => (await ticket(id)).ticket,
            onClose: ({ event }) => {
              closed[index] = event.reason;
            },
          });
          p.attach();
          clients.add(p);
          return p;
        }),
      );
      await eventually(() => providers.every((p) => p.synced), 8000);
      expect(providers.map((p) => markdown(p.document))).toEqual([
        "alpha",
        "beta",
      ]);
      await apiCall("PATCH", "/api/docs/" + ids[0], {
        expected_revision: 1,
        archived: true,
      });
      await eventually(() => closed[0] === "archived");
      text(providers[1]!, 0).insert(0, "still ");
      await eventually(() => providers[1]!.unsyncedChanges === 0);
      expect(closed[1]).toBeUndefined();
      expect((await apiCall("GET", "/api/docs/" + ids[1])).content).toBe(
        "still beta",
      );
    } finally {
      for (const p of clients) drop(p);
      socket.destroy();
      await stop("SIGTERM");
      await start();
    }
  });
  test("an issue description is edited live next to a doc and API edits merge into it", async () => {
    await stop("SIGTERM");
    await start(undefined, { BATON_COLLAB_MAX_DOCS: "4" });
    const socket = new HocuspocusProviderWebsocket({
      url: api!.replace("http", "ws") + "/api/collab",
    });
    try {
      const issue = await apiCall(
        "POST",
        "/api/issues",
        { title: "Live issue", description: "first\n\nsecond" },
        pat,
        201,
      );
      const doc = await create("alpha");
      const issueGrant = await apiCall(
        "POST",
        "/api/issues/" + issue.id + "/collab-ticket",
        {},
      );
      const docGrant = await ticket(doc);
      const join = (name: string, renew: () => Promise<string>) => {
        const p = new HocuspocusProvider({
          websocketProvider: socket,
          name,
          token: renew,
        });
        p.attach();
        clients.add(p);
        return p;
      };
      const live = join(
        "issue/" + issue.id + "/" + issueGrant.epoch,
        async () =>
          (await apiCall("POST", "/api/issues/" + issue.id + "/collab-ticket", {}))
            .ticket,
      );
      const other = join(doc + "/" + docGrant.epoch, async () => (await ticket(doc)).ticket);
      await eventually(() => live.synced && other.synced, 8000);
      expect(markdown(live.document)).toBe("first\n\nsecond");
      text(live, 0).insert(0, "typed ");
      await eventually(() => live.unsyncedChanges === 0);
      // Reading the issue saves pending typing first.
      expect((await apiCall("GET", "/api/issues/" + issue.id)).description).toBe(
        "typed first\n\nsecond",
      );
      const edited = await apiCall(
        "PATCH",
        "/api/issues/" + issue.id + "/description",
        { old_text: "second", new_text: "second by API" },
      );
      expect(edited.description).toBe("typed first\n\nsecond by API");
      await eventually(
        () => markdown(live.document) === "typed first\n\nsecond by API",
      );
      expect(markdown(other.document)).toBe("alpha");
    } finally {
      for (const p of clients) drop(p);
      socket.destroy();
      await stop("SIGTERM");
      await start();
    }
  });
  test("first join keeps BOM and UTF-8 author ranges", async () => {
    const id = await create("\uFEFF甲\n\n乙"),
      b = await connect(id, other);
    expect(markdown(b.document)).toBe("\uFEFF甲\n\n乙");
    text(b, 1).insert(0, "B");
    await eventually(() => b.unsyncedChanges === 0);
    const d = await apiCall("GET", "/api/docs/" + id);
    expect(d.content).toBe("\uFEFF甲\n\nB乙");
    expect(d.block_authors[0]).toMatchObject({ start: 0, end: 8 });
    expect(d.block_authors[0].id).not.toBe(process.env.LIVE_OTHER_ID);
    expect(d.block_authors[1]).toMatchObject({
      start: 8,
      end: 12,
      id: process.env.LIVE_OTHER_ID,
    });
  });
  test("rewriting the first block to match the second keeps the actual writer", async () => {
    const id = await create("foo\n\nbar"),
      a = await connect(id, other);
    a.document.transact(() => {
      text(a, 0).delete(0, 3);
      text(a, 0).insert(0, "bar");
    });
    await eventually(() => a.unsyncedChanges === 0);
    const d = await apiCall("GET", "/api/docs/" + id);
    expect(d.content).toBe("bar\n\nbar");
    expect(d.block_authors[0].id).toBe(process.env.LIVE_OTHER_ID);
    expect(d.block_authors[1].id).not.toBe(process.env.LIVE_OTHER_ID);
  });
  test("NUL input is refused before relay and cannot delay member removal", async () => {
    const project = await apiCall(
      "POST",
      "/api/projects",
      { name: "NUL body", visibility: "private" },
      pat,
      201,
    );
    const member = process.env.LIVE_OTHER_ID;
    await apiCall(
      "POST",
      "/api/projects/" + project.id + "/members",
      { user_id: member, role: "member" },
      pat,
      201,
    );
    const { id } = await apiCall(
      "POST",
      "/api/docs",
      { title: "Body", content: "hello", project_id: project.id },
      pat,
      201,
    );
    const a = await connect(id),
      b = await connect(id, other);
    let reason = "",
      leaked = false;
    a.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    b.document.on("update", () => {
      leaked ||= markdown(b.document) !== "hello";
    });
    text(a, 0).insert(0, "\0");
    await eventually(() => !!reason || leaked);
    expect(reason).toBe("rejected");
    expect(leaked).toBe(false);
    const start = performance.now();
    await apiCall(
      "DELETE",
      "/api/projects/" + project.id + "/members/" + member,
      undefined,
      pat,
      204,
    );
    expect(performance.now() - start).toBeLessThan(5000);
  });
  test("SIGKILL followed by revocation saves the two original authors", async () => {
    const project = await apiCall(
      "POST",
      "/api/projects",
      { name: "Restart", visibility: "private" },
      pat,
      201,
    );
    const member = process.env.LIVE_OTHER_ID;
    await apiCall(
      "POST",
      "/api/projects/" + project.id + "/members",
      { user_id: member, role: "member" },
      pat,
      201,
    );
    const { id } = await apiCall(
      "POST",
      "/api/docs",
      { title: "Mixed", content: "one\n\ntwo", project_id: project.id },
      pat,
      201,
    );
    const a = await connect(id),
      b = await connect(id, other);
    const statusURL = process.env.LIVE_RESET + "/save-status";
    await fetch(statusURL + "?code=503");
    try {
      text(a, 0).insert(0, "A ");
      await eventually(() => markdown(b.document).startsWith("A "));
      text(b, 1).insert(0, "B ");
      await eventually(() => markdown(a.document).includes("B two"));
      await apiCall("GET", "/api/docs/" + id);
      expect(Number(await (await fetch(statusURL)).text())).toBeGreaterThan(0);
      await stop("SIGKILL");
      drop(a);
      drop(b);
      expect((await fetch(process.env.LIVE_RESET + "/restart-go")).status).toBe(
        204,
      );
      await eventually(async () => {
        try {
          return (await fetch(api + "/health")).ok;
        } catch {
          return false;
        }
      });

      await apiCall(
        "DELETE",
        "/api/projects/" + project.id + "/members/" + member,
        undefined,
        pat,
        204,
      );
    } finally {
      await fetch(statusURL + "?code=0");
      if (sidecar.signalCode || sidecar.exitCode !== null) await start();
    }
    expect(markdown((await connect(id)).document)).toBe("A one\n\nB two");
    const saved = await apiCall("GET", "/api/docs/" + id);
    expect(saved.block_authors[1].id).toBe(member);
    await apiCall("POST", "/api/docs/" + id + "/collab-ticket", {}, other, 404);
  });
  test("permanent refusal keeps the draft accessible and reopening retries it", async () => {
    const id = await create("hello"),
      a = await connect(id);
    const epoch = a.configuration.name.split("/")[1];
    const statusURL = process.env.LIVE_RESET + "/save-status";
    let reason = "";
    a.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    await fetch(statusURL + "?code=400");
    try {
      text(a, 0).insert(0, "kept ");
      await eventually(() => a.unsyncedChanges === 0);
      await apiCall("GET", "/api/docs/" + id);
      await eventually(() => reason === "rejected");
      drop(a);
      const draft = await fetch(
        api + "/api/docs/" + id + "/recovered-drafts/" + epoch,
        {
          headers: {
            "X-Workspace-ID": workspace,
            Authorization: "Bearer " + pat,
          },
        },
      );
      expect(await draft.text()).toBe("kept hello");
      await delay(250);
      expect(Number(await (await fetch(statusURL)).text())).toBe(1);
    } finally {
      await fetch(statusURL + "?code=0");
    }
    expect(markdown((await connect(id)).document)).toBe("kept hello");
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      "kept hello",
    );
  });
  test("a deleted doc's accepted draft is recovered only on the private volume", async () => {
    const id = await create("hello"),
      a = await connect(id),
      b = await connect(id, other);
    const epoch = a.configuration.name.split("/")[1];
    text(a, 0).insert(0, "kept ");
    await eventually(() => markdown(b.document) === "kept hello");
    await stop("SIGKILL");
    drop(a);
    drop(b);
    try {
      await apiCall("DELETE", "/api/docs/" + id, undefined, pat, 403);
      await apiCall("DELETE", "/api/docs/" + id, undefined, null);
    } finally {
      await start();
    }
    const dir = process.env.BATON_COLLAB_STATE_DIR,
      file = [workspace, id, epoch].join("_") + ".json";
    expect(existsSync(dir + "/" + file)).toBe(false);
    const archived = readdirSync(dir + "/recovery").find(
      (name) =>
        name.startsWith(file.slice(0, -5) + "_") && name.endsWith(".md"),
    );
    expect(readFileSync(dir + "/recovery/" + archived, "utf8")).toBe(
      "kept hello",
    );
    await apiCall(
      "GET",
      "/api/docs/" + id + "/recovered-drafts/" + epoch,
      undefined,
      pat,
      404,
    );
  });
  test("journal write failure refuses input before another provider sees it", async () => {
    const dir = process.env.BATON_COLLAB_STATE_DIR!;
    const id = await create("hello"),
      a = await connect(id),
      b = await connect(id, other);
    let reason = "",
      leaked = false;
    a.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    b.document.on("update", () => {
      leaked ||= markdown(b.document) !== "hello";
    });
    try {
      chmodSync(dir, 0o500);
      text(a, 0).insert(0, "X");
      await eventually(() => !!reason || leaked);
      expect(reason).toBe("rejected");
      expect(leaked).toBe(false);
    } finally {
      chmodSync(dir, 0o700);
    }
    drop(a);
    drop(b);
    await stop("SIGKILL");
    await start();
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe("hello");
  });
  test("sidecar refuses a short shared secret at startup", async () => {
    const child = spawn(process.execPath, ["dist/collab.cjs"], {
      env: {
        ...process.env,
        BATON_COLLAB_PORT: "0",
        BATON_COLLAB_SECRET: "a".repeat(31),
      },
      stdio: ["ignore", "ignore", "pipe"],
    });
    let message = "";
    child.stderr.on("data", (bytes) => {
      message += bytes;
    });
    try {
      await eventually(() => child.exitCode !== null);
      expect(message).toContain("BATON_COLLAB_SECRET");
      expect(message).toContain("32");
    } finally {
      if (child.exitCode === null) {
        const done = once(child, "exit");
        child.kill();
        await done;
      }
    }
  });
  test("table followed by a noninitial ordered list saves its live writer", async () => {
    const id = await create("a\n| --- |\n2. item"),
      writer = await connect(id, other);
    const list = writer.document.getXmlFragment("body").get(1) as Y.XmlElement;
    const item = list.get(0) as Y.XmlElement;
    const paragraph = item.get(0) as Y.XmlElement;
    const value = paragraph.get(0) as Y.XmlText;
    writer.document.transact(() => {
      value.delete(0, value.length);
      value.insert(0, "revised");
    });
    await eventually(() => writer.unsyncedChanges === 0);
    const d = await apiCall("GET", "/api/docs/" + id);
    expect(d.content).toBe(markdown(writer.document));
    expect(d.block_authors.at(-1).id).toBe(process.env.LIVE_OTHER_ID);
  });
  test("inserted paragraph separator preserves both live writers", async () => {
    const id = await create("first\n\nsecond"),
      a = await connect(id),
      b = await connect(id, other);
    const first = a.document.getXmlFragment("body").get(0) as Y.XmlElement;
    a.document.transact(() => {
      first.setAttribute("source", "first\n");
      text(a, 0).insert(0, "测");
    });
    await eventually(() => markdown(b.document).startsWith("测"));
    text(b, 1).insert(0, "B");
    await eventually(() => markdown(a.document).includes("Bsecond"));
    const d = await apiCall("GET", "/api/docs/" + id);
    expect(d.content).toBe("测first\n\nBsecond");
    expect(d.block_authors[0].id).not.toBe(process.env.LIVE_OTHER_ID);
    expect(d.block_authors[1].id).toBe(process.env.LIVE_OTHER_ID);
  });
  test.each([524288, 1048576, 1572864, 2097150])(
    "first sync of %i bytes fits the browser deadline",
    async (size) => {
      const content = "a".repeat(size);
      const id = await create(content);
      const start = performance.now();
      const client = await connect(id);
      const elapsed = Math.round(performance.now() - start);
      console.log("first sync", size, elapsed, "ms");
      expect(elapsed).toBeLessThan(8000);
      expect(markdown(client.document) === content).toBe(true);
    },
  );
  test("oversized paste keeps the last savable body", async () => {
    const original = "a".repeat((2 << 20) - 2);
    const id = await create(original),
      writer = await connect(id),
      reader = await connect(id, other);
    let reason = "",
      leaked = false;
    reader.document.on("update", () => {
      leaked ||= markdown(reader.document) !== original;
    });
    writer.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    text(writer, 0).insert(0, "paste");
    await eventually(() => reason === "document_limit" || leaked);
    expect(leaked).toBe(false);
    expect(reason).toBe("document_limit");
    expect(markdown(writer.document).startsWith("paste")).toBe(true);
    expect((await apiCall("GET", "/api/docs/" + id)).content === original).toBe(
      true,
    );
  });
  test("retired dirty epoch yields control to the current epoch", async () => {
    const id = await create(),
      old = await connect(id);
    text(old, 0).insert(0, "pending ");
    await eventually(() => old.unsyncedChanges === 0);
    expect(
      (
        await fetch(process.env.LIVE_RESET + "?id=" + id, {
          method: "POST",
        })
      ).status,
    ).toBe(204);
    // No fresh slot exists when the old epoch tries to save.
    let reason = "";
    old.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    for (let n = 0; n < 350 && !reason; n++) await delay(100);
    expect(reason).toBe("stale_epoch");
    drop(old);
    const fresh = await connect(id, other);
    await apiCall("POST", "/api/docs/" + id + "/edit", {
      old: "last",
      new: "direct",
    });
    await eventually(() => markdown(fresh.document).endsWith("direct"));
    expect(markdown(fresh.document)).toBe("first\n\nsecond\n\ndirect");
    const drafts = await apiCall(
      "GET",
      "/api/docs/" + id + "/recovered-drafts",
      undefined,
      other,
    );
    expect(drafts).toHaveLength(1);
    expect(drafts[0].epoch).toBe(old.configuration.name.split("/")[1]);
    const response = await fetch(
      api + "/api/docs/" + id + "/recovered-drafts/" + drafts[0].id,
      {
        headers: {
          Authorization: "Bearer " + other,
          "X-Workspace-ID": workspace,
        },
      },
    );
    expect(await response.text()).toBe("pending first\n\nsecond\n\nlast");
  }, 45000);
  test("moving a live document closes its former viewer", async () => {
    const project = await apiCall(
      "POST",
      "/api/projects",
      { name: "Restricted", visibility: "private" },
      pat,
      201,
    );
    const id = await create();
    const former = await connect(id, other);
    const owner = await connect(id);
    let closed = "", code = 0, observed = 0;
    const started = performance.now();
    former.on("close", ({ event }: onCloseParameters) => {
      closed = event.reason;
      code = event.code;
      observed = performance.now() - started;
    });
    await apiCall("PATCH", "/api/docs/" + id, {
      expected_revision: 1,
      project_id: project.id,
    });
    await eventually(() => closed === "rejected");
    expect(code).toBe(1000);
    console.log("move request start to socket close (ms)", observed);
    // Input kept in the disconnected editor remains a local draft.
    text(former, 0).insert(0, "private draft ");
    text(owner, 0).insert(0, "authorized ");
    await eventually(() => owner.unsyncedChanges === 0);
    const saved = await apiCall("GET", "/api/docs/" + id);
    expect(saved.content).toBe("authorized first\n\nsecond\n\nlast");
    expect(markdown(former.document)).toBe(
      "private draft first\n\nsecond\n\nlast",
    );
    const revision = await apiCall(
      "GET",
      "/api/docs/" + id + "/revisions/" + saved.revision,
    );
    expect(revision.contributors).toEqual([
      { type: "member", id: saved.block_authors[0].id },
    ]);
  });
  test.each([
    "private",
    "remove",
    "replace lead",
    "archive",
    "delete",
  ] as const)("%s change closes affected live viewers", async (change) => {
    const project = await apiCall(
      "POST",
      "/api/projects",
      {
        name: "Access change",
        visibility: change === "private" ? "workspace" : "private",
        ...(change === "replace lead"
          ? { lead: { type: "member", id: process.env.LIVE_OTHER_ID } }
          : {}),
      },
      pat,
      201,
    );
    if (change !== "private" && change !== "replace lead") {
      await apiCall(
        "POST",
        "/api/projects/" + project.id + "/members",
        { user_id: process.env.LIVE_OTHER_ID, role: "member" },
        pat,
        201,
      );
    }
    const d = await apiCall(
      "POST",
      "/api/docs",
      { title: "Visibility", content: "body", project_id: project.id },
      pat,
      201,
    );
    const reader = await connect(d.id, other),
      owner = await connect(d.id);
    let reason = "";
    reader.on("close", ({ event }: onCloseParameters) => {
      reason = event.reason;
    });
    const projectPath = "/api/projects/" + project.id;
    if (change === "private") {
      await apiCall("PATCH", projectPath, { visibility: "private" });
    } else if (change === "archive" || change === "delete") {
      if (change === "archive")
        await apiCall("PATCH", "/api/docs/" + d.id, {
          expected_revision: 1,
          archived: true,
        });
      else await apiCall("DELETE", "/api/docs/" + d.id, undefined, null);
    } else {
      if (change === "replace lead") {
        await apiCall("PATCH", projectPath, { lead: null });
        // Private-project leads are also explicit members. Clearing the lead
        // alone preserves access until this independent membership is removed.
        expect((await ticket(d.id, other)).enabled).toBe(true);
      }
      await apiCall(
        "DELETE",
        projectPath + "/members/" + process.env.LIVE_OTHER_ID,
        undefined,
        pat,
        204,
      );
    }
    const expectedReason = change === "archive" ? "archived" : "rejected";
    await eventually(() => reason === expectedReason);
    if (change !== "archive" && change !== "delete") {
      text(owner, 0).insert(0, "owner ");
      await eventually(() => owner.unsyncedChanges === 0);
      const stored = await apiCall("GET", "/api/docs/" + d.id);
      expect(stored.content).toBe("owner body");
      expect(stored.block_authors[0].id).not.toBe(process.env.LIVE_OTHER_ID);
      expect(markdown(reader.document)).toBe("body");
    }
  });
  test.each([true, false])(
    "last writer removed, control available %s",
    async (available) => {
      const project = await apiCall(
        "POST",
        "/api/projects",
        { name: "Shared", visibility: "private" },
        pat,
        201,
      );
      const members = "/api/projects/" + project.id + "/members";
      await apiCall(
        "POST",
        members,
        { user_id: process.env.LIVE_OTHER_ID, role: "member" },
        pat,
        201,
      );
      const doc = await apiCall(
        "POST",
        "/api/docs",
        { title: "Drain", content: "one\n\ntwo", project_id: project.id },
        pat,
        201,
      );
      const a = await connect(doc.id),
        b = await connect(doc.id, other);
      let closed = "";
      b.on("close", ({ event }: onCloseParameters) => {
        closed = event.reason;
      });
      text(a, 0).insert(0, "A ");
      await eventually(() => markdown(b.document).startsWith("A "));
      text(b, 1).insert(0, "B ");
      await eventually(
        () => markdown(a.document).endsWith("B two") && b.unsyncedChanges === 0,
      );
      const control = (off: boolean) =>
        fetch(process.env.LIVE_RESET + "/control?off=" + Number(off), {
          method: "POST",
        });
      try {
        if (!available) expect((await control(true)).status).toBe(204);
        await apiCall(
          "DELETE",
          members + "/" + process.env.LIVE_OTHER_ID,
          undefined,
          pat,
          204,
        );
        drop(a);
        const history = async () =>
          (await apiCall("GET", "/api/docs/" + doc.id + "/revisions"))
            .revisions[0];
        await eventually(
          async () => (await history()).content === "A one\n\nB two",
        );
        expect((await history()).contributors.at(-1).id).toBe(
          process.env.LIVE_OTHER_ID,
        );
        for (let i = 0; i < 350 && closed !== "rejected"; i++) await delay(100);
        expect(closed).toBe("rejected");
      } finally {
        if (!available) await control(false);
      }
    },
    45000,
  );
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
    await eventually(() =>
      [...(a.awareness?.getStates().values() ?? [])].some(
        (state) =>
          state.user?.type === "agent" && state.user?.name === "Runner",
      ),
    );
    await eventually(() => markdown(a.document).endsWith("agent"));
    expect(a.document.getXmlFragment("body").get(0)).toBe(first);
    expect(
      (await apiCall("GET", "/api/docs/" + id + "/revisions/2")).content,
    ).toBe("typing first\n\nsecond\n\nlast");
  });
  test("run without a triggering member updates an idle live viewer", async () => {
    const id = await create(),
      viewer = await connect(id);
    expect(
      (
        await fetch(process.env.LIVE_RESET + "/agent-trigger", {
          method: "POST",
        })
      ).status,
    ).toBe(204);
    await apiCall(
      "POST",
      "/api/docs/" + id + "/edit",
      { old: "last", new: "automation" },
      process.env.LIVE_AGENT!,
    );
    await eventually(() => markdown(viewer.document).endsWith("automation"));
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
    const id = await create("first\n\nsecond\n\nanchor\n\nlast"),
      a = await connect(id),
      b = await connect(id, other);
    text(a, 0).insert(0, "saved ");
    await eventually(() => markdown(b.document).includes("saved"));
    await apiCall("GET", "/api/docs/" + id);
    text(b, 1).insert(0, "pending ");
    await eventually(() => markdown(a.document).includes("pending"));
    await stop("SIGKILL");
    await eventually(() => !a.synced && !b.synced);
    const direct = await apiCall("POST", "/api/docs/" + id + "/edit", {
      old: "last",
      new: "direct",
    });
    expect(direct.content).not.toContain("pending");
    await start();
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      "saved first\n\npending second\n\nanchor\n\ndirect",
    );
    await eventually(
      () =>
        a.synced &&
        b.synced &&
        markdown(a.document).endsWith("direct") &&
        markdown(b.document).endsWith("direct"),
    );
    expect(markdown(a.document)).toBe(
      "saved first\n\npending second\n\nanchor\n\ndirect",
    );
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      markdown(b.document),
    );
  });
  test("cold API read retries a checkpoint when Go was unavailable at restart", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    text(a, 0).insert(0, "pending ");
    await eventually(() => markdown(b.document).startsWith("pending"));
    await stop("SIGKILL");
    drop(a);
    drop(b);
    let unavailable = true;
    const proxy = createServer(async (req, res) => {
      if (unavailable) {
        res.writeHead(503).end();
        return;
      }
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(Buffer.from(chunk));
      const reply = await fetch(
        new URL(req.url!, process.env.BATON_COLLAB_INTERNAL_URL!),
        {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "X-Collab-Secret": String(req.headers["x-collab-secret"]),
            "X-Workspace-ID": String(req.headers["x-workspace-id"]),
            "X-Member-ID": String(req.headers["x-member-id"]),
          },
          body: Buffer.concat(chunks).toString(),
        },
      );
      res.writeHead(reply.status).end(await reply.text());
    });
    proxy.listen(0, "127.0.0.1");
    await once(proxy, "listening");
    try {
      await start("http://127.0.0.1:" + (proxy.address() as AddressInfo).port);
      unavailable = false;
      expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
        "pending first\n\nsecond\n\nlast",
      );
    } finally {
      await stop("SIGTERM");
      proxy.close();
      await start();
    }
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
  test("saving verifies every ticket against its document, epoch and acceptance time", async () => {
    const id = await create("hello"),
      grant = await ticket(id),
      peer = new Y.Doc();
    try {
      patch(peer, "saved");
      const claims = JSON.parse(
        Buffer.from(grant.ticket.split(".")[0], "base64url").toString(),
      );
      const exp = Math.floor(Date.now() / 1000) - 1,
        acceptedAt = exp * 1000 - 1;
      const expired = resign(grant.ticket, { exp });
      const save = async (token: string, at: number, writer = claims.id) =>
        fetch(
          process.env.BATON_COLLAB_INTERNAL_URL +
            "/internal/docs/" +
            id +
            "/save",
          {
            method: "POST",
            headers: {
              "Content-Type": "application/json",
              "X-Collab-Secret": process.env.BATON_COLLAB_SECRET!,
              "X-Workspace-ID": workspace,
              "X-Member-ID": claims.id,
            },
            body: JSON.stringify({
              epoch: grant.epoch,
              revision: 1,
              content: "saved",
              state: Buffer.from(Y.encodeStateAsUpdate(peer)).toString(
                "base64",
              ),
              contributors: [{ type: "member", id: writer }],
              proofs: [{ token, acceptedAt: at }],
              writers: [],
            }),
          },
        );
      for (const token of [
        resign(grant.ticket, {}, "invalid"),
        resign(grant.ticket, { doc: crypto.randomUUID() }),
        resign(grant.ticket, { epoch: crypto.randomUUID() }),
        resign(grant.ticket, { workspace: crypto.randomUUID() }),
      ]) {
        expect((await save(token, acceptedAt)).status).toBe(403);
      }
      expect((await save(expired, exp * 1000)).status).toBe(403);
      expect(
        (await save(expired, acceptedAt, process.env.LIVE_OTHER_ID)).status,
      ).toBe(403);
      expect((await save(expired, acceptedAt)).status).toBe(200);
      expect((await apiCall("GET", "/api/docs/" + id)).content).toBe("saved");
    } finally {
      peer.destroy();
    }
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
  test("a renewed ticket keeps the same connection past its initial expiry", async () => {
    const id = await create(),
      grant = await ticket(id);
    let issued = 0;
    const p = new HocuspocusProvider({
      url: api!.replace("http", "ws") + "/api/collab",
      name: id + "/" + grant.epoch,
      token: async () => {
        issued++;
        return issued === 1
          ? resign(grant.ticket, { exp: Math.floor(Date.now() / 1000) + 2 })
          : (await ticket(id)).ticket;
      },
    });
    clients.add(p);
    await eventually(() => p.synced && issued === 2);
    await delay(2100);
    expect(p.synced).toBe(true);
    text(p, 0).insert(0, "renewed ");
    await eventually(() => p.unsyncedChanges === 0);
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      markdown(p.document),
    );
  });
  test("a session edits past renewal expiries after at least three ticket renewals", async () => {
    const id = await create("hello"),
      grant = await ticket(id);
    let issued = 0;
    let firstRenewalExp = 0;
    let closeReason = "";
    const baseExp = Math.floor(Date.now() / 1000);
    const p = new HocuspocusProvider({
      url: api!.replace("http", "ws") + "/api/collab",
      name: id + "/" + grant.epoch,
      token: async () => {
        issued++;
        if (issued === 1) return resign(grant.ticket, { exp: baseExp + 2 });
        const fresh = (await ticket(id)).ticket;
        if (issued === 2) {
          firstRenewalExp = baseExp + 3;
          return resign(fresh, { exp: firstRenewalExp });
        }
        if (issued === 3) return resign(fresh, { exp: baseExp + 4 });
        return resign(fresh, { exp: Math.floor(Date.now() / 1000) + 120 });
      },
      onClose: ({ event }) => {
        closeReason = event.reason;
      },
    });
    clients.add(p);
    // Initial token (1) + three renewals (2, 3, 4) -> issued === 4.
    await eventually(() => p.synced && issued >= 4);
    const waitMs = Math.max(0, (firstRenewalExp + 1) * 1000 - Date.now());
    await delay(waitMs);
    expect(closeReason).toBe("");
    text(p, 0).insert(0, "after three renewals ");
    await eventually(() => p.unsyncedChanges === 0 && closeReason === "");
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      "after three renewals hello",
    );
  });
  test("the WebSocket transport closes messages over eight MiB", async () => {
    for (let attempt = 0; attempt < 8; attempt++) {
      const ws = new WebSocket(api!.replace("http", "ws") + "/api/collab");
      await new Promise<void>((resolve, reject) => {
        ws.onopen = () => resolve();
        ws.onerror = reject;
      });
      const closed = new Promise<CloseEvent>((resolve) => {
        ws.onclose = resolve;
      });
      ws.send(new Uint8Array((8 << 20) + 1));
      expect((await closed).code).toBe(1009);
    }
  });
  test("only bounded relative cursor positions reach other providers", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    const pos = Y.createRelativePositionFromTypeIndex(text(b, 0), 0);
    b.setAwarenessField("cursor", {
      anchor: pos,
      head: pos,
      extra: "x".repeat(3 * 1024),
    });
    const state = () => a.awareness?.getStates().get(b.document.clientID);
    await eventually(() => !!state()?.cursor?.anchor);
    expect(state()?.cursor.extra).toBeUndefined();
    expect(Buffer.byteLength(JSON.stringify(state()))).toBeLessThanOrEqual(
      2048,
    );
    expect(
      Y.createAbsolutePositionFromRelativePosition(
        state()!.cursor.anchor,
        a.document,
      )?.index,
    ).toBe(0);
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
  test("continuous typing saves within 30 seconds and the last disconnect flushes", async () => {
    const id = await create(),
      p = await connect(id);
    const history = async () =>
      (await apiCall("GET", "/api/docs/" + id + "/revisions")).revisions[0];
    text(p, 0).insert(0, "X");
    const typing = setInterval(() => text(p, 0).insert(0, "X"), 1000);
    try {
      await delay(6000);
      expect((await history()).revision).toBe(1);
      await delay(25500);
      expect((await history()).revision).toBe(2);
    } finally {
      clearInterval(typing);
    }
    text(p, 2).insert(0, "flush ");
    const expected = markdown(p.document);
    await eventually(() => p.unsyncedChanges === 0);
    drop(p);
    await eventually(async () => (await history()).content === expected);
  }, 45000);
  test("idle typing and graceful termination flush to history", async () => {
    const id = await create(),
      a = await connect(id),
      b = await connect(id, other);
    const history = async () =>
      (await apiCall("GET", "/api/docs/" + id + "/revisions")).revisions[0];
    text(a, 0).insert(0, "idle ");
    await eventually(() => markdown(b.document).startsWith("idle"));
    await delay(2000);
    expect((await history()).revision).toBe(1);
    await eventually(async () => (await history()).revision === 2);
    text(b, 2).insert(0, "stop ");
    await eventually(() => markdown(a.document).includes("stop"));
    await stop("SIGTERM");
    expect((await history()).content).toContain("stop last");
    drop(a);
    drop(b);
    await start();
  });
  test("API update and restore are visible on the live connection", async () => {
    const id = await create(),
      a = await connect(id);
    const updated = await apiCall("PATCH", "/api/docs/" + id, {
      expected_revision: 1,
      content: "changed",
    });
    await eventually(() => markdown(a.document) === "changed");
    await apiCall("POST", "/api/docs/" + id + "/rollback", {
      target_revision: 1,
      expected_revision: updated.revision,
    });
    await eventually(() => markdown(a.document) === "first\n\nsecond\n\nlast");
  });
  test("opening without editing creates no revision", async () => {
    const id = await create(),
      a = await connect(id);
    drop(a);
    expect((await apiCall("GET", "/api/docs/" + id)).revision).toBe(1);
  });
  test("archiving preserves acknowledged live edits and refuses new connections while archived", async () => {
    const id = await create("hello"),
      preTicket = await ticket(id),
      a = await connect(id);
    let closeReason = "";
    a.on("close", ({ event }: onCloseParameters) => {
      closeReason = event.reason;
    });
    text(a, 0).insert(0, "acknowledged ");
    await eventually(() => a.unsyncedChanges === 0);

    await apiCall("PATCH", "/api/docs/" + id, {
      expected_revision: 1,
      archived: true,
    });
    await eventually(() => closeReason === "archived");
    drop(a);

    expect((await ticket(id)).enabled).toBe(false);
    let preRefused = "";
    const attempt = new HocuspocusProvider({
      url: api!.replace("http", "ws") + "/api/collab",
      name: id + "/" + preTicket.epoch,
      token: preTicket.ticket,
      onAuthenticationFailed: ({ reason }) => {
        preRefused = reason;
      },
      onClose: ({ event }) => {
        preRefused ||= event.reason;
      },
    });
    clients.add(attempt);
    await eventually(() => Boolean(preRefused));
    expect(preRefused).toBe("archived");
    expect(attempt.synced).toBe(false);
    drop(attempt);

    // Give unload a moment, then unarchive and check whether acknowledged text survived.
    await delay(300);
    const archivedDoc = await apiCall("GET", "/api/docs/" + id);
    const unarchived = await apiCall("PATCH", "/api/docs/" + id, {
      expected_revision: archivedDoc.revision,
      archived: false,
    });
    expect(unarchived.content).toBe("acknowledged hello");
    expect(
      await apiCall("GET", "/api/docs/" + id + "/recovered-drafts"),
    ).toEqual([]);
    const reopened = await connect(id);
    expect(markdown(reopened.document)).toBe("acknowledged hello");
  });
  test("neutralized document mentions neither create extra revisions nor duplicate paragraphs on reconcile", async () => {
    const target = await create("target"),
      neutral = `[doc](mention://doc/${target})`,
      legacy = `[Legacy Title](mention://doc/${target})`;

    // 1. A live save whose only difference from stored body is a doc mention label creates no revision.
    const labelOnlyId = await create(`Check ${neutral}`),
      labelOnlyClient = await connect(labelOnlyId);
    patch(labelOnlyClient.document, `Check ${legacy}`);
    await eventually(() => labelOnlyClient.unsyncedChanges === 0);
    const afterLabelOnly = await apiCall("GET", "/api/docs/" + labelOnlyId);
    expect.soft(afterLabelOnly.revision).toBe(1);
    drop(labelOnlyClient);

    // 2. After saving a legacy mention, an offline metadata change + live edit must not duplicate the paragraph.
    const id = await create("initial"),
      a = await connect(id);
    patch(a.document, `Check ${legacy}`);
    await eventually(() => a.unsyncedChanges === 0);
    const saved = await apiCall("GET", "/api/docs/" + id);
    expect(saved.revision).toBe(2);
    expect(saved.content).toBe(`Check ${neutral}`);

    await fetch(process.env.LIVE_RESET + "/control?off=1", { method: "POST" });
    try {
      await apiCall("PATCH", "/api/docs/" + id, {
        expected_revision: 2,
        title: "Renamed",
      });
      text(a, 0).insert(0, "Now ");
      await eventually(() => a.unsyncedChanges === 0);
    } finally {
      await fetch(process.env.LIVE_RESET + "/control?off=0", {
        method: "POST",
      });
    }
    const reconciled = await apiCall("GET", "/api/docs/" + id);
    expect(reconciled.content).toBe(`Now Check ${neutral}`);
  });
  test("a client joining while an unload save is in flight edits without false stale_epoch", async () => {
    await stop("SIGTERM");
    let intercept = false;
    let releaseSave!: () => void;
    const saveGate = new Promise<void>((r) => {
      releaseSave = r;
    });
    let notifySave!: () => void;
    const saveArrived = new Promise<void>((r) => {
      notifySave = r;
    });
    const proxy = createServer(async (req, res) => {
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(Buffer.from(chunk));
      const path = req.url ?? "";
      if (intercept && path.endsWith("/save")) {
        notifySave();
        await saveGate;
      }
      if (intercept && path.endsWith("/load")) {
        releaseSave();
      }
      if (intercept && path.endsWith("/head")) {
        await delay(30);
      }
      const headers: Record<string, string> = {
        "Content-Type": "application/json",
        "X-Collab-Secret": String(req.headers["x-collab-secret"]),
        "X-Workspace-ID": String(req.headers["x-workspace-id"]),
        "X-Member-ID": String(req.headers["x-member-id"]),
      };
      if (req.headers["x-baton-socket"])
        headers["X-Baton-Socket"] = String(req.headers["x-baton-socket"]);
      if (req.headers["x-baton-ticket"])
        headers["X-Baton-Ticket"] = String(req.headers["x-baton-ticket"]);
      const reply = await fetch(
        new URL(path, process.env.BATON_COLLAB_INTERNAL_URL!),
        {
          method: "POST",
          headers,
          body: Buffer.concat(chunks).toString(),
        },
      );
      res.writeHead(reply.status).end(await reply.text());
    });
    proxy.listen(0, "127.0.0.1");
    await once(proxy, "listening");
    try {
      await start("http://127.0.0.1:" + (proxy.address() as AddressInfo).port);
      const id = await create("hello"),
        a = await connect(id);
      text(a, 0).insert(0, "first ");
      await eventually(() => a.unsyncedChanges === 0);

      intercept = true;
      drop(a);
      await saveArrived;

      const b = await connect(id, other);
      let closeReason = "";
      b.on("close", ({ event }: onCloseParameters) => {
        closeReason = event.reason;
      });
      intercept = false;

      expect(closeReason).toBe("");
      text(b, 0).insert(0, "second ");
      await eventually(() => b.unsyncedChanges === 0 && closeReason === "");
      expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
        "second first hello",
      );
    } finally {
      await stop("SIGTERM");
      proxy.close();
      await start();
    }
  });
  test("merging live text with an API write preserves each paragraph author and drops overwritten live writers", async () => {
    const otherID = process.env.LIVE_OTHER_ID!;
    const id = await create("base");
    const ownerID = (await apiCall("GET", "/api/docs/" + id)).block_authors[0]
      .id as string;
    const b = await connect(id, other),
      a = await connect(id, pat);
    await fetch(process.env.LIVE_RESET + "/control?off=1", { method: "POST" });
    try {
      const t0 = text(b, 0);
      t0.delete(0, 4);
      t0.insert(0, "live");
      await eventually(() => markdown(a.document) === "live");
      const p1 = new Y.XmlElement("paragraph"),
        t1 = new Y.XmlText();
      t1.insert(0, "pat end");
      p1.insert(0, [t1]);
      a.document.getXmlFragment("body").insert(1, [p1]);
      await eventually(() => markdown(b.document) === "live\n\npat end");
      await apiCall("PATCH", "/api/docs/" + id, {
        expected_revision: 1,
        content: "direct\n\nmore",
      });
    } finally {
      await fetch(process.env.LIVE_RESET + "/control?off=0", {
        method: "POST",
      });
    }
    const merged = await apiCall("GET", "/api/docs/" + id);
    expect(merged.content).toBe("direct\n\nmore\n\nlive\n\npat end");
    const authorAt = (
      doc: {
        content: string;
        block_authors: Array<{ start: number; end: number; id: string }>;
      },
      needle: string,
    ) => {
      const offset = Buffer.from(doc.content).indexOf(needle);
      return doc.block_authors.find(
        (entry) => entry.start <= offset && offset < entry.end,
      )?.id;
    };
    expect(authorAt(merged, "direct")).toBe(ownerID);
    expect(authorAt(merged, "live")).toBe(otherID);
    expect(authorAt(merged, "pat end")).toBe(ownerID);
  });
  test("replacing a live-touched block with stored API text drops its live writer", async () => {
    const otherID = process.env.LIVE_OTHER_ID!;
    const id2 = await create("one\n\nmiddle\n\ntwo");
    const ownerID = (await apiCall("GET", "/api/docs/" + id2)).block_authors[0]
      .id as string;
    const c = await connect(id2, other);
    await fetch(process.env.LIVE_RESET + "/control?off=1", { method: "POST" });
    try {
      text(c, 0).insert(0, "X");
      await eventually(() => c.unsyncedChanges === 0);
      text(c, 0).delete(0, 1);
      text(c, 2).insert(0, "other ");
      await eventually(
        () =>
          c.unsyncedChanges === 0 &&
          markdown(c.document) === "one\n\nmiddle\n\nother two",
      );
      await apiCall("PATCH", "/api/docs/" + id2, {
        expected_revision: 1,
        content: "pat one\n\nmiddle\n\ntwo",
      });
    } finally {
      await fetch(process.env.LIVE_RESET + "/control?off=0", {
        method: "POST",
      });
    }
    const overwritten = await apiCall("GET", "/api/docs/" + id2);
    expect(overwritten.content).toBe("pat one\n\nmiddle\n\nother two");
    const authorAt = (
      doc: {
        content: string;
        block_authors: Array<{ start: number; end: number; id: string }>;
      },
      needle: string,
    ) => {
      const offset = Buffer.from(doc.content).indexOf(needle);
      return doc.block_authors.find(
        (entry) => entry.start <= offset && offset < entry.end,
      )?.id;
    };
    expect(authorAt(overwritten, "pat one")).toBe(ownerID);
    expect(authorAt(overwritten, "other two")).toBe(otherID);
  });
  test("removed member loses presence and access", async () => {
    const id = await create(),
      owner = await connect(id);
    const a = await connect(id, other);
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
    expect(
      (
        await fetch(process.env.LIVE_RESET + "/agent-trigger", {
          method: "POST",
        })
      ).status,
    ).toBe(204);
    await apiCall(
      "POST",
      "/api/docs/" + id + "/edit",
      { old: "last", new: "agent after removal" },
      process.env.LIVE_AGENT!,
    );
    await eventually(() =>
      markdown(owner.document).endsWith("agent after removal"),
    );
    expect((await apiCall("GET", "/api/docs/" + id)).content).toBe(
      markdown(owner.document),
    );
    await apiCall("POST", "/api/docs/" + id + "/collab-ticket", {}, other, 403);
  });
});
