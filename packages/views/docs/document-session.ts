import { generateClientOpId } from "@baton/core";
import { merge } from "@baton/editor";

type Draft = { title: string; content: string };
type Revision = Draft & { revision: number };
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
  ) {
    this.closedLive = { reason, epoch, content, seq: ++this.closeSeq };
    if (reason === "rejected") {
      this.rejectedLive = true;
      this.draft = { ...this.draft, content };
    }
    this.changed();
  }
  dismissLiveClose() {
    this.closedLive = undefined;
    if (this.rejectedLive) {
      this.rejectedLive = false;
      this.schedule();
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
  recoverBody(base: T, content: string) {
    const recovered = merge(base.content, this.base.content, content);
    if (recovered === null) {
      this.latest = this.base;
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
    if (
      doc.revision <= this.base.revision ||
      (this.latest && doc.revision < this.latest.revision)
    )
      return;
    this.latest = doc;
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
    const sent = this.draft;
    try {
      const saved = await this.save(this.base, sent);
      const apply = () => {
        this.pending = false;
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
      this.pending = false;
      if (error instanceof DocumentConflict) this.remoteConflict(error.latest);
      else {
        this.status = "error";
        this.error = error;
      }
      this.changed();
    }
  }
  private remoteConflict(latest: T) {
    if (!this.latest || latest.revision >= this.latest.revision)
      this.latest = latest;
    this.status = "conflict";
  }
}
