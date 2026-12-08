import { paths, writeDocDrafts } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { mountIssues, project } from "../issues/issue-test-support";
import { activeAgent, me, workspace } from "../test-support";
import { DocHistoryPage } from "./doc-history-page";
import { DocsPage } from "./docs-page";

const timestamp = "2026-12-01T10:00:00Z";

test("full-page split-pane version history renders breadcrumb, provenance list, rich rendered preview, diff toggle, and server-confirmed restore", async () => {
  const docId = "doc-hist-1";
  const currentDoc = {
    id: docId,
    workspace_id: workspace.id,
    project_id: project.id,
    parent_id: null,
    title: "Architecture Spec",
    icon: "",
    position: 0,
    revision: 2,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "agent",
    updated_by_id: activeAgent.id,
    archived_at: null,
    created_at: timestamp,
    updated_at: timestamp,
    content: "# Architecture v2\n\nUpdated with <mark>highlighted security</mark> details.\n\n| Layer | Owner |\n| --- | --- |\n| API | Go |",
    block_authors: [],
  };

  const revisions = [
    {
      id: "rev-2",
      workspace_id: workspace.id,
      doc_id: docId,
      revision: 2,
      title: "Architecture Spec",
      content: currentDoc.content,
      summary: "Refined security highlights",
      author_type: "agent",
      author_id: activeAgent.id,
      source: {
        kind: "discussion",
        id: "thread-1",
        doc_id: docId,
        thread_id: "thread-1",
        label: "security section",
      },
      created_at: "2026-12-01T12:00:00Z",
    },
    {
      id: "rev-1",
      workspace_id: workspace.id,
      doc_id: docId,
      revision: 1,
      title: "Architecture Spec (Draft)",
      content: "# Initial Draft\n\nOriginal baseline text.\n\n```mermaid\nflowchart TD\n  A --> B\n```",
      summary: "Initial version",
      author_type: "member",
      author_id: "alice",
      created_at: timestamp,
    },
  ];

  const { navigation, writes } = mountIssues(<DocHistoryPage docId={docId} />, {
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === `/api/docs/${docId}` && method === "GET") return Response.json(currentDoc);
      if (url.pathname === `/api/docs/${docId}/revisions` && method === "GET") {
        return Response.json({ revisions });
      }
      if (url.pathname === `/api/docs/${docId}/rollback` && method === "POST") {
        return Response.json({
          ...currentDoc,
          revision: 3,
          title: revisions[1]!.title,
          content: revisions[1]!.content,
        });
      }
      return undefined;
    },
  });

  // Breadcrumb: 知识库 › Architecture Spec › 历史
  const breadcrumb = await screen.findByRole("navigation", { name: t("docHistoryPageTitle") });
  expect(within(breadcrumb).getByRole("link", { name: t("navDocs") }).getAttribute("href")).toBe(
    paths.docs(workspace.slug),
  );
  expect(within(breadcrumb).getByRole("link", { name: "Architecture Spec" }).getAttribute("href")).toBe(
    paths.doc(workspace.slug, docId),
  );
  expect(within(breadcrumb).getByText(t("docHistoryBreadcrumb"))).toBeTruthy();

  // Left pane: version list with vN, 当前 badge, author, summary, provenance
  const listPane = screen.getByRole("complementary", { name: t("docHistoryListLabel") });
  expect(await within(listPane).findByText(t("docHistoryCurrentShortBadge"))).toBeTruthy();
  expect(within(listPane).getByText("Dispatch Bot")).toBeTruthy();
  expect(within(listPane).getByText("Refined security highlights")).toBeTruthy();
  expect(
    within(listPane).getByText(t("docHistorySourceComment", { label: "security section" })),
  ).toBeTruthy();

  // Right pane: rich rendered read-only document preview (NOT raw markdown <pre>)
  const previewPane = screen.getByRole("region", { name: t("docHistoryPreviewLabel") });
  expect(await within(previewPane).findByRole("heading", { name: "Architecture v2" })).toBeTruthy();
  expect(previewPane.querySelector("mark")?.textContent).toBe("highlighted security");
  expect(previewPane.querySelector("table")).toBeTruthy();
  expect(within(previewPane).queryByRole("button", { name: t("docHistoryRestoreVersionAction") })).toBeNull();

  // Select v1 in left pane -> renders v1 richly including Mermaid diagram & shows 恢复此版本 button
  fireEvent.click(within(listPane).getByRole("button", { name: /v1/u }));
  expect(await within(previewPane).findByRole("heading", { name: "Initial Draft" })).toBeTruthy();
  await waitFor(() => {
    expect(previewPane.querySelector('[data-rich-media="mermaid"]')).toBeTruthy();
  });

  // Toggle to raw Markdown diff view
  fireEvent.click(within(previewPane).getByRole("button", { name: t("docHistoryViewDiff") }));
  expect(within(previewPane).getByText("- Original baseline text.")).toBeTruthy();
  fireEvent.click(within(previewPane).getByRole("button", { name: t("docHistoryViewRendered") }));
  expect(await within(previewPane).findByRole("heading", { name: "Initial Draft" })).toBeTruthy();

  // Click 恢复此版本 -> confirm -> POST /rollback -> redirects back to doc after server confirms
  fireEvent.click(within(previewPane).getByRole("button", { name: t("docHistoryRestoreVersionAction") }));
  const confirm = await screen.findByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: 1 }) });
  fireEvent.click(within(confirm).getByRole("button", { name: t("docRollbackConfirmTitle", { revision: 1 }) }));

  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/docs/${docId}/rollback`,
      method: "POST",
      body: { target_revision: 1, expected_revision: 2 },
    }),
  );
  await waitFor(() =>
    expect(navigation.push).toHaveBeenCalledWith(paths.doc(workspace.slug, docId)),
  );
});

test("document ⋯ menu opens the full-page version history route", async () => {
  const docId = "doc-nav-hist";
  const doc = {
    id: docId,
    workspace_id: workspace.id,
    project_id: project.id,
    parent_id: null,
    title: "Handbook",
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
    content: "Body",
    block_authors: [],
  };
  const { navigation } = mountIssues(<DocsPage selectedDocId={docId} />, {
    respond: (url) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === `/api/docs/${docId}`) return Response.json(doc);
      if (url.pathname === `/api/docs/${docId}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${docId}/revisions`) return Response.json({ revisions: [] });
      return undefined;
    },
  });

  await screen.findByLabelText(t("docContentLabel"));
  fireEvent.click(screen.getByRole("button", { name: t("moreActions") }));
  fireEvent.click(screen.getByRole("button", { name: t("docTabHistory") }));
  expect(navigation.push).toHaveBeenCalledWith(`${paths.doc(workspace.slug, docId)}/history`);
});

test("version history 404 screen also surfaces any local draft for the missing document", async () => {
  localStorage.clear();
  const docId = "doc-hist-missing";
  writeDocDrafts(localStorage, [workspace.id, me.user.id, docId].join("/"), "tab-hist", [
    { revision: 2, title: "Lost History Doc", content: "Unsaved history body" },
  ]);

  mountIssues(<DocHistoryPage docId={docId} />, {
    respond: (url) => {
      if (url.pathname === `/api/docs/${docId}` || url.pathname === `/api/docs/${docId}/revisions`) {
        return Response.json({ error: { code: "not_found", message: "missing" } }, { status: 404 });
      }
      return undefined;
    },
  });

  expect(await screen.findByRole("heading", { name: t("docsNotFound") })).toBeTruthy();
  const draftField = screen.getByLabelText(t("docNotFoundDraftHeading")) as HTMLTextAreaElement;
  expect(draftField.value).toBe("Lost History Doc\n\nUnsaved history body");
  localStorage.clear();
});

test("version history shows all grouped contributors and renders clickable provenance in the preview pane", async () => {
  const docId = "doc-hist-multi";
  const currentDoc = {
    id: docId,
    workspace_id: workspace.id,
    project_id: project.id,
    parent_id: null,
    title: "Shared Spec",
    icon: "",
    position: 0,
    revision: 3,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "agent",
    updated_by_id: activeAgent.id,
    archived_at: null,
    created_at: timestamp,
    updated_at: timestamp,
    content: "# Shared Spec\n\nBody.",
    block_authors: [],
  };
  const revisions = [
    {
      id: "rev-3",
      workspace_id: workspace.id,
      doc_id: docId,
      revision: 3,
      group_revision: 2,
      title: "Shared Spec With VeryLongUnbrokenHeadingSegment",
      content: "# Shared Spec\n\nBody.",
      summary: "Joint edit",
      author_type: "agent",
      author_id: activeAgent.id,
      contributors: [
        { type: "member", id: "alice" },
        { type: "agent", id: activeAgent.id },
      ],
      source: {
        kind: "issue",
        id: "issue-42",
        label: "ENG-42",
      },
      created_at: timestamp,
    },
  ];

  mountIssues(<DocHistoryPage docId={docId} />, {
    respond: (url) => {
      if (url.pathname === `/api/docs/${docId}`) return Response.json(currentDoc);
      if (url.pathname === `/api/docs/${docId}/revisions`) return Response.json({ revisions });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      return undefined;
    },
  });

  const listPane = await screen.findByRole("complementary", { name: t("docHistoryListLabel") });
  expect(within(listPane).getByText("Alice, Dispatch Bot")).toBeTruthy();

  const previewPane = screen.getByRole("region", { name: t("docHistoryPreviewLabel") });
  expect(within(previewPane).getByText("Alice, Dispatch Bot")).toBeTruthy();
  const sourceLink = within(previewPane).getByRole("link", {
    name: t("docHistorySourceIssue", { label: "ENG-42" }),
  });
  expect(sourceLink.getAttribute("href")).toBe(paths.issue(workspace.slug, "issue-42"));
});
