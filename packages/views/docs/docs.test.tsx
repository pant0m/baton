import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { mountIssues, project } from "../issues/issue-test-support";
import { AppShell } from "../layout/app-shell";
import { activeAgent, fill, workspace } from "../test-support";
import { DocsPage } from "./docs-page";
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

test("3-pane DocsPage supports tree move cycle guard, outline jump, inline @Agent comment receipt, detached quote badge, 409 conflict draft preservation, and rollback", async () => {
  const rootDoc = makeDocSummary("doc-root", "System Architecture", { revision: 2 });
  const childDoc = makeDocSummary("doc-child", "Realtime Protocol", { parent_id: "doc-root", revision: 1 });
  const peerDoc = makeDocSummary("doc-peer", "Release Playbook", { revision: 1 });

  let currentRootDetail = {
    ...rootDoc,
    content: "# Architecture Overview\n\nTyped contracts govern all layers.\n\n## Realtime Sync\n\nEvents invalidate scoped keys.",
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

  // Move dialog prevents selecting self (doc-root) or descendant (doc-child), allowing peer (doc-peer)
  fireEvent.click(screen.getByRole("button", { name: t("docMoveAction") }));
  const moveDialog = await screen.findByRole("dialog", { name: t("docMoveDialogTitle") });
  const parentSelect = within(moveDialog).getByLabelText(t("docMoveParentLabel")) as HTMLSelectElement;
  const optionValues = Array.from(parentSelect.options).map((opt) => opt.value);
  expect(optionValues).toEqual(["", "doc-peer"]);
  fireEvent.click(within(moveDialog).getByRole("button", { name: t("cancel") }));

  // Inline comment popover with anchor quote + @Agent wake -> creates comment and switches to Comments tab
  fireEvent.click(screen.getByRole("button", { name: t("docAddCommentAction") }));
  const popover = await screen.findByRole("dialog", { name: t("docCommentPopoverTitle") });
  fireEvent.change(within(popover).getByLabelText(t("docCommentQuoteLabel")), {
    target: { value: "Typed contracts govern all layers." },
  });
  fireEvent.change(within(popover).getByLabelText(t("docCommentBodyLabel")), {
    target: { value: "Expand examples @Disp" },
  });
  fireEvent.click(await within(popover).findByRole("option", { name: /Dispatch Bot/u }));
  fireEvent.click(within(popover).getByRole("button", { name: t("docCommentSubmit") }));

  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: "/api/docs/doc-root/comments",
      method: "POST",
      body: {
        body: `Expand examples [@${activeAgent.name}](mention://agent/${activeAgent.id})`,
        anchor_quote: "Typed contracts govern all layers.",
        anchor_prefix: "# Architecture Overview\n\n",
        anchor_suffix: "\n\n## Realtime Sync\n\nEvents invalidate sc",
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

  // Edit mode + 409 revision_conflict preserves unsaved user draft and allows reconciliation with the latest version
  fireEvent.click(screen.getByRole("button", { name: t("docEditAction") }));
  fill(t("docContentLabel"), "# Architecture Overview\n\nMy unsaved user draft text.");
  fill(t("docSummaryLabel"), "Draft update");
  fireEvent.click(screen.getByRole("button", { name: t("docSaveRevision", { from: 2, to: 3 }) }));

  expect(await screen.findByText(t("docConflictTitle", { revision: 3 }))).toBeTruthy();
  // User's unsaved draft is preserved in the textarea!
  expect((screen.getByLabelText(t("docContentLabel")) as HTMLTextAreaElement).value).toBe(
    "# Architecture Overview\n\nMy unsaved user draft text.",
  );

  // Inspect latest server version without losing draft
  fireEvent.click(screen.getByRole("button", { name: t("docConflictInspectLatest") }));
  expect(await screen.findByText(/Concurrent server v3 text/u)).toBeTruthy();
  expect((screen.getByLabelText(t("docContentLabel")) as HTMLTextAreaElement).value).toBe(
    "# Architecture Overview\n\nMy unsaved user draft text.",
  );

  // Reconcile against v3. Loading it preserves the local text for copying.
  fireEvent.click(screen.getByRole("button", { name: t("docConflictReloadLatest") }));
  await waitFor(() => expect((screen.getByLabelText(t("docContentLabel")) as HTMLTextAreaElement).value).toContain("Concurrent server v3 text."));
  expect(screen.getByText(/My unsaved user draft text\./u, { selector: "pre" })).toBeTruthy();
  const reconciled = "# Architecture Overview\n\nConcurrent server v3 text. My unsaved user draft text.";
  fill(t("docContentLabel"), reconciled);
  fireEvent.click(screen.getByRole("button", { name: t("docSaveRevision", { from: 3, to: 4 }) }));
  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: "/api/docs/doc-root",
      method: "PATCH",
      body: {
        expected_revision: 3,
        title: "System Architecture",
        project_id: project.id,
        content: reconciled,
        summary: "Draft update",
      },
    }),
  );

  // History tab preview diff modal + 1-click rollback to v1
  fireEvent.click(within(inspector).getByRole("tab", { name: new RegExp(t("docTabHistory"), "u") }));
  expect(await within(inspector).findByText("Initial commit")).toBeTruthy();
  fireEvent.click(within(inspector).getAllByRole("button", { name: t("docHistoryPreviewAction") })[1]!);
  const previewDialog = await screen.findByRole("dialog", {
    name: t("docHistoryPreviewDialogTitle", { revision: 1 }),
  });
  expect(within(previewDialog).getByText("- Initial version.")).toBeTruthy();
  expect(within(previewDialog).getByText("+ Concurrent server v3 text. My unsaved user draft text.")).toBeTruthy();
  fireEvent.click(
    within(previewDialog).getByRole("button", { name: t("docHistoryRollbackAction", { revision: 1 }) }),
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
