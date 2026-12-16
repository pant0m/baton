import type { Editor } from "@tiptap/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";

let lastTestCollabProvider:
  | {
      synced: boolean;
      unsyncedChanges: number;
      syncNow: () => void;
    }
  | undefined;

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
    private options: { onSynced?: (payload: { state: boolean }) => void };
    constructor(options: { onSynced?: (payload: { state: boolean }) => void }) {
      this.options = options;
      lastTestCollabProvider = Object.assign(this, options);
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
import { GlobalCreateIssue } from "../issues/global-create-issue";
import { mountIssues, project } from "../issues/issue-test-support";
import { CreateIssueProvider, type InitialIssueDraft } from "../shared/create-issue-context";
import { activeAgent, workspace } from "../test-support";
import { buildIssueDraftFromDocSnippet } from "./doc-issue-draft";
import { DocsPage } from "./docs-page";

const timestamp = "2026-12-05T10:00:00Z";

function makeWireDoc(
  id: string,
  title: string,
  content: string,
  visibility: "workspace" | "private" = "workspace",
  revision = 1,
) {
  return {
    id,
    workspace_id: workspace.id,
    project_id: visibility === "private" ? null : project.id,
    parent_id: null,
    folder_id: null,
    visibility,
    title,
    icon: "",
    position: 0,
    revision,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "member",
    updated_by_id: "alice",
    archived_at: null,
    created_at: timestamp,
    updated_at: timestamp,
    content,
    block_authors: [],
  };
}

test("buildIssueDraftFromDocSnippet strips list markers and never leaks private doc references", () => {
  const workspaceDraft = buildIssueDraftFromDocSnippet("- [ ] Fix subdomain takeover\nVerify CNAME records", {
    id: "doc-pub-1",
    projectId: project.id,
    visibility: "workspace",
  });
  expect(workspaceDraft).toEqual({
    title: "Fix subdomain takeover",
    description: `- [ ] Fix subdomain takeover\nVerify CNAME records\n\n${t("docCreateIssueSourceLabel")}[doc](mention://doc/doc-pub-1)`,
    defaultProjectId: project.id,
    fromPrivateDoc: false,
  });

  const privateDraft = buildIssueDraftFromDocSnippet("- [x] Audit source_run_id_v2_check", {
    id: "doc-priv-9",
    projectId: null,
    visibility: "private",
  });
  expect(privateDraft).toEqual({
    title: "Audit source_run_id_v2_check",
    description: "",
    defaultProjectId: undefined,
    fromPrivateDoc: true,
  });
  expect(privateDraft?.description).not.toContain("doc-priv-9");
  expect(privateDraft?.description).not.toContain("mention://doc");
});

test("DocsPage separates private docs, creates private docs, and publishes or reclaims visibility with confirmation", async () => {
  let privDoc = makeWireDoc("priv-1", "Red Team Notes", "Confidential checklist", "private", 3);
  const pubDoc = makeWireDoc("pub-1", "Shared Playbook", "Team SOP", "workspace", 1);
  const visibilityCalls: unknown[] = [];
  let createdPrivate = false;

  mountIssues(<DocsPage selectedDocId="priv-1" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/docs") {
        return Response.json({ docs: [privDoc, pubDoc] });
      }
      if (url.pathname === "/api/docs/private" && method === "POST") {
        createdPrivate = true;
        const next = makeWireDoc("priv-2", t("docUntitled"), "", "private", 1);
        return Response.json(next, { status: 201 });
      }
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/priv-1/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-1/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-1/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/priv-1/visibility" && method === "POST") {
        visibilityCalls.push(body);
        const nextVis = (body as { visibility: "workspace" | "private" }).visibility;
        privDoc = { ...privDoc, visibility: nextVis, revision: privDoc.revision + 1 };
        return Response.json(privDoc);
      }
      if (url.pathname === "/api/docs/priv-1") return Response.json(privDoc);
      if (url.pathname === "/api/docs/priv-2") return Response.json(makeWireDoc("priv-2", t("docUntitled"), "", "private", 1));
      if (url.pathname === "/api/docs/priv-2/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-2/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-2/revisions") return Response.json({ revisions: [] });
      return undefined;
    },
  });

  const privSection = await screen.findByRole("region", { name: t("docsPrivateSection") });
  expect(await within(privSection).findByText("Red Team Notes")).toBeTruthy();
  const wsSection = screen.getByRole("region", { name: t("docsWorkspaceSection") });
  expect(within(wsSection).getByText("Shared Playbook")).toBeTruthy();
  expect(within(wsSection).queryByText("Red Team Notes")).toBeNull();

  // Badge and publish action shown on private doc
  expect(await screen.findByText(t("docPrivateBadge"), {}, { timeout: 5000 })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("docPublishAction") }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("docPublishConfirmTitle") });
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));

  await waitFor(() =>
    expect(visibilityCalls).toEqual([{ visibility: "workspace", expected_revision: 3 }]),
  );

  // Create new private doc via sidebar "+" icon button
  fireEvent.click(within(privSection).getByRole("button", { name: t("docsNewPrivateDoc") }));
  await waitFor(() => expect(createdPrivate).toBe(true));
});

test("selecting prose in a private doc opens CreateIssueDialog with private-doc notice and hides action inside code blocks", async () => {
  const privDoc = makeWireDoc(
    "priv-sel",
    "Scratchpad",
    "Audit internal staging gateway\n\n```bash\ncurl -I https://staging.example.test\n```",
    "private",
    1,
  );

  function Harness() {
    const [draft, setDraft] = useState<InitialIssueDraft | null>(null);
    return (
      <CreateIssueProvider value={(next) => setDraft(next ?? {})}>
        <DocsPage selectedDocId="priv-sel" />
        {draft && <GlobalCreateIssue initialDraft={draft} onClose={() => setDraft(null)} />}
      </CreateIssueProvider>
    );
  }

  mountIssues(<Harness />, {
    respond: (url) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [privDoc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/priv-sel/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-sel/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-sel/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/priv-sel") return Response.json(privDoc);
      return undefined;
    },
  });

  const el = await screen.findByLabelText(t("docContentLabel"), {}, { timeout: 5000 });
  const ed = (el as HTMLElement & { editor: Editor }).editor;

  // Selecting inside the code block hides "Create issue"
  let codeFrom = 0;
  let codeTo = 0;
  ed.state.doc.descendants((node, pos) => {
    if (node.type.name === "codeBlock") {
      codeFrom = pos + 1;
      codeTo = pos + 5;
      return false;
    }
    return true;
  });
  act(() => {
    ed.view.focus();
    ed.commands.setTextSelection({ from: codeFrom, to: codeTo });
  });
  const codeToolbar = await screen.findByRole("toolbar", { name: t("docSelectionToolbar") });
  expect(within(codeToolbar).queryByRole("button", { name: t("docSelectionCreateIssue") })).toBeNull();

  // Selecting normal paragraph prose offers "Create issue" and opens prefilled dialog with private notice
  act(() => {
    ed.view.focus();
    ed.commands.setTextSelection({ from: 1, to: 31 });
  });
  const proseToolbar = await screen.findByRole("toolbar", { name: t("docSelectionToolbar") });
  fireEvent.click(within(proseToolbar).getByRole("button", { name: t("docSelectionCreateIssue") }));

  const dialog = await screen.findByRole("dialog", { name: t("issueNew") });
  expect(within(dialog).getByText(t("docCreateIssuePrivateNotice"))).toBeTruthy();
  const titleInput = within(dialog).getByLabelText(t("issueTitle")) as HTMLInputElement;
  expect(titleInput.value).toBe("Audit internal staging gateway");
});

test("publishing waits for unsaved edits and aborts with error in ConfirmDialog if saving fails", async () => {
  let privDoc = makeWireDoc("priv-sync", "Draft Title", "Initial body", "private", 2);
  let failSave = true;
  const visibilityCalls: unknown[] = [];

  mountIssues(<DocsPage selectedDocId="priv-sync" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [privDoc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/priv-sync/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-sync/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-sync/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/priv-sync" && method === "PATCH") {
        if (failSave) {
          return Response.json({ error: { code: "internal", message: "disk full" } }, { status: 500 });
        }
        const patch = body as { title?: string; content?: string };
        privDoc = {
          ...privDoc,
          title: patch.title ?? privDoc.title,
          content: patch.content ?? privDoc.content,
          revision: privDoc.revision + 1,
        };
        return Response.json(privDoc);
      }
      if (url.pathname === "/api/docs/priv-sync/visibility" && method === "POST") {
        visibilityCalls.push(body);
        privDoc = { ...privDoc, visibility: "workspace" };
        return Response.json(privDoc);
      }
      if (url.pathname === "/api/docs/priv-sync") return Response.json(privDoc);
      return undefined;
    },
  });

  const titleEl = await screen.findByLabelText(t("docTitleLabel"), {}, { timeout: 5000 });
  fireEvent.change(titleEl, { target: { value: "Updated Before Publish" } });

  fireEvent.click(screen.getByRole("button", { name: t("docPublishAction") }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("docPublishConfirmTitle") });
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));

  // Failed save blocks visibility change and surfaces the error inside ConfirmDialog
  expect(await within(confirmDialog).findByRole("alert")).toBeTruthy();
  expect(visibilityCalls).toEqual([]);

  // Once saving succeeds, confirming publishes using the newly saved revision (3)
  failSave = false;
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));
  await waitFor(() =>
    expect(visibilityCalls).toEqual([{ visibility: "workspace", expected_revision: 3 }]),
  );
});

test("publishing awaits an already in-flight save and aborts cleanly on a 409 revision conflict", async () => {
  let privDoc = makeWireDoc("priv-inflight", "Initial", "Body v1", "private", 4);
  const visibilityCalls: unknown[] = [];
  let holdPatch = true;
  let releasePatch: (() => void) | undefined;
  let patchStarted: (() => void) | undefined;
  const patchStartedPromise = new Promise<void>((resolve) => {
    patchStarted = resolve;
  });
  let returnConflict = false;

  mountIssues(<DocsPage selectedDocId="priv-inflight" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [privDoc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/priv-inflight/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-inflight/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-inflight/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/priv-inflight" && method === "PATCH") {
        patchStarted?.();
        return (async () => {
          if (holdPatch) {
            await new Promise<void>((resolve) => {
              releasePatch = resolve;
            });
          }
          if (returnConflict) {
            const serverLatest = { ...privDoc, title: "Concurrent Remote Edit", revision: 9 };
            return Response.json(
              {
                error: { code: "revision_conflict", kind: "doc_merge_conflict", message: "conflict" },
                current_doc: serverLatest,
              },
              { status: 409 },
            );
          }
          const patch = body as { title?: string };
          privDoc = { ...privDoc, title: patch.title ?? privDoc.title, revision: privDoc.revision + 1 };
          return Response.json(privDoc);
        })();
      }
      if (url.pathname === "/api/docs/priv-inflight/visibility" && method === "POST") {
        visibilityCalls.push(body);
        privDoc = { ...privDoc, visibility: "workspace", revision: privDoc.revision + 1 };
        return Response.json(privDoc);
      }
      if (url.pathname === "/api/docs/priv-inflight") return Response.json(privDoc);
      return undefined;
    },
  });

  const titleEl = await screen.findByLabelText(t("docTitleLabel"), {}, { timeout: 5000 });

  // 1) Start an in-flight blur save (held open), click Publish -> Confirm while save is still in flight:
  // visibility switch MUST wait until the in-flight save finishes and then send expected_revision: 5!
  fireEvent.change(titleEl, { target: { value: "In-Flight Title Edit" } });
  fireEvent.blur(titleEl);
  await patchStartedPromise;

  fireEvent.click(screen.getByRole("button", { name: t("docPublishAction") }));
  const inflightConfirm = await screen.findByRole("dialog", { name: t("docPublishConfirmTitle") });
  fireEvent.click(within(inflightConfirm).getByRole("button", { name: t("docPublishConfirmSubmit") }));
  expect(visibilityCalls).toEqual([]);

  holdPatch = false;
  releasePatch?.();
  await waitFor(() =>
    expect(visibilityCalls).toEqual([{ visibility: "workspace", expected_revision: 5 }]),
  );

  // 2) Reclaim, then trigger a 409 revision conflict during pre-reclaim/publish flush -> dialog closes & visibility mutation does NOT fire!
  returnConflict = true;
  fireEvent.change(titleEl, { target: { value: "Conflicting Local Title" } });
  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  fireEvent.click(await screen.findByRole("button", { name: t("docMakePrivateAction") }));
  const conflictConfirm = await screen.findByRole("dialog", { name: t("docMakePrivateConfirmTitle") });
  fireEvent.click(within(conflictConfirm).getByRole("button", { name: t("docMakePrivateConfirmTitle") }));

  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: t("docMakePrivateConfirmTitle") })).toBeNull(),
  );
  expect(visibilityCalls).toHaveLength(1);
});

test("live-collab publish surfaces GET/503 flush errors and aborts if another client concurrently changed project scope", async () => {
  lastTestCollabProvider = undefined;
  let privDoc = makeWireDoc("priv-live-race", "Scoped Secret", "Live text", "private", 1);
  const visibilityCalls: unknown[] = [];
  let postVisibilityAttempts = 0;
  let failGet503 = true;
  let failFlush503 = true;

  mountIssues(<DocsPage selectedDocId="priv-live-race" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [privDoc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/priv-live-race/collab-ticket" && method === "POST") {
        return Response.json({
          enabled: true,
          epoch: "11111111-2222-4333-8444-555555555555",
          ticket: "eyJ0eXBlIjoibWVtYmVyIiwiaWQiOiJhbGljZSIsIm5hbWUiOiJBbGljZSJ9.sig",
          expires_at: Math.floor(Date.now() / 1000) + 300,
        });
      }
      if (url.pathname === "/api/docs/priv-live-race/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-live-race/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-live-race/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/priv-live-race/visibility" && method === "POST") {
        postVisibilityAttempts += 1;
        if (failFlush503) {
          return Response.json(
            { error: { code: "collab_flush_failed", message: "sidecar flush unavailable" } },
            { status: 503 },
          );
        }
        visibilityCalls.push(body);
        privDoc = { ...privDoc, visibility: "workspace", revision: privDoc.revision + 1 };
        return Response.json(privDoc);
      }
      if (url.pathname === "/api/docs/priv-live-race" && method === "GET") {
        if (failGet503 && lastTestCollabProvider?.synced) {
          return Response.json(
            { error: { code: "unavailable", message: "pre-publish get failed" } },
            { status: 503 },
          );
        }
        return Response.json(privDoc);
      }
      return undefined;
    },
  });

  await screen.findByText(t("docPrivateBadge"), {}, { timeout: 5000 });
  await waitFor(() => expect(lastTestCollabProvider).toBeDefined());
  act(() => {
    lastTestCollabProvider!.syncNow();
  });

  // 1) Pre-publish GET failure in live-collab mode surfaces localized error inside ConfirmDialog
  fireEvent.click(screen.getByRole("button", { name: t("docPublishAction") }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("docPublishConfirmTitle") });
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));

  const getAlert = await within(confirmDialog).findByRole("alert");
  expect(getAlert.textContent?.trim().length).toBeGreaterThan(0);
  expect(postVisibilityAttempts).toBe(0);
  expect(visibilityCalls).toEqual([]);

  // 2) Server 503 collab_flush_failed on POST /visibility surfaces localized error inside ConfirmDialog
  failGet503 = false;
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));
  await waitFor(() => expect(postVisibilityAttempts).toBe(1));
  expect((await within(confirmDialog).findByRole("alert")).textContent?.trim().length).toBeGreaterThan(0);
  expect(visibilityCalls).toEqual([]);

  // 3) Dual-client interleaved publish:
  // Another client concurrently published privDoc into a private project (revision 2, project_id = project.id)
  // while this ConfirmDialog was open on revision 1! Confirming MUST abort POST /visibility AND close/invalidate
  // the stale ConfirmDialog so it cannot be clicked again to wipe project_id!
  failFlush503 = false;
  privDoc = {
    ...privDoc,
    visibility: "workspace",
    project_id: project.id,
    revision: 2,
  };
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: t("docPublishConfirmTitle") })).toBeNull(),
  );
  expect(screen.getByRole("alert").textContent).toContain(t("docConflictBody"));
  expect(postVisibilityAttempts).toBe(1);
  expect(visibilityCalls).toEqual([]);
});

test("solo-mode publish refuses to merge a private draft into an already-published doc and same-revision folder move syncs session base", async () => {
  // Unit verification on DocumentSession.remote: same-revision folder move updates base.folderId while keeping draft intact!
  const { DocumentSession } = await import("./document-session");
  const session = new DocumentSession(
    {
      id: "move-1",
      title: "Base Title",
      content: "Base Body",
      revision: 2,
      folderId: "folder-A",
      visibility: "workspace" as const,
    },
    async (_base, draft) => ({
      id: "move-1",
      title: draft.title,
      content: draft.content,
      revision: 3,
      folderId: "folder-B",
      visibility: "workspace" as const,
    }),
    () => {},
  );
  session.edit({ content: "Local unsaved draft" });
  session.remote({
    id: "move-1",
    title: "Base Title",
    content: "Base Body",
    revision: 2,
    folderId: "folder-B",
    visibility: "workspace",
  });
  expect(session.base.folderId).toBe("folder-B");
  expect(session.draft.content).toBe("Local unsaved draft");

  // Integration verification: when another client already published privDoc (scope_changed_revision = 2),
  // server rejects PATCH with 409 revision_conflict instead of writing the private draft into the published doc,
  // and DocumentWorkspace closes the stale ConfirmDialog with zero POST /visibility calls!
  const privDoc = makeWireDoc("priv-solo-scope", "Solo Secret", "Draft text", "private", 1);
  const visibilityCalls: unknown[] = [];

  mountIssues(<DocsPage selectedDocId="priv-solo-scope" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [privDoc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/priv-solo-scope/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/priv-solo-scope/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/priv-solo-scope/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/priv-solo-scope" && method === "PATCH") {
        const alreadyPublished = {
          ...privDoc,
          visibility: "workspace" as const,
          project_id: project.id,
          revision: 2,
        };
        return Response.json(
          {
            error: { code: "revision_conflict", message: "scope changed" },
            current_doc: alreadyPublished,
          },
          { status: 409 },
        );
      }
      if (url.pathname === "/api/docs/priv-solo-scope/visibility" && method === "POST") {
        visibilityCalls.push(body);
        return Response.json(privDoc);
      }
      if (url.pathname === "/api/docs/priv-solo-scope") return Response.json(privDoc);
      return undefined;
    },
  });

  const titleEl = await screen.findByLabelText(t("docTitleLabel"), {}, { timeout: 5000 });
  fireEvent.change(titleEl, { target: { value: "Unpublished Private Draft Title" } });

  fireEvent.click(screen.getByRole("button", { name: t("docPublishAction") }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("docPublishConfirmTitle") });
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("docPublishConfirmSubmit") }));

  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: t("docPublishConfirmTitle") })).toBeNull(),
  );
  expect(privDoc.title).toBe("Solo Secret");
  expect(visibilityCalls).toEqual([]);
});

test("moving a workspace doc between folders at the same revision syncs session base so reclaim succeeds", async () => {
  // Full-component verification: moving a workspace document between folders at the same revision (2)
  // syncs DocumentSession.base.folderId so subsequent Reclaim as private succeeds instead of self-conflicting!
  let movableDoc = {
    ...makeWireDoc("ws-folder-move", "Movable Doc", "Body", "workspace", 2),
    folder_id: "00000000-0000-0000-0000-000000000901" as string | null,
  };
  const folderA = {
    id: "00000000-0000-0000-0000-000000000901",
    workspace_id: workspace.id,
    parent_id: null,
    name: "Initial Folder",
    icon: "",
    position: 500,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "member",
    updated_by_id: "alice",
    created_at: timestamp,
    updated_at: timestamp,
  };
  const folderB = {
    id: "00000000-0000-0000-0000-000000000902",
    workspace_id: workspace.id,
    parent_id: null,
    name: "Target Folder",
    icon: "",
    position: 1000,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "member",
    updated_by_id: "alice",
    created_at: timestamp,
    updated_at: timestamp,
  };
  const reclaimCalls: unknown[] = [];

  mountIssues(<DocsPage selectedDocId="ws-folder-move" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [folderA, folderB] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [movableDoc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/docs/ws-folder-move/comments") return Response.json({ comments: [] });
      if (url.pathname === "/api/docs/ws-folder-move/discussion-runs") return Response.json({ runs: [] });
      if (url.pathname === "/api/docs/ws-folder-move/revisions") return Response.json({ revisions: [] });
      if (url.pathname === "/api/docs/ws-folder-move/move" && method === "POST") {
        const parsed = body as { folder_id?: string | null };
        movableDoc = { ...movableDoc, folder_id: parsed.folder_id ?? null };
        return Response.json(movableDoc);
      }
      if (url.pathname === "/api/docs/ws-folder-move/visibility" && method === "POST") {
        reclaimCalls.push(body);
        movableDoc = { ...movableDoc, visibility: "private", folder_id: null, revision: 3 };
        return Response.json(movableDoc);
      }
      if (url.pathname === "/api/docs/ws-folder-move") return Response.json(movableDoc);
      return undefined;
    },
  });

  await screen.findByLabelText(t("docTitleLabel"), {}, { timeout: 5000 });
  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  fireEvent.click(await screen.findByRole("button", { name: t("docMoveAction") }));
  const moveDialog = await screen.findByRole("dialog", { name: t("docMoveDialogTitle") });
  fireEvent.click(within(moveDialog).getByRole("option", { name: "Target Folder" }));
  fireEvent.click(within(moveDialog).getByRole("button", { name: t("docMoveSubmit") }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("docMoveDialogTitle") })).toBeNull());

  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  fireEvent.click(await screen.findByRole("button", { name: t("docMakePrivateAction") }));
  const reclaimDialog = await screen.findByRole("dialog", { name: t("docMakePrivateConfirmTitle") });
  fireEvent.click(within(reclaimDialog).getByRole("button", { name: t("docMakePrivateConfirmTitle") }));

  await waitFor(() => expect(reclaimCalls).toHaveLength(1));
  expect(reclaimCalls[0]).toMatchObject({ visibility: "private", expected_revision: 2 });
});
