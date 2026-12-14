import { paths, writeDocDrafts } from "@baton/core";
import { decode, encode, splitBlocks } from "@baton/editor";
import type { Editor } from "@tiptap/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { formatDateTimeShort, t } from "../i18n";
import { issue, mountIssues, project } from "../issues/issue-test-support";
import { AppShell } from "../layout/app-shell";
import { activeAgent, fill, me, workspace } from "../test-support";
import { DocsPage } from "./docs-page";
import { docRevisionSummary } from "./doc-dialogs";
import DocDiscussionPanel from "./doc-discussion-panel";
import { Markdown } from "../shared/markdown";

const timestamp = "2026-12-01T10:00:00Z";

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

function makeDocSummary(
  id: string,
  title: string,
  overrides: Partial<{
    parent_id: string | null;
    project_id: string | null;
    revision: number;
    archived_at: string | null;
    position: number;
  }> = {},
) {
  return {
    id,
    workspace_id: workspace.id,
    project_id: project.id,
    parent_id: null,
    title,
    icon: "",
    position: 0,
    revision: 1,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "member",
    updated_by_id: "alice",
    archived_at: null,
    created_at: timestamp,
    updated_at: timestamp,
    ...overrides,
  };
}

test("a document reply reports an unavailable agent after switching discussion tabs", async () => {
  const root = {
    id: "root-comment", doc_id: "doc-1", workspace_id: workspace.id, body: "Review the draft",
    author_type: "member", author_id: "alice", created_at: timestamp, updated_at: timestamp,
  };
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const { writes } = mountIssues(
    <DocDiscussionPanel docId={root.doc_id} slug={workspace.slug} members={[]} onStartDraft={() => {}} onEndDraft={() => {}} />,
    { respond: (url, method) => {
      if (url.pathname === "/api/docs/doc-1/comments") return method === "POST" ? pending : Response.json({ comments: [root] });
      if (url.pathname === "/api/docs/doc-1/discussion-runs") return Response.json({ runs: [] });
    } },
  );
  fireEvent.click(await screen.findByRole("button", { name: t("docCommentReply") }));
  const editor = screen.getByRole("textbox", { name: t("docCommentBodyLabel") });
  const body = "Please take a look";
  fireEvent.change(editor, { target: { value: body } });
  fireEvent.keyDown(editor, { key: "Enter" });
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/docs/doc-1/comments", method: "POST", body: { body, parent_id: root.id },
  }));
  fireEvent.click(screen.getByRole("tab", { name: new RegExp(t("docCommentResolved"), "u") }));
  expect(screen.queryByRole("textbox", { name: t("docCommentBodyLabel") })).toBeNull();

  finish(Response.json({
    ...root, id: "reply", parent_id: root.id, body, unavailable_agents: [activeAgent.id],
  }, { status: 201 }));
  expect(await screen.findByText(t("docCommentAgentUnavailable"))).toBeTruthy();
});

test("app shell exposes Docs navigation, G then D chord shortcut, keyboard help entry, and command palette page", async () => {
  const { navigation } = mountIssues(<AppShell>content</AppShell>, {
    navigation: { pathname: paths.issues(workspace.slug) },
    respond: (url) => {
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/inbox") return Response.json({ items: [], unread_count: 0 });
      if (url.pathname === "/api/reviews/mine") return Response.json({ reviews: [] });
      if (url.pathname === "/api/skills") return Response.json({ skills: [] });
      return undefined;
    },
  });

  const nav = await screen.findByRole("navigation", { name: t("workspaceNav") });
  const docsLink = within(nav).getByRole("link", { name: t("navDocs") });
  expect(docsLink.getAttribute("href")).toBe(paths.docs(workspace.slug));

  // G then D navigates to Docs
  fireEvent.keyDown(window, { key: "g" });
  fireEvent.keyDown(window, { key: "d" });
  expect(navigation.push).toHaveBeenCalledWith(paths.docs(workspace.slug));

  // ? opens KeyboardShortcutsDialog showing G then D
  fireEvent.keyDown(window, { key: "?" });
  const shortcutsDialog = await screen.findByRole("dialog", { name: t("shortcutsDialogTitle") });
  expect(within(shortcutsDialog).getByText(t("navDocs"))).toBeTruthy();
  fireEvent.click(within(shortcutsDialog).getByRole("button", { name: t("close") }));

  // Command palette matches "docs" and navigates to Docs
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  const palette = await screen.findByRole("dialog", { name: t("commandPaletteLabel") });
  const searchInput = within(palette).getByRole("combobox", { name: t("quickSearch") });
  fireEvent.change(searchInput, { target: { value: "wiki" } });
  const docsOption = within(palette).getByRole("option", { name: t("navDocs") });
  fireEvent.click(docsOption);
  expect(navigation.push).toHaveBeenLastCalledWith(paths.docs(workspace.slug));
});

test("Rich DocsPage supports tree move cycle guard, outline jump, inline @Agent comment receipt, detached quote badge, 409 conflict draft preservation, and rollback", async () => {
  const rootDoc = makeDocSummary("doc-root", "System Architecture", { revision: 2 });
  const childDoc = makeDocSummary("doc-child", "Realtime Protocol", { parent_id: "doc-root", revision: 1 });
  const peerDoc = makeDocSummary("doc-peer", "Release Playbook", { revision: 1 });

  let currentRootDetail = {
    ...rootDoc,
    content: "# Architecture Overview\n\nTyped contracts govern all layers.\n\n## Realtime Sync\n\nEvents invalidate scoped keys.\n\n### Contracts",
  };

  let comments: Array<{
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
  }> = [
    {
      id: "dc-detached",
      workspace_id: workspace.id,
      doc_id: "doc-root",
      parent_id: null,
      anchor_quote: "Legacy sentence removed in v2",
      anchor_prefix: "",
      anchor_suffix: "",
      body: "Outdated note",
      author_type: "member",
      author_id: "alice",
      resolved_at: null,
      resolved_by: null,
      chat_id: null,
      run_id: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];

  const revisions = [
    {
      id: "rev-2",
      workspace_id: workspace.id,
      doc_id: "doc-root",
      revision: 2,
      title: "System Architecture",
      content: currentRootDetail.content,
      summary: "Added Realtime Sync section",
      author_type: "member",
      author_id: "alice",
      created_at: timestamp,
    },
    {
      id: "rev-1",
      workspace_id: workspace.id,
      doc_id: "doc-root",
      revision: 1,
      title: "System Architecture",
      content: "# Architecture Overview\n\nInitial version.",
      summary: "Initial commit",
      author_type: "member",
      author_id: "alice",
      created_at: timestamp,
    },
  ];

  let shouldConflictNextPatch = true;

  const { writes } = mountIssues(<DocsPage selectedDocId="doc-root" />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/agents" && method === "GET") {
        return Response.json({ agents: [activeAgent] });
      }
      if (url.pathname === "/api/docs" && method === "GET") {
        return Response.json({ docs: [rootDoc, childDoc, peerDoc] });
      }
      if (url.pathname === "/api/docs" && method === "POST") {
        const payload = body as { title: string; parent_id?: string | null };
        return Response.json(
          {
            ...makeDocSummary("doc-new", payload.title, { parent_id: payload.parent_id ?? null }),
            content: "",
          },
          { status: 201 },
        );
      }
      if (url.pathname === "/api/docs/doc-root" && method === "GET") {
        return Response.json(currentRootDetail);
      }
      if (url.pathname === "/api/docs/doc-root" && method === "PATCH") {
        if (shouldConflictNextPatch) {
          shouldConflictNextPatch = false;
          currentRootDetail = {
            ...currentRootDetail,
            revision: 3,
            updated_by_type: "agent",
            updated_by_id: activeAgent.id,
            content: "# Architecture Overview\n\nConcurrent server v3 text.",
          };
          return Response.json(
            {
              error: { code: "doc_merge_conflict", message: "Stale revision" },
              current_doc: currentRootDetail,
            },
            { status: 409 },
          );
        }
        const patch = body as { title?: string; content?: string };
        currentRootDetail = {
          ...currentRootDetail,
          revision: currentRootDetail.revision + 1,
          title: patch.title ?? currentRootDetail.title,
          content: patch.content ?? currentRootDetail.content,
        };
        return Response.json(currentRootDetail);
      }
      if (url.pathname === "/api/docs/doc-root/move" && method === "POST") {
        return Response.json({ ...currentRootDetail, parent_id: "doc-peer" });
      }
      if (url.pathname === "/api/docs/doc-root/revisions" && method === "GET") {
        return Response.json({ revisions });
      }
      if (url.pathname === "/api/docs/doc-root/rollback" && method === "POST") {
        currentRootDetail = {
          ...currentRootDetail,
          revision: 5,
          content: revisions[1]!.content,
        };
        return Response.json(currentRootDetail);
      }
      if (url.pathname === "/api/docs/doc-root/comments" && method === "GET") {
        return Response.json({ comments });
      }
      if (url.pathname === "/api/docs/doc-root/discussion-runs") {
        return Response.json({ runs: [] });
      }
      if (url.pathname === "/api/docs/doc-root/comments" && method === "POST") {
        const input = body as { body: string; anchor_quote?: string; mention_agent_id?: string };
        const created = {
          id: "dc-agent",
          workspace_id: workspace.id,
          doc_id: "doc-root",
          parent_id: null,
          anchor_quote: input.anchor_quote ?? "",
          anchor_prefix: "",
          anchor_suffix: "",
          body: input.body,
          author_type: "member",
          author_id: "alice",
          resolved_at: null,
          resolved_by: null,
          chat_id: input.body.includes("mention://agent/") ? "chat-42" : null,
          run_id: input.body.includes("mention://agent/") ? "run-99" : null,
          created_at: timestamp,
          updated_at: timestamp,
        };
        comments = [...comments, created];
        return Response.json(created, { status: 201 });
      }
      if (url.pathname === "/api/docs/doc-root/comments/dc-detached" && method === "PATCH") {
        comments = comments.map((c) =>
          c.id === "dc-detached" ? { ...c, resolved_at: timestamp, resolved_by: "alice" } : c,
        );
        return Response.json(comments[0]);
      }
      return undefined;
    },
  });

  // Tree sidebar renders root, child, and peer
  const sidebar = await screen.findByRole("complementary", { name: t("docsSidebarLabel") });
  expect(await within(sidebar).findByText("System Architecture")).toBeTruthy();
  expect(within(sidebar).getByText("Realtime Protocol")).toBeTruthy();
  expect(within(sidebar).getByText("Release Playbook")).toBeTruthy();

  // Outline tab extracts # and ## headings and jumps on click
  const headingEl = await screen.findByRole("heading", { name: "Realtime Sync" });
  expect(headingEl.id).toBe("doc-heading-realtime-sync");
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  const scrollSpy = vi.fn();
  Object.defineProperty(HTMLElement.prototype, "scrollIntoView", {
    configurable: true,
    value: scrollSpy,
  });
  fireEvent.click(within(inspector).getByRole("button", { name: /Realtime Sync/u }));
  expect(scrollSpy).toHaveBeenCalledTimes(1);

  expect(writes.filter(w => w.method === "PATCH")).toHaveLength(0);
  expect(screen.queryByRole("tablist")).toBeNull();
  expect(screen.getByLabelText(t("docContentLabel")).getAttribute("contenteditable")).toBe("true");
  fireEvent.click(screen.getByRole("button", {name:t("moreActions")}));
  // Move dialog prevents selecting self (doc-root) or descendant (doc-child), allowing peer (doc-peer)
  fireEvent.click(screen.getByRole("button", { name: t("docMoveAction") }));
  const moveDialog = await screen.findByRole("dialog", { name: t("docMoveDialogTitle") });
  const moveList = within(moveDialog).getByRole("listbox", { name: t("docsDocMoveDestinationLabel") });
  expect((within(moveList).getByRole("option", { name: "System Architecture" }) as HTMLButtonElement).disabled).toBe(true);
  expect((within(moveList).getByRole("option", { name: "Realtime Protocol" }) as HTMLButtonElement).disabled).toBe(true);
  expect((within(moveList).getByRole("option", { name: "Release Playbook" }) as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(within(moveDialog).getByRole("button", { name: t("cancel") }));

  const editor = (screen.getByLabelText(t("docContentLabel")) as HTMLElement & { editor: Editor }).editor;
  act(() => {
    editor.view.focus();
    editor.state.doc.descendants((node, pos) => {
      if (node.isText && node.text === "Typed contracts govern all layers.") {
        editor.commands.setTextSelection({ from: pos, to: pos + node.nodeSize });
      }
    });
  });
  fireEvent.click(await screen.findByRole("button", { name: t("docSelectionComment") }));
  const draft = await within(inspector).findByRole("group", { name: t("docCommentPopoverTitle") });
  fireEvent.change(within(draft).getByLabelText(t("docCommentBodyLabel")), {
    target: { value: "Expand examples @Disp" },
  });
  fireEvent.click(await within(draft).findByRole("option", { name: /Dispatch Bot/u }));
  fireEvent.keyDown(within(draft).getByLabelText(t("docCommentBodyLabel")), { key: "Enter", metaKey: true });

  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: "/api/docs/doc-root/comments",
      method: "POST",
      body: {
        body: `Expand examples [@${activeAgent.name}](mention://agent/${activeAgent.id})`,
        anchor_quote: "Typed contracts govern all layers.",
        anchor_prefix: "Architecture Overview\n\n",
        anchor_suffix: "\n\nRealtime Sync\n\nEvents invalidate scope",
      },
    }),
  );

  // Comments tab shows Detached badge on dc-detached AND @Agent run receipt link on dc-agent
  expect(await within(inspector).findByText(t("docCommentDetached"))).toBeTruthy();
  const runReceiptLink = await within(inspector).findByRole("link", { name: t("docCommentRunReceipt") });
  expect(runReceiptLink.getAttribute("href")).toBe(`/${workspace.slug}/chats/chat-42?run=run-99`);

  // Resolve detached comment
  fireEvent.click(within(inspector).getAllByRole("button", { name: t("docCommentResolveAction") })[0]!);
  expect(await within(inspector).findByText(t("docCommentResolved"))).toBeTruthy();

  fill(t("docTitleLabel"), "My unsaved title");
  expect(await screen.findByText(t("docConflictBody"), {}, {timeout:3500})).toBeTruthy();
  expect(screen.getByText(t("docConflictAuthor", { actor: activeAgent.name }))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", {name:t("docConflictReloadLatest")}));
  expect(await screen.findByText("My unsaved title")).toBeTruthy();
  fill(t("docTitleLabel"), "Recovered title");
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({expected_revision:3,title:"Recovered title"}), {timeout:3500});
  fireEvent.click(screen.getByRole("button", { name: /编辑$/u }));
  expect(await within(inspector).findByText("Initial commit")).toBeTruthy();
  fireEvent.click(within(inspector).getAllByRole("button", { name: t("docHistoryPreviewAction") })[1]!);
  const previewDialog = await screen.findByRole("dialog", {
    name: t("docHistoryPreviewDialogTitle", { revision: 1 }),
  });
  expect(within(previewDialog).getByText("- Initial version.")).toBeTruthy();
  expect(within(previewDialog).getByText("+ Concurrent server v3 text.")).toBeTruthy();
  fireEvent.click(
    within(previewDialog).getByRole("button", { name: t("docHistoryRollbackAction", { revision: 1 }) }),
  );
  const confirmPreviewRollback = await screen.findByRole("dialog", {
    name: t("docRollbackConfirmTitle", { revision: 1 }),
  });
  fireEvent.click(
    within(confirmPreviewRollback).getByRole("button", { name: t("docRollbackConfirmTitle", { revision: 1 }) }),
  );

  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: "/api/docs/doc-root/rollback",
      method: "POST",
      body: { target_revision: 1, expected_revision: 4 },
    }),
  );
});

test("document chips resolve pasted workspace links and hide inaccessible titles", async () => {
  const visible = "12345678-aaaa-4aaa-aaaa-123456789abc";
  const hidden = "22345678-aaaa-4aaa-aaaa-123456789abc";
  const deleted = "32345678-aaaa-4aaa-aaaa-123456789abc";
  mountIssues(<Markdown slug={workspace.slug} members={[]} apiBase="https://baton.test" source={[
    "https://baton.test/" + workspace.slug + "/docs/" + visible,
    "[Hidden title](mention://doc/" + hidden + ")",
    "[Old title](mention://doc/" + deleted + ")",
  ].join("\n\n")} />, {respond: url => {
    if (!url.pathname.endsWith("/reference")) return;
    return Response.json(url.pathname.includes(visible) ? {status: "visible", title: "Current title"}
      : {status: url.pathname.includes(hidden) ? "forbidden" : "deleted"});
  }});
  expect((await screen.findByRole("link", {name: "Current title"})).getAttribute("href")).toBe(paths.doc(workspace.slug, visible));
  expect(await screen.findByText(t("docRefHidden"))).toBeTruthy();
  expect(await screen.findByText(t("docRefDeleted"))).toBeTruthy();
  expect(screen.queryByText("Hidden title")).toBeNull();
});

function mountRich(id:string, content:string, authorIds:string[] = [], updatedAt = timestamp) {
  const summary=makeDocSummary(id,"Rich document");
  const encoder=new TextEncoder();
  const blocks=splitBlocks(content);
  let byteOffset=0;
  const block_authors=authorIds.reduce<{id:string;type:"member"|"agent";updated_at:string;start:number;end:number}[]>((acc,authorId,i) => {
    const len=encoder.encode(blocks[i] ?? "").length;
    const start=byteOffset;
    byteOffset+=len;
    const prev=acc.at(-1);
    if(prev && prev.id===authorId && prev.end===start) prev.end=byteOffset;
    else acc.push({id:authorId,type:authorId === "alice" ? "member":"agent",updated_at:timestamp,start,end:byteOffset});
    return acc;
  },[]);
  let current={...summary,content,updated_at:updatedAt,block_authors};
  return mountIssues(<DocsPage selectedDocId={id}/>,{
    issues:[issue(1)],
    respond:(url,method,body) => {
      if(url.pathname==="/api/docs") return Response.json({docs:[current]});
      if(url.pathname==="/api/agents") return Response.json({agents:[activeAgent]});
      if(url.pathname==="/api/squads") return Response.json({squads:[{id:"squad",name:"Crew",mode:"leader_dispatch",created_by:"alice",workspace_id:workspace.id,leader_agent_id:activeAgent.id,created_at:timestamp,updated_at:timestamp}]});
      if(url.pathname.endsWith("/comments")) return Response.json({comments:[]});
      if(url.pathname.endsWith("/revisions")) return Response.json({revisions:[]});
      if(url.pathname === "/api/docs/"+id) {
        if(method==="PATCH") current={...current,...body as {content?:string},revision:current.revision+1};
        if(method==="DELETE") return Response.json({deleted:true});
        return Response.json(current);
      }
      return undefined;
    }
  });
}

test("author avatars follow block runs and preserve the member preference",async () => {
  const source="first\n\nsecond\n\nagent\n\nlast";
  const mount=mountRich("margin",source,["alice","alice",activeAgent.id,"alice"]);
  const el=await screen.findByLabelText(t("docContentLabel"));
  await waitFor(() => expect(el.querySelectorAll("[data-author-avatar]")).toHaveLength(3));
  expect(el.querySelector("[data-author-id=alice]")?.getAttribute("title")).toContain("Alice");
  expect(el.querySelector("[data-author-avatar=active-agent]")?.getAttribute("title")).toContain("Dispatch Bot");
  expect(el.querySelector("[data-author-avatar=active-agent]")?.getAttribute("title")).toContain(formatDateTimeShort(timestamp));
  const ed=(el as HTMLElement & {editor:Editor}).editor;
  act(() => {ed.commands.setContent(decode("agent\n\nnew\n\nfirst",ed.schema));});
  expect(Array.from(el.querySelectorAll("[data-author-id]"),n=>n.getAttribute("data-author-id"))).toEqual([activeAgent.id,"alice","alice"]);
  fireEvent.click(screen.getByRole("button",{name:t("moreActions")}));
  fireEvent.click(screen.getByLabelText(t("docShowAuthors")));
  expect(el.querySelector("[data-author-avatar]")).toBeNull();
  mount.unmount();
  mountRich("margin-2",source,["alice","alice",activeAgent.id,"alice"]);
  const next=await screen.findByLabelText(t("docContentLabel"));
  expect(next.querySelector("[data-author-avatar]")).toBeNull();
  fireEvent.click(screen.getByRole("button",{name:t("moreActions")}));
  fireEvent.click(screen.getByLabelText(t("docShowAuthors")));
  await waitFor(() => expect(next.querySelectorAll("[data-author-avatar]")).toHaveLength(3));
});

test("slash commands insert rich blocks and the body menu inserts seven kinds of mention",async () => {
  mountRich("commands","start");
  const el=await screen.findByLabelText(t("docContentLabel"));
  const ed=(el as HTMLElement & {editor:Editor}).editor;
  function typeTrigger(value:string) {
    act(() => {ed.commands.setContent(decode("",ed.schema));ed.view.focus();ed.commands.insertContent(value);});
  }
  const blocks=[["docBlockHeading","heading"],["docBlockBullet","bulletList"],["docBlockOrdered","orderedList"],["docBlockTasks","taskList"],["docBlockQuote","blockquote"],["docBlockCode","codeBlock"],["docBlockTable","table"],["docBlockRule","horizontalRule"],["docBlockParagraph","paragraph"]] as const;
  for(const [label,type] of blocks) {
    typeTrigger("/");
    fireEvent.click(await screen.findByRole("option",{name:t(label)}));
    expect(ed.state.doc.firstChild?.type.name).toBe(type);
  }
  for(const [label,kind] of [["doc","doc"],["Alice","member"],["Dispatch Bot","agent"],["Crew","squad"],["Task 1","issue"],["Atlas","project"],["custom","workflow"]]) {
    typeTrigger("@");
    const option=await within(await screen.findByRole("listbox",{name:t("mentionActors")})).findByRole("option",{name:new RegExp(label==="doc" ? "Rich document" : label!)});
    fireEvent.click(option);
    expect(encode(ed.state.doc)).toContain("mention://"+kind+"/");
    if (kind === "doc") expect(encode(ed.state.doc)).toContain("[doc](mention://doc/");
    if (kind === "member" || kind === "agent") expect(encode(ed.state.doc)).toContain("[@" + label + "](mention://");

  }
});

test("the document menu copies its canonical link, archives and confirms deletion",async () => {
  const copy=vi.fn(async () => {});
  Object.defineProperty(navigator,"clipboard",{configurable:true,value:{writeText:copy}});
  const {writes}=mountRich("actions","# One\n\n## Two");
  await screen.findByLabelText(t("docContentLabel"));
  expect(screen.queryByRole("complementary",{name:t("docInspectorLabel")})).toBeNull();
  expect(screen.queryByText(t("docRevisionBadge",{revision:1}))).toBeNull();
  const more=screen.getByRole("button",{name:t("moreActions")});
  const controls = within(more.parentElement!);
  expect(controls.getByRole("status").textContent).toBe(t("docSaved"));
  expect(controls.getAllByRole("button")).toEqual([
    controls.getByRole("button", { name: t("docsOutlineToggle") }),
    controls.getByRole("button", { name: t("docTabComments") + " 0" }),
    more,
  ]);
  expect(more.parentElement!.children).toHaveLength(4);
  const tree = screen.getByRole("complementary", { name: t("docsSidebarLabel") });
  expect(screen.getAllByRole("button", { name: t("docsCreateMenu") })).toEqual([
    within(tree).getByRole("button", { name: t("docsCreateMenu") }),
  ]);
  fireEvent.click(more);
  for (const key of ["docCopyLink", "docTabHistory", "docMoveAction", "docArchiveAction", "delete"] as const) {
    expect(controls.getByRole("button", { name: t(key) })).toBeTruthy();
  }
  fireEvent.click(screen.getByRole("button",{name:t("docCopyLink")}));
  expect(copy).toHaveBeenCalledWith(expect.stringMatching(/\/acme-inc\/docs\/actions$/));
  fireEvent.click(screen.getByRole("button",{name:t("docArchiveAction")}));
  await waitFor(()=>expect(writes.at(-1)?.body).toEqual({expected_revision:1,archived:true}));
  fireEvent.click(more);
  fireEvent.click(screen.getByRole("button",{name:t("delete")}));
  const dialog=await screen.findByRole("dialog",{name:t("docDeleteConfirmTitle")});
  fireEvent.click(within(dialog).getByRole("button",{name:t("docDeleteConfirmTitle")}));
  await waitFor(()=>expect(writes.at(-1)?.method).toBe("DELETE"));
});

test("the last editor and relative time open document history", async () => {
  mountRich("metadata", "paragraph", [], new Date(Date.now() - 6 * 60_000).toISOString());
  const name = t("docUpdatedMeta", {actor: "Alice", time: t("inboxRelativeMinutes", {count: 6})});
  fireEvent.click(await screen.findByRole("button", {name}));
  expect(await screen.findByRole("complementary", {name: t("docInspectorLabel")})).toBeTruthy();
});

test("document history localizes the initial revision summary without rewriting later user summaries", async () => {
  const doc = { ...makeDocSummary("doc-init", "Spec", { revision: 3 }), content: "v3", block_authors: [] };
  const revisions = [
    {
      id: "rev-3", workspace_id: workspace.id, doc_id: doc.id, revision: 3, title: "Spec", content: "v3",
      summary: "", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-2", workspace_id: workspace.id, doc_id: doc.id, revision: 2, title: "Spec", content: "v2",
      summary: "Initial version", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-1", workspace_id: workspace.id, doc_id: doc.id, revision: 1, title: "Spec", content: "v1",
      summary: "Initial version", author_type: "member", author_id: "alice", created_at: timestamp,
    },
  ];
  mountIssues(<DocsPage selectedDocId={doc.id} />, {
    respond: url => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === `/api/docs/${doc.id}`) return Response.json(doc);
      if (url.pathname === `/api/docs/${doc.id}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${doc.id}/revisions`) return Response.json({ revisions });
    },
  });

  await screen.findByLabelText(t("docContentLabel"));
  fireEvent.click(screen.getByRole("button", { name: /编辑$/u }));

  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  const items = await within(inspector).findAllByRole("listitem");
  expect(within(items[0]!).getByText(t("docHistoryNoSummary"))).toBeTruthy();
  expect(within(items[1]!).getByText("Initial version")).toBeTruthy();
  expect(within(items[2]!).getByText(t("docHistoryInitialSummary"))).toBeTruthy();
  expect(within(items[2]!).queryByText("Initial version")).toBeNull();

  fireEvent.click(within(items[2]!).getByRole("button", { name: t("docHistoryPreviewAction") }));
  const previewDialog = await screen.findByRole("dialog", { name: t("docHistoryPreviewDialogTitle", { revision: 1 }) });
  expect(within(previewDialog).getByText(t("docHistoryInitialSummary"))).toBeTruthy();
  expect(within(previewDialog).queryByText("Initial version")).toBeNull();
});

test("docRevisionSummary localizes server rollback summaries without rewriting user-authored text", () => {
  const history = [
    { revision: 5, title: "Spec", content: "hand-edited", summary: "Rollback to v2" },
    { revision: 4, title: "Spec", content: "v2 text", summary: "Rollback to v2" },
    { revision: 2, title: "Spec", content: "v2 text", summary: "" },
    { revision: 1, title: "Spec", content: "v1 text", summary: "Initial version" },
  ];

  expect(docRevisionSummary(history[1]!, history)).toBe(t("docHistoryRollbackSummary", { revision: 2 }));
  // Target revision pruned from grouped history still localizes when revision > target.
  expect(docRevisionSummary({ revision: 6, title: "Spec", content: "v3 text", summary: "Rollback to v3" }, history))
    .toBe(t("docHistoryRollbackSummary", { revision: 3 }));

  // User-authored summaries that happen to mention rollback stay untouched.
  expect(docRevisionSummary(history[0]!, history)).toBe("Rollback to v2");
  expect(docRevisionSummary({ revision: 2, title: "Spec", content: "v2 text", summary: "Rollback to v2" }, history))
    .toBe("Rollback to v2");
  expect(docRevisionSummary({ revision: 2, title: "Spec", content: "v2 text", summary: "Rollback to v5" }, history))
    .toBe("Rollback to v5");
  expect(docRevisionSummary({ revision: 4, title: "Spec", content: "v2 text", summary: "Rollback to v02" }, history))
    .toBe("Rollback to v02");
  expect(docRevisionSummary({ revision: 4, title: "Spec", content: "v2 text", summary: "Rollback to v2 with notes" }, history))
    .toBe("Rollback to v2 with notes");
  expect(docRevisionSummary({ revision: 4, title: "Spec", content: "v2 text", summary: "rollback to v2" }, history))
    .toBe("rollback to v2");
});

test("document history localizes stored and newly created rollback summaries while keeping manual summaries", async () => {
  let doc = { ...makeDocSummary("doc-rb", "Spec", { revision: 4 }), content: "manual v4", block_authors: [] };
  let revisions = [
    {
      id: "rev-4", workspace_id: workspace.id, doc_id: doc.id, revision: 4, title: "Spec", content: "manual v4",
      summary: "Rollback to v2", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-3", workspace_id: workspace.id, doc_id: doc.id, revision: 3, title: "Spec", content: "v1",
      summary: "Rollback to v1", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-2", workspace_id: workspace.id, doc_id: doc.id, revision: 2, title: "Spec", content: "v2",
      summary: "", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-1", workspace_id: workspace.id, doc_id: doc.id, revision: 1, title: "Spec", content: "v1",
      summary: "Initial version", author_type: "member", author_id: "alice", created_at: timestamp,
    },
  ];
  mountIssues(<DocsPage selectedDocId={doc.id} />, {
    respond: (url, method) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === `/api/docs/${doc.id}` && method === "GET") return Response.json(doc);
      if (url.pathname === `/api/docs/${doc.id}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${doc.id}/revisions`) return Response.json({ revisions });
      if (url.pathname === `/api/docs/${doc.id}/rollback` && method === "POST") {
        doc = { ...doc, revision: 5, content: "v2" };
        revisions = [
          {
            id: "rev-5", workspace_id: workspace.id, doc_id: doc.id, revision: 5, title: "Spec", content: "v2",
            summary: "Rollback to v2", author_type: "member", author_id: "alice", created_at: timestamp,
          },
          ...revisions,
        ];
        return Response.json(doc);
      }
    },
  });

  await screen.findByLabelText(t("docContentLabel"));
  fireEvent.click(screen.getByRole("button", { name: /编辑$/u }));

  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  const initialItems = await within(inspector).findAllByRole("listitem");
  // v4 is a manual edit whose author typed "Rollback to v2": keep verbatim.
  expect(within(initialItems[0]!).getByText("Rollback to v2")).toBeTruthy();
  // v3 is a stored rollback to v1: localize in both list and preview dialog.
  expect(within(initialItems[1]!).getByText(t("docHistoryRollbackSummary", { revision: 1 }))).toBeTruthy();
  expect(within(initialItems[1]!).queryByText("Rollback to v1")).toBeNull();

  fireEvent.click(within(initialItems[1]!).getByRole("button", { name: t("docHistoryPreviewAction") }));
  const previewDialog = await screen.findByRole("dialog", { name: t("docHistoryPreviewDialogTitle", { revision: 3 }) });
  expect(within(previewDialog).getByText(t("docHistoryRollbackSummary", { revision: 1 }))).toBeTruthy();
  expect(within(previewDialog).queryByText("Rollback to v1")).toBeNull();
  fireEvent.click(within(previewDialog).getByRole("button", { name: t("close") }));

  // Rolling back to v2 creates v5 ("Rollback to v2") and renders localized summary.
  fireEvent.click(within(initialItems[2]!).getByRole("button", { name: t("docHistoryRollbackAction", { revision: 2 }) }));
  const confirmRollback = await screen.findByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: 2 }) });
  fireEvent.click(within(confirmRollback).getByRole("button", { name: t("docRollbackConfirmTitle", { revision: 2 }) }));
  await waitFor(async () => {
    const updatedItems = await within(inspector).findAllByRole("listitem");
    expect(updatedItems).toHaveLength(5);
    expect(within(updatedItems[0]!).getByText(t("docHistoryRollbackSummary", { revision: 2 }))).toBeTruthy();
    expect(within(updatedItems[0]!).queryByText("Rollback to v2")).toBeNull();
    expect(within(updatedItems[1]!).getByText("Rollback to v2")).toBeTruthy();
  });
});

test("document rollback asks for confirmation naming the version and cancels cleanly", async () => {
  let doc = { ...makeDocSummary("doc-confirm-rb", "Release Notes", { revision: 3 }), content: "Current v3 body", block_authors: [] };
  const revisions = [
    {
      id: "rev-3", workspace_id: workspace.id, doc_id: doc.id, revision: 3, title: "Release Notes", content: "Current v3 body",
      summary: "Updated v3", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-2", workspace_id: workspace.id, doc_id: doc.id, revision: 2, title: "Release Notes", content: "Previous v2 body",
      summary: "Draft v2", author_type: "member", author_id: "alice", created_at: timestamp,
    },
  ];
  const { writes } = mountIssues(<DocsPage selectedDocId={doc.id} />, {
    respond: (url, method) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === `/api/docs/${doc.id}` && method === "GET") return Response.json(doc);
      if (url.pathname === `/api/docs/${doc.id}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${doc.id}/revisions`) return Response.json({ revisions });
      if (url.pathname === `/api/docs/${doc.id}/rollback` && method === "POST") {
        doc = { ...doc, revision: 4, content: "Previous v2 body" };
        return Response.json(doc);
      }
      return undefined;
    },
  });

  const contentEl = await screen.findByLabelText(t("docContentLabel"));
  expect(contentEl.textContent).toContain("Current v3 body");
  fireEvent.click(screen.getByRole("button", { name: /编辑$/u }));

  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  const items = await within(inspector).findAllByRole("listitem");

  // Single click in history list opens confirmation dialog naming v2 instead of rolling back immediately.
  fireEvent.click(within(items[1]!).getByRole("button", { name: t("docHistoryRollbackAction", { revision: 2 }) }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: 2 }) });
  expect(within(confirmDialog).getByText(t("docRollbackConfirmBody", { revision: 2 }))).toBeTruthy();
  expect(writes.filter((w) => w.path.endsWith("/rollback"))).toHaveLength(0);

  // Cancel leaves document untouched.
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("cancel") }));
  expect(screen.queryByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: 2 }) })).toBeNull();
  expect(writes.filter((w) => w.path.endsWith("/rollback"))).toHaveLength(0);
  expect(contentEl.textContent).toContain("Current v3 body");

  // Confirming executes the rollback.
  fireEvent.click(within(items[1]!).getByRole("button", { name: t("docHistoryRollbackAction", { revision: 2 }) }));
  const confirmAgain = await screen.findByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: 2 }) });
  fireEvent.click(within(confirmAgain).getByRole("button", { name: t("docRollbackConfirmTitle", { revision: 2 }) }));
  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/docs/${doc.id}/rollback`,
      method: "POST",
      body: { target_revision: 2, expected_revision: 3 },
    }),
  );
});

test("archived document page is read-only, shows archived badge and restore action, and becomes editable again after restore", async () => {
  let doc = {
    ...makeDocSummary("doc-archive-state", "Runbook", { revision: 2 }),
    content: "# Runbook\n\nActive steps.",
    block_authors: [],
  };
  const revisions = [
    {
      id: "rev-2", workspace_id: workspace.id, doc_id: doc.id, revision: 2, title: "Runbook", content: doc.content,
      summary: "Second version", author_type: "member", author_id: "alice", created_at: timestamp,
    },
    {
      id: "rev-1", workspace_id: workspace.id, doc_id: doc.id, revision: 1, title: "Runbook", content: "# Runbook\n\nInitial.",
      summary: "Initial version", author_type: "member", author_id: "alice", created_at: timestamp,
    },
  ];

  const { writes } = mountIssues(<DocsPage selectedDocId={doc.id} />, {
    respond: (url, method, body) => {
      if (url.pathname === "/api/docs" && method === "GET") {
        const includeArchived = url.searchParams.get("include_archived") === "true";
        return Response.json({ docs: includeArchived || !doc.archived_at ? [doc] : [] });
      }
      if (url.pathname === `/api/docs/${doc.id}` && method === "GET") return Response.json(doc);
      if (url.pathname === `/api/docs/${doc.id}` && method === "PATCH") {
        const patch = body as { title?: string; content?: string; archived?: boolean };
        doc = {
          ...doc,
          revision: doc.revision + 1,
          title: patch.title ?? doc.title,
          content: patch.content ?? doc.content,
          archived_at: patch.archived === undefined ? doc.archived_at : patch.archived ? timestamp : null,
        };
        return Response.json(doc);
      }
      if (url.pathname === `/api/docs/${doc.id}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${doc.id}/revisions`) return Response.json({ revisions });
      return undefined;
    },
  });

  const contentEl = await screen.findByLabelText(t("docContentLabel"));
  const titleInput = screen.getByLabelText(t("docTitleLabel")) as HTMLInputElement;
  expect(contentEl.getAttribute("contenteditable")).toBe("true");
  expect(titleInput.readOnly).toBe(false);
  expect(screen.queryByText(t("archived"))).toBeNull();

  // Archive from the document menu.
  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  fireEvent.click(screen.getByRole("button", { name: t("docArchiveAction") }));
  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/docs/${doc.id}`,
      method: "PATCH",
      body: { expected_revision: 2, archived: true },
    }),
  );

  // Page becomes read-only, shows archived badge next to title, and offers Restore.
  const article = contentEl.closest("article")!;
  expect(await within(article).findByText(t("archived"))).toBeTruthy();
  const restoreButton = within(article).getByRole("button", { name: t("docRestoreAction") });
  expect(titleInput.readOnly).toBe(true);
  expect(contentEl.getAttribute("contenteditable")).toBe("false");

  // History preview remains available while rollback action is hidden when archived.
  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  expect(screen.queryByRole("button", { name: t("docMoveAction") })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /编辑$/u }));
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  await within(inspector).findByText("Second version");
  expect(within(inspector).queryByRole("button", { name: t("docHistoryRollbackAction", { revision: 1 }) })).toBeNull();

  // Restore makes the document editable again without reload.
  fireEvent.click(restoreButton);
  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/docs/${doc.id}`,
      method: "PATCH",
      body: { expected_revision: 3, archived: false },
    }),
  );
  await waitFor(() => expect(within(article).queryByText(t("archived"))).toBeNull());
  expect(within(article).queryByRole("button", { name: t("docRestoreAction") })).toBeNull();
  expect(titleInput.readOnly).toBe(false);
  expect(contentEl.getAttribute("contenteditable")).toBe("true");

  fill(t("docTitleLabel"), "Runbook Restored");
  await waitFor(
    () =>
      expect(writes.at(-1)).toEqual({
        path: `/api/docs/${doc.id}`,
        method: "PATCH",
        body: { expected_revision: 4, title: "Runbook Restored" },
      }),
    { timeout: 3500 },
  );
});

test("a workspace without documents introduces docs and creates the first one", async () => {
  const { writes } = mountIssues(<DocsPage />, {
    respond: (url, method) => {
      if (url.pathname === "/api/docs" && method === "GET") return Response.json({ docs: [] });
      if (url.pathname === "/api/docs" && method === "POST") {
        return Response.json({ ...makeDocSummary("doc-first", "Untitled"), content: "" }, { status: 201 });
      }
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      return undefined;
    },
  });
  const intro = await screen.findByRole("region", { name: t("docsIntroTitle") });
  for (const key of ["docsIntroAgents", "docsIntroDiscussions", "docsIntroHistory"] as const) {
    expect(within(intro).getByText(t(key))).toBeTruthy();
  }
  fireEvent.click(within(intro).getByRole("button", { name: t("docsNewDoc") }));
  await waitFor(() => expect(writes.some(write => write.path === "/api/docs" && write.method === "POST")).toBe(true));
});

test("an empty docs view keeps the short empty state once the workspace has folders", async () => {
  mountIssues(<DocsPage />, {
    respond: (url) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [] });
      if (url.pathname === "/api/doc-folders") {
        return Response.json({ folders: [{
          id: "folder-1", workspace_id: workspace.id, parent_id: null, name: "Specs", position: 0,
          created_by_type: "member", created_by_id: "alice", created_at: timestamp, updated_at: timestamp,
        }] });
      }
      return undefined;
    },
  });
  expect(await screen.findByText(t("docsEmptyTitle"))).toBeTruthy();
  expect(screen.queryByRole("region", { name: t("docsIntroTitle") })).toBeNull();
});

test("a missing document exposes the local draft kept for this reader", async () => {
  localStorage.clear();
  const copy = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: copy } });
  const docId = "doc-missing-draft";
  writeDocDrafts(localStorage, [workspace.id, me.user.id, docId].join("/"), "tab-1", [
    { revision: 3, title: "Recovered title", content: "Local body" },
  ]);

  mountIssues(<DocsPage selectedDocId={docId} />, {
    respond: (url) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [] });
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === `/api/docs/${docId}`) {
        return Response.json({ error: { code: "not_found", message: "missing" } }, { status: 404 });
      }
      return undefined;
    },
  });

  expect(await screen.findByRole("heading", { name: t("docsNotFound") })).toBeTruthy();
  expect(screen.getByText(t("docNotFoundDraftHeading"))).toBeTruthy();
  const draftField = screen.getByLabelText(t("docNotFoundDraftHeading")) as HTMLTextAreaElement;
  expect(draftField.readOnly).toBe(true);
  expect(draftField.value).toBe("Recovered title\n\nLocal body");

  fireEvent.click(screen.getByRole("button", { name: t("docCopyLocalDraft") }));
  await waitFor(() => expect(copy).toHaveBeenCalledWith("Recovered title\n\nLocal body"));
  localStorage.clear();
});

test("an autosave 404 transitions an open document to missing while preserving its local draft", async () => {
  localStorage.clear();
  const docId = "doc-vanished";
  let deleted = false;
  const doc = { ...makeDocSummary(docId, "Living Spec"), content: "Original body", block_authors: [] };

  mountIssues(<DocsPage selectedDocId={docId} />, {
    respond: (url, method) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: deleted ? [] : [doc] });
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === `/api/docs/${docId}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${docId}/discussion-runs`) return Response.json({ runs: [] });
      if (url.pathname === `/api/docs/${docId}/revisions`) return Response.json({ revisions: [] });
      if (url.pathname === `/api/docs/${docId}`) {
        if (method === "PATCH") {
          deleted = true;
          return Response.json({ error: { code: "not_found", message: "deleted" } }, { status: 404 });
        }
        if (deleted) {
          return Response.json({ error: { code: "not_found", message: "deleted" } }, { status: 404 });
        }
        return Response.json(doc);
      }
      return undefined;
    },
  });

  await screen.findByDisplayValue("Living Spec");
  fill(t("docTitleLabel"), "Edited Right Before Delete");

  expect(await screen.findByRole("heading", { name: t("docsNotFound") }, { timeout: 4000 })).toBeTruthy();
  const draftField = (await screen.findByLabelText(t("docNotFoundDraftHeading"))) as HTMLTextAreaElement;
  expect(draftField.value).toContain("Edited Right Before Delete");
  expect(draftField.value).toContain("Original body");
  localStorage.clear();
});

test("deleting a root discussion comment with 0 replies and an active run warns about the active run without saying 0 replies will be deleted", async () => {
  const docId = "doc-delete-zero-replies";
  const doc = { ...makeDocSummary(docId, "Review Spec"), content: "Important architecture statement.", block_authors: [] };
  const rootComment = {
    id: "comment-root-1",
    doc_id: docId,
    workspace_id: workspace.id,
    parent_id: null,
    author_type: "member",
    author_id: me.user.id,
    body: "Please verify this claim",
    anchor_quote: "Important architecture statement.",
    anchor_prefix: "",
    anchor_suffix: "",
    resolved_at: null,
    resolved_by: null,
    chat_id: "chat-carrier-1",
    run_id: "run-doc-1",
    created_at: timestamp,
    updated_at: timestamp,
  };
  mountIssues(<DocsPage selectedDocId={docId} />, {
    respond: (url) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === `/api/docs/${docId}`) return Response.json(doc);
      if (url.pathname === `/api/docs/${docId}/revisions`) return Response.json({ revisions: [] });
      if (url.pathname === `/api/docs/${docId}/comments`) return Response.json({ comments: [rootComment] });
      if (url.pathname === `/api/docs/${docId}/discussion-runs`) {
        return Response.json({
          runs: [{
            thread_id: rootComment.id,
            run: {
              id: "run-doc-1",
              workspace_id: workspace.id,
              agent_id: activeAgent.id,
              runtime_id: null,
              chat_id: "chat-carrier-1",
              trigger_kind: "chat",
              triggered_by_type: "member",
              triggered_by_id: me.user.id,
              status: "running",
              attempt: 1,
              retry_of_run_id: null,
              failure_kind: "",
              failure_message: "",
              claimed_at: timestamp,
              started_at: timestamp,
              finished_at: null,
              last_heartbeat_at: timestamp,
              created_at: timestamp,
              updated_at: timestamp,
            },
          }],
        });
      }
      return undefined;
    },
  });

  fireEvent.click(await screen.findByRole("button", { name: new RegExp(`^${t("docTabComments")}`) }));
  const inspector = await screen.findByRole("complementary", { name: t("docInspectorLabel") });
  fireEvent.click(await within(inspector).findByText("Please verify this claim"));
  fireEvent.click(await within(inspector).findByRole("button", { name: t("docCommentDeleteAction") }));
  const confirm = await screen.findByRole("dialog", { name: t("docCommentDeleteAction") });
  expect(await within(confirm).findByText(t("docDeleteThreadRuns", { count: 1 }))).toBeTruthy();
  expect(within(confirm).queryByText(t("docDeleteThreadReplies", { count: 0 }))).toBeNull();
});
