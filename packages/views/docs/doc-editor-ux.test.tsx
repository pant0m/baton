import { writeDocDrafts } from "@baton/core";
import { selectionToolbarPlacement } from "./rich-body";
import { decode, encode, splitBlocks } from "@baton/editor";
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
  navigation?: { search?: string },
) {
  let doc = makeDoc(id, "UX Doc", content);
  return mountIssues(<DocsPage selectedDocId={id} />, {
    navigation,
    respond: (url, method, body) => {
      const custom = extraRespond?.(url, method, body);
      if (custom) return custom;
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === `/api/docs/${id}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${id}/discussion-runs`) return Response.json({ runs: [] });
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

  fireEvent.click(within(freshToolbar).getByRole("button", { name: t("docSelectionComment") }));
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  expect(await within(inspector).findByText("Hello", { selector: "blockquote" })).toBeTruthy();
  const composer = within(inspector).getByPlaceholderText(t("docCommentBodyLabel"));
  expect(document.activeElement).toBe(composer);
  expect(el.querySelector("[data-thread-draft]")?.textContent).toBe("Hello");
  fireEvent.keyDown(composer, { key: "Escape" });
  expect(within(inspector).queryByText("Hello", { selector: "blockquote" })).toBeNull();
  expect(el.querySelector("[data-thread-draft]")).toBeNull();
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

test("comment panel provides open/resolved tabs with counts and renders live in-thread @agent run status until settled", async () => {
  const id = "doc-threads";
  type WireDocComment = {
    id: string;
    workspace_id: string;
    doc_id: string;
    parent_id: string | null;
    anchor_quote: string;
    anchor_prefix: string;
    anchor_suffix: string;
    body: string;
    author_type: string;
    author_id: string;
    resolved_at: string | null;
    resolved_by: string | null;
    chat_id: string | null;
    run_id: string | null;
    created_at: string;
    updated_at: string;
  };
  let comments: WireDocComment[] = [
    {
      id: "c-open",
      workspace_id: workspace.id,
      doc_id: id,
      parent_id: null,
      anchor_quote: "Intro line",
      anchor_prefix: "",
      anchor_suffix: "",
      body: "Please refine @Dispatch Bot",
      author_type: "member",
      author_id: "alice",
      resolved_at: null,
      resolved_by: null,
      chat_id: "chat-live",
      run_id: "run-live",
      created_at: timestamp,
      updated_at: timestamp,
    },
    {
      id: "c-closed",
      workspace_id: workspace.id,
      doc_id: id,
      parent_id: null,
      anchor_quote: "",
      anchor_prefix: "",
      anchor_suffix: "",
      body: "Already addressed note",
      author_type: "member",
      author_id: "alice",
      resolved_at: timestamp,
      resolved_by: "alice",
      chat_id: null,
      run_id: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];
  let runStatus: "queued" | "running" | "completed" = "queued";
  let stopRequested = false;
  const startedAt = new Date(Date.now() - 12_000).toISOString();
  const run = () => ({
    id: "run-live",
    workspace_id: workspace.id,
    scope: "chat",
    issue_id: null,
    chat_id: "chat-live",
    agent_id: activeAgent.id,
    trigger_kind: "chat",
    triggered_by_type: "member",
    triggered_by_id: "alice",
    status: runStatus,
    attempt: 1,
    runtime_id: null,
    retry_of_run_id: null,
    failure_kind: "",
    failure_message: "",
    claimed_at: null,
    finished_at: null,
    last_heartbeat_at: null,
    started_at: runStatus === "running" ? startedAt : null,
    created_at: startedAt,
    updated_at: startedAt,
  });

  const { client } = mountDoc(id, "Intro line\n\nBody", (url, method) => {
    if (url.pathname === `/api/docs/${id}/comments` && method === "GET") {
      return Response.json({ comments });
    }
    if (url.pathname === `/api/docs/${id}/comments/c-open` && method === "PATCH") {
      comments = comments.map((c) =>
        c.id === "c-open" ? { ...c, resolved_at: timestamp, resolved_by: "alice" } : c,
      );
      return Response.json(comments[0]);
    }
    if (url.pathname === `/api/docs/${id}/comments/c-closed` && method === "PATCH") {
      comments = comments.map((c) =>
        c.id === "c-closed" ? { ...c, resolved_at: null, resolved_by: null } : c,
      );
      return Response.json(comments[1]);
    }
    if (url.pathname === `/api/docs/${id}/discussion-runs` && method === "GET") {
      return Response.json({ runs: runStatus === "completed" ? [] : [{ thread_id: "c-open", run: run() }] });
    }
    if (url.pathname === "/api/chats/chat-live/runs/run-live/events" && method === "GET") {
      return Response.json({
        events: url.searchParams.get("after_seq") === "1" ? [] : [{
          seq: 1, kind: "tool_start", created_at: timestamp,
          payload: { callId: "edit", name: "baton_doc_edit", args: { path: "Introduction" } },
        }],
        next_after_seq: 1,
        has_more: false,
      });
    }
    if (url.pathname === "/api/chats/chat-live/runs/run-live/stop" && method === "POST") {
      stopRequested = true;
      runStatus = "completed";
      return Response.json({ run: { ...run(), status: "cancelled" }, restored_draft: null });
    }
    return undefined;
  });

  await screen.findByLabelText(t("docContentLabel"));
  fireEvent.click(screen.getByRole("button", { name: new RegExp(t("docTabComments")) }));

  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  const tablist = await within(inspector).findByRole("tablist", { name: t("docCommentsFilterLabel") });
  const openTab = within(tablist).getByRole("tab", { name: new RegExp(t("docThreadOpen")) });
  const resolvedTab = within(tablist).getByRole("tab", { name: new RegExp(t("docCommentResolved")) });

  expect(openTab.getAttribute("aria-selected")).toBe("true");
  expect(openTab.textContent).toContain("1");
  expect(resolvedTab.textContent).toContain("1");
  expect(within(inspector).getByText("Please refine @Dispatch Bot")).toBeTruthy();
  expect(within(inspector).queryByText("Already addressed note")).toBeNull();

  expect(await within(inspector).findByText(t("docThreadAgentStarting"))).toBeTruthy();
  runStatus = "running";
  expect(await within(inspector).findByText(t("docThreadAgentRunning"), {}, { timeout: 3_000 })).toBeTruthy();
  expect(await within(inspector).findByText(/baton_doc_edit.*Introduction/u)).toBeTruthy();
  expect(within(inspector).getByLabelText(t("runDuration")).textContent).toBeTruthy();
  const logsLink = within(inspector).getByRole("link", { name: t("docThreadViewRunLogs") });
  expect(logsLink.getAttribute("href")).toBe(`/${workspace.slug}/chats/chat-live?run=run-live`);
  fireEvent.click(within(inspector).getByRole("button", { name: t("runStop") }));
  await waitFor(() => expect(stopRequested).toBe(true));

  // Switch to Resolved tab -> shows only resolved thread and can reopen it
  fireEvent.click(resolvedTab);
  expect(resolvedTab.getAttribute("aria-selected")).toBe("true");
  expect(within(inspector).getByText("Already addressed note")).toBeTruthy();
  expect(within(inspector).queryByText("Please refine @Dispatch Bot")).toBeNull();

  // Reopen the resolved comment -> moves to open tab count 2 / resolved count 0
  fireEvent.click(within(inspector).getByRole("button", { name: t("docCommentReopenAction") }));
  await waitFor(() => {
    expect(openTab.textContent).toContain("2");
    expect(resolvedTab.textContent).toContain("0");
  });

  // Switch back to Open tab and resolve c-open -> moves to resolved tab
  fireEvent.click(openTab);
  const openThread = document.getElementById("thread-c-open")!;
  fireEvent.click(within(openThread).getByRole("button", { name: t("docCommentResolveAction") }));
  await waitFor(() => {
    expect(openTab.textContent).toContain("1");
    expect(resolvedTab.textContent).toContain("1");
  });

  // Once the agent posts its reply for run-live, the live status card settles and hides
  runStatus = "completed";
  comments = [
    ...comments,
    {
      id: "c-agent-reply",
      workspace_id: workspace.id,
      doc_id: id,
      parent_id: "c-open",
      anchor_quote: "",
      anchor_prefix: "",
      anchor_suffix: "",
      body: "Updated the intro section.",
      author_type: "agent",
      author_id: activeAgent.id,
      resolved_at: null,
      resolved_by: null,
      chat_id: "chat-live",
      run_id: "run-live",
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];
  fireEvent.click(resolvedTab);
  await act(async () => {
    await client.invalidateQueries();
  });
  await waitFor(() => {
    expect(within(inspector).getByText("Updated the intro section.")).toBeTruthy();
    expect(within(inspector).queryByText(t("docThreadAgentRunning"))).toBeNull();
  });
});

test("the document title wraps, flattens pasted newlines, and exits on Enter", async () => {
  mountDoc("doc-title-wrap", "Body");
  const titleEl = (await screen.findByLabelText(t("docTitleLabel"))) as HTMLTextAreaElement;
  expect(titleEl.tagName).toBe("TEXTAREA");
  expect(titleEl.parentElement?.getAttribute("data-replicated-value")).toBe("UX Doc");

  titleEl.focus();
  expect(document.activeElement).toBe(titleEl);

  // Pasted multiline text flattens newlines into spaces and updates the grid mirror.
  fireEvent.change(titleEl, { target: { value: "First line\r\nSecond line\nThird" } });
  expect(titleEl.value).toBe("First line Second line Third");
  expect(titleEl.parentElement?.getAttribute("data-replicated-value")).toBe("First line Second line Third");

  // IME composition Enter does not blur.
  fireEvent.compositionStart(titleEl);
  fireEvent.keyDown(titleEl, { key: "Enter", isComposing: true });
  expect(document.activeElement).toBe(titleEl);
  fireEvent.compositionEnd(titleEl);

  // Plain Enter blurs the title field.
  fireEvent.keyDown(titleEl, { key: "Enter" });
  expect(document.activeElement).not.toBe(titleEl);

  // Escape also blurs the title field.
  titleEl.focus();
  expect(document.activeElement).toBe(titleEl);
  fireEvent.keyDown(titleEl, { key: "Escape" });
  expect(document.activeElement).not.toBe(titleEl);
});

test("slash menu hides on no match, matches Chinese keywords, and unwraps blocks cleanly", async () => {
  mountDoc("doc-slash-ergo", "> Quoted");
  const el = await screen.findByLabelText(t("docContentLabel"));
  const ed = (el as HTMLElement & { editor: Editor }).editor;

  // Unmatched query hides the listbox completely.
  act(() => {
    ed.view.focus();
    ed.commands.setContent("<p>/zzzzzz</p>");
    ed.commands.setTextSelection(ed.state.doc.content.size - 1);
  });
  expect(screen.queryByRole("listbox", { name: t("docInsertBlock") })).toBeNull();

  // Chinese alias matches task list and hovering updates aria-selected.
  act(() => {
    ed.commands.setContent("<p>/待办</p>");
    ed.commands.setTextSelection(ed.state.doc.content.size - 1);
  });
  const listbox = await screen.findByRole("listbox", { name: t("docInsertBlock") });
  expect(within(listbox).getByRole("option", { name: t("docBlockTasks") })).toBeTruthy();

  // Pinyin syllables and initials match Chinese block items in the live editor.
  act(() => {
    ed.commands.setContent("<p>/dm</p>");
    ed.commands.setTextSelection(ed.state.doc.content.size - 1);
  });
  const pinyinList = await screen.findByRole("listbox", { name: t("docInsertBlock") });
  expect(within(pinyinList).getByRole("option", { name: t("docBlockCode") })).toBeTruthy();

  // Inside a blockquote, slash conversion clears the blockquote wrapper cleanly.
  act(() => {
    ed.commands.setContent("<blockquote><p>/h2</p></blockquote>");
    ed.commands.setTextSelection(ed.state.doc.content.size - 2);
  });
  const quoteList = await screen.findByRole("listbox", { name: t("docInsertBlock") });
  const h2Opt = within(quoteList).getByRole("option", { name: t("docBlockHeading") });
  fireEvent.mouseEnter(h2Opt);
  expect(h2Opt.getAttribute("aria-selected")).toBe("true");
  fireEvent.click(h2Opt);
  expect(ed.state.doc.child(0).type.name).toBe("heading");
  expect(ed.state.doc.child(0).attrs.level).toBe(2);
});

test("selection toolbar suppresses whitespace selections, limits code blocks to Comment, and displays H4 honestly", async () => {
  mountDoc("doc-sel-ergo", "Hello   world\n\n```ts\nconst x = 1\n```\n\n#### Deep Section");
  const el = await screen.findByLabelText(t("docContentLabel"));
  const ed = (el as HTMLElement & { editor: Editor }).editor;

  // 1. Whitespace-only selection ("   " between Hello and world) suppresses the toolbar.
  act(() => {
    ed.view.focus();
    ed.commands.setTextSelection({ from: 6, to: 9 });
  });
  expect(screen.queryByRole("toolbar", { name: t("docSelectionToolbar") })).toBeNull();

  // 2. Selection inside a code block shows ONLY the Comment button.
  let codeStart = 0;
  ed.state.doc.descendants((node, pos) => {
    if (node.type.name === "codeBlock" && codeStart === 0) codeStart = pos + 1;
  });
  act(() => {
    ed.commands.setTextSelection({ from: codeStart, to: codeStart + 5 });
  });
  const codeToolbar = await screen.findByRole("toolbar", { name: t("docSelectionToolbar") });
  expect(within(codeToolbar).getByRole("button", { name: t("docSelectionComment") })).toBeTruthy();
  expect(within(codeToolbar).queryByRole("button", { name: t("docFormatBold") })).toBeNull();
  expect(within(codeToolbar).queryByRole("button", { name: t("docFormatBlockType") })).toBeNull();

  // 3. Selection inside H4 displays "H4" in the block-type switcher, and Comment collapses selection.
  let h4Start = 0;
  ed.state.doc.descendants((node, pos) => {
    if (node.type.name === "heading" && node.attrs.level === 4 && h4Start === 0) h4Start = pos + 1;
  });
  act(() => {
    ed.commands.setTextSelection({ from: h4Start, to: h4Start + 4 });
  });
  const h4Toolbar = await screen.findByRole("toolbar", { name: t("docSelectionToolbar") });
  expect(within(h4Toolbar).getByRole("button", { name: t("docFormatBlockType") }).textContent).toContain("H4");
  fireEvent.click(within(h4Toolbar).getByRole("button", { name: t("docSelectionComment") }));
  expect(ed.state.selection.empty).toBe(true);
});

test("block handle hides turn-into on dividers, marks current block, reuses empty paragraph on +, and closes on outside pointerdown", async () => {
  mountDoc("doc-handle-ergo", "## Heading Two\n\n---\n\nTail");
  const el = await screen.findByLabelText(t("docContentLabel"));
  const ed = (el as HTMLElement & { editor: Editor }).editor;

  // Insert an explicit empty paragraph at index 2 for testing + reuse.
  act(() => {
    const emptyP = ed.state.schema.nodes.paragraph!.create();
    const pos = ed.state.doc.child(0).nodeSize + ed.state.doc.child(1).nodeSize;
    ed.view.dispatch(ed.state.tr.insert(pos, emptyP));
  });

  const wrapper = el.parentElement!.parentElement!;
  wrapper.getBoundingClientRect = () =>
    ({ top: 0, left: 0, bottom: 240, right: 600, width: 600, height: 240, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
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

  // 1. Heading 2 block marks Heading 2 with aria-current="true" and outside pointerdown closes the menu.
  fireEvent.mouseMove(wrapper, { clientY: 20 });
  fireEvent.click(await screen.findByRole("button", { name: t("docBlockHandle") }));
  const h2Menu = await screen.findByRole("menu", { name: t("docBlockMenuLabel") });
  expect(within(h2Menu).getByRole("menuitem", { name: t("docBlockHeading") }).getAttribute("aria-current")).toBe("true");
  fireEvent.pointerDown(document.body);
  expect(screen.queryByRole("menu", { name: t("docBlockMenuLabel") })).toBeNull();

  // 2. Horizontal rule (block 1) hides Turn into section.
  fireEvent.mouseMove(wrapper, { clientY: 60 });
  fireEvent.click(screen.getByRole("button", { name: t("docBlockHandle") }));
  const hrMenu = await screen.findByRole("menu", { name: t("docBlockMenuLabel") });
  expect(within(hrMenu).queryByText(t("docBlockTurnInto"))).toBeNull();
  expect(within(hrMenu).getByRole("menuitem", { name: t("docBlockDuplicate") })).toBeTruthy();
  expect(within(hrMenu).getByRole("menuitem", { name: t("docBlockDelete") })).toBeTruthy();
  fireEvent.pointerDown(document.body);

  // 3. Clicking + on the already-empty paragraph (block 2) opens slash menu in place without inserting another paragraph.
  const countBefore = ed.state.doc.childCount;
  fireEvent.mouseMove(wrapper, { clientY: 100 });
  fireEvent.click(screen.getByRole("button", { name: t("docBlockAddBelow") }));
  expect(ed.state.doc.childCount).toBe(countBefore);
  expect(await screen.findByRole("listbox", { name: t("docInsertBlock") })).toBeTruthy();

  // 4. Typing hides the hover handle.
  fireEvent.mouseMove(wrapper, { clientY: 20 });
  expect(screen.getByRole("button", { name: t("docBlockHandle") })).toBeTruthy();
  fireEvent.keyDown(el, { key: "a" });
  expect(screen.queryByRole("button", { name: t("docBlockHandle") })).toBeNull();
});

test("sidebar outline normalizes heading indentation and tracks the active section on scroll", async () => {
  mountDoc(
    "doc-outline-active",
    "## Overview\n\nAlpha\n\n### Details\n\nBeta\n\n## Rollout\n\nGamma",
  );
  await screen.findByLabelText(t("docContentLabel"));
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });

  const overviewBtn = within(inspector).getByRole("button", { name: /Overview/ });
  const detailsBtn = within(inspector).getByRole("button", { name: /Details/ });
  const rolloutBtn = within(inspector).getByRole("button", { name: /Rollout/ });

  // Minimum level is H2, so H2 is flush at 0.5rem and H3 is indented one step (1.25rem).
  expect(overviewBtn.style.paddingLeft).toBe("0.5rem");
  expect(detailsBtn.style.paddingLeft).toBe("1.25rem");
  expect(overviewBtn.getAttribute("aria-current")).toBe("location");

  // Simulate scrolling down so Rollout crosses the active viewport threshold.
  const overviewEl = document.getElementById("doc-heading-overview")!;
  const detailsEl = document.getElementById("doc-heading-details")!;
  const rolloutEl = document.getElementById("doc-heading-rollout")!;
  overviewEl.getBoundingClientRect = () => ({ top: -400, bottom: -370, height: 30 } as DOMRect);
  detailsEl.getBoundingClientRect = () => ({ top: -200, bottom: -170, height: 30 } as DOMRect);
  rolloutEl.getBoundingClientRect = () => ({ top: 40, bottom: 70, height: 30 } as DOMRect);

  fireEvent.scroll(window);
  await waitFor(() => {
    expect(rolloutBtn.getAttribute("aria-current")).toBe("location");
    expect(overviewBtn.getAttribute("aria-current")).toBeNull();
  });
});

test("discussions sync active body highlight, hide inactive resolved highlights, show resolved-by info, and switch to open on reopen", async () => {
  const id = "doc-discussion-sync";
  let comments = [
    {
      id: "t-open",
      workspace_id: workspace.id,
      doc_id: id,
      parent_id: null,
      anchor_quote: "Alpha quote",
      anchor_prefix: "",
      anchor_suffix: "",
      body: "Open note",
      author_type: "member",
      author_id: "alice",
      resolved_at: null as string | null,
      resolved_by: null as string | null,
      chat_id: null,
      run_id: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
    {
      id: "t-closed",
      workspace_id: workspace.id,
      doc_id: id,
      parent_id: null,
      anchor_quote: "Beta quote",
      anchor_prefix: "",
      anchor_suffix: "",
      body: "Resolved note",
      author_type: "member",
      author_id: "alice",
      resolved_at: timestamp as string | null,
      resolved_by: "alice" as string | null,
      chat_id: null,
      run_id: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];

  mountDoc(id, "Alpha quote and Beta quote plus Plain text.", (url, method, body) => {
    if (url.pathname === `/api/docs/${id}/comments` && method === "GET") {
      return Response.json({ comments });
    }
    if (url.pathname.startsWith(`/api/docs/${id}/comments/`) && method === "PATCH") {
      const commentId = url.pathname.split("/").at(-1)!;
      const patch = body as { resolved?: boolean };
      comments = comments.map((item) =>
        item.id === commentId
          ? { ...item, resolved_at: patch.resolved ? timestamp : null, resolved_by: patch.resolved ? "alice" : null }
          : item,
      );
      return Response.json(comments.find((item) => item.id === commentId));
    }
    return undefined;
  });

  const bodyEl = await screen.findByLabelText(t("docContentLabel"));

  // Initially only the open quote is highlighted; resolved quote is hidden.
  await waitFor(() => {
    expect(bodyEl.querySelector('[data-thread="t-open"]')).toBeTruthy();
    expect(bodyEl.querySelector('[data-thread="t-closed"]')).toBeNull();
  });

  // Clicking the open highlight activates the thread both in the editor and in the panel.
  fireEvent.click(bodyEl.querySelector('[data-thread="t-open"]')!);
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  await waitFor(() => {
    expect(bodyEl.querySelector('[data-thread="t-open"][data-thread-active="true"]')).toBeTruthy();
    expect(document.getElementById("thread-t-open")?.getAttribute("data-active")).toBe("true");
  });

  // Clicking outside any highlight inside the document body clears the active highlight.
  fireEvent.click(bodyEl);
  await waitFor(() => {
    expect(bodyEl.querySelector('[data-thread-active="true"]')).toBeNull();
    expect(document.getElementById("thread-t-open")?.getAttribute("data-active")).toBeNull();
  });

  // Switch to Resolved tab -> shows resolved-by metadata and clicking Jump to passage reveals the resolved highlight.
  const tablist = within(inspector).getByRole("tablist", { name: t("docCommentsFilterLabel") });
  const openTab = within(tablist).getByRole("tab", { name: new RegExp(t("docThreadOpen")) });
  const resolvedTab = within(tablist).getByRole("tab", { name: new RegExp(t("docCommentResolved")) });
  fireEvent.click(resolvedTab);

  const resolvedCard = document.getElementById("thread-t-closed")!;
  expect(resolvedCard.textContent).toContain("Alice");
  fireEvent.click(within(resolvedCard).getByRole("button", { name: t("docJumpToPassage") }));
  await waitFor(() => {
    expect(bodyEl.querySelector('[data-thread="t-closed"][data-thread-active="true"]')).toBeTruthy();
  });
  await act(async () => {
    await new Promise((resolve) => requestAnimationFrame(() => resolve(undefined)));
  });

  // Reopening switches directly to the Open tab and activates the reopened thread.
  fireEvent.click(within(resolvedCard).getByRole("button", { name: t("docCommentReopenAction") }));
  await waitFor(() => {
    expect(openTab.getAttribute("aria-selected")).toBe("true");
    expect(document.getElementById("thread-t-closed")?.getAttribute("data-active")).toBe("true");
    expect(bodyEl.querySelector('[data-thread="t-closed"][data-thread-active="true"]')).toBeTruthy();
  });
});

test("long doc discussion threads fold earlier replies beyond 3, expand on click, and start expanded on deep link or body highlight", async () => {
  const id = "doc-fold-threads";
  const makeComment = (commentId: string, parentId: string | null, body: string, anchorQuote = "") => ({
    id: commentId,
    workspace_id: workspace.id,
    doc_id: id,
    parent_id: parentId,
    anchor_quote: anchorQuote,
    anchor_prefix: "",
    anchor_suffix: "",
    body,
    author_type: "member",
    author_id: "alice",
    resolved_at: null,
    resolved_by: null,
    chat_id: null,
    run_id: null,
    created_at: timestamp,
    updated_at: timestamp,
  });

  const comments = [
    // Thread with exactly 3 replies -> stays completely unfolded.
    makeComment("t-short", null, "Short root", "Alpha passage"),
    makeComment("s-1", "t-short", "Short reply 1"),
    makeComment("s-2", "t-short", "Short reply 2"),
    makeComment("s-3", "t-short", "Short reply 3"),
    // Thread with 5 replies -> shows root, "Show 3 earlier replies", and latest 2 replies.
    makeComment("t-long", null, "Long root", "Beta passage"),
    makeComment("l-1", "t-long", "Long reply 1"),
    makeComment("l-2", "t-long", "Long reply 2"),
    makeComment("l-3", "t-long", "Long reply 3"),
    makeComment("l-4", "t-long", "Long reply 4"),
    makeComment("l-5", "t-long", "Long reply 5"),
    // Second long thread with 4 replies -> used to test highlight activation expansion.
    makeComment("t-highlight", null, "Highlight root", "Gamma passage"),
    makeComment("h-1", "t-highlight", "Highlight reply 1"),
    makeComment("h-2", "t-highlight", "Highlight reply 2"),
    makeComment("h-3", "t-highlight", "Highlight reply 3"),
    makeComment("h-4", "t-highlight", "Highlight reply 4"),
  ];

  const first = mountDoc(id, "Alpha passage and Beta passage and Gamma passage.", (url, method) => {
    if (url.pathname === `/api/docs/${id}/comments` && method === "GET") {
      return Response.json({ comments });
    }
    return undefined;
  });

  const bodyEl = await screen.findByLabelText(t("docContentLabel"));
  fireEvent.click(screen.getByRole("button", { name: new RegExp(t("docTabComments")) }));
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });

  // 3-reply thread shows all 3 replies without a fold toggle.
  const shortThread = await waitFor(() => {
    const node = document.getElementById("thread-t-short");
    expect(node).toBeTruthy();
    return node!;
  });
  expect(within(shortThread).getByText("Short root")).toBeTruthy();
  expect(within(shortThread).getByText("Short reply 1")).toBeTruthy();
  expect(within(shortThread).getByText("Short reply 2")).toBeTruthy();
  expect(within(shortThread).getByText("Short reply 3")).toBeTruthy();
  expect(within(shortThread).queryByRole("button", { name: /更早|earlier/i })).toBeNull();

  // 5-reply thread folds replies 1..3 and exposes "Show 3 earlier replies" + replies 4..5.
  const longThread = document.getElementById("thread-t-long")!;
  expect(within(longThread).getByText("Long root")).toBeTruthy();
  expect(within(longThread).queryByText("Long reply 1")).toBeNull();
  expect(within(longThread).queryByText("Long reply 2")).toBeNull();
  expect(within(longThread).queryByText("Long reply 3")).toBeNull();
  expect(within(longThread).getByText("Long reply 4")).toBeTruthy();
  expect(within(longThread).getByText("Long reply 5")).toBeTruthy();

  fireEvent.click(within(longThread).getAllByRole("button", { name: t("docCommentDeleteAction") })[0]!);
  const confirmDelete = await screen.findByRole("dialog", { name: t("docCommentDeleteAction") });
  expect(within(confirmDelete).getByText(t("docDeleteThreadReplies", { count: 5 }))).toBeTruthy();
  fireEvent.click(within(confirmDelete).getByRole("button", { name: t("cancel") }));

  const expandBtn = within(longThread).getByRole("button", {
    name: t("docCommentShowEarlierReplies", { count: 3 }),
  });
  fireEvent.click(expandBtn);
  expect(within(longThread).getByText("Long reply 1")).toBeTruthy();
  expect(within(longThread).getByText("Long reply 2")).toBeTruthy();
  expect(within(longThread).getByText("Long reply 3")).toBeTruthy();
  expect(within(longThread).queryByRole("button", { name: t("docCommentShowEarlierReplies", { count: 3 }) })).toBeNull();

  // Clicking the document highlight for a folded 4-reply thread activates and expands it.
  const highlightThread = document.getElementById("thread-t-highlight")!;
  expect(within(highlightThread).queryByText("Highlight reply 1")).toBeNull();
  expect(within(highlightThread).getByRole("button", { name: t("docCommentShowEarlierReplies", { count: 2 }) })).toBeTruthy();
  const mark = await waitFor(() => {
    const el = bodyEl.querySelector('[data-thread="t-highlight"]');
    expect(el).toBeTruthy();
    return el!;
  });
  fireEvent.click(mark);
  await waitFor(() => {
    expect(within(highlightThread).getByText("Highlight reply 1")).toBeTruthy();
    expect(within(highlightThread).getByText("Highlight reply 2")).toBeTruthy();
    expect(highlightThread.getAttribute("data-active")).toBe("true");
  });
  expect(within(inspector).queryByRole("button", { name: t("docCommentShowEarlierReplies", { count: 2 }) })).toBeNull();
  first.unmount();

  // Deep-linking to an earlier reply (?thread=l-2) starts that thread expanded immediately.
  const second = mountDoc(
    id,
    "Alpha passage and Beta passage and Gamma passage.",
    (url, method) => {
      if (url.pathname === `/api/docs/${id}/comments` && method === "GET") {
        return Response.json({ comments });
      }
      return undefined;
    },
    { search: "?thread=l-2" },
  );
  const deepInspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  const deepLongThread = await waitFor(() => {
    const node = document.getElementById("thread-t-long");
    expect(node).toBeTruthy();
    return node!;
  });
  expect(deepLongThread.getAttribute("data-active")).toBe("true");
  expect(document.getElementById("comment-l-2")?.getAttribute("data-highlighted")).toBe("true");
  expect(within(deepLongThread).getByText("Long reply 1")).toBeTruthy();
  expect(within(deepLongThread).getByText("Long reply 2")).toBeTruthy();
  expect(within(deepLongThread).queryByRole("button", { name: t("docCommentShowEarlierReplies", { count: 3 }) })).toBeNull();
  // Other non-active long thread remains folded.
  const otherLong = within(deepInspector).getByText("Highlight root").closest("li[id^='thread-']") as HTMLElement;
  expect(within(otherLong).queryByText("Highlight reply 1")).toBeNull();
  expect(within(otherLong).getByRole("button", { name: t("docCommentShowEarlierReplies", { count: 2 }) })).toBeTruthy();
  second.unmount();
});

test("list-item drag handles appear alongside top-level handles, reorder siblings, open item actions, and preserve block attribution", async () => {
  const id = "doc-list-handles";
  const content = "Intro paragraph\n\n- Alpha\n- Beta\n- Gamma\n\nChecklist\n\n- [ ] Task one\n- [x] Task two";
  const byteEncoder = new TextEncoder();
  const blocks = splitBlocks(content);
  const b0 = byteEncoder.encode(blocks[0]!).length;
  const b1 = b0 + byteEncoder.encode(blocks[1]!).length;
  const b2 = b1 + byteEncoder.encode(blocks[2]!).length;
  const b3 = b2 + byteEncoder.encode(blocks[3]!).length;
  const docWithAuthors = {
    ...makeDoc(id, "List Handle Doc", content),
    block_authors: [
      { type: "member", id: "alice", updated_at: timestamp, start: 0, end: b0 },
      { type: "agent", id: activeAgent.id, updated_at: timestamp, start: b0, end: b1 },
      { type: "member", id: "alice", updated_at: timestamp, start: b1, end: b3 },
    ],
  };

  mountDoc(id, content, (url, method) => {
    if (url.pathname === "/api/docs" && method === "GET") {
      return Response.json({ docs: [docWithAuthors] });
    }
    if (url.pathname === `/api/docs/${id}` && method === "GET") {
      return Response.json(docWithAuthors);
    }
    return undefined;
  });

  const el = await screen.findByLabelText(t("docContentLabel"));
  const ed = (el as HTMLElement & { editor: Editor }).editor;
  const wrapper = el.parentElement!.parentElement!;

  const rectOf = (top: number, height: number, left = 0): DOMRect =>
    ({ top, bottom: top + height, left, right: 600, width: 600 - left, height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;

  const dispatchDrag = (target: Element, type: "dragover" | "drop", clientY: number, dataTransfer: object) => {
    const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientY });
    Object.defineProperty(event, "dataTransfer", { value: dataTransfer });
    fireEvent(target, event);
  };

  wrapper.getBoundingClientRect = () => rectOf(0, 400, 0);
  const assignRects = () => {
    let cursor = 0;
    Array.from(el.children).forEach((child) => {
      if (!(child instanceof HTMLElement) || child.hasAttribute("data-author-avatar")) return;
      const items = Array.from(child.querySelectorAll(":scope > li"));
      if (items.length > 0) {
        const start = cursor;
        items.forEach((li) => {
          const itemTop = cursor;
          li.getBoundingClientRect = () => rectOf(itemTop, 30, 36);
          cursor += 30;
        });
        const height = cursor - start;
        child.getBoundingClientRect = () => rectOf(start, height, 0);
      } else {
        const blockTop = cursor;
        child.getBoundingClientRect = () => rectOf(blockTop, 30, 0);
        cursor += 30;
      }
      cursor += 10;
    });
  };
  assignRects();

  // Block-level author attribution is present on top-level blocks.
  expect(el.querySelectorAll("[data-author-id]").length).toBeGreaterThanOrEqual(4);
  expect(el.querySelectorAll("[data-author-avatar]").length).toBeGreaterThanOrEqual(3);

  // Hovering a bullet list item (Beta at y=80) shows BOTH the top-level block handle AND the list-item handle.
  const bulletItems = Array.from(el.querySelectorAll("ul:not([data-type='taskList']) > li"));
  fireEvent.mouseMove(bulletItems[1]!, { clientY: 80 });
  expect(await screen.findByRole("button", { name: t("docBlockHandle") })).toBeTruthy();
  const itemHandle = await screen.findByRole("button", { name: t("docListItemHandle") });
  expect(itemHandle).toBeTruthy();

  // Dragging Beta (index 1) above Alpha (y=45) reorders sibling items within the bullet list.
  const dt = { setData: () => {}, getData: () => "", effectAllowed: "move", dropEffect: "move" };
  fireEvent.dragStart(itemHandle, { dataTransfer: dt });
  dispatchDrag(wrapper, "dragover", 45, dt);
  expect(wrapper.querySelector('[data-list-item-drop-indicator="0"]')).toBeTruthy();
  dispatchDrag(wrapper, "drop", 45, dt);
  fireEvent.dragEnd(itemHandle);
  expect(ed.state.doc.child(1).child(0).textContent).toBe("Beta");
  expect(ed.state.doc.child(1).child(1).textContent).toBe("Alpha");
  expect(ed.state.doc.child(1).child(2).textContent).toBe("Gamma");

  // Open list-item menu on Beta (now index 0) -> marks Bulleted list current, duplicate inserts copy below.
  assignRects();
  const updatedBullets = Array.from(el.querySelectorAll("ul:not([data-type='taskList']) > li"));
  fireEvent.mouseMove(updatedBullets[0]!, { clientY: 50 });
  fireEvent.click(await screen.findByRole("button", { name: t("docListItemHandle") }));
  const itemMenu = await screen.findByRole("menu", { name: t("docListItemMenuLabel") });
  expect(within(itemMenu).getByRole("menuitem", { name: t("docBlockBullet") }).getAttribute("aria-current")).toBe("true");
  fireEvent.click(within(itemMenu).getByRole("menuitem", { name: t("docBlockDuplicate") }));
  expect(ed.state.doc.child(1).childCount).toBe(4);
  expect(ed.state.doc.child(1).child(1).textContent).toBe("Beta");

  // Delete the duplicated Beta (index 1) via list-item menu.
  assignRects();
  const afterDupBullets = Array.from(el.querySelectorAll("ul:not([data-type='taskList']) > li"));
  fireEvent.mouseMove(afterDupBullets[1]!, { clientY: 80 });
  fireEvent.click(await screen.findByRole("button", { name: t("docListItemHandle") }));
  const delMenu = await screen.findByRole("menu", { name: t("docListItemMenuLabel") });
  fireEvent.click(within(delMenu).getByRole("menuitem", { name: t("docBlockDelete") }));
  expect(ed.state.doc.child(1).childCount).toBe(3);

  // Hovering a task item shows its own list-item handle and lets turning it into a numbered list.
  assignRects();
  const taskItems = Array.from(el.querySelectorAll("ul[data-type='taskList'] > li"));
  expect(taskItems).toHaveLength(2);
  const taskTop = taskItems[0]!.getBoundingClientRect().top + 10;
  fireEvent.mouseMove(taskItems[0]!, { clientY: taskTop });
  fireEvent.click(await screen.findByRole("button", { name: t("docListItemHandle") }));
  const taskMenu = await screen.findByRole("menu", { name: t("docListItemMenuLabel") });
  expect(within(taskMenu).getByRole("menuitem", { name: t("docBlockTasks") }).getAttribute("aria-current")).toBe("true");
  fireEvent.click(within(taskMenu).getByRole("menuitem", { name: t("docBlockOrdered") }));
  expect(ed.state.doc.child(3).type.name).toBe("orderedList");
  expect(ed.state.doc.child(3).child(0).textContent).toBe("Task one");
  expect(ed.state.doc.child(4).type.name).toBe("taskList");
  expect(ed.state.doc.child(4).child(0).textContent).toBe("Task two");

  // Top-level block drag still works unchanged: drag Intro paragraph (0) below bullet list (gap 2).
  assignRects();
  fireEvent.mouseMove(wrapper, { clientY: 15 });
  const topHandle = await screen.findByRole("button", { name: t("docBlockHandle") });
  const bulletBottom = el.querySelector("ul:not([data-type='taskList'])")!.getBoundingClientRect().bottom;
  fireEvent.dragStart(topHandle, { dataTransfer: dt });
  dispatchDrag(wrapper, "dragover", bulletBottom - 2, dt);
  dispatchDrag(wrapper, "drop", bulletBottom - 2, dt);
  fireEvent.dragEnd(topHandle);
  expect(ed.state.doc.child(0).type.name).toBe("bulletList");
  expect(ed.state.doc.child(1).textContent).toBe("Intro paragraph");
});

test("selection toolbar uses viewport clearance above a selection at the start of an editor", () => {
  expect(selectionToolbarPlacement(100, 108, 148)).toEqual({ above: true, top: 0 });
  expect(selectionToolbarPlacement(-300, 48, 72)).toEqual({ above: false, top: 380 });
});

test("restoring a retained solo draft updates both editor fields", async () => {
  const id = "doc-retained-solo";
  writeDocDrafts(localStorage, [workspace.id, "alice", id].join("/"), "previous", [
    { title: "Restored title", content: "Restored paragraph", revision: 1 },
  ]);
  mountDoc(id, "Saved paragraph");
  await screen.findByText(t("docLocalDraftRetained"));
  fireEvent.click(screen.getByRole("button", { name: t("restoreLocalDraft") }));
  await screen.findByDisplayValue("Restored title");
  expect(await screen.findByText("Restored paragraph", { selector: ".ProseMirror p" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("docDiscardDraft") })).toBeNull();
});
