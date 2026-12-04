import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test, vi } from "vitest";
import * as Y from "yjs";
import type { Ticket } from "./ticket";

import { markdown, patch } from "./body";

test("rebuilds an old BOM checkpoint from the matching Markdown revision", async () => {
  const stateDir = mkdtempSync(join(tmpdir(), "baton-bom-"));
  vi.stubEnv("BATON_COLLAB_STATE_DIR", stateDir);
  try {
    vi.resetModules();
    const { Live } = await import("./live");
    const legacy = new Y.Doc(),
      restored = new Y.Doc();
    patch(legacy, "Intro\n# Head\n\nLast");
    legacy.getXmlFragment("body").insert(0, [new Y.XmlElement("paragraph")]);
    const content = "\uFEFFIntro\n# Head\n\nLast";
    new Live(
      restored,
      {
        type: "member",
        id: "writer",
        doc: "doc",
        workspace: "workspace",
        epoch: "epoch",
        name: "",
        avatar: "",
        exp: 0,
      },
      {
        content,
        revision: 1,
        state_revision: 1,
        epoch: "epoch",
        state: Buffer.from(Y.encodeStateAsUpdate(legacy)).toString("base64"),
      },
    );
    expect(markdown(restored)).toBe(content);
    expect(restored.getXmlFragment("body").length).toBe(3);
    restored.destroy();
    legacy.destroy();
  } finally {
    vi.unstubAllEnvs();
    rmSync(stateDir, { recursive: true, force: true });
  }
});

test("a refused save retains the entire checkpoint and both writers for retry", async () => {
  const directory = mkdtempSync(join(tmpdir(), "baton-live-"));
  const doc = new Y.Doc();
  try {
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://localhost.invalid");
    vi.resetModules();
    const { Live } = await import("./live");
    const ticket: Ticket = {
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      type: "member",
      id: crypto.randomUUID(),
      name: "A",
      token: "test-ticket-a",
      avatar: "",
      exp: Date.now() / 1000 + 300,
    };
    const other = {
      ...ticket,
      id: crypto.randomUUID(),
      token: "test-ticket-b",
      name: "B",
    };
    const notify = vi.fn();
    const live = new Live(
      doc,
      ticket,
      {
        revision: 1,
        epoch: ticket.epoch,
        content: "one\n\ntwo",
        state: null,
        state_revision: 0,
      },
      notify,
    );
    for (const [index, author] of [ticket, other].entries()) {
      const peer = new Y.Doc();
      Y.applyUpdate(peer, Y.encodeStateAsUpdate(doc));
      const vector = Y.encodeStateVector(doc);
      const block = peer.getXmlFragment("body").get(index) as Y.XmlElement;
      (block.get(0) as Y.XmlText).insert(0, author.name + " ");
      live.acceptUpdate(Y.encodeStateAsUpdate(peer, vector), {
        context: { socket: { ticket: author } },
      } as Parameters<(typeof live)["acceptUpdate"]>[1]);
      peer.destroy();
    }
    const [file] = readdirSync(directory);
    const checkpoint = () => readFileSync(join(directory, file!), "utf8");
    const before = checkpoint();
    const fetch = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(new Response(null, { status: 503 }))
      .mockResolvedValueOnce(
        Response.json(
          { error: { code: "validation", field: "body" } },
          { status: 400 },
        ),
      )
      .mockResolvedValueOnce(
        Response.json({ revision: 2, content: "A one\n\nB two" }),
      );
    vi.stubGlobal("fetch", fetch);
    await expect(live.flush()).rejects.toThrow("503");
    expect(checkpoint()).toBe(before);
    await expect(live.flush()).rejects.toThrow("rejected");
    expect(notify).toHaveBeenCalledWith("rejected", 4403);
    expect(checkpoint()).toBe(before);
    await live.flush();
    expect(fetch).toHaveBeenCalledTimes(2);
    live.reopen();
    await live.flush();
    expect(fetch.mock.calls[2]?.[1]?.headers).toMatchObject({
      "X-Member-ID": other.id,
    });
    expect(fetch.mock.calls[1]?.[1]?.body).toBe(fetch.mock.calls[0]?.[1]?.body);
    const save = JSON.parse(String(fetch.mock.calls[1]?.[1]?.body));
    expect(save.content).toBe("A one\n\nB two");
    expect(save.contributors).toEqual(
      [ticket, other].map(({ id, type }) => ({ id, type })),
    );
    expect(readdirSync(directory)).toEqual([]);
  } finally {
    doc.destroy();
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
    rmSync(directory, { recursive: true, force: true });
  }
});

test("a direct-write reconciliation cannot publish Yjs IDs before its checkpoint", async () => {
  const directory = mkdtempSync(join(tmpdir(), "baton-reconcile-"));
  const doc = new Y.Doc();
  const ticket: Ticket = {
    workspace: "workspace",
    doc: "doc",
    epoch: "epoch",
    type: "member",
    id: "id",
    name: "A",
    avatar: "",
    exp: Date.now() / 1000 + 300,
    token: "token",
  };
  try {
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://localhost.invalid");
    vi.resetModules();
    const { Live } = await import("./live");
    const snap = {
      epoch: "epoch",
      content: "old",
      revision: 1,
      state_revision: 1,
      state: null,
    };
    const live = new Live(doc, ticket, snap);
    const head = { ...snap, revision: 2, content: "old\n\nnew" };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(Response.json(head))),
    );
    mkdirSync(join(directory, "workspace_doc_epoch.json.new"));
    const updates = vi.fn();
    doc.on("update", updates);
    await expect(live.checkRemote()).rejects.toThrow();
    expect(updates).not.toHaveBeenCalled();
    expect(markdown(doc)).toBe("old");
  } finally {
    doc.destroy();
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
    rmSync(directory, { recursive: true, force: true });
  }
});

test("oversize reconciliation retains the draft and skips the same rejected head after restart", async () => {
  const directory = mkdtempSync(join(tmpdir(), "baton-limit-")),
    doc = new Y.Doc(),
    restarted = new Y.Doc();
  try {
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://localhost.invalid");
    vi.resetModules();
    const { Live } = await import("./live");
    const ticket: Ticket = {
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      id: crypto.randomUUID(),
      type: "member",
      name: "A",
      token: "test-ticket-a",
      avatar: "",
      exp: Date.now() / 1000 + 300,
    };
    const snapshot = {
      revision: 1,
      state_revision: 1,
      state: null,
      epoch: ticket.epoch,
      content: "base",
    };
    const notify = vi.fn(),
      live = new Live(doc, ticket, snapshot, notify);
    const node = (doc.getXmlFragment("body").get(0) as Y.XmlElement).get(
      0,
    ) as Y.XmlText;
    doc.transact(() => node.insert(0, "a".repeat(1100000)), {
      source: "connection",
      connection: { context: { socket: { ticket } } },
    });
    const draft = markdown(doc),
      head = { ...snapshot, revision: 2, content: "b".repeat(1100000) };
    const fetch = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(Response.json(head))
      .mockResolvedValueOnce(Response.json(head));
    vi.stubGlobal("fetch", fetch);
    await expect(live.checkRemote()).rejects.toThrow("document_limit");
    expect(notify).toHaveBeenCalledWith("document_limit", 4429);
    expect(markdown(doc)).toBe(draft);
    await expect(live.flush()).rejects.toThrow("document_limit");
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(() => new Live(restarted, ticket, head)).toThrow("document_limit");
    const [file] = readdirSync(directory);
    const journal = JSON.parse(readFileSync(join(directory, file!), "utf8"));
    Y.applyUpdate(restarted, Buffer.from(journal.state, "base64"));
    expect(markdown(restarted)).toBe(draft);
  } finally {
    doc.destroy();
    restarted.destroy();
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
    rmSync(directory, { recursive: true, force: true });
  }
});

test.each([200 * 1024, (2 << 20) - 64])(
  "journal latency at %i Markdown bytes",
  async (size) => {
    const directory = mkdtempSync(join(tmpdir(), "baton-latency-"));
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.resetModules();
    const { Live } = await import("./live");
    const { createHmac } = await import("node:crypto");
    const doc = new Y.Doc(),
      peer = new Y.Doc();
    const t: Ticket = {
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      id: crypto.randomUUID(),
      type: "member",
      name: "Editor",
      avatar: "",
      exp: Math.floor(Date.now() / 1000) + 300,
    };
    const payload = Buffer.from(JSON.stringify(t)).toString("base64url");
    t.token =
      payload +
      "." +
      createHmac("sha256", "benchmark-secret")
        .update(payload)
        .digest("base64url");
    try {
      const live = new Live(doc, t, {
        epoch: t.epoch,
        state: null,
        revision: 1,
        state_revision: 0,
        content: "a".repeat(size),
      });
      const samples: number[] = [];
      const append = live["journalInput"].bind(live);
      live["journalInput"] = (update, ticket) => {
        const start = performance.now();
        append(update, ticket);
        samples.push(performance.now() - start);
      };
      Y.applyUpdate(peer, Y.encodeStateAsUpdate(doc));
      const block = peer.getXmlFragment("body").get(0) as Y.XmlElement;
      const text = block.get(0) as Y.XmlText;
      for (let i = 0; i < 48; i++) {
        const vector = Y.encodeStateVector(peer);
        text.insert(0, "x");
        live.acceptUpdate(Y.encodeStateAsUpdate(peer, vector), {
          context: { socket: { ticket: t } },
        } as Parameters<typeof live.acceptUpdate>[1]);
      }
      const cold = samples[0]!;
      samples.sort((a, b) => a - b);
      console.log(
        "journal latency (ms)",
        JSON.stringify({
          size,
          n: samples.length,
          cold,
          median: (samples[23]! + samples[24]!) / 2,
          p95: samples[45],
        }),
      );
      expect(markdown(doc)).toHaveLength(size + 48);
    } finally {
      doc.destroy();
      peer.destroy();
      vi.unstubAllEnvs();
      rmSync(directory, { recursive: true, force: true });
    }
  },
  30000,
);

test("recoverDraft lists retained drafts with timestamps and returns their Markdown", async () => {
  const directory = mkdtempSync(join(tmpdir(), "baton-recover-draft-"));
  const doc = new Y.Doc();
  try {
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.resetModules();
    const { Live, recoverDraft } = await import("./live");
    const ticket: Ticket = {
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      id: crypto.randomUUID(),
      type: "member",
      name: "A",
      token: "test-ticket",
      avatar: "",
      exp: Date.now() / 1000 + 300,
    };
    const live = new Live(doc, ticket, {
      revision: 1,
      epoch: ticket.epoch,
      content: "hello",
      state: null,
      state_revision: 0,
    });
    const peer = new Y.Doc();
    Y.applyUpdate(peer, Y.encodeStateAsUpdate(doc));
    const vector = Y.encodeStateVector(doc);
    ((peer.getXmlFragment("body").get(0) as Y.XmlElement).get(0) as Y.XmlText).insert(
      0,
      "kept ",
    );
    live.acceptUpdate(Y.encodeStateAsUpdate(peer, vector), {
      context: { socket: { ticket } },
    } as Parameters<typeof live.acceptUpdate>[1]);
    peer.destroy();
    const list = JSON.parse(recoverDraft(ticket.workspace, ticket.doc, null)!) as {
      id: string;
      epoch: string;
      updated_at: string;
    }[];
    expect(list).toHaveLength(1);
    expect(list[0]?.id).toBe(ticket.epoch);
    expect(list[0]?.epoch).toBe(ticket.epoch);
    expect(Number.isFinite(Date.parse(list[0]?.updated_at ?? ""))).toBe(true);
    expect(recoverDraft(ticket.workspace, ticket.doc, list[0]!.id)).toBe("kept hello");
  } finally {
    doc.destroy();
    vi.unstubAllEnvs();
    rmSync(directory, { recursive: true, force: true });
  }
});

test("reconcile preserves live block writers across separator shifts and drops overwritten writers", async () => {
  const directory = mkdtempSync(join(tmpdir(), "baton-authors-"));
  const doc1 = new Y.Doc(),
    doc2 = new Y.Doc();
  try {
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://localhost.invalid");
    vi.resetModules();
    const { Live } = await import("./live");
    const liveA: Ticket = {
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      type: "member",
      id: crypto.randomUUID(),
      name: "A",
      token: "ticket-a",
      avatar: "",
      exp: Date.now() / 1000 + 300,
    };
    const liveB: Ticket = {
      ...liveA,
      id: crypto.randomUUID(),
      name: "B",
      token: "ticket-b",
    };

    const mergeLive = new Live(doc1, liveA, {
      revision: 1,
      epoch: liveA.epoch,
      content: "base",
      state: null,
      state_revision: 0,
    });
    {
      const peerA = new Y.Doc();
      Y.applyUpdate(peerA, Y.encodeStateAsUpdate(doc1));
      const vecA = Y.encodeStateVector(doc1);
      const t0 = (peerA.getXmlFragment("body").get(0) as Y.XmlElement).get(
        0,
      ) as Y.XmlText;
      t0.delete(0, 4);
      t0.insert(0, "live");
      mergeLive.acceptUpdate(Y.encodeStateAsUpdate(peerA, vecA), {
        context: { socket: { ticket: liveA } },
      } as Parameters<(typeof mergeLive)["acceptUpdate"]>[1]);
      peerA.destroy();

      const peerB = new Y.Doc();
      Y.applyUpdate(peerB, Y.encodeStateAsUpdate(doc1));
      const vecB = Y.encodeStateVector(doc1);
      const p1 = new Y.XmlElement("paragraph"),
        t1 = new Y.XmlText();
      t1.insert(0, "tail");
      p1.insert(0, [t1]);
      peerB.getXmlFragment("body").insert(1, [p1]);
      mergeLive.acceptUpdate(Y.encodeStateAsUpdate(peerB, vecB), {
        context: { socket: { ticket: liveB } },
      } as Parameters<(typeof mergeLive)["acceptUpdate"]>[1]);
      peerB.destroy();
    }

    const mergedContent = "direct\n\nmore\n\nlive\n\ntail";
    const fetch1 = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(
        Response.json({ epoch: liveA.epoch, revision: 2 }),
      )
      .mockResolvedValueOnce(
        Response.json({
          epoch: liveA.epoch,
          revision: 2,
          content: "direct\n\nmore",
          state: null,
          state_revision: 0,
        }),
      )
      .mockResolvedValueOnce(
        Response.json({ revision: 3, content: mergedContent }),
      );
    vi.stubGlobal("fetch", fetch1);
    await mergeLive.flush(true);
    const save1 = JSON.parse(String(fetch1.mock.calls[2]?.[1]?.body));
    expect(save1.content).toBe(mergedContent);
    expect(
      save1.writers.map(
        (w: { start: number; end: number; actor: { id: string } }) => ({
          text: Buffer.from(mergedContent)
            .subarray(w.start, w.end)
            .toString("utf8"),
          id: w.actor.id,
        }),
      ),
    ).toEqual([
      { text: "live\n\n", id: liveA.id },
      { text: "tail", id: liveB.id },
    ]);

    const doc2Ticket = { ...liveA, doc: crypto.randomUUID() };
    const doc2Other = { ...liveB, doc: doc2Ticket.doc };
    const overwriteLive = new Live(doc2, doc2Ticket, {
      revision: 1,
      epoch: doc2Ticket.epoch,
      content: "one\n\nmiddle\n\ntwo",
      state: null,
      state_revision: 0,
    });
    {
      const peerA = new Y.Doc();
      Y.applyUpdate(peerA, Y.encodeStateAsUpdate(doc2));
      const vecA1 = Y.encodeStateVector(doc2);
      const t0 = (peerA.getXmlFragment("body").get(0) as Y.XmlElement).get(
        0,
      ) as Y.XmlText;
      t0.insert(0, "X");
      overwriteLive.acceptUpdate(Y.encodeStateAsUpdate(peerA, vecA1), {
        context: { socket: { ticket: doc2Ticket } },
      } as Parameters<(typeof overwriteLive)["acceptUpdate"]>[1]);
      const vecA2 = Y.encodeStateVector(doc2);
      t0.delete(0, 1);
      overwriteLive.acceptUpdate(Y.encodeStateAsUpdate(peerA, vecA2), {
        context: { socket: { ticket: doc2Ticket } },
      } as Parameters<(typeof overwriteLive)["acceptUpdate"]>[1]);
      peerA.destroy();

      const peerB = new Y.Doc();
      Y.applyUpdate(peerB, Y.encodeStateAsUpdate(doc2));
      const vecB = Y.encodeStateVector(doc2);
      const t2 = (peerB.getXmlFragment("body").get(2) as Y.XmlElement).get(
        0,
      ) as Y.XmlText;
      t2.insert(0, "B ");
      overwriteLive.acceptUpdate(Y.encodeStateAsUpdate(peerB, vecB), {
        context: { socket: { ticket: doc2Other } },
      } as Parameters<(typeof overwriteLive)["acceptUpdate"]>[1]);
      peerB.destroy();
    }

    const overwrittenContent = "direct\n\nmiddle\n\nB two";
    const fetch2 = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(
        Response.json({ epoch: doc2Ticket.epoch, revision: 2 }),
      )
      .mockResolvedValueOnce(
        Response.json({
          epoch: doc2Ticket.epoch,
          revision: 2,
          content: "direct\n\nmiddle\n\ntwo",
          state: null,
          state_revision: 0,
        }),
      )
      .mockResolvedValueOnce(
        Response.json({ revision: 3, content: overwrittenContent }),
      );
    vi.stubGlobal("fetch", fetch2);
    await overwriteLive.flush(true);
    const save2 = JSON.parse(String(fetch2.mock.calls[2]?.[1]?.body));
    expect(save2.content).toBe(overwrittenContent);
    expect(
      save2.writers.map(
        (w: { start: number; end: number; actor: { id: string } }) => ({
          text: Buffer.from(overwrittenContent)
            .subarray(w.start, w.end)
            .toString("utf8"),
          id: w.actor.id,
        }),
      ),
    ).toEqual([{ text: "B two", id: doc2Other.id }]);
  } finally {
    doc1.destroy();
    doc2.destroy();
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
    rmSync(directory, { recursive: true, force: true });
  }
});

test("internal load and check map archived documents to the archived reason", async () => {
  try {
    vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://localhost.invalid");
    vi.stubEnv("BATON_COLLAB_SECRET", "0123456789abcdef0123456789abcdef");
    vi.resetModules();
    const { internal } = await import("./live");
    const ticket: Ticket = {
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      type: "member",
      id: crypto.randomUUID(),
      name: "A",
      token: "test-ticket",
      avatar: "",
      exp: Date.now() / 1000 + 300,
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json(
          { error: { code: "doc_archived", message: "document is archived" } },
          { status: 409 },
        ),
      ),
    );
    for (const action of ["load", "check"] as const) {
      await expect(internal(ticket, action)).rejects.toMatchObject({
        message: "archived",
        reason: "archived",
        code: 4409,
      });
    }
  } finally {
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
  }
});

test("an issue description journals and saves under its own namespace", async () => {
  const directory = mkdtempSync(join(tmpdir(), "baton-issue-"));
  const doc = new Y.Doc();
  try {
    vi.stubEnv("BATON_COLLAB_STATE_DIR", directory);
    vi.stubEnv("BATON_COLLAB_INTERNAL_URL", "http://localhost.invalid");
    vi.resetModules();
    const { Live } = await import("./live");
    const ticket: Ticket = {
      kind: "issue",
      workspace: crypto.randomUUID(),
      doc: crypto.randomUUID(),
      epoch: crypto.randomUUID(),
      type: "member",
      id: crypto.randomUUID(),
      name: "A",
      token: "test-ticket",
      avatar: "",
      exp: Date.now() / 1000 + 300,
    };
    const live = new Live(doc, ticket, {
      revision: 1,
      epoch: ticket.epoch,
      content: "one",
      state: null,
      state_revision: 0,
    });
    const peer = new Y.Doc();
    Y.applyUpdate(peer, Y.encodeStateAsUpdate(doc));
    const vector = Y.encodeStateVector(doc);
    const block = peer.getXmlFragment("body").get(0) as Y.XmlElement;
    (block.get(0) as Y.XmlText).insert(0, "A ");
    live.acceptUpdate(Y.encodeStateAsUpdate(peer, vector), {
      context: { socket: { ticket } },
    } as Parameters<(typeof live)["acceptUpdate"]>[1]);
    peer.destroy();
    expect(readdirSync(directory)).toEqual([
      ticket.workspace + "_issue-" + ticket.doc + "_" + ticket.epoch + ".json",
    ]);
    const fetch = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(Response.json({ revision: 2, content: "A one" }));
    vi.stubGlobal("fetch", fetch);
    await live.flush();
    expect(String(fetch.mock.calls[0]?.[0])).toBe(
      "http://localhost.invalid/internal/issues/" + ticket.doc + "/save",
    );
    expect(readdirSync(directory)).toEqual([]);
  } finally {
    doc.destroy();
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
    rmSync(directory, { recursive: true, force: true });
  }
});
