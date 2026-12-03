import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import { createApiClient } from "../api/client";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import { DocFolderSchema, DocSummarySchema } from "./schema";
import { buildDocKnowledgeTree, collectDescendantFolderIds } from "./tree";

const now = "2026-04-16T09:00:00.000Z";
const ws = "ws-folders-1";

test("buildDocKnowledgeTree nests folders, folder docs, child docs, and root docs safely", () => {
  const fEng = DocFolderSchema.parse({
    id: "f-eng",
    workspace_id: ws,
    parent_id: null,
    name: "Engineering",
    position: 1000,
    created_at: now,
    updated_at: now,
  });
  const fApi = DocFolderSchema.parse({
    id: "f-api",
    workspace_id: ws,
    parent_id: "f-eng",
    name: "API",
    position: 1000,
    created_at: now,
    updated_at: now,
  });
  const dRoot = DocSummarySchema.parse({
    id: "d-root",
    workspace_id: ws,
    parent_id: null,
    folder_id: null,
    title: "Handbook",
    revision: 1,
    position: 1000,
    created_at: now,
    updated_at: now,
  });
  const dInFolder = DocSummarySchema.parse({
    id: "d-in-api",
    workspace_id: ws,
    parent_id: null,
    folder_id: "f-api",
    title: "REST Spec",
    revision: 1,
    position: 1000,
    created_at: now,
    updated_at: now,
  });
  const dChild = DocSummarySchema.parse({
    id: "d-child",
    workspace_id: ws,
    parent_id: "d-in-api",
    folder_id: null,
    title: "Auth",
    revision: 1,
    position: 1000,
    created_at: now,
    updated_at: now,
  });

  const tree = buildDocKnowledgeTree([fApi, fEng], [dChild, dRoot, dInFolder]);
  expect(tree.folders).toHaveLength(1);
  expect(tree.folders[0]?.folder.id).toBe("f-eng");
  expect(tree.folders[0]?.depth).toBe(0);
  expect(tree.folders[0]?.subfolders[0]?.folder.id).toBe("f-api");
  expect(tree.folders[0]?.subfolders[0]?.depth).toBe(1);
  expect(tree.folders[0]?.subfolders[0]?.docs[0]?.doc.id).toBe("d-in-api");
  expect(tree.folders[0]?.subfolders[0]?.docs[0]?.depth).toBe(2);
  expect(tree.folders[0]?.subfolders[0]?.docs[0]?.children[0]?.doc.id).toBe("d-child");
  expect(tree.folders[0]?.subfolders[0]?.docs[0]?.children[0]?.depth).toBe(3);
  expect(tree.rootDocs.map((n) => n.doc.id)).toEqual(["d-root"]);

  expect([...collectDescendantFolderIds([fEng, fApi], "f-eng")].sort()).toEqual(["f-api", "f-eng"]);
});

test("folder API endpoints and doc_folder:changed realtime sync work end-to-end", async () => {
  const calls: Array<{ method: string; path: string; body: unknown }> = [];
  const sampleFolder = {
    id: "f-1",
    workspace_id: ws,
    parent_id: null,
    name: "Specs",
    position: 1000,
    created_by_type: "member",
    created_by_id: "u-1",
    created_at: now,
    updated_at: now,
  };
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === "string" ? input : input.toString());
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, path: url.pathname + url.search, body });
    if (url.pathname === "/api/doc-folders" && method === "GET") {
      return Response.json({ folders: [sampleFolder] });
    }
    if (url.pathname === "/api/doc-folders" && method === "POST") {
      return Response.json({ ...sampleFolder, name: body.name }, { status: 201 });
    }
    if (url.pathname === "/api/doc-folders/f-1" && method === "PATCH") {
      return Response.json({ ...sampleFolder, name: body.name });
    }
    if (url.pathname === "/api/doc-folders/f-1/move" && method === "POST") {
      return Response.json({ ...sampleFolder, parent_id: body.parent_id });
    }
    if (url.pathname === "/api/doc-folders/f-1" && method === "DELETE") {
      return Response.json({ deleted: true });
    }
    return new Response("not found", { status: 404 });
  });

  const api = createApiClient({ baseUrl: "http://api.test", fetch: fetchMock as typeof fetch });
  const listed = await api.listDocFolders({ workspaceId: ws });
  expect(listed.folders).toHaveLength(1);
  const created = await api.createDocFolder({ name: "Specs" }, { workspaceId: ws });
  expect(created.name).toBe("Specs");
  const updated = await api.updateDocFolder("f-1", { name: "Product Specs" }, { workspaceId: ws });
  expect(updated.name).toBe("Product Specs");
  const moved = await api.moveDocFolder("f-1", { parentId: null }, { workspaceId: ws });
  expect(moved.parentId).toBeNull();
  const deleted = await api.deleteDocFolder("f-1", { workspaceId: ws });
  expect(deleted.deleted).toBe(true);
  expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual([
    "GET /api/doc-folders",
    "POST /api/doc-folders",
    "PATCH /api/doc-folders/f-1",
    "POST /api/doc-folders/f-1/move",
    "DELETE /api/doc-folders/f-1",
  ]);

  const client = new QueryClient();
  client.setQueryData(workKeys.docFolders(ws), listed);
  client.setQueryData(workKeys.docs(ws), { docs: [] });
  applyRealtimeEvents(client, ws, [
    { type: "doc_folder:changed", workspace_id: ws, actor: null, payload: { id: "f-1" } },
  ]);
  expect(client.getQueryState(workKeys.docFolders(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.docs(ws))?.isInvalidated).toBe(true);
});
