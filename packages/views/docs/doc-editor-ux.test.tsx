import { decode, encode } from "@baton/editor";
import type { Editor } from "@tiptap/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { mountIssues, project } from "../issues/issue-test-support";
import { activeAgent, workspace } from "../test-support";
import { DocsPage } from "./docs-page";

const timestamp = "2026-12-01T10:00:00Z";

function makeDoc(id: string, title: string, content: string, revision = 1) {
  return {
    id,
    workspace_id: workspace.id,
    project_id: project.id,
    parent_id: null,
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

function mountDoc(
  id: string,
  content: string,
  extraRespond?: (url: URL, method: string, body: unknown) => Response | Promise<Response> | undefined,
) {
  let doc = makeDoc(id, "UX Doc", content);
  return mountIssues(<DocsPage selectedDocId={id} />, {
    respond: (url, method, body) => {
      const custom = extraRespond?.(url, method, body);
      if (custom) return custom;
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === `/api/docs/${id}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${id}/revisions`) return Response.json({ revisions: [] });
      if (url.pathname === `/api/docs/${id}`) {
        if (method === "PATCH") {
          doc = { ...doc, ...(body as { content?: string }), revision: doc.revision + 1 };
        }
        return Response.json(doc);
      }
      return undefined;
    },
  });
}

test("selection formatting toolbar toggles inline marks, links, block types, and triggers comment anchoring", async () => {
  mountDoc("doc-toolbar", "Hello world");
  const el = await screen.findByLabelText(t("docContentLabel"));
  const ed = (el as HTMLElement & { editor: Editor }).editor;

  act(() => {
    ed.view.focus();
    ed.commands.setTextSelection({ from: 1, to: 6 }); // "Hello"
  });

  const toolbar = await screen.findByRole("toolbar", { name: t("docSelectionToolbar") });

  // Inline formatting: Bold, Italic, Strike, Code, Highlight
  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatBold") }));
  expect(encode(ed.state.doc)).toContain("**Hello**");

  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatHighlight") }));
  expect(encode(ed.state.doc)).toContain("<mark>**Hello**</mark>");

  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatItalic") }));
  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatStrike") }));
  expect(ed.isActive("italic")).toBe(true);
  expect(ed.isActive("strike")).toBe(true);

  // Code toggle
  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatCode") }));
  expect(ed.isActive("code")).toBe(true);
  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatCode") }));

  // Inline link popover
  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatLink") }));
  const urlInput = await within(toolbar).findByPlaceholderText(t("docFormatLinkPlaceholder"));
  fireEvent.change(urlInput, { target: { value: "https://example.com/spec" } });
  fireEvent.click(within(toolbar).getByRole("button", { name: t("docFormatLinkApply") }));
  expect(encode(ed.state.doc)).toContain("https://example.com/spec");

  // Block-type switcher
  act(() => {
    ed.view.focus();
    ed.commands.setTextSelection({ from: 1, to: 6 });
  });
  const freshToolbar = await screen.findByRole("toolbar", { name: t("docSelectionToolbar") });
  fireEvent.click(within(freshToolbar).getByRole("button", { name: t("docFormatBlockType") }));
  fireEvent.click(within(freshToolbar).getByRole("option", { name: t("docBlockHeading1") }));
  expect(ed.state.doc.firstChild?.type.name).toBe("heading");
  expect(ed.state.doc.firstChild?.attrs.level).toBe(1);

  // Comment button still opens comment composer anchored to selected text
  fireEvent.click(within(freshToolbar).getByRole("button", { name: t("docSelectionComment") }));
  const dialog = await screen.findByRole("dialog", { name: t("docCommentPopoverTitle") });
  expect((within(dialog).getByLabelText(t("docCommentQuoteLabel")) as HTMLInputElement).value).toBe("Hello");
});

test("slash menu exposes all 14 blocks, filters by English/Markdown aliases, inserts Mermaid blocks, and uploads downloadable files", async () => {
  const uploadedId = "12345678-1234-4123-8123-1234567890ab";
  const OriginalXHR = globalThis.XMLHttpRequest;
  class MockUploadXHR {
    status = 201;
    responseText = JSON.stringify({
      id: uploadedId,
      filename: "design-spec.pdf",
      content_type: "application/pdf",
      size: 1024,
      url: `/api/attachments/${uploadedId}`,
      created_at: timestamp,
    });
    withCredentials = false;
    upload: { onprogress?: (event: ProgressEvent) => void } = {};
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onabort: (() => void) | null = null;
    open() {}
    setRequestHeader() {}
    send() {
      queueMicrotask(() => this.onload?.());
    }
    abort() {}
  }
  globalThis.XMLHttpRequest = MockUploadXHR as unknown as typeof XMLHttpRequest;

  try {
    mountDoc("doc-slash", "");

    const el = await screen.findByLabelText(t("docContentLabel"));
    const ed = (el as HTMLElement & { editor: Editor }).editor;

    function typeSlash(term: string) {
      act(() => {
        ed.commands.setContent(decode("", ed.schema));
        ed.view.focus();
        ed.commands.insertContent("/" + term);
      });
    }

    // All 14 items are listed on bare "/"
    typeSlash("");
    const listbox = await screen.findByRole("listbox", { name: t("docInsertBlock") });
    expect(within(listbox).getAllByRole("option")).toHaveLength(14);

    // Alias search checks
    const aliasCases = [
      ["h1", "docBlockHeading1"],
      ["h2", "docBlockHeading"],
      ["h3", "docBlockHeading3"],
      ["mermaid", "docBlockMermaid"],
      ["table", "docBlockTable"],
      ["code", "docBlockCode"],
      ["todo", "docBlockTasks"],
      ["quote", "docBlockQuote"],
      ["image", "docBlockImage"],
      ["file", "docBlockFile"],
      ["hr", "docBlockRule"],
    ] as const;
    for (const [alias, key] of aliasCases) {
      typeSlash(alias);
      expect(await screen.findByRole("option", { name: t(key) })).toBeTruthy();
    }

    // Inserting Mermaid diagram creates a mermaid codeBlock
    typeSlash("mermaid");
    fireEvent.click(await screen.findByRole("option", { name: t("docBlockMermaid") }));
    expect(ed.state.doc.firstChild?.type.name).toBe("codeBlock");
    expect(ed.state.doc.firstChild?.attrs.language).toBe("mermaid");

    // Selecting File uploads a non-image attachment and inserts a downloadable file link
    typeSlash("file");
    fireEvent.click(await screen.findByRole("option", { name: t("docBlockFile") }));
    const fileInput = document.querySelector<HTMLInputElement>('input[type="file"][data-file-upload="attachment"]');
    expect(fileInput).toBeTruthy();
    const pdf = new File(["%PDF-1.4"], "design-spec.pdf", { type: "application/pdf" });
    fireEvent.change(fileInput!, { target: { files: [pdf] } });

    await waitFor(() => {
      expect(encode(ed.state.doc)).toContain(`[design-spec.pdf](/api/attachments/${uploadedId})`);
    });
    const link = el.querySelector<HTMLAnchorElement>('a[data-attachment-link="true"]');
    expect(link?.getAttribute("href")).toContain(`/api/attachments/${uploadedId}?download=1`);
  } finally {
    globalThis.XMLHttpRequest = OriginalXHR;
  }
});

test("block handle adds paragraph below, converts/duplicates/deletes blocks, and reorders blocks on drag", async () => {
  mountDoc("doc-blocks", "First paragraph\n\nSecond paragraph\n\nThird paragraph");
  const el = await screen.findByLabelText(t("docContentLabel"));
  const ed = (el as HTMLElement & { editor: Editor }).editor;

  // Give the three paragraphs vertical rects in jsdom so hover & drop hit-testing works deterministically.
  const wrapper = el.parentElement!.parentElement!;
  wrapper.getBoundingClientRect = () =>
    ({ top: 0, left: 0, bottom: 200, right: 600, width: 600, height: 200, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
  const assignRects = () => {
    Array.from(el.children).forEach((child, index) => {
      child.getBoundingClientRect = () =>
        ({
          top: index * 40,
          bottom: (index + 1) * 40,
          left: 0,
          right: 600,
          width: 600,
          height: 40,
          x: 0,
          y: index * 40,
          toJSON: () => ({}),
        }) as DOMRect;
    });
  };
  assignRects();

  // Hover first block -> shows + and drag handle
  fireEvent.mouseMove(wrapper, { clientY: 20 });
  const addBtn = await screen.findByRole("button", { name: t("docBlockAddBelow") });
  const handleBtn = screen.getByRole("button", { name: t("docBlockHandle") });

  // Click + inserts an empty paragraph below block 0 and opens block slash menu
  fireEvent.click(addBtn);
  expect(ed.state.doc.childCount).toBe(4);
  expect(ed.state.doc.child(1).textContent).toBe("");
  expect(await screen.findByRole("listbox", { name: t("docInsertBlock") })).toBeTruthy();

  // Delete that inserted empty paragraph via block menu on block 1
  assignRects();
  fireEvent.mouseMove(wrapper, { clientY: 60 });
  fireEvent.click(handleBtn);
  const blockMenu = await screen.findByRole("menu", { name: t("docBlockMenuLabel") });
  fireEvent.click(within(blockMenu).getByRole("menuitem", { name: t("docBlockDelete") }));
  expect(ed.state.doc.childCount).toBe(3);

  // Convert block 0 to Heading 2 via "转换为"
  assignRects();
  fireEvent.mouseMove(wrapper, { clientY: 20 });
  fireEvent.click(screen.getByRole("button", { name: t("docBlockHandle") }));
  const convertMenu = await screen.findByRole("menu", { name: t("docBlockMenuLabel") });
  fireEvent.click(within(convertMenu).getByRole("menuitem", { name: t("docBlockHeading") }));
  expect(ed.state.doc.child(0).type.name).toBe("heading");
  expect(ed.state.doc.child(0).attrs.level).toBe(2);

  // Duplicate block 1 right below
  assignRects();
  fireEvent.mouseMove(wrapper, { clientY: 60 });
  fireEvent.click(screen.getByRole("button", { name: t("docBlockHandle") }));
  const dupMenu = await screen.findByRole("menu", { name: t("docBlockMenuLabel") });
  fireEvent.click(within(dupMenu).getByRole("menuitem", { name: t("docBlockDuplicate") }));
  expect(ed.state.doc.childCount).toBe(4);
  expect(ed.state.doc.child(1).textContent).toBe("Second paragraph");
  expect(ed.state.doc.child(2).textContent).toBe("Second paragraph");

  // Drag block 0 down past block 2 (clientY = 150 -> bottom half of last block)
  assignRects();
  fireEvent.mouseMove(wrapper, { clientY: 20 });
  const dragHandle = screen.getByRole("button", { name: t("docBlockHandle") });
  const dataTransfer = {
    setData: () => {},
    getData: () => "0",
    effectAllowed: "move",
    dropEffect: "move",
  };
  fireEvent.dragStart(dragHandle, { dataTransfer });
  fireEvent.dragOver(wrapper, { clientY: 155, dataTransfer });
  fireEvent.drop(wrapper, { clientY: 155, dataTransfer });
  fireEvent.dragEnd(dragHandle);
  expect(ed.state.doc.child(ed.state.doc.childCount - 1).textContent).toBe("First paragraph");
  expect(ed.state.doc.child(0).textContent).toBe("Second paragraph");
});
