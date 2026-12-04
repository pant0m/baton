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
