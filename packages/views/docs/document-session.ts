import { generateClientOpId } from "@baton/core";
import { merge } from "@baton/editor";

type Draft = { title: string; content: string };
type ScopeFields = {
  visibility?: "workspace" | "private";
  projectId?: string | null;
};
type Revision = Draft & { revision: number } & ScopeFields;

export function sameDocumentScope(a: ScopeFields, b: ScopeFields): boolean {
  return (
    (a.visibility ?? "workspace") === (b.visibility ?? "workspace") &&
    (a.projectId ?? null) === (b.projectId ?? null)
  );
}
export class DocumentConflict<T extends Revision> extends Error {
  constructor(readonly latest: T) {
    super();
  }
}
export class DocumentSession<T extends Revision> {
  readonly storageId = generateClientOpId();
  restored: Revision[] = [];
  storageFailed = false;
  private suspended = false;
  get hasUnsaved() {
    return this.dirty || this.pending || this.retained.length > 0;
  }
  draftsToKeep() {
    const own = this.retained.filter(d => !this.restored.includes(d));
    return this.dirty || this.pending
      ? [...own, { title: this.draft.title, content: this.draft.content, revision: this.base.revision }]
      : own;
  }
  discardRetained(index: number) {
    this.retained.splice(index, 1);
    this.changed();
  }
  discardAll() {
    clearTimeout(this.timer);
    this.discardGeneration++;
    this.suspended = true;
    this.pending = false;
    this.livePending = false;
    this.draft = this.base;
    this.retained = [];
    this.restored = [];
    this.latest = undefined;
    this.error = undefined;
    this.closedLive = undefined;
    this.rejectedLive = false;
    this.status = "saved";
  }
  suspend() {
    this.suspended = true;
    clearTimeout(this.timer);
  }
  resume() {
    this.suspended = false;
    this.schedule();
  }
  limitedBodyBytes?: number;
  rejectedLive = false;
  closedLive?: {
    reason: "rejected" | "stale_epoch";
    epoch: string;
    content: string;
    seq: number;
  };
  private closeSeq = 0;
  recordLiveClose(
    reason: "rejected" | "stale_epoch",
    epoch: string,
    content: string,
    originBase?: T,
  ) {
    this.closedLive = { reason, epoch, content, seq: ++this.closeSeq };
    if (reason === "rejected") {
      const current =
        this.latest && this.latest.revision > this.base.revision
          ? this.latest
          : this.base;
      if (originBase && !sameDocumentScope(originBase, current)) {
        this.applyCrossScopeDraft(originBase, current, content);
        return;
      }
      this.rejectedLive = true;
      this.draft = { ...this.draft, content };
    }
    this.changed();
  }
  dismissLiveClose() {
    this.closedLive = undefined;
    if (this.rejectedLive) {
      this.rejectedLive = false;
      if (this.status !== "conflict") {
        this.schedule();
      }
    }
    this.changed();
  }
  holdLimitedBody(base: T, content: string) {
    this.limitedBodyBytes = new TextEncoder().encode(content).length;
    this.recoverBody(base, content);
    this.changed();
  }
  liveBody = false;
  livePending = false;
  base: T;
  draft: Draft;
  status: "saved" | "saving" | "conflict" | "error" = "saved";
  retained: Revision[] = [];
  error: unknown;
  latest?: T;
  private composing = false;
  private pending = false;
  private flushSeq = 0;
  private inFlightSeq = 0;
  private discardGeneration = 0;
  private inFlight?: Promise<void>;
  private acknowledge?: () => void;
  private timer?: ReturnType<typeof setTimeout>;
  private lastEdit = 0;

  constructor(
    initial: T,
    private save: (base: T, draft: Draft) => Promise<T>,
    private changed: () => void,
  ) {
    this.base = initial;
    this.draft = initial;
  }
  subscribe(listener: () => void) {
    this.changed = listener;
  }
  get canJoinLive() {
    return (
      !this.rejectedLive &&
      this.limitedBodyBytes === undefined &&
      this.status === "saved" &&
      !this.pending &&
      !this.composing &&
      !this.dirty
    );
  }
  private applyCrossScopeDraft(base: T, current: T, content: string) {
    const hasUnsavedBody =
      content !== base.content && content !== current.content;
    const trimmedTitle = this.draft.title.trim();
    const hasUnsavedTitle =
      trimmedTitle !== base.title && trimmedTitle !== current.title;
    if (hasUnsavedBody || hasUnsavedTitle || this.status === "conflict") {
      clearTimeout(this.timer);
      this.rejectedLive = false;
      this.latest = current;
      this.base = base;
      this.draft = {
        title: this.draft.title,
        content: hasUnsavedBody ? content : this.draft.content,
      };
      this.status = "conflict";
      this.changed();
      return;
    }
    this.base = this.draft = current;
    this.latest = undefined;
    this.status = "saved";
    this.changed();
  }
  recoverBody(base: T, content: string) {
    const current =
      this.latest && this.latest.revision > this.base.revision
        ? this.latest
        : this.base;
    if (!sameDocumentScope(base, current)) {
      this.applyCrossScopeDraft(base, current, content);
      return;
    }
    const recovered = merge(base.content, this.base.content, content);
    if (recovered === null) {
      this.latest = current;
      this.base = base;
      this.draft = { ...this.draft, content };
      this.status = "conflict";
      this.changed();
    } else if (recovered !== this.draft.content)
      this.edit({ content: recovered });
  }
  get isComposing() {
    return this.composing;
  }
  private get dirty() {
    return (
      this.base.title !== this.draft.title.trim() ||
      this.base.content !== this.draft.content
    );
  }
  edit(change: Partial<Draft>) {
    this.draft = { ...this.draft, ...change };
    this.rejectedLive = false;
    if (this.limitedBodyBytes !== undefined && change.content !== undefined) {
      const bytes = new TextEncoder().encode(change.content).length;
      if (bytes < this.limitedBodyBytes && bytes <= 2 * 1024 * 1024) this.limitedBodyBytes = undefined;
    }
    this.lastEdit = Date.now();
    if (this.status !== "conflict")
      this.status = this.dirty || this.pending ? "saving" : "saved";
    this.adoptClean();
    this.schedule();
    this.changed();
  }
  compose(active: boolean) {
    this.composing = active;
    if (!active) {
      this.lastEdit = Date.now();
      this.acknowledge?.();
      this.acknowledge = undefined;
      this.adoptClean();
    }
    this.schedule();
  }
  remote(doc: T) {
    if (doc.revision === this.base.revision) {
      if (sameDocumentScope(this.base, doc)) {
        this.base = {
          ...doc,
          title: this.base.title,
          content: this.base.content,
          revision: this.base.revision,
        };
      }
      return;
    }
    if (
      doc.revision < this.base.revision ||
      (this.latest && doc.revision < this.latest.revision)
    )
      return;
    this.latest = doc;
    if ((this.dirty || this.pending) && !sameDocumentScope(this.base, doc)) {
      clearTimeout(this.timer);
      this.status = "conflict";
      this.changed();
      return;
    }
    this.adoptClean();
  }
  private adoptClean() {
    if (
      this.latest &&
      !this.dirty &&
      !this.pending &&
      !this.composing &&
      this.status !== "conflict"
    ) {
      if (this.latest.revision > this.base.revision)
        this.base = this.draft = this.latest;
      this.latest = undefined;
      this.changed();
    }
  }
  loadLatest() {
    if (!this.latest || this.composing) return;
    this.retained.push({ ...this.draft, revision: this.base.revision });
    this.base = this.draft = this.latest;
    this.latest = undefined;
    this.status = "saved";
    this.changed();
  }
  private schedule() {
    clearTimeout(this.timer);
    if (
      !this.rejectedLive &&
      this.limitedBodyBytes === undefined &&
      !this.suspended &&
      this.status === "saving" &&
      this.dirty &&
      !this.pending &&
      !this.composing
    ) {
      this.timer = setTimeout(
        () => void this.flush(),
        Math.max(0, this.lastEdit + 1500 - Date.now()),
      );
    }
  }
  private currentStatus(): "saved" | "saving" | "conflict" | "error" {
    return this.status;
  }
  async flush() {
    if (
      this.rejectedLive ||
      this.limitedBodyBytes !== undefined ||
      !this.dirty ||
      this.pending ||
      this.composing ||
      this.status === "conflict"
    )
      return;
    this.pending = true;
    const sentBase = this.base;
    const sent = this.draft;
    const seq = ++this.flushSeq;
    const gen = this.discardGeneration;
    this.inFlightSeq = seq;
    const task = (async () => {
      try {
        const saved = await this.save(sentBase, sent);
        if (gen !== this.discardGeneration) return;
        const apply = () => {
          if (gen !== this.discardGeneration) return;
          this.pending = false;
          if (
            this.status === "conflict" ||
            !sameDocumentScope(this.base, saved)
          ) {
            clearTimeout(this.timer);
            if (!this.latest || saved.revision >= this.latest.revision) {
              this.latest = saved;
            }
            if (this.draft.title === sent.title) {
              this.draft = { ...this.draft, title: saved.title };
            }
            this.status = "conflict";
            this.changed();
            return;
          }
          const content = merge(sent.content, saved.content, this.draft.content);
          if (
            content === null ||
            (sent.title.trim() !== this.draft.title.trim() &&
              saved.title !== sent.title.trim() &&
              saved.title !== this.draft.title.trim())
          ) {
            this.remoteConflict(saved);
          } else {
            this.draft = {
              content,
              title:
                this.draft.title === sent.title ? saved.title : this.draft.title,
            };
            this.retained = this.retained.filter(d => d.content !== saved.content || d.title !== saved.title);
            this.base = saved;
            this.status = this.dirty ? "saving" : "saved";
            this.adoptClean();
            this.schedule();
          }
          this.changed();
        };
        if (this.composing) this.acknowledge = apply;
        else apply();
      } catch (error) {
        if (gen !== this.discardGeneration) return;
        this.pending = false;
        if (this.status === "conflict") {
          if (
            error instanceof DocumentConflict &&
            (!this.latest || error.latest.revision >= this.latest.revision)
          ) {
            this.latest = error.latest;
          }
          this.changed();
          return;
        }
        if (error instanceof DocumentConflict) this.remoteConflict(error.latest);
        else {
          this.status = "error";
          this.error = error;
        }
        this.changed();
      } finally {
        if (this.inFlightSeq === seq) {
          this.inFlight = undefined;
        }
      }
    })();
    this.inFlight = task;
    await task;
  }
  async ensureSynced(): Promise<
    | { ok: true; revision: number }
    | { ok: false; reason: "conflict" | "unsaved" }
    | { ok: false; reason: "error"; error: unknown }
  > {
    clearTimeout(this.timer);
    if (this.inFlight) {
      await this.inFlight;
    }
    while (
      this.dirty &&
      !this.pending &&
      !this.composing &&
      !this.rejectedLive &&
      this.limitedBodyBytes === undefined &&
      this.currentStatus() !== "conflict"
    ) {
      clearTimeout(this.timer);
      await this.flush();
      const afterStatus = this.currentStatus();
      if (afterStatus === "error" || afterStatus === "conflict") {
        break;
      }
    }
    const finalStatus = this.currentStatus();
    if (finalStatus === "conflict") {
      return { ok: false, reason: "conflict" };
    }
    if (finalStatus === "error") {
      return { ok: false, reason: "error", error: this.error };
    }
    if (
      this.dirty ||
      this.pending ||
      this.livePending ||
      this.composing ||
      this.rejectedLive ||
      this.limitedBodyBytes !== undefined
    ) {
      return { ok: false, reason: "unsaved" };
    }
    return { ok: true, revision: this.base.revision };
  }
  private remoteConflict(latest: T) {
    if (!this.latest || latest.revision >= this.latest.revision)
      this.latest = latest;
    this.status = "conflict";
  }
}
