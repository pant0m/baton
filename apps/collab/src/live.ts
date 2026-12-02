import {
  mkdirSync,
  readdirSync,
  readFileSync,
  statSync,
  renameSync,
  unlinkSync,
  writeFileSync,
  existsSync,
} from "node:fs";
import { join } from "node:path";
import { isTransactionOrigin, type Connection } from "@hocuspocus/server";
import * as Y from "yjs";
import { anchors } from "@baton/editor";
import { parts, markdown, patch, recover, writerRanges } from "./body";
import type { Actor, Ticket } from "./ticket";
import { reject } from "./ticket";

export type Snapshot = {
  content: string;
  revision: number;
  state: string | null;
  state_revision: number;
  epoch: string;
};
type Change = { actor: Actor; order: number };
type Journal = {
  limitHead?: { epoch: string; revision: number };
  base: string;
  revision: number;
  state: string;
  writers: Record<number, Actor>;
  order?: Record<number, number>;
  contributors: Actor[];
  ticket: Ticket;
};
const directory = process.env.BATON_COLLAB_STATE_DIR || ".baton-collab";
const maxMarkdownBytes = 2 << 20;
const maxStateBytes = 8 << 20;
const maxCheckpointBytes = 32 << 20;
function checkRejectedHead(log: Journal, snapshot: Snapshot) {
  if (
    log.limitHead?.epoch === snapshot.epoch &&
    log.limitHead.revision === snapshot.revision
  )
    reject("document_limit", 4429);
}
function readJournal(path: string): Journal {
  if (statSync(path).size > maxCheckpointBytes) reject("document_limit", 4429);
  return JSON.parse(readFileSync(path, "utf8"));
}
function journalFiles(prefix = "") {
  if (!existsSync(directory)) return [];
  return readdirSync(directory).filter(
    (file) => file.startsWith(prefix) && file.endsWith(".json"),
  );
}

type Pending = { ticket: Ticket; attempt?: Promise<void> };
const pending = new Map<string, Pending>();

export async function retryPending(
  workspace: string,
  id: string,
  viewer: string | null,
) {
  const key = workspace + "/" + id;
  const entry = pending.get(key);
  if (!entry) return false;
  if (!entry.attempt) {
    entry.attempt = (async () => {
      const t = { ...entry.ticket, id: viewer ?? entry.ticket.id };
      const snapshot: Snapshot = await (await internal(t, "load")).json();
      const doc = new Y.Doc();
      try {
        await new Live(doc, { ...t, epoch: snapshot.epoch }, snapshot).flush();
        pending.delete(key);
      } finally {
        doc.destroy();
      }
    })().finally(() => {
      delete entry.attempt;
    });
  }
  await entry.attempt;
  return true;
}

// A subsequent authenticated read can retry if Go starts after the sidecar.
export async function restorePending() {
  for (const file of journalFiles()) {
    try {
      const log = readJournal(join(directory, file));
      pending.set(log.ticket.workspace + "/" + log.ticket.doc, {
        ticket: log.ticket,
      });
    } catch {
      console.error("Unreadable document checkpoint retained", file);
    }
  }
  for (const entry of pending.values()) {
    const t = entry.ticket;
    try {
      await retryPending(t.workspace, t.doc, t.id);
    } catch {
      console.error("Pending document checkpoint retained for retry", t.doc);
    }
  }
}
export async function internal(
  ticket: Ticket,
  action: string,
  body?: unknown,
  signal?: AbortSignal,
) {
  const response = await fetch(
    new URL(
      "/internal/docs/" + ticket.doc + "/" + action,
      process.env.BATON_COLLAB_INTERNAL_URL,
    ),
    {
      method: "POST",
      redirect: "error",
      headers: {
        "Content-Type": "application/json",
        "X-Collab-Secret": process.env.BATON_COLLAB_SECRET!,
        "X-Workspace-ID": ticket.workspace,
        "X-Member-ID": ticket.id,
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: signal ?? AbortSignal.timeout(4500),
    },
  );
  if (response.status === 403 || response.status === 404) reject("rejected");
  if (action === "save" && response.status === 400) {
    const { error } = await response.json();
    if (error?.code === "validation" && error?.field === "body")
      reject("invalid_reference", 4400);
  }
  if (!response.ok && response.status !== 409)
    throw new Error("internal " + action + " failed: " + response.status);
  return response;
}

export class Live {
  get workspace() {
    return this.ticket.workspace;
  }
  get id() {
    return this.ticket.doc;
  }
  useViewer(id: string) {
    this.viewer = id;
  }
  private viewer: string;
  private readonly fragment;
  private readonly path;
  private obsoletePaths: string[] = [];
  private retired = false;
  async retire() {
    this.retired = true;
    await this.sequence;
    for (const release of this.savedAdmissions) release();
    this.savedAdmissions.clear();
    const recoverJournal = (
      log: Journal,
      path: string,
      base: string,
      current: string,
      draft: string,
    ) => {
      const content = recover(base, current, draft);
      if (Buffer.byteLength(content) > maxMarkdownBytes) {
        log.limitHead = { epoch: snapshot.epoch, revision: snapshot.revision };
        this.writeCheckpoint(JSON.stringify(log), path);
        reject("document_limit", 4429);
      }
      return content;
    };
    if (existsSync(this.path))
      pending.set(this.workspace + "/" + this.id, { ticket: this.ticket });
  }
  private revision: number;
  private base: string;
  private writers = new Map<Y.XmlElement | Y.XmlText | Y.XmlHook, Change>();
  private contributors = new Map<string, Change>();
  private sequence: Promise<void> = Promise.resolve();
  private retrySave = false;
  private needsSnapshot: boolean;
  private version = 0;
  private limitHead?: { epoch: string; revision: number };

  constructor(
    readonly doc: Y.Doc,
    private ticket: Ticket,
    snapshot: Snapshot,
    private readonly notify?: (reason: string, code: number) => void,
  ) {
    this.viewer = ticket.id;
    this.fragment = doc.getXmlFragment("body");
    this.path = join(
      directory,
      ticket.workspace + "_" + ticket.doc + "_" + ticket.epoch + ".json",
    );
    this.revision = snapshot.revision;
    this.base = snapshot.content;
    this.needsSnapshot = snapshot.state_revision !== snapshot.revision;
    mkdirSync(directory, { recursive: true, mode: 0o700 });
    if (existsSync(this.path)) {
      const log = readJournal(this.path);
      checkRejectedHead(log, snapshot);
      let base = log.base;
      if (snapshot.state) {
        // If an acknowledgement was lost, the database may already include
        // some journaled operations. Yjs recognizes their original item IDs.
        Y.applyUpdate(doc, Buffer.from(snapshot.state, "base64"));
        if (snapshot.state_revision > log.revision) base = markdown(doc);
      }
      Y.applyUpdate(doc, Buffer.from(log.state, "base64"));

      for (const actor of log.contributors)
        this.contributors.set(actor.id, { actor, order: 0 });
      for (const [key, actor] of Object.entries(log.writers)) {
        const node = this.fragment.get(Number(key));
        const order = log.order?.[Number(key)] ?? 0;
        this.version = Math.max(this.version, order);
        if (node) this.writers.set(node, { actor, order });
      }
      patch(
        doc,
        recoverJournal(log, this.path, base, snapshot.content, markdown(doc)),
      );
      this.needsSnapshot = true;
    } else if (snapshot.state) {
      Y.applyUpdate(doc, Buffer.from(snapshot.state, "base64"));
      // Legacy checkpoints can contain a spurious leading paragraph. At the
      // same revision the stored Markdown is authoritative for rebuilding it.
      if (
        snapshot.content.startsWith("\uFEFF") &&
        !doc.getMap("markdown").has("bom")
      )
        this.needsSnapshot = true;
      if (this.needsSnapshot) patch(doc, snapshot.content);
    } else patch(doc, snapshot.content);
    // An epoch reset invalidates CRDT item IDs. Recover the old draft through
    // Markdown and keep the new epoch's structures for incoming clients.
    for (const file of journalFiles(
      ticket.workspace + "_" + ticket.doc + "_",
    )) {
      const oldPath = join(directory, file);
      if (oldPath === this.path) continue;
      const log = readJournal(oldPath);
      checkRejectedHead(log, snapshot);
      const old = new Y.Doc();
      Y.applyUpdate(old, Buffer.from(log.state, "base64"));
      const draft = markdown(old);
      const oldBlocks = parts(old);
      old.destroy();
      const merged = recoverJournal(
        log,
        oldPath,
        log.base,
        markdown(doc),
        draft,
      );
      patch(doc, merged);
      const blocks = parts(doc);
      const aligned = new Map(
        anchors(oldBlocks, blocks, blocks).map(([previous, next]) => [
          previous,
          next,
        ]),
      );
      for (const actor of log.contributors)
        this.contributors.set(actor.id, { actor, order: 0 });
      for (const [key, actor] of Object.entries(log.writers)) {
        const index = aligned.get(Number(key));
        const order = log.order?.[Number(key)] ?? 0;
        this.version = Math.max(this.version, order);
        if (index !== undefined)
          this.writers.set(this.fragment.get(index), { actor, order });
      }
      this.obsoletePaths.push(oldPath);
      this.needsSnapshot = true;
    }
    this.checkSize(doc, this.base, ticket);
    this.fragment.observeDeep((events, tr) => {
      if (!isTransactionOrigin(tr.origin) || tr.origin.source !== "connection")
        return;
      this.limitHead = undefined;
      const t: Ticket = tr.origin.connection.context.ticket;
      const change = {
        actor: { id: t.id, type: t.type },
        order: ++this.version,
      };
      this.ticket = t;
      this.contributors.delete(t.id);
      this.contributors.set(t.id, change);
      for (const event of events) {
        if (event.target === this.fragment) {
          for (const item of event.changes.added)
            for (const node of item.content.getContent()) {
              if (node instanceof Y.XmlElement || node instanceof Y.XmlText)
                this.writers.set(node, change);
            }
        } else {
          const index = event.path[0];
          if (typeof index === "number")
            this.writers.set(this.fragment.get(index), change);
        }
      }
      this.checkpoint();
    });
  }
  // A batch keeps its permission to finish before a workspace access change,
  // even if Go cannot reach the sidecar to request an immediate flush.
  private admission?: {
    ready: Promise<Response>;
    controller: AbortController;
    users: number;
  };
  private savedAdmissions = new Set<() => void>();
  async holdInput(ticket: Ticket) {
    if (!this.admission) {
      const controller = new AbortController();
      this.admission = {
        controller,
        ready: internal(ticket, "hold", undefined, controller.signal),
        users: 0,
      };
    }
    const lease = this.admission;
    lease.users++;
    const release = () => {
      if (--lease.users === 0) {
        if (this.admission === lease) this.admission = undefined;
        lease.controller.abort();
      }
    };
    try {
      await lease.ready;
      return release;
    } catch (error) {
      release();
      throw error;
    }
  }
  acceptUpdate(
    update: Uint8Array,
    connection: Connection,
    release: () => void,
  ) {
    const version = this.version;
    const candidate = new Y.Doc();
    try {
      Y.applyUpdate(candidate, Y.encodeStateAsUpdate(this.doc));
      Y.applyUpdate(candidate, update);
      this.checkSize(candidate, this.base, connection.context.ticket);

      // Commit synchronously with validation. The protocol's subsequent apply
      // recognizes the same Yjs item IDs and only acknowledges the update.
      Y.applyUpdate(this.doc, update, { source: "connection", connection });
      if (version === this.version) return false;
      this.savedAdmissions.add(release);
      return true;
    } finally {
      candidate.destroy();
    }
  }
  private checkSize(candidate: Y.Doc, base: string, ticket: Ticket) {
    const stateBytes = Y.encodeStateAsUpdate(candidate).length;
    // Reserve space for base64, the JSON-escaped base and the largest writer
    // entry for every live top-level node (UUID, ordinal and numeric key).
    const checkpointBytes =
      4 * Math.ceil(stateBytes / 3) +
      Buffer.byteLength(JSON.stringify(base)) +
      Buffer.byteLength(JSON.stringify(ticket)) +
      128 *
        (candidate.getXmlFragment("body").length + this.contributors.size + 1) +
      512;
    if (
      stateBytes > maxStateBytes ||
      checkpointBytes > maxCheckpointBytes ||
      Buffer.byteLength(markdown(candidate)) > maxMarkdownBytes
    )
      reject("document_limit", 4429);
  }
  private image(): Journal {
    const writers: Record<number, Actor> = {};
    const order: Record<number, number> = {};
    this.fragment.toArray().forEach((node, i) => {
      const change = this.writers.get(node);
      if (change) {
        writers[i] = change.actor;
        order[i] = change.order;
      }
    });
    return {
      limitHead: this.limitHead,
      base: this.base,
      revision: this.revision,
      ticket: this.ticket,
      writers,
      order,
      contributors: [...this.contributors.values()].map((c) => c.actor),
      state: Buffer.from(Y.encodeStateAsUpdate(this.doc)).toString("base64"),
    };
  }
  private checkpoint() {
    this.writeCheckpoint(JSON.stringify(this.image()));
  }
  private writeCheckpoint(serialized: string, path = this.path) {
    if (Buffer.byteLength(serialized) > maxCheckpointBytes)
      reject("document_limit", 4429);
    writeFileSync(path + ".new", serialized, {
      mode: 0o600,
    });
    renameSync(path + ".new", path);
  }
  private async reconcile() {
    const head: { epoch: string; revision: number } = await (
      await internal({ ...this.ticket, id: this.viewer }, "check")
    ).json();
    if (head.epoch !== this.ticket.epoch) reject("stale_epoch", 4409);
    if (this.limitHead?.revision === head.revision)
      reject("document_limit", 4429);
    this.limitHead = undefined;
    if (head.revision === this.revision) return;
    const snapshot: Snapshot = await (
      await internal({ ...this.ticket, id: this.viewer }, "load")
    ).json();
    if (snapshot.epoch !== this.ticket.epoch) reject("stale_epoch", 4409);
    if (snapshot.revision === this.revision) return;
    const content = recover(this.base, snapshot.content, markdown(this.doc));
    // A direct API write can race offline typing. Validate the merged snapshot
    // before publishing its diff, keeping the original checkpoint on failure.
    const candidate = new Y.Doc();
    try {
      const vector = Y.encodeStateVector(this.doc);
      Y.applyUpdate(candidate, Y.encodeStateAsUpdate(this.doc));
      if (Buffer.byteLength(content) > maxMarkdownBytes)
        reject("document_limit", 4429);
      patch(candidate, content);
      this.checkSize(candidate, snapshot.content, this.ticket);
      Y.applyUpdate(this.doc, Y.encodeStateAsUpdate(candidate, vector));
    } catch (error) {
      if (error instanceof Error && error.message === "document_limit") {
        this.limitHead = { epoch: snapshot.epoch, revision: snapshot.revision };
        this.checkpoint();
        for (const release of this.savedAdmissions) release();
        this.savedAdmissions.clear();
        this.notify?.("document_limit", 4429);
      }
      throw error;
    } finally {
      candidate.destroy();
    }
    this.base = snapshot.content;
    this.revision = snapshot.revision;
    this.needsSnapshot = true;
    this.checkpoint();
  }
  private async persist(refresh: boolean): Promise<void> {
    if (this.retired) return;
    if (refresh) await this.reconcile();
    if (this.limitHead) reject("document_limit", 4429);
    while (this.contributors.size || this.needsSnapshot) {
      const admissions = [...this.savedAdmissions];
      this.admission = undefined;
      const content = markdown(this.doc);
      const changed = this.version;
      const contributors = new Map(this.contributors),
        writers = new Map(this.writers);
      const image = this.image();
      const ranges = writers.size ? writerRanges(this.doc) : [];
      const storedWriters = Object.entries(image.writers)
        .map(([key, actor]) => ({
          ...ranges[Number(key)]!,
          actor,
          order: image.order?.[Number(key)] ?? 0,
        }))
        .filter((range) => range.start < range.end);

      const response = await internal(
        { ...this.ticket, id: this.viewer },
        "save",
        {
          epoch: this.ticket.epoch,
          revision: this.revision,
          content,
          state: image.state,
          contributors: image.contributors,
          writers: storedWriters,
        },
      );
      if (response.status === 409) {
        const result = await response.json();
        if (result.error?.code === "stale_epoch") reject("stale_epoch", 4409);
        await this.reconcile();
        continue;
      }
      this.revision = (await response.json()).revision;
      for (const release of admissions) {
        this.savedAdmissions.delete(release);
        release();
      }
      this.base = content;
      this.needsSnapshot = false;
      this.retrySave = false;
      for (const [key, v] of contributors)
        if (this.contributors.get(key) === v) this.contributors.delete(key);
      for (const [key, v] of writers)
        if (this.writers.get(key) === v) this.writers.delete(key);
      if (changed !== this.version) this.checkpoint();
      else if (existsSync(this.path)) unlinkSync(this.path);
      for (const path of this.obsoletePaths)
        if (existsSync(path)) unlinkSync(path);
      this.obsoletePaths = [];
      return;
    }
  }
  checkRemote() {
    return this.enqueue(async () => {
      if (this.retired) return;
      await this.reconcile();
      if (this.needsSnapshot || this.retrySave) await this.persist(false);
    });
  }
  flush(refresh = false) {
    return this.enqueue(() => this.persist(refresh));
  }
  apply(viewer: string | null, commit: () => Promise<boolean>) {
    return this.enqueue(async () => {
      if (viewer) this.useViewer(viewer);
      await this.persist(true);
      if (await commit()) await this.persist(true);
    });
  }
  private enqueue(work: () => Promise<void>) {
    const run = this.sequence.then(work);
    this.sequence = run.catch((error: unknown) => {
      if (error instanceof Error && error.message === "invalid_reference")
        this.notify?.("invalid_reference", 4400);
      this.retrySave = !this.limitHead;
    });
    return run;
  }
}
