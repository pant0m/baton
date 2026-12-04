import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { mountIssues } from "../issues/issue-test-support";
import { workspace } from "../test-support";
import { DocsPage } from "./docs-page";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});

const timestamp = "2026-04-16T09:00:00.000Z";

function makeDoc(
  id: string,
  title: string,
  overrides: Record<string, unknown> = {},
) {
  return {
    id,
    workspace_id: workspace.id,
    project_id: null as string | null,
    parent_id: null as string | null,
    folder_id: null as string | null,
    title,
    icon: "doc",
    position: 1000,
    revision: 1,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "member",
    updated_by_id: "alice",
    archived_at: null as string | null,
    created_at: timestamp,
    updated_at: timestamp,
    ...overrides,
  };
}

function makeFolder(
  id: string,
  name: string,
  overrides: Record<string, unknown> = {},
) {
  return {
    id,
    workspace_id: workspace.id,
    parent_id: null as string | null,
    name,
    position: 1000,
    created_by_type: "member",
    created_by_id: "alice",
    created_at: timestamp,
    updated_at: timestamp,
    ...overrides,
  };
}

afterEach(() => {
  vi.useRealTimers();
});

test("sidebar top + menu, folder & doc row menus, full-text search, and toggleable outline work end-to-end", async () => {
  const copy = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: copy },
  });

  let folders = [
    makeFolder("f-eng", "Engineering"),
    makeFolder("f-api", "API", { parent_id: "f-eng" }),
  ];
  let docs = [
    makeDoc("doc-1", "Service Architecture", { folder_id: "f-api" }),
    makeDoc("doc-2", "Team Handbook"),
  ];
  const docBodies: Record<string, string> = {
    "doc-1": "# Overview\n\nSecret quorum consensus protocol details.\n\n## Storage\n\nPostgreSQL primary.",
    "doc-2": "# Welcome\n\nOnboarding guide for engineers.",
  };

  const { writes } = mountIssues(<DocsPage selectedDocId="doc-1" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders" && method === "GET") {
        return Response.json({ folders });
      }
      if (url.pathname === "/api/doc-folders" && method === "POST") {
        const input = body as { name: string; parent_id?: string | null };
        const created = makeFolder(`f-${folders.length + 1}`, input.name, {
          parent_id: input.parent_id ?? null,
        });
        folders = [...folders, created];
        return Response.json(created, { status: 201 });
      }
      if (url.pathname.startsWith("/api/doc-folders/") && url.pathname.endsWith("/move") && method === "POST") {
        const id = url.pathname.split("/")[3]!;
        const input = body as { parent_id?: string | null };
        folders = folders.map((f) => (f.id === id ? { ...f, parent_id: input.parent_id ?? null } : f));
        return Response.json(folders.find((f) => f.id === id));
      }
      if (url.pathname.startsWith("/api/doc-folders/") && method === "PATCH") {
        const id = url.pathname.split("/")[3]!;
        const input = body as { name?: string };
        folders = folders.map((f) => (f.id === id ? { ...f, name: input.name ?? f.name } : f));
        return Response.json(folders.find((f) => f.id === id));
      }
      if (url.pathname.startsWith("/api/doc-folders/") && method === "DELETE") {
        const id = url.pathname.split("/")[3]!;
        folders = folders.filter((f) => f.id !== id);
        return Response.json({ deleted: true });
      }
      if (url.pathname === "/api/docs" && method === "GET") {
        return Response.json({ docs });
      }
      if (url.pathname === "/api/docs" && method === "POST") {
        const input = body as { title: string; folder_id?: string | null; parent_id?: string | null; content?: string };
        const id = `doc-${docs.length + 1}`;
        const created = makeDoc(id, input.title, {
          folder_id: input.folder_id ?? null,
          parent_id: input.parent_id ?? null,
        });
        docs = [...docs, created];
        docBodies[id] = input.content ?? "";
        return Response.json({ ...created, content: docBodies[id], block_authors: [] }, { status: 201 });
      }
      if (url.pathname.startsWith("/api/docs/") && url.pathname.endsWith("/move") && method === "POST") {
        const id = url.pathname.split("/")[3]!;
        const input = body as { folder_id?: string | null; parent_id?: string | null };
        docs = docs.map((d) =>
          d.id === id ? { ...d, folder_id: input.folder_id ?? null, parent_id: input.parent_id ?? null } : d,
        );
        const updated = docs.find((d) => d.id === id)!;
        return Response.json({ ...updated, content: docBodies[id] ?? "", block_authors: [] });
      }
      if (url.pathname.startsWith("/api/docs/") && method === "PATCH") {
        const id = url.pathname.split("/")[3]!;
        const input = body as { title?: string };
        docs = docs.map((d) =>
          d.id === id ? { ...d, title: input.title ?? d.title, revision: d.revision + 1 } : d,
        );
        const updated = docs.find((d) => d.id === id)!;
        return Response.json({ ...updated, content: docBodies[id] ?? "", block_authors: [] });
      }
      if (url.pathname.startsWith("/api/docs/") && method === "GET" && !url.pathname.includes("/revisions") && !url.pathname.includes("/comments")) {
        const id = url.pathname.split("/")[3]!;
        const found = docs.find((d) => d.id === id);
        if (!found) return new Response("not found", { status: 404 });
        return Response.json({ ...found, content: docBodies[id] ?? "", block_authors: [] });
      }
      if (url.pathname.endsWith("/comments")) return Response.json({ comments: [] });
      if (url.pathname.endsWith("/revisions")) return Response.json({ revisions: [] });
      if (url.pathname === "/api/search" && method === "GET") {
        const q = url.searchParams.get("q") ?? "";
        if (q.toLowerCase().includes("quorum")) {
          return Response.json({
            query: q,
            results: [
              {
                kind: "doc",
                id: "doc-1",
                doc_id: "doc-1",
                title: "Service Architecture",
                subtitle: "Document",
                snippet: "Secret quorum consensus protocol details.",
                match_ranges: [[7, 13]],
                updated_at: timestamp,
              },
            ],
          });
        }
        return Response.json({ query: q, results: [] });
      }
      return undefined;
    },
  });

  const sidebar = await screen.findByRole("complementary", { name: t("docsSidebarLabel") });

  // 1. Folders and docs render together in the tree.
  expect(await within(sidebar).findByText("Engineering")).toBeTruthy();
  expect(within(sidebar).getByText("API")).toBeTruthy();
  expect(within(sidebar).getByText("Service Architecture")).toBeTruthy();
  expect(within(sidebar).getByText("Team Handbook")).toBeTruthy();

  // 2. Toggleable outline works even for a doc with only 2 headings!
  const outlineButton = await screen.findByRole("button", { name: t("docsOutlineToggle") });
  fireEvent.click(outlineButton);
  const outlineNav = await screen.findByRole("navigation", { name: t("docsOutlineTitle") });
  expect(within(outlineNav).getByRole("button", { name: /Overview/ })).toBeTruthy();
  expect(within(outlineNav).getByRole("button", { name: /Storage/ })).toBeTruthy();
  fireEvent.click(within(outlineNav).getByRole("button", { name: /Storage/ }));
  expect(screen.queryByRole("navigation", { name: t("docsOutlineTitle") })).toBeNull();

  // 3. Top + menu offers 新建文档 and 新建文件夹; create a new folder.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsCreateMenu") }));
  expect(screen.getByRole("menuitem", { name: t("docsNewDoc") })).toBeTruthy();
  fireEvent.click(screen.getByRole("menuitem", { name: t("docsNewFolder") }));
  const createFolderDialog = await screen.findByRole("dialog", { name: t("docsFolderCreateDialogTitle") });
  fireEvent.change(within(createFolderDialog).getByLabelText(t("docsFolderNameLabel")), {
    target: { value: "Product" },
  });
  fireEvent.click(within(createFolderDialog).getByRole("button", { name: t("docsFolderCreateSubmit") }));
  await waitFor(() => expect(within(sidebar).getByText("Product")).toBeTruthy());

  // 4. Folder row "..." menu: rename folder.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsFolderActions", { name: "Product" }) }));
  for (const label of [t("docsNewDoc"), t("docsNewFolder"), t("docsRenameAction"), t("docsMoveEllipsis"), t("docDeleteAction")]) {
    expect(screen.getByRole("menuitem", { name: label })).toBeTruthy();
  }
  fireEvent.click(screen.getByRole("menuitem", { name: t("docsRenameAction") }));
  const renameFolderDialog = await screen.findByRole("dialog", { name: t("docsFolderRenameDialogTitle") });
  fireEvent.change(within(renameFolderDialog).getByLabelText(t("docsFolderNameLabel")), {
    target: { value: "Product Specs" },
  });
  fireEvent.click(within(renameFolderDialog).getByRole("button", { name: t("docsFolderRenameSubmit") }));
  await waitFor(() => expect(within(sidebar).getByText("Product Specs")).toBeTruthy());

  // 5. Doc row "..." menu: copy link + move doc into folder.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsDocActions", { title: "Team Handbook" }) }));
  for (const label of [t("docsNewSubdoc"), t("docsRenameAction"), t("docsMoveEllipsis"), t("docCopyLink"), t("docDeleteAction")]) {
    expect(screen.getByRole("menuitem", { name: label })).toBeTruthy();
  }
  fireEvent.click(screen.getByRole("menuitem", { name: t("docCopyLink") }));
  expect(copy).toHaveBeenCalledWith(expect.stringMatching(/\/acme-inc\/docs\/doc-2$/));

  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsDocActions", { title: "Team Handbook" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("docsMoveEllipsis") }));
  const moveDocDialog = await screen.findByRole("dialog", { name: t("docMoveDialogTitle") });
  const moveListbox = within(moveDocDialog).getByRole("listbox", { name: t("docsDocMoveDestinationLabel") });
  // Current location is marked and confirm starts disabled until another target is chosen.
  expect(within(moveListbox).getByRole("option", { name: new RegExp(t("docsFolderRootOption")) }).textContent).toContain(
    t("docMoveCurrentBadge"),
  );
  expect((within(moveDocDialog).getByRole("button", { name: t("docMoveSubmit") }) as HTMLButtonElement).disabled).toBe(true);
  // Self is disabled to prevent cycles.
  expect((within(moveListbox).getByRole("option", { name: "Team Handbook" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(within(moveListbox).getByRole("option", { name: "Engineering" }));
  fireEvent.click(within(moveDocDialog).getByRole("button", { name: t("docMoveSubmit") }));
  await waitFor(() =>
    expect(writes.some((w) => w.path === "/api/docs/doc-2/move" && (w.body as { folder_id?: string }).folder_id === "f-eng")).toBe(true),
  );

  // Document page ⋯ menu Move dialog also exposes folders in hierarchical order.
  fireEvent.click(screen.getByRole("button", { name: t("docMore") }));
  fireEvent.click(screen.getByRole("button", { name: t("docMoveAction") }));
  const pageMoveDialog = await screen.findByRole("dialog", { name: t("docMoveDialogTitle") });
  const pageMoveList = within(pageMoveDialog).getByRole("listbox", { name: t("docsDocMoveDestinationLabel") });
  expect(within(pageMoveList).getByRole("option", { name: "Engineering" })).toBeTruthy();
  expect(within(pageMoveList).getByRole("option", { name: new RegExp("API") }).textContent).toContain(
    t("docMoveCurrentBadge"),
  );
  fireEvent.click(within(pageMoveDialog).getByRole("button", { name: t("cancel") }));

  // 6. Full-text sidebar search finds body-only content ("quorum") via /api/search?category=doc and restores tree when cleared.
  const searchInput = within(sidebar).getByRole("searchbox", { name: t("docsSearchPlaceholder") });
  fireEvent.change(searchInput, { target: { value: "quorum" } });
  await waitFor(() => expect(within(sidebar).getByText(/consensus protocol/)).toBeTruthy());
  expect(within(sidebar).queryByText("Engineering")).toBeNull();

  // Clear search -> tree restored and header breadcrumb includes folder chain.
  await act(async () => {
    fireEvent.change(searchInput, { target: { value: "" } });
  });
  expect(await within(sidebar).findByText("Engineering")).toBeTruthy();
  const breadcrumb = screen.getByRole("link", { name: t("navDocs") }).closest("nav");
  expect(breadcrumb?.textContent).toContain("Engineering");
  expect(breadcrumb?.textContent).toContain("API");

  // 7. Sidebar omits the project filter dropdown and hides the archived toggle when no docs are archived.
  expect(within(sidebar).queryByLabelText(t("docProjectLabel"))).toBeNull();
  expect(within(sidebar).queryByText(t("docsShowArchived"))).toBeNull();
  expect(within(sidebar).queryByRole("button", { name: /显示已归档/ })).toBeNull();
});

test("creating root, folder, and child docs creates immediately without a modal and focuses the title", async () => {
  const folders = [makeFolder("f-ops", "Operations")];
  let docs = [
    makeDoc("doc-1", "Existing Guide"),
    makeDoc("doc-archived", "Legacy Note", { archived_at: timestamp }),
  ];
  const docBodies: Record<string, string> = {
    "doc-1": "# Existing\n\nBody.",
    "doc-archived": "# Legacy\n\nArchived body.",
  };

  const { navigation, writes } = mountIssues(<DocsPage />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders" && method === "GET") {
        return Response.json({ folders });
      }
      if (url.pathname === "/api/docs" && method === "GET") {
        const includeArchived = url.searchParams.get("include_archived") === "true";
        return Response.json({
          docs: includeArchived ? docs : docs.filter((d) => !d.archived_at),
        });
      }
      if (url.pathname === "/api/docs" && method === "POST") {
        const input = body as {
          title: string;
          folder_id?: string | null;
          parent_id?: string | null;
          project_id?: string | null;
          content?: string;
        };
        const id = `doc-${docs.length + 1}`;
        const created = makeDoc(id, input.title, {
          folder_id: input.folder_id ?? null,
          parent_id: input.parent_id ?? null,
          project_id: input.project_id ?? null,
        });
        docs = [...docs, created];
        docBodies[id] = input.content ?? "";
        return Response.json({ ...created, content: docBodies[id], block_authors: [] }, { status: 201 });
      }
      if (url.pathname.startsWith("/api/docs/") && method === "GET" && !url.pathname.includes("/revisions") && !url.pathname.includes("/comments")) {
        const id = url.pathname.split("/")[3]!;
        const found = docs.find((d) => d.id === id);
        if (!found) return new Response("not found", { status: 404 });
        return Response.json({ ...found, content: docBodies[id] ?? "", block_authors: [] });
      }
      if (url.pathname.endsWith("/comments")) return Response.json({ comments: [] });
      if (url.pathname.endsWith("/revisions")) return Response.json({ revisions: [] });
      return undefined;
    },
  });

  const sidebar = await screen.findByRole("complementary", { name: t("docsSidebarLabel") });
  await within(sidebar).findByText("Existing Guide");

  // Archived footer toggle appears only when archived docs exist and reveals archived entries on click.
  expect(within(sidebar).queryByText("Legacy Note")).toBeNull();
  const archivedToggle = within(sidebar).getByRole("button", {
    name: t("docsShowArchivedCount", { count: 1 }),
  });
  fireEvent.click(archivedToggle);
  expect(await within(sidebar).findByText("Legacy Note")).toBeTruthy();
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsHideArchived") }));
  await waitFor(() => expect(within(sidebar).queryByText("Legacy Note")).toBeNull());

  // 1. Top + -> 新建文档 creates immediately without opening a dialog and focuses title.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsCreateMenu") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("docsNewDoc") }));
  expect(screen.queryByRole("dialog", { name: t("docCreateDialogTitle") })).toBeNull();
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/docs").at(-1)).toEqual({
      path: "/api/docs",
      method: "POST",
      body: { title: t("docUntitled"), content: "", folder_id: null, parent_id: null, project_id: null },
    }),
  );
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/${workspace.slug}/docs/doc-3`));
  await waitFor(() => {
    const titleInput = screen.getByLabelText(t("docTitleLabel")) as HTMLInputElement;
    expect(titleInput.value).toBe(t("docUntitled"));
    expect(document.activeElement).toBe(titleInput);
  });

  // 2. Folder row "..." -> 新建文档 creates inside the folder with project_id: null.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsFolderActions", { name: "Operations" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("docsNewDoc") }));
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/docs").at(-1)).toEqual({
      path: "/api/docs",
      method: "POST",
      body: { title: t("docUntitled"), content: "", folder_id: "f-ops", parent_id: null, project_id: null },
    }),
  );
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/${workspace.slug}/docs/doc-4`));

  // 3. Doc row "..." -> 新建子文档 creates as a child doc with folder_id: null.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsDocActions", { title: "Existing Guide" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("docsNewSubdoc") }));
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/docs").at(-1)).toEqual({
      path: "/api/docs",
      method: "POST",
      body: { title: t("docUntitled"), content: "", folder_id: null, parent_id: "doc-1", project_id: null },
    }),
  );
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/${workspace.slug}/docs/doc-5`));
});

test("doc tree supports drag-and-drop moves, refuses invalid drops without bubbling, and exposes empty-folder, quick-add, context menu, and hover prefetch", async () => {
  let folders = [
    makeFolder("f-parent", "Parent"),
    makeFolder("f-child", "Child", { parent_id: "f-parent" }),
    makeFolder("f-grandchild", "Grandchild", { parent_id: "f-child" }),
    makeFolder("f-other", "Other Folder"),
  ];
  let docs = [
    makeDoc("doc-1", "Runbook", { folder_id: "f-child" }),
    makeDoc("doc-2", "Standalone"),
    makeDoc("doc-3", "Prefetch Target"),
  ];
  const prefetched: string[] = [];
  const { writes, navigation } = mountIssues(<DocsPage selectedDocId="doc-1" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/doc-folders" && method === "GET") {
        return Response.json({ folders });
      }
      if (url.pathname === "/api/docs" && method === "GET") {
        return Response.json({ docs });
      }
      if (url.pathname === "/api/docs" && method === "POST") {
        const input = body as { title: string; folder_id?: string | null; parent_id?: string | null };
        const created = makeDoc(`doc-${docs.length + 1}`, input.title, {
          folder_id: input.folder_id ?? null,
          parent_id: input.parent_id ?? null,
        });
        docs = [...docs, created];
        return Response.json({ ...created, content: "", block_authors: [] }, { status: 201 });
      }
      if (url.pathname.startsWith("/api/docs/") && url.pathname.endsWith("/move") && method === "POST") {
        const id = url.pathname.split("/")[3]!;
        const input = body as { folder_id?: string | null; parent_id?: string | null };
        docs = docs.map((doc) =>
          doc.id === id
            ? { ...doc, folder_id: input.folder_id ?? null, parent_id: input.parent_id ?? null }
            : doc,
        );
        const updated = docs.find((d) => d.id === id)!;
        return Response.json({ ...updated, content: "", block_authors: [] });
      }
      if (url.pathname.startsWith("/api/doc-folders/") && url.pathname.endsWith("/move") && method === "POST") {
        const id = url.pathname.split("/")[3]!;
        const input = body as { parent_id?: string | null };
        folders = folders.map((f) => (f.id === id ? { ...f, parent_id: input.parent_id ?? null } : f));
        return Response.json(folders.find((f) => f.id === id));
      }
      if (url.pathname.startsWith("/api/docs/") && method === "GET" && !url.pathname.includes("/comments") && !url.pathname.includes("/revisions")) {
        const id = url.pathname.split("/")[3]!;
        prefetched.push(id);
        const found = docs.find((d) => d.id === id);
        if (!found) return new Response("not found", { status: 404 });
        return Response.json({ ...found, content: "", block_authors: [] });
      }
      if (url.pathname.endsWith("/comments")) return Response.json({ comments: [] });
      if (url.pathname.endsWith("/revisions")) return Response.json({ revisions: [] });
      return undefined;
    },
  });

  const sidebar = await screen.findByRole("complementary", { name: t("docsSidebarLabel") });
  await within(sidebar).findByText("Runbook");

  // 1. Empty folders show the empty-folder placeholder when expanded.
  expect(within(sidebar).getAllByText(t("docsEmptyFolder")).length).toBeGreaterThanOrEqual(2);

  // 2. Refused drops (doc onto its own folder; folder onto descendant) never bubble to root.
  const makeDT = () => ({ setData: vi.fn(), effectAllowed: "", dropEffect: "" });
  const runbookRow = within(sidebar).getByText("Runbook");
  const childFolder = within(sidebar).getByText("Child").closest("[data-doc-folder]")!;
  const grandchildFolder = within(sidebar).getByText("Grandchild").closest("[data-doc-folder]")!;
  const otherFolder = within(sidebar).getByText("Other Folder").closest("[data-doc-folder]")!;

  const dtRefuseDoc = makeDT();
  fireEvent.dragStart(runbookRow, { dataTransfer: dtRefuseDoc });
  fireEvent.dragOver(childFolder, { dataTransfer: dtRefuseDoc });
  fireEvent.drop(childFolder, { dataTransfer: dtRefuseDoc });
  fireEvent.dragEnd(runbookRow, { dataTransfer: dtRefuseDoc });

  const dtRefuseFolder = makeDT();
  fireEvent.dragStart(within(sidebar).getByText("Child"), { dataTransfer: dtRefuseFolder });
  fireEvent.dragOver(grandchildFolder, { dataTransfer: dtRefuseFolder });
  fireEvent.drop(grandchildFolder, { dataTransfer: dtRefuseFolder });
  fireEvent.dragEnd(within(sidebar).getByText("Child"), { dataTransfer: dtRefuseFolder });

  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 25));
  });
  expect(writes.filter((w) => w.path.endsWith("/move"))).toHaveLength(0);

  // 3. Dragging a document onto another folder moves it there.
  const dtDoc = makeDT();
  fireEvent.dragStart(within(sidebar).getByText("Standalone"), { dataTransfer: dtDoc });
  fireEvent.dragOver(otherFolder, { dataTransfer: dtDoc });
  fireEvent.drop(otherFolder, { dataTransfer: dtDoc });
  fireEvent.dragEnd(within(sidebar).getByText("Standalone"), { dataTransfer: dtDoc });

  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/docs/doc-2/move",
      method: "POST",
      body: { parent_id: null, folder_id: "f-other" },
    }),
  );

  // 4. Dragging a folder by its name onto another folder moves it without being blocked by the title button.
  const dtFolder = makeDT();
  fireEvent.dragStart(within(sidebar).getByText("Grandchild"), { dataTransfer: dtFolder });
  fireEvent.dragOver(otherFolder, { dataTransfer: dtFolder });
  fireEvent.drop(otherFolder, { dataTransfer: dtFolder });
  fireEvent.dragEnd(within(sidebar).getByText("Grandchild"), { dataTransfer: dtFolder });

  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/doc-folders/f-grandchild/move",
      method: "POST",
      body: { parent_id: "f-other" },
    }),
  );

  // 5. Dragging a folder onto the root drop zone promotes it to workspace root.
  const dtRoot = makeDT();
  fireEvent.dragStart(within(sidebar).getByText("Child"), { dataTransfer: dtRoot });
  const rootZone = sidebar.querySelector("[data-doc-drop-root]")!;
  expect(rootZone).toBeTruthy();
  fireEvent.dragOver(rootZone, { dataTransfer: dtRoot });
  fireEvent.drop(rootZone, { dataTransfer: dtRoot });
  fireEvent.dragEnd(within(sidebar).getByText("Child"), { dataTransfer: dtRoot });

  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/doc-folders/f-child/move",
      method: "POST",
      body: { parent_id: null },
    }),
  );

  // 6. Folder quick-add + button creates a doc inside that folder in one click.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsNewDocInFolder", { name: "Other Folder" }) }));
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/docs").at(-1)).toEqual({
      path: "/api/docs",
      method: "POST",
      body: { title: t("docUntitled"), content: "", folder_id: "f-other", parent_id: null, project_id: null },
    }),
  );
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/${workspace.slug}/docs/doc-4`));

  // 7. Right-clicking a doc row opens its context menu.
  fireEvent.contextMenu(within(sidebar).getByRole("link", { name: "Runbook" }), { clientX: 80, clientY: 120 });
  expect(await screen.findByRole("menu", { name: t("docsDocActions", { title: "Runbook" }) })).toBeTruthy();
  fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });

  // 8. Hovering an uncached doc row prefetches the doc after hover intent delay.
  prefetched.length = 0;
  const prefetchRow = within(sidebar).getByRole("link", { name: "Prefetch Target" }).closest("[data-doc-node]")!;
  fireEvent.mouseEnter(prefetchRow);
  await waitFor(() => expect(prefetched).toContain("doc-3"), { timeout: 1_000 });
});
