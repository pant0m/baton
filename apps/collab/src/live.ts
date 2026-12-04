import {
  appendFileSync,
  openSync,
  closeSync,
  fsyncSync,
  truncateSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  statSync,
  renameSync,
  unlinkSync,
  writeFileSync,
  existsSync,
} from "node:fs";
import { basename, dirname, join } from "node:path";
import { isTransactionOrigin, type Connection } from "@hocuspocus/server";
import * as Y from "yjs";
import { validateBody, markdown, patch, recover, writerRanges } from "./body";
import type { Actor, Ticket } from "./ticket";
import { kindOf, reject, resourceKey } from "./ticket";

export type Snapshot = {
  content: string;
  revision: number;
  state: string | null;
  state_revision: number;
  epoch: string;
};
type Change = { actor: Actor; order: number };
type Journal = {
  proofs?: Record<string, { acceptedAt: number }>;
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
function syncDirectory(path: string) {
  const fd = openSync(path, "r");
  try {
    fsyncSync(fd);
  } finally {
    closeSync(fd);
  }
}
function checkRejectedHead(log: Journal, snapshot: Snapshot) {
  if (
    log.limitHead?.epoch === snapshot.epoch &&
    log.limitHead.revision === snapshot.revision
  )
    reject("document_limit", 4429);
}
function recordWriters(
  fragment: Y.XmlFragment,
  events: Y.YEvent<Y.AbstractType<unknown>>[],
  writers: Map<Y.XmlElement | Y.XmlText | Y.XmlHook, Change>,
  change: Change,
) {
  for (const event of events) {
    if (event.target === fragment) {
      for (const item of event.changes.added)
        for (const node of item.content.getContent()) {
          if (node instanceof Y.XmlElement || node instanceof Y.XmlText)
            writers.set(node, change);
        }
    } else {
      const index = event.path[0];
      if (typeof index === "number") writers.set(fragment.get(index), change);
    }
  }
}
function readJournal(path: string): Journal {
  if (statSync(path).size > maxCheckpointBytes) reject("document_limit", 4429);
  const raw = readFileSync(path, "utf8");
  const [header, ...rows] = raw.split("\n");
  const log: Journal = JSON.parse(header!);
  if (!rows.length) return log; // previous single-image format
  const tail = rows.pop()!;
  if (tail)
    truncateSync(path, Buffer.byteLength(raw) - Buffer.byteLength(tail));
  if (!rows.length) return log;
  const doc = new Y.Doc();
  try {
    Y.applyUpdate(doc, Buffer.from(log.state, "base64"));
    const fragment = doc.getXmlFragment("body");
    const writers = new Map<Y.XmlElement | Y.XmlText | Y.XmlHook, Change>();
    let order = 0;
    for (const [key, actor] of Object.entries(log.writers)) {
      const prior = log.order?.[Number(key)] ?? 0;
      order = Math.max(order, prior);
      writers.set(fragment.get(Number(key)), { actor, order: prior });
    }
    fragment.observeDeep((events, txn) =>
      recordWriters(fragment, events, writers, txn.origin),
    );
    for (const line of rows) {
      const { ticket, update, acceptedAt } = JSON.parse(line);
      const actor = { type: ticket.type, id: ticket.id };
      log.ticket = ticket;
      log.contributors = log.contributors.filter((c) => c.id !== actor.id);
      log.contributors.push(actor);
      if (ticket.token) (log.proofs ??= {})[ticket.token] = { acceptedAt };
      Y.applyUpdate(doc, Buffer.from(update, "base64"), {
        actor,
        order: ++order,
      });
    }
    log.writers = {};
    log.order = {};
    fragment.toArray().forEach((node, i) => {
      const writer = writers.get(node);
      if (writer) {
        log.writers[i] = writer.actor;
        log.order![i] = writer.order;
      }
    });
    log.state = Buffer.from(Y.encodeStateAsUpdate(doc)).toString("base64");
    return log;
  } finally {
    doc.destroy();
  }
}
function journalFiles(prefix = "") {
  if (!existsSync(directory)) return [];
  return readdirSync(directory).filter(
    (file) => file.startsWith(prefix) && file.endsWith(".json"),
  );
}

const recoveryDirectory = join(directory, "recovery");
function archiveJournal(file: string) {
  mkdirSync(recoveryDirectory, { recursive: true, mode: 0o700 });
  const path = join(directory, file);
  const saved = join(
    recoveryDirectory,
    file.slice(0, -5) + "_" + crypto.randomUUID() + ".json",
  );
  writeFileSync(saved + ".md", journalMarkdown(path), {
    mode: 0o600,
    flush: true,
  });
  renameSync(path, saved);
  syncDirectory(recoveryDirectory);
  syncDirectory(directory);
}
function journalMarkdown(path: string) {
  const doc = new Y.Doc();
  try {
    Y.applyUpdate(doc, Buffer.from(readJournal(path).state, "base64"));
    return markdown(doc);
  } finally {
    doc.destroy();
  }
}
function archivedDrafts(prefix: string) {
  return existsSync(recoveryDirectory)
    ? readdirSync(recoveryDirectory).filter(
        (file) => file.startsWith(prefix) && file.endsWith(".json"),
      )
    : [];
}
export function recoverDraft(
  workspace: string,
  doc: string,
  id: string | null,
) {
  const prefix = workspace + "_" + doc + "_";
  const archived = archivedDrafts(prefix).map((file) => {
    const [epoch, key] = file.slice(prefix.length, -5).split("_");
    return { id: key ?? epoch, epoch, file };
  });
  if (!id) {
    const stamp = (path: string) => {
      try {
        return statSync(path).mtime.toISOString();
      } catch {
        return undefined;
      }
    };
    return JSON.stringify([
      ...journalFiles(prefix).flatMap((file) => {
        const updated_at = stamp(join(directory, file));
        const epoch = file.slice(prefix.length, -5);
        return updated_at ? [{ id: epoch, epoch, updated_at }] : [];
      }),
      ...archived.flatMap(({ id, epoch, file }) => {
        const updated_at = stamp(join(recoveryDirectory, file));
        return updated_at ? [{ id, epoch, updated_at }] : [];
      }),
    ]);
  }
  const active = join(directory, prefix + id + ".json");
  if (existsSync(active)) return journalMarkdown(active);
  const entry =
    archived.find((d) => d.id === id) ?? archived.find((d) => d.epoch === id);
  return entry
    ? readFileSync(join(recoveryDirectory, entry.file + ".md"), "utf8")
    : null;
}
type Pending = { blocked?: boolean; ticket: Ticket; attempt?: Promise<void> };
const pending = new Map<string, Pending>();

export async function retryPending(
  workspace: string,
  resource: string,
  background = false,
) {
  const key = workspace + "/" + resource;
  const entry = pending.get(key);
  if (!entry) return false;
  if (!entry.attempt) {
    entry.attempt = (async () => {
      const t = entry.ticket;
      let snapshot: Snapshot;
      try {
        snapshot = await (await internal(t, "recover")).json();
      } catch (error) {
        if (!(error instanceof Error && "absent" in error)) throw error;
        for (const file of journalFiles(workspace + "_" + resource + "_"))
          archiveJournal(file);
        pending.delete(key);
        return;
      }
      if (background && entry.blocked && snapshot.epoch === t.epoch) return;
      const doc = new Y.Doc();
      try {
        try {
          await new Live(
            doc,
            { ...t, epoch: snapshot.epoch },
            snapshot,
          ).flush();
        } catch (error) {
          if (!(error instanceof Error && "permanent" in error)) throw error;
          for (const file of journalFiles(workspace + "_" + resource + "_"))
            archiveJournal(file);
        }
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
      pending.set(log.ticket.workspace + "/" + resourceKey(log.ticket), {
        ticket: log.ticket,
      });
    } catch {
      console.error("Unreadable document checkpoint retained", file);
    }
  }
  await retryOffline();
}

export async function retryOffline() {
  for (const entry of pending.values()) {
    const t = entry.ticket;
    try {
      await retryPending(t.workspace, resourceKey(t), true);
    } catch {
      console.error("Pending document checkpoint retained for retry", t.doc);
    }
  }
}
export async function internal(
  ticket: Ticket,
  action: string,
  body?: unknown,
  socketId?: string,
) {
  const response = await fetch(
    new URL(
      (kindOf(ticket) === "issue" ? "/internal/issues/" : "/internal/docs/") +
        ticket.doc +
        "/" +
        action,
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
        ...(socketId
          ? { "X-Baton-Socket": socketId, "X-Baton-Ticket": ticket.token! }
          : {}),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(4500),
    },
  );
  if (response.status === 404 && ["recover", "head", "save"].includes(action))
    throw Object.assign(new Error("rejected"), {
      absent: true,
      permanent: true,
    });
  if (
    action === "save" &&
    response.status >= 400 &&
    response.status < 500 &&
    ![408, 409, 425, 429].includes(response.status)
  )
    throw Object.assign(new Error("rejected"), { permanent: true });
  if (response.status === 409 && (action === "load" || action === "check")) {
    const payload = (await response.json().catch(() => null)) as {
      error?: { code?: string };
    } | null;
    if (payload?.error?.code === "doc_archived") reject("archived", 4409);
    reject("rejected");
  }
  if (response.status === 403 || response.status === 404) reject("rejected");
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
  get key() {
    return resourceKey(this.ticket);
  }
  private proofs: NonNullable<Journal["proofs"]> = {};
  private readonly fragment;
  private readonly path;
  private refused = false;
  private repairLength?: number;
  reopen() {
    this.refused = false;
  }
  private retired = false;
  async retire() {
    this.retired = true;
    await this.sequence;
    if (existsSync(this.path))
      pending.set(this.workspace + "/" + this.key, {
        ticket: this.ticket,
        blocked: this.refused,
      });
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
    this.fragment = doc.getXmlFragment("body");
    this.path = join(
      directory,
      ticket.workspace + "_" + resourceKey(ticket) + "_" + ticket.epoch + ".json",
    );
    this.revision = snapshot.revision;
    this.base = snapshot.content;
    this.needsSnapshot = snapshot.state_revision !== snapshot.revision;
    if (mkdirSync(directory, { recursive: true, mode: 0o700 }))
      syncDirectory(dirname(directory));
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
    if (existsSync(this.path)) {
      const log = readJournal(this.path);
      Object.assign(this.proofs, log.proofs);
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
      this.dropWriters(
        patch(
          doc,
          recoverJournal(log, this.path, base, snapshot.content, markdown(doc)),
        ),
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
    // A retired grant cannot authorize a save in the new epoch. Keep the
    // original journal and expose its exact Markdown for deliberate recovery.
    for (const file of journalFiles(
      ticket.workspace + "_" + resourceKey(ticket) + "_",
    )) {
      if (join(directory, file) !== this.path) archiveJournal(file);
    }
    this.checkSize(doc, this.base, ticket);
    this.fragment.observeDeep((events, tr) => {
      if (!isTransactionOrigin(tr.origin) || tr.origin.source !== "connection")
        return;
      this.limitHead = undefined;
      this.refused = false;
      const t: Ticket = tr.origin.connection.context.socket.ticket;
      const change = {
        actor: { id: t.id, type: t.type },
        order: ++this.version,
      };
      this.ticket = t;
      this.contributors.delete(t.id);
      this.contributors.set(t.id, change);
      recordWriters(this.fragment, events, this.writers, change);
    });
  }
  acceptUpdate(update: Uint8Array, connection: Connection) {
    const version = this.version;
    const candidate = new Y.Doc();
    try {
      Y.applyUpdate(candidate, Y.encodeStateAsUpdate(this.doc));
      let changed = false;
      candidate.once("update", () => {
        changed = true;
      });
      Y.applyUpdate(candidate, update);
      // The protocol would otherwise retain unresolved dependencies outside
      // the admitted image and apply them on a later connection's update.
      if (candidate.store.pendingStructs || candidate.store.pendingDs)
        reject("rejected");
      if (!changed) return false;
      const ticket: Ticket = connection.context.socket.ticket;
      this.checkSize(candidate, this.base, ticket);
      this.journalInput(update, ticket);
      // Commit synchronously with validation. The protocol's subsequent apply
      // recognizes the same Yjs item IDs and only acknowledges the update.
      Y.applyUpdate(this.doc, update, { source: "connection", connection });
      if (version === this.version) {
        const actor = { id: ticket.id, type: ticket.type };
        this.contributors.set(actor.id, { actor, order: ++this.version });
      }
      return true;
    } finally {
      candidate.destroy();
    }
  }
  private journalInput(update: Uint8Array, ticket: Ticket) {
    if (!ticket.token) reject("rejected");
    const acceptedAt = Date.now();
    if (acceptedAt >= ticket.exp * 1000) reject("ticket_expired", 4401);
    const entry =
      JSON.stringify({
        ticket,
        acceptedAt,
        update: Buffer.from(update).toString("base64"),
      }) + "\n";
    try {
      if (this.repairLength !== undefined) {
        truncateSync(this.path, this.repairLength);
        this.repairLength = undefined;
      }
      if (
        !existsSync(this.path) ||
        statSync(this.path).size + Buffer.byteLength(entry) > maxCheckpointBytes
      )
        this.checkpoint();
      const previous = statSync(this.path).size;
      if (previous + Buffer.byteLength(entry) > maxCheckpointBytes)
        reject("document_limit", 4429);
      try {
        appendFileSync(this.path, entry, { flush: true });
      } catch (error) {
        this.repairLength = previous;
        truncateSync(this.path, previous);
        this.repairLength = undefined;
        throw error;
      }
    } catch (error) {
      if (error instanceof Error && error.message === "document_limit")
        throw error;
      reject("rejected");
    }
    this.proofs[ticket.token] = { acceptedAt };
  }
  private checkSize(candidate: Y.Doc, base: string, ticket: Ticket) {
    const body = markdown(candidate);
    const reason = validateBody(body);
    if (reason) reject(reason, reason === "document_limit" ? 4429 : 4403);
    const stateBytes = Y.encodeStateAsUpdate(candidate).length;
    // Reserve space for base64, the JSON-escaped base and the largest writer
    // entry for every live top-level node (UUID, ordinal and numeric key).
    const checkpointBytes =
      4 * Math.ceil(stateBytes / 3) +
      Buffer.byteLength(JSON.stringify(base)) +
      Buffer.byteLength(JSON.stringify(ticket)) +
      Buffer.byteLength(JSON.stringify(this.proofs)) +
      (ticket.token?.length ?? 0) +
      128 *
        (candidate.getXmlFragment("body").length + this.contributors.size + 1) +
      512;
    if (stateBytes > maxStateBytes || checkpointBytes > maxCheckpointBytes)
      reject("document_limit", 4429);
  }
  private dropWriters(replaced: ReadonlySet<string>) {
    if (!replaced.size) return;
    for (const [node] of this.writers) {
      const id = node._item?.id;
      if (!id || node._item?.deleted || replaced.has(id.client + "/" + id.clock))
        this.writers.delete(node);
    }
  }
  private image(
    doc = this.doc,
    base = this.base,
    revision = this.revision,
    replaced?: ReadonlySet<string>,
  ): Journal {
    const writers: Record<number, Actor> = {};
    const order: Record<number, number> = {};
    const changes = new Map(
      [...this.writers].map(([node, change]) => [
        node._item!.id.client + "/" + node._item!.id.clock,
        change,
      ]),
    );
    doc
      .getXmlFragment("body")
      .toArray()
      .forEach((node, i) => {
        const id = node._item!.id;
        const key = id.client + "/" + id.clock;
        const change = replaced?.has(key) ? undefined : changes.get(key);
        if (change) {
          writers[i] = change.actor;
          order[i] = change.order;
        }
      });
    return {
      proofs: { ...this.proofs },
      limitHead: this.limitHead,
      base,
      revision,
      ticket: this.ticket,
      writers,
      order,
      contributors: [...this.contributors.values()].map((c) => c.actor),
      state: Buffer.from(Y.encodeStateAsUpdate(doc)).toString("base64"),
    };
  }
  private checkpoint() {
    this.writeCheckpoint(JSON.stringify(this.image()));
  }
  private writeCheckpoint(serialized: string, path = this.path) {
    if (Buffer.byteLength(serialized) + 1 > maxCheckpointBytes)
      reject("document_limit", 4429);
    writeFileSync(path + ".new", serialized + "\n", {
      flush: true,
      mode: 0o600,
    });
    renameSync(path + ".new", path);
    syncDirectory(dirname(path));
  }
  private async reconcile() {
    const head: { epoch: string; revision: number } = await (
      await internal(this.ticket, "head")
    ).json();
    if (head.epoch !== this.ticket.epoch) reject("stale_epoch", 4409);
    if (this.limitHead?.revision === head.revision)
      reject("document_limit", 4429);
    this.limitHead = undefined;
    if (head.revision === this.revision) return;
    const snapshot: Snapshot = await (
      await internal(this.ticket, "recover")
    ).json();
    if (snapshot.epoch !== this.ticket.epoch) reject("stale_epoch", 4409);
    if (snapshot.revision === this.revision) return;
    const content = recover(this.base, snapshot.content, markdown(this.doc));
    // A direct API write can race offline typing. Validate the merged snapshot
    // before publishing its diff, keeping the original checkpoint on failure.
    const candidate = new Y.Doc();
    let replaced: Set<string>;
    try {
      const vector = Y.encodeStateVector(this.doc);
      Y.applyUpdate(candidate, Y.encodeStateAsUpdate(this.doc));
      if (Buffer.byteLength(content) > maxMarkdownBytes)
        reject("document_limit", 4429);
      replaced = patch(candidate, content);
      this.checkSize(candidate, snapshot.content, this.ticket);
      this.writeCheckpoint(
        JSON.stringify(
          this.image(candidate, snapshot.content, snapshot.revision, replaced),
        ),
      );
      Y.applyUpdate(this.doc, Y.encodeStateAsUpdate(candidate, vector));
    } catch (error) {
      if (error instanceof Error && error.message === "document_limit") {
        this.limitHead = { epoch: snapshot.epoch, revision: snapshot.revision };
        this.checkpoint();
        this.notify?.("document_limit", 4429);
      }
      throw error;
    } finally {
      candidate.destroy();
    }
    this.dropWriters(replaced);
    this.base = snapshot.content;
    this.revision = snapshot.revision;
    this.needsSnapshot = true;
  }
  private async persist(refresh: boolean): Promise<void> {
    if (this.retired || this.refused) return;
    if (refresh) await this.reconcile();
    if (this.limitHead) reject("document_limit", 4429);
    while (this.contributors.size || this.needsSnapshot) {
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

      const response = await internal(this.ticket, "save", {
        epoch: this.ticket.epoch,
        revision: this.revision,
        content,
        state: image.state,
        contributors: image.contributors,
        writers: storedWriters,
        proofs: Object.entries(image.proofs ?? {}).map(([token, proof]) => ({
          token,
          ...proof,
        })),
      });
      if (response.status === 409) {
        const result = await response.json();
        if (result.error?.code === "stale_epoch") reject("stale_epoch", 4409);
        if (result.error?.code !== "revision_conflict")
          throw Object.assign(new Error("rejected"), { permanent: true });
        await this.reconcile();
        continue;
      }
      const saved: { revision: number; content: string } =
        await response.json();
      this.revision = saved.revision;
      for (const [key, proof] of Object.entries(image.proofs ?? {}))
        if (this.proofs[key] === proof) delete this.proofs[key];
      this.base = saved.content;
      this.needsSnapshot = false;
      this.retrySave = false;
      for (const [key, v] of contributors)
        if (this.contributors.get(key) === v) {
          this.contributors.delete(key);
        }
      for (const [key, v] of writers)
        if (this.writers.get(key) === v) this.writers.delete(key);
      if (changed !== this.version) this.checkpoint();
      else if (existsSync(this.path)) unlinkSync(this.path);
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
  apply(commit: () => Promise<boolean>) {
    return this.enqueue(async () => {
      await this.persist(true);
      if (await commit()) await this.persist(true);
    });
  }
  private enqueue(work: () => Promise<void>) {
    const run = this.sequence.then(work);
    this.sequence = run.catch((error: unknown) => {
      if (error instanceof Error && "permanent" in error) {
        this.refused = true;
        if ("absent" in error && existsSync(this.path))
          archiveJournal(basename(this.path));
        this.notify?.("rejected", 4403);
      }
      this.retrySave = !this.limitHead && !this.refused;
    });
    return run;
  }
}
