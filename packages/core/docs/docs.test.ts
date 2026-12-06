// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  buildDocTree,
  collectDescendantDocIds,
  computeSelectionAnchorContext,
  createApiClient,
  docCommentsQueryOptions,
  DocCommentSchema,
  DocDetailSchema,
  docQueryOptions,
  docRevisionsQueryOptions,
  DocRevisionSchema,
  docsQueryOptions,
  DocSummarySchema,
  extractDocOutline,
  getDocAncestors,
  isCommentAnchorDetached,
  parseDocRevisionConflict,
  useCreateDocCommentMutation,
  useCreateDocMutation,
  useDeleteDocCommentMutation,
  useDeleteDocMutation,
  useMoveDocMutation,
  useRollbackDocMutation,
  useUpdateDocCommentMutation,
  useUpdateDocMutation,
  workKeys,
} from "../index";

const now = "2026-12-01T12:00:00Z";
const ws = "ws-docs";

const wireRootDoc = {
  id: "doc-root",
  workspace_id: ws,
  project_id: "proj-1",
  parent_id: null,
  title: "Architecture Guide",
  icon: "📘",
  position: 1,
  revision: 2,
  created_by_type: "member",
  created_by_id: "alice",
  updated_by_type: "agent",
  updated_by_id: "agent-1",
  archived_at: null,
  created_at: now,
  updated_at: now,
};

const wireChildDoc = {
  ...wireRootDoc,
  id: "doc-child",
  parent_id: "doc-root",
  title: "API Contract",
  position: 0,
  revision: 1,
};

const wireGrandchildDoc = {
  ...wireRootDoc,
  id: "doc-grandchild",
  parent_id: "doc-child",
  title: "Error Codes",
  position: 0,
  revision: 1,
};

const wireDocDetail = {
  ...wireRootDoc,
  content: "# Overview\n\nCore architecture rules.\n\n## Sync Contract\n\nRealtime payloads stay typed.\n\n```md\n# Ignored Fence Heading\n```\n\n### Sync Contract\n\nNested details.",
};

const wireRevision = {
  id: "rev-1",
  workspace_id: ws,
  doc_id: "doc-root",
  revision: 1,
  title: "Architecture Guide",
  content: "# Overview\n\nInitial draft.",
  summary: "Initial version",
  author_type: "member",
  author_id: "alice",
  created_at: now,
};

const wireComment = {
  id: "dc-1",
  workspace_id: ws,
  doc_id: "doc-root",
  parent_id: null,
  anchor_quote: "Realtime payloads stay typed.",
  anchor_prefix: "## Sync Contract\n\n",
  anchor_suffix: "\n\n```md",
  body: "Please expand the event list.",
  author_type: "member",
  author_id: "alice",
  resolved_at: null,
  resolved_by: null,
  chat_id: "chat-9",
  run_id: "run-9",
  created_at: now,
  updated_at: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-query")>()),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("doc schemas, tree helpers, outline extraction, and anchor detachment work accurately", () => {
  const root = DocSummarySchema.parse(wireRootDoc);
  const child = DocSummarySchema.parse(wireChildDoc);
  const grandchild = DocSummarySchema.parse(wireGrandchildDoc);

  expect(root.workspaceId).toBe(ws);
  expect(root.projectId).toBe("proj-1");
  expect(root.updatedByType).toBe("agent");

  const tree = buildDocTree([grandchild, root, child]);
  expect(tree).toHaveLength(1);
  expect(tree[0]?.doc.id).toBe("doc-root");
  expect(tree[0]?.children[0]?.doc.id).toBe("doc-child");
  expect(tree[0]?.children[0]?.children[0]?.doc.id).toBe("doc-grandchild");

  const descendants = collectDescendantDocIds([root, child, grandchild], "doc-root");
  expect([...descendants].sort()).toEqual(["doc-child", "doc-grandchild", "doc-root"]);
  expect([...collectDescendantDocIds([root, child, grandchild], "doc-child")].sort()).toEqual([
    "doc-child",
    "doc-grandchild",
  ]);

  expect(getDocAncestors([root, child, grandchild], "doc-grandchild").map((d) => d.id)).toEqual([
    "doc-root",
    "doc-child",
  ]);

  const detail = DocDetailSchema.parse(wireDocDetail);
  const outline = extractDocOutline(detail.content);
  expect(outline).toEqual([
    { level: 1, text: "Overview", slug: "overview", line: 1 },
    { level: 2, text: "Sync Contract", slug: "sync-contract", line: 5 },
    { level: 3, text: "Sync Contract", slug: "sync-contract-2", line: 13 },
  ]);

  const contributors=[{type:"member",id:"user-1"},{type:"member",id:"user-2"}];
  expect(DocRevisionSchema.parse({...wireRevision, contributors})).toMatchObject({contributors});
  const rev = DocRevisionSchema.parse(wireRevision);
  expect(rev.docId).toBe("doc-root");
  expect(rev.summary).toBe("Initial version");

  const comment = DocCommentSchema.parse(wireComment);
  expect(comment.chatId).toBe("chat-9");
  expect(comment.runId).toBe("run-9");
  expect(isCommentAnchorDetached(detail.content, comment.anchorQuote)).toBe(false);
  expect(isCommentAnchorDetached(detail.content, "Removed sentence")).toBe(true);
  expect(isCommentAnchorDetached(detail.content, "")).toBe(false);

  const anchor = computeSelectionAnchorContext("Hello world, this is Baton docs!", "Baton", 6);
  expect(anchor).toEqual({
    anchorQuote: "Baton",
    anchorPrefix: "is is ",
    anchorSuffix: " docs!",
  });
});

test("docs API endpoints, 409 revision_conflict parsing, mutations, and realtime events work end-to-end", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  let conflictNextPatch = false;

  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.includes("/api/docs?") && method === "GET") {
      return Response.json({ docs: [wireRootDoc, wireChildDoc] });
    }
    if (url.endsWith("/api/docs") && method === "POST") {
      return Response.json(wireDocDetail, { status: 201 });
    }
    if (url.endsWith("/api/docs/doc-root") && method === "GET") {
      return Response.json(wireDocDetail);
    }
    if (url.endsWith("/api/docs/doc-root") && method === "PATCH") {
      if (conflictNextPatch) {
        conflictNextPatch = false;
        return Response.json(
          {
            error: { code: "revision_conflict", kind: "doc_merge_conflict", message: "Document was updated" },
            current_doc: { ...wireDocDetail, revision: 5, content: "# Server v5" },
          },
          { status: 409 },
        );
      }
      return Response.json({ ...wireDocDetail, revision: 3 });
    }
    if (url.endsWith("/api/docs/doc-child/move") && method === "POST") {
      return Response.json({ ...wireChildDoc, parent_id: null, content: "" });
    }
    if (url.endsWith("/api/docs/doc-child") && method === "DELETE") {
      return Response.json({ deleted: true });
    }
    if (url.endsWith("/api/docs/doc-root/revisions") && method === "GET") {
      return Response.json({ revisions: [wireRevision] });
    }
    if (url.endsWith("/api/docs/doc-root/rollback") && method === "POST") {
      return Response.json({ ...wireDocDetail, revision: 4, content: wireRevision.content });
    }
    if (url.endsWith("/api/docs/doc-root/comments") && method === "GET") {
      return Response.json({ comments: [wireComment] });
    }
    if (url.endsWith("/api/docs/doc-root/comments") && method === "POST") {
      return Response.json(wireComment, { status: 201 });
    }
    if (url.endsWith("/api/docs/doc-root/comments/dc-1") && method === "PATCH") {
      return Response.json({ ...wireComment, resolved_at: now, resolved_by: "alice" });
    }
    if (url.endsWith("/api/docs/doc-root/comments/dc-1") && method === "DELETE") {
      return Response.json({ deleted: true });
    }
    return Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => ws,
    getCsrfToken: () => "csrf",
  });

  const list = await client.fetchQuery(docsQueryOptions(api, ws, { projectId: "proj-1", includeArchived: true }));
  expect(list.docs).toHaveLength(2);
  expect(calls[0]?.url).toBe("https://baton.test/api/docs?project_id=proj-1&include_archived=true");

  const detail = await client.fetchQuery(docQueryOptions(api, ws, "doc-root"));
  expect(detail.revision).toBe(2);

  const revisions = await client.fetchQuery(docRevisionsQueryOptions(api, ws, "doc-root"));
  expect(revisions.revisions).toHaveLength(1);

  const comments = await client.fetchQuery(docCommentsQueryOptions(api, ws, "doc-root"));
  expect(comments.comments).toHaveLength(1);

  await useCreateDocMutation(api, ws).mutateAsync({
    title: "Architecture Guide",
    parentId: null,
    projectId: "proj-1",
    content: "# Overview",
  });
  expect(calls.at(-1)?.body).toEqual({
    title: "Architecture Guide",
    parent_id: null,
    project_id: "proj-1",
    content: "# Overview",
  });

  conflictNextPatch = true;
  let caughtConflict: unknown;
  try {
    await useUpdateDocMutation(api, ws).mutateAsync({
      id: "doc-root",
      input: { expectedRevision: 2, content: "# Draft text" },
    });
  } catch (err) {
    caughtConflict = err;
  }
  const parsedConflict = parseDocRevisionConflict(caughtConflict);
  expect(parsedConflict?.kind).toBe("doc_merge_conflict");
  expect(parsedConflict?.currentDoc?.revision).toBe(5);
  expect(parsedConflict?.currentDoc?.content).toBe("# Server v5");

  const updated = await useUpdateDocMutation(api, ws).mutateAsync({
    id: "doc-root",
    input: { expectedRevision: 5, content: "# Merged", summary: "Merged conflict" },
  });
  expect(updated.revision).toBe(3);

  await useMoveDocMutation(api, ws).mutateAsync({
    id: "doc-child",
    input: { parentId: null, position: 2 },
  });
  expect(calls.at(-1)?.body).toEqual({ parent_id: null, position: 2 });

  const rolled = await useRollbackDocMutation(api, ws).mutateAsync({
    id: "doc-root",
    input: { targetRevision: 1, expectedRevision: 3 },
  });
  expect(rolled.revision).toBe(4);
  expect(calls.at(-1)?.body).toEqual({ target_revision: 1, expected_revision: 3 });

  await useCreateDocCommentMutation(api, ws).mutateAsync({
    docId: "doc-root",
    input: {
      body: "Please expand the event list.",
      anchorQuote: "Realtime payloads stay typed.",
      mentionAgentId: "agent-1",
    },
  });
  expect(calls.at(-1)?.body).toEqual({
    body: "Please expand the event list.",
    anchor_quote: "Realtime payloads stay typed.",
    mention_agent_id: "agent-1",
  });

  const resolved = await useUpdateDocCommentMutation(api, ws).mutateAsync({
    docId: "doc-root",
    commentId: "dc-1",
    input: { resolved: true },
  });
  expect(resolved.resolvedAt).toBe(now);

  await useDeleteDocCommentMutation(api, ws).mutateAsync({ docId: "doc-root", commentId: "dc-1" });
  await useDeleteDocMutation(api, ws).mutateAsync("doc-child");

  // Realtime sync events
  client.setQueryData(workKeys.docs(ws), list);
  client.setQueryData(workKeys.doc(ws, "doc-root"), detail);
  client.setQueryData(workKeys.docComments(ws, "doc-root"), comments);

  applyRealtimeEvents(client, ws, [
    { type: "doc:changed", workspace_id: ws, actor: null, payload: { id: "doc-root" } },
    { type: "doc_comment:changed", workspace_id: ws, actor: null, payload: { doc_id: "doc-root" } },
  ]);
  expect(client.getQueryState(workKeys.docs(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.doc(ws, "doc-root"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.docComments(ws, "doc-root"))?.isInvalidated).toBe(true);

  client.setQueryData(workKeys.doc(ws, "doc-gone"), detail);
  applyRealtimeEvents(client, ws, [
    { type: "doc:deleted", workspace_id: ws, actor: null, payload: { id: "doc-gone" } },
  ]);
  expect(client.getQueryData(workKeys.doc(ws, "doc-gone"))).toBeUndefined();
});

test("lists and reads server-side recovered document drafts", async () => {
  const epoch = "11111111-2222-4333-8444-555555555555";
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(typeof input === "string" ? input : input.toString());
    if (url.pathname === "/api/docs/doc-root/recovered-drafts") {
      return Response.json([{ id: epoch, epoch, updated_at: now }]);
    }
    if (url.pathname === `/api/docs/doc-root/recovered-drafts/${epoch}`) {
      return new Response("# Recovered\n\nkept body", {
        status: 200,
        headers: { "Content-Type": "text/plain; charset=utf-8" },
      });
    }
    throw new Error(`unexpected request: ${url.pathname}`);
  });
  const api = createApiClient({
    baseUrl: "http://baton.local",
    fetch: fetchMock as typeof fetch,
    getWorkspaceId: () => ws,
  });
  const drafts = await api.listDocRecoveredDrafts("doc-root");
  expect(drafts).toEqual([{ id: epoch, epoch, updatedAt: now }]);
  const body = await api.getDocRecoveredDraft("doc-root", epoch);
  expect(body).toBe("# Recovered\n\nkept body");
});

test("deep headings appear in the outline with stable repeated slugs", () => {
  expect(extractDocOutline("#### Detail\n##### Detail\n###### Leaf\n####### Literal").map(h => [h.level, h.slug]))
    .toEqual([[4, "detail"], [5, "detail-2"], [6, "leaf"]]);
});
