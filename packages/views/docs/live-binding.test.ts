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

let lastProvider: (MockProviderOptions & { synced: boolean; isAuthenticated: boolean; unsyncedChanges: number; awareness: { getLocalState: () => null; getStates: () => Map<number, unknown> } }) | undefined;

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
  visibility: "workspace",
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

test("waitForOutboundSync resolves true once outbound Yjs updates are acknowledged and false on timeout", async () => {
  const { connectEditor } = await import("./live-binding");
  const doc = { ...baseDoc, id: "doc-outbound-ack" };
  const session = new DocumentSession(doc, vi.fn(), () => {});
  const conn = connectEditor({
    editor: createTestEditor("saved content"),
    session,
    grant,
    url: "ws://localhost/api/collab",
    renew: vi.fn(async () => grant),
    publish: () => {},
    bound: (active) => {
      session.liveBody = active;
    },
    ended: () => {},
  });
  const provider = lastProvider!;
  (provider as unknown as { syncNow: () => void }).syncNow();

  // Simulate an unacknowledged outbound Yjs update
  provider.unsyncedChanges = 2;
  provider.onUnsyncedChanges?.({ number: 2 });
  expect(session.livePending).toBe(true);

  // Times out returning false while unsyncedChanges > 0
  expect(await conn.waitForOutboundSync(25)).toBe(false);

  // Once the collaboration server acknowledges the update (number -> 0), waitForOutboundSync resolves true!
  const pendingWait = conn.waitForOutboundSync(1000);
  provider.unsyncedChanges = 0;
  provider.onUnsyncedChanges?.({ number: 0 });
  expect(await pendingWait).toBe(true);
  expect(session.livePending).toBe(false);
  conn.destroy();
});

test("disconnect recovery never auto-saves a private live draft after another client publishes the document", async () => {
  vi.useFakeTimers();
  try {
    const { connectEditor } = await import("./live-binding");
    const privateBase: DocDetail = {
      ...baseDoc,
      id: "doc-priv-scope-recover",
      visibility: "private",
      revision: 1,
      content: "initial private note",
    };
    const publishedDoc: DocDetail = {
      ...privateBase,
      visibility: "workspace",
      revision: 2,
      content: "initial private note",
    };

    // Case A: Client A disconnects -> Client B publishes (adoptClean advances session.base to rev 2 workspace) -> old socket closes with stale_epoch.
    const saveCallsA: Array<[number, string, string]> = [];
    const sessionA = new DocumentSession(
      privateBase,
      async (base, draft) => {
        saveCallsA.push([base.revision, base.visibility, draft.content]);
        return { ...base, content: draft.content, revision: base.revision + 1 };
      },
      () => {},
    );
    const editorA = createTestEditor("initial private note");
    connectEditor({
      editor: editorA,
      session: sessionA,
      grant,
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => grant),
      publish: () => {},
      bound: (active) => {
        sessionA.liveBody = active;
      },
      ended: () => {},
    });
    const providerA = lastProvider!;
    (providerA as unknown as { syncNow: () => void }).syncNow();

    editorA.commands.setContent(decode("pending local secret", editorA.schema));
    providerA.unsyncedChanges = 1;
    providerA.onUnsyncedChanges?.({ number: 1 });

    // 1. Transient disconnect enters reconnecting mode
    providerA.onClose?.({ event: { code: 1006, reason: "" } });
    // 2. Remote revision 2 (workspace) arrives while solo draft is still clean
    sessionA.remote(publishedDoc);
    expect(sessionA.base.visibility).toBe("workspace");
    expect(sessionA.base.revision).toBe(2);
    // 3. Old live socket receives stale_epoch
    providerA.onClose?.({ event: { code: 4409, reason: "stale_epoch" } });

    await vi.advanceTimersByTimeAsync(5000);
    expect(saveCallsA).toEqual([]);
    expect(sessionA.status).toBe("conflict");
    expect(sessionA.draft.content).toBe("pending local secret");
    expect(sessionA.latest?.visibility).toBe("workspace");

    // Reloading latest retains the private draft locally without uploading it to the workspace doc.
    sessionA.loadLatest();
    expect(sessionA.retained).toHaveLength(1);
    expect(sessionA.retained[0]?.content).toBe("pending local secret");
    expect(sessionA.base.visibility).toBe("workspace");
    expect(saveCallsA).toEqual([]);

    // Case B: Direct stale_epoch without intermediate 1006 reconnecting, after remote(publishedDoc) already ran adoptClean.
    const saveCallsB: Array<[number, string, string]> = [];
    const sessionB = new DocumentSession(
      privateBase,
      async (base, draft) => {
        saveCallsB.push([base.revision, base.visibility, draft.content]);
        return { ...base, content: draft.content, revision: base.revision + 1 };
      },
      () => {},
    );
    const editorB = createTestEditor("initial private note");
    connectEditor({
      editor: editorB,
      session: sessionB,
      grant,
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => grant),
      publish: () => {},
      bound: (active) => {
        sessionB.liveBody = active;
      },
      ended: () => {},
    });
    const providerB = lastProvider!;
    (providerB as unknown as { syncNow: () => void }).syncNow();

    editorB.commands.setContent(decode("direct close secret", editorB.schema));
    providerB.unsyncedChanges = 1;
    providerB.onUnsyncedChanges?.({ number: 1 });
    sessionB.remote(publishedDoc);
    providerB.onClose?.({ event: { code: 4409, reason: "stale_epoch" } });

    await vi.advanceTimersByTimeAsync(5000);
    expect(saveCallsB).toEqual([]);
    expect(sessionB.status).toBe("conflict");
    expect(sessionB.draft.content).toBe("direct close secret");

    // Case C: `rejected` close after cross-scope publish followed by editing title or dismissing banner
    // MUST NOT auto-save the old private draft body into the published workspace doc!
    const saveCallsC: Array<[number, string, string]> = [];
    const sessionC = new DocumentSession(
      privateBase,
      async (base, draft) => {
        saveCallsC.push([base.revision, base.visibility, draft.content]);
        return { ...base, content: draft.content, revision: base.revision + 1 };
      },
      () => {},
    );
    const editorC = createTestEditor("initial private note");
    connectEditor({
      editor: editorC,
      session: sessionC,
      grant,
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => grant),
      publish: () => {},
      bound: (active) => {
        sessionC.liveBody = active;
      },
      ended: () => {},
    });
    const providerC = lastProvider!;
    (providerC as unknown as { syncNow: () => void }).syncNow();

    editorC.commands.setContent(decode("direct close secret", editorC.schema));
    providerC.unsyncedChanges = 1;
    providerC.onUnsyncedChanges?.({ number: 1 });
    sessionC.remote(publishedDoc);
    providerC.onClose?.({ event: { code: 4403, reason: "rejected" } });

    sessionC.edit({ title: "Updated Title After Rejected" });
    sessionC.dismissLiveClose();
    await vi.advanceTimersByTimeAsync(5000);
    expect(saveCallsC).toEqual([]);
    expect(sessionC.status).toBe("conflict");
    expect(sessionC.latest?.visibility).toBe("workspace");
    expect(sessionC.draft.title).toBe("Updated Title After Rejected");
    expect(sessionC.draft.content).toBe("direct close secret");

    // Case D: Unsaved title with clean body across a scope change preserves `pending title` AND actionable `session.latest`!
    const saveCallsD: Array<[number, string, string]> = [];
    const sessionD = new DocumentSession(
      privateBase,
      async (base, draft) => {
        saveCallsD.push([base.revision, base.visibility, draft.title]);
        return { ...base, title: draft.title, revision: base.revision + 1 };
      },
      () => {},
    );
    const editorD = createTestEditor("initial private note");
    connectEditor({
      editor: editorD,
      session: sessionD,
      grant,
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => grant),
      publish: () => {},
      bound: (active) => {
        sessionD.liveBody = active;
      },
      ended: () => {},
    });
    const providerD = lastProvider!;
    (providerD as unknown as { syncNow: () => void }).syncNow();

    sessionD.edit({ title: "pending title" });
    // Trigger local editor track with identical markdown content (e.g. type + undo)
    editorD.commands.setContent(decode("initial private note", editorD.schema));
    providerD.unsyncedChanges = 1;
    providerD.onUnsyncedChanges?.({ number: 1 });

    sessionD.remote(publishedDoc);
    expect(sessionD.status).toBe("conflict");
    providerD.onClose?.({ event: { code: 4409, reason: "stale_epoch" } });

    await vi.advanceTimersByTimeAsync(5000);
    expect(saveCallsD).toEqual([]);
    expect(sessionD.status).toBe("conflict");
    expect(sessionD.draft.title).toBe("pending title");
    expect(sessionD.latest).toEqual(publishedDoc);

    sessionD.loadLatest();
    expect(sessionD.status).toBe("saved");
    expect(sessionD.retained).toHaveLength(1);
    expect(sessionD.retained[0]?.title).toBe("pending title");

    // Case E: An in-flight title save completing AFTER a cross-scope live close (`projectId: "proj-1" -> null`)
    // MUST NOT clear `status === "conflict"` or schedule an auto-save of the unsynced project-only body into workspace root!
    type TestDoc = typeof privateBase;
    const projectBase: TestDoc = {
      ...privateBase,
      visibility: "workspace",
      projectId: "proj-1",
      content: "initial project note",
      revision: 1,
    };
    const movedToWorkspaceDoc: TestDoc = {
      ...projectBase,
      projectId: null,
      revision: 2,
    };
    const saveCallsE: Array<{ revision: number; projectId: string | null; title: string; content: string }> = [];
    let resolveInFlightTitleSave!: (doc: TestDoc) => void;
    const sessionE = new DocumentSession(
      projectBase,
      (base, draft) => {
        saveCallsE.push({
          revision: base.revision,
          projectId: base.projectId,
          title: draft.title,
          content: draft.content,
        });
        return new Promise<TestDoc>((resolve) => {
          resolveInFlightTitleSave = resolve;
        });
      },
      () => {},
    );
    const editorE = createTestEditor("initial project note");
    connectEditor({
      editor: editorE,
      session: sessionE,
      grant: {
        ...grant,
        scope: { visibility: "workspace" as const, project_id: "proj-1" },
      },
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => ({
        ...grant,
        scope: { visibility: "workspace" as const },
      })),
      publish: () => {},
      bound: (active) => {
        sessionE.liveBody = active;
      },
      ended: () => {},
    });
    const providerE = lastProvider!;
    (providerE as unknown as { syncNow: () => void }).syncNow();

    // User types restricted body inside the live collaborative editor (unsynced), while solo draft is still clean.
    editorE.commands.setContent(decode("project-only unsynced body", editorE.schema));
    providerE.unsyncedChanges = 1;
    providerE.onUnsyncedChanges?.({ number: 1 });

    // Server broadcasts project move (`projectId: null`, rev 2) before live socket closes; clean solo base adopts rev 2.
    sessionE.remote(movedToWorkspaceDoc);

    // User edits title and triggers an in-flight REST save while live socket is still open.
    sessionE.edit({ title: "Renamed Title" });
    const titleFlushPromise = sessionE.flush();
    expect(saveCallsE).toHaveLength(1);
    expect(saveCallsE[0]?.content).toBe("initial project note");

    // Live socket closes (`rejected` or `stale_epoch`), capturing `"project-only unsynced body"` into cross-scope `"conflict"`!
    providerE.onClose?.({ event: { code: 4403, reason: "rejected" } });
    expect(sessionE.status).toBe("conflict");
    expect(sessionE.draft.content).toBe("project-only unsynced body");

    // Now the in-flight title save resolves at revision 3 (`projectId: null`).
    resolveInFlightTitleSave({
      ...movedToWorkspaceDoc,
      title: "Renamed Title",
      revision: 3,
    });
    await titleFlushPromise;
    await vi.advanceTimersByTimeAsync(5000);

    // MUST stay in `"conflict"`, MUST NOT auto-save `"project-only unsynced body"` at revision 3!
    expect(saveCallsE).toHaveLength(1);
    expect(sessionE.status).toBe("conflict");
    expect(sessionE.draft.content).toBe("project-only unsynced body");
    expect(sessionE.latest?.revision).toBe(3);

    // Case F: Consecutive A (workspace root) -> B (project) -> A (workspace root) moves!
    // After clean online renewal into B advances `liveBase` to B, unsynced edits formed in B MUST enter
    // cross-scope `"conflict"` when the document moves back to A and closes — NEVER merging/auto-saving into A!
    const rootDocA1: TestDoc = {
      ...privateBase,
      visibility: "workspace",
      projectId: null,
      content: "shared root paragraph",
      revision: 1,
    };
    const projectDocB2: TestDoc = {
      ...rootDocA1,
      projectId: "proj-B",
      revision: 2,
    };
    const rootDocA3: TestDoc = {
      ...rootDocA1,
      projectId: null,
      revision: 3,
    };
    const saveCallsF: Array<{ revision: number; projectId: string | null; content: string }> = [];
    const sessionF = new DocumentSession(
      rootDocA1,
      async (base, draft) => {
        saveCallsF.push({
          revision: base.revision,
          projectId: base.projectId,
          content: draft.content,
        });
        return { ...base, content: draft.content, revision: base.revision + 1 };
      },
      () => {},
    );
    const editorF = createTestEditor("shared root paragraph");
    let nextRenewScope: { visibility: "workspace"; project_id?: string } = {
      visibility: "workspace",
      project_id: "proj-B",
    };
    connectEditor({
      editor: editorF,
      session: sessionF,
      grant: {
        ...grant,
        scope: { visibility: "workspace" as const },
      },
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => ({
        ...grant,
        ticket: "e30.renewed-proj-B",
        scope: nextRenewScope,
      })),
      publish: () => {},
      bound: (active) => {
        sessionF.liveBody = active;
      },
      ended: () => {},
    });
    const providerF = lastProvider!;
    await providerF.token();
    providerF.isAuthenticated = true;
    (providerF as unknown as { syncNow: () => void }).syncNow();

    // Step 2: Document moves A -> B; clean online token renewal succeeds (`unsyncedChanges === 0`),
    // and `session.remote(projectDocB2)` updates `session.base` to B.
    await expect(providerF.token()).resolves.toBe("e30.renewed-proj-B");
    sessionF.remote(projectDocB2);

    // Step 3: User types an unsynced secret inside project B, then document moves back B -> A (`rootDocA3`)
    // and client receives `session.remote(rootDocA3)` before the live connection closes!
    editorF.commands.setContent(decode("secret typed inside project B", editorF.schema));
    providerF.unsyncedChanges = 1;
    providerF.onUnsyncedChanges?.({ number: 1 });
    sessionF.remote(rootDocA3);

    // Step 4: Live connection closes due to scope change (`stale_epoch` or `rejected`).
    nextRenewScope = { visibility: "workspace" };
    await expect(providerF.token()).rejects.toThrow("stale_epoch");
    await vi.advanceTimersByTimeAsync(5000);

    expect(saveCallsF).toEqual([]);
    expect(sessionF.status).toBe("conflict");
    expect(sessionF.base.projectId).toBe("proj-B");
    expect(sessionF.latest?.projectId).toBeNull();
    expect(sessionF.draft.content).toBe("secret typed inside project B");

    // Case G: Initial `connectEditor` when minted `grant.scope` already carries `project_id: "proj-B"`
    // before `session.remote` updated `session.base` (`projectId: null`)!
    const saveCallsG: Array<{ revision: number; projectId: string | null; content: string }> = [];
    const sessionG = new DocumentSession(
      rootDocA1,
      async (base, draft) => {
        saveCallsG.push({
          revision: base.revision,
          projectId: base.projectId,
          content: draft.content,
        });
        return { ...base, content: draft.content, revision: base.revision + 1 };
      },
      () => {},
    );
    const editorG = createTestEditor("shared root paragraph");
    connectEditor({
      editor: editorG,
      session: sessionG,
      grant: {
        ...grant,
        scope: { visibility: "workspace" as const, project_id: "proj-B" },
      },
      url: "ws://localhost/api/collab",
      renew: vi.fn(async () => ({
        ...grant,
        scope: { visibility: "workspace" as const },
      })),
      publish: () => {},
      bound: (active) => {
        sessionG.liveBody = active;
      },
      ended: () => {},
    });
    const providerG = lastProvider!;
    await providerG.token();
    providerG.isAuthenticated = true;
    (providerG as unknown as { syncNow: () => void }).syncNow();

    editorG.commands.setContent(decode("secret typed on initial scoped grant", editorG.schema));
    providerG.unsyncedChanges = 1;
    providerG.onUnsyncedChanges?.({ number: 1 });
    sessionG.remote(rootDocA3);
    providerG.onClose?.({ event: { code: 4409, reason: "stale_epoch" } });
    await vi.advanceTimersByTimeAsync(5000);

    expect(saveCallsG).toEqual([]);
    expect(sessionG.status).toBe("conflict");
    expect(sessionG.base.projectId).toBe("proj-B");
    expect(sessionG.draft.content).toBe("secret typed on initial scoped grant");

    // Case H: Out-of-order browser `renew()` responses during A -> B (hung) -> C (completes) -> B (arrives late)
    // while holding unsynced edits in C MUST NOT revert `liveBase` / `grant` back to B or falsely trigger `stale_epoch`!
    const projectDocC3: TestDoc = {
      ...rootDocA1,
      projectId: "proj-C",
      revision: 3,
    };
    const rootDocA4: TestDoc = {
      ...rootDocA1,
      projectId: null,
      revision: 4,
    };
    const endedReasonsH: string[] = [];
    const sessionH = new DocumentSession(
      rootDocA1,
      async (base, draft) => ({ ...base, content: draft.content, revision: base.revision + 1 }),
      () => {},
    );
    const editorH = createTestEditor("shared root paragraph");
    let renewCountH = 0;
    let resolveDelayedB!: (value: {
      enabled: true;
      epoch: string;
      ticket: string;
      expires_at: number;
      scope: { visibility: "workspace"; project_id: string };
    }) => void;
    connectEditor({
      editor: editorH,
      session: sessionH,
      grant: {
        ...grant,
        scope: { visibility: "workspace" as const },
      },
      url: "ws://localhost/api/collab",
      renew: () => {
        renewCountH++;
        if (renewCountH === 1) {
          return new Promise((resolve) => {
            resolveDelayedB = resolve;
          });
        }
        return Promise.resolve({
          ...grant,
          ticket: "e30.ticket-C",
          scope: { visibility: "workspace" as const, project_id: "proj-C" },
        });
      },
      publish: () => {},
      bound: (active) => {
        sessionH.liveBody = active;
      },
      ended: (reason) => {
        endedReasonsH.push(reason);
      },
    });
    const providerH = lastProvider!;
    await providerH.token();
    providerH.isAuthenticated = true;
    (providerH as unknown as { syncNow: () => void }).syncNow();

    // Start renew #1 (B, hung in flight), then complete renew #2 (C) while clean!
    const delayedBTokenPromise = providerH.token();
    await expect(providerH.token()).resolves.toBe("e30.ticket-C");
    sessionH.remote(projectDocC3);

    // Type an unsynced edit inside C, then let delayed renew #1 (B) arrive out-of-order!
    editorH.commands.setContent(decode("unsynced edit inside project C", editorH.schema));
    providerH.unsyncedChanges = 1;
    providerH.onUnsyncedChanges?.({ number: 1 });

    resolveDelayedB({
      ...grant,
      ticket: "e30.ticket-B",
      scope: { visibility: "workspace", project_id: "proj-B" },
    });
    await expect(delayedBTokenPromise).resolves.toBe("e30.ticket-C");
    await Promise.resolve();
    expect(endedReasonsH).toEqual([]);

    // Confirm `liveBase` stayed on C (not reverted to B): moving C -> A and closing records base `proj-C`!
    sessionH.remote(rootDocA4);
    providerH.onClose?.({ event: { code: 4409, reason: "stale_epoch" } });
    expect(sessionH.status).toBe("conflict");
    expect(sessionH.base.projectId).toBe("proj-C");
  } finally {
    vi.useRealTimers();
  }
});
