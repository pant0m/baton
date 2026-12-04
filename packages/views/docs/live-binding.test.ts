import type { DocDetail } from "@baton/core";
import { decode, extensions } from "@baton/editor";
import { Editor } from "@tiptap/core";
import { afterEach, expect, test, vi } from "vitest";
import { DocumentSession } from "./document-session";

type MockProviderOptions = {
  token: () => Promise<string>;
  onAuthenticated?: () => void;
  onUnsyncedChanges?: (payload: { number: number }) => void;
  onSynced?: (payload: { state: boolean }) => void;
  onClose?: (payload: { event: { code: number; reason: string } }) => void;
  onAuthenticationFailed?: (payload: { reason: string }) => void;
};

let lastProvider: (MockProviderOptions & { synced: boolean; unsyncedChanges: number; awareness: { getLocalState: () => null; getStates: () => Map<number, unknown> } }) | undefined;

vi.mock("@hocuspocus/provider", () => ({
  HocuspocusProviderWebsocket: class {
    destroy() {}
  },
  HocuspocusProvider: class {
    synced = false;
    unsyncedChanges = 0;
    isAuthenticated = false;
    awareness = {
      clientID: 1,
      getLocalState: () => null,
      setLocalState() {},
      setLocalStateField() {},
      getStates: () => new Map<number, unknown>(),
      on() {},
      off() {},
    };
    attach() {}
    private options: MockProviderOptions;
    constructor(options: MockProviderOptions) {
      this.options = options;
      lastProvider = Object.assign(this, options);
    }
    setAwarenessField() {}
    onMessage() {}
    destroy() {}
    syncNow() {
      this.synced = true;
      this.options.onSynced?.({ state: true });
    }
  },
}));

const baseDoc: DocDetail = {
  id: "doc-live-close",
  workspaceId: "ws-1",
  projectId: null,
  parentId: null,
  folderId: null,
  title: "Spec",
  icon: "doc",
  position: 0,
  revision: 1,
  createdByType: "member",
  createdById: "alice",
  updatedByType: "member",
  updatedById: "alice",
  archivedAt: null,
  createdAt: "2026-12-03T00:00:00Z",
  updatedAt: "2026-12-03T00:00:00Z",
  content: "saved content",
};

const grant = {
  enabled: true as const,
  epoch: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee",
  ticket: "eyJ0eXBlIjoibWVtYmVyIiwiaWQiOiJhbGljZSIsIm5hbWUiOiJBbGljZSJ9.sig",
  expires_at: Math.floor(Date.now() / 1000) + 300,
};

const editors: Editor[] = [];

function createTestEditor(content: string) {
  const element = document.createElement("div");
  const editor = new Editor({ element, extensions, content: "", injectCSS: false });
  editor.commands.setContent(decode(content, editor.schema), { emitUpdate: false });
  editors.push(editor);
  return editor;
}

afterEach(() => {
  lastProvider = undefined;
  while (editors.length > 0) editors.pop()?.destroy();
});

test("closing a live connection because the document was archived records no recovery panel", async () => {
  const { connectEditor } = await import("./live-binding");
  const editor = createTestEditor("saved content");
  const session = new DocumentSession(baseDoc, vi.fn(), () => {});
  const ended = vi.fn();

  connectEditor({
    editor,
    session,
    grant,
    url: "ws://localhost/api/collab",
    renew: vi.fn(async () => ({ enabled: false as const })),
    publish: () => {},
    bound: (active) => {
      session.liveBody = active;
    },
    ended,
  });

  (lastProvider as unknown as { syncNow: () => void }).syncNow();
  editor.commands.setContent(decode("acknowledged before archive", editor.schema));
  lastProvider!.onClose?.({ event: { code: 1000, reason: "archived" } });

  expect(ended).toHaveBeenCalledWith("archived", false);
  expect(session.closedLive).toBeUndefined();
  expect(session.rejectedLive).toBe(false);
});

test("token renewal disabled after archive stops cleanly without recording stale_epoch recovery", async () => {
  const { connectEditor } = await import("./live-binding");
  const editor = createTestEditor("saved content");
  const session = new DocumentSession(baseDoc, vi.fn(), () => {});
  const ended = vi.fn();

  connectEditor({
    editor,
    session,
    grant,
    url: "ws://localhost/api/collab",
    renew: vi.fn(async () => ({ enabled: false as const })),
    publish: () => {},
    bound: () => {},
    ended,
  });

  // First token() call consumes initial grant; second calls renew() which returns { enabled: false }.
  await lastProvider!.token();
  await expect(lastProvider!.token()).rejects.toThrow("archived");
  await new Promise<void>((r) => queueMicrotask(r));

  expect(ended).toHaveBeenCalledWith("archived", false);
  expect(session.closedLive).toBeUndefined();
});

test("real disconnects record recovery panel only when unsaved local content exists", async () => {
  const { connectEditor } = await import("./live-binding");

  // 1. Clean viewer rejected -> no recovery panel, rejectedLive = true.
  const cleanEditor = createTestEditor("saved content");
  const cleanSession = new DocumentSession(baseDoc, vi.fn(), () => {});
  connectEditor({
    editor: cleanEditor,
    session: cleanSession,
    grant,
    url: "ws://localhost/api/collab",
    renew: vi.fn(async () => grant),
    publish: () => {},
    bound: () => {},
    ended: () => {},
  });
  (lastProvider as unknown as { syncNow: () => void }).syncNow();
  lastProvider!.onClose?.({ event: { code: 1000, reason: "rejected" } });
  expect(cleanSession.closedLive).toBeUndefined();
  expect(cleanSession.rejectedLive).toBe(true);

  // 2. Dirty editor rejected -> recovery panel retained with unsaved local markdown.
  const dirtyEditor = createTestEditor("saved content");
  const dirtySession = new DocumentSession(baseDoc, vi.fn(), () => {});
  connectEditor({
    editor: dirtyEditor,
    session: dirtySession,
    grant,
    url: "ws://localhost/api/collab",
    renew: vi.fn(async () => grant),
    publish: () => {},
    bound: () => {},
    ended: () => {},
  });
  (lastProvider as unknown as { syncNow: () => void }).syncNow();
  dirtyEditor.commands.setContent(decode("unsaved local edit", dirtyEditor.schema));
  lastProvider!.onClose?.({ event: { code: 1000, reason: "rejected" } });
  expect(dirtySession.closedLive).toMatchObject({
    reason: "rejected",
    epoch: grant.epoch,
    content: "unsaved local edit",
  });
});

test("returning to a doc left moments ago binds its connected session at once", async () => {
  const { connectEditor } = await import("./live-binding");
  const doc = { ...baseDoc, id: "doc-warm-return" };
  const first = new DocumentSession(doc, vi.fn(), () => {});
  const options = {
    grant,
    url: "ws://localhost/api/collab",
    renew: vi.fn(async () => grant),
    publish: () => {},
    ended: vi.fn(),
  };
  const left = connectEditor({ ...options, editor: createTestEditor("saved content"), session: first, bound: () => {} });
  const provider = lastProvider as unknown as { syncNow: () => void; destroy: () => void };
  provider.syncNow();
  const destroy = vi.spyOn(provider, "destroy");
  left.destroy();
  expect(destroy).not.toHaveBeenCalled();

  const bound = vi.fn();
  const second = new DocumentSession(doc, vi.fn(), () => {});
  const back = connectEditor({ ...options, editor: createTestEditor("saved content"), session: second, bound });
  expect(lastProvider).toBe(provider);
  await new Promise<void>((r) => queueMicrotask(r));
  expect(bound).toHaveBeenCalledWith(true);
  back.destroy();
});
