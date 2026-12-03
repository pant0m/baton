import { encode } from "@baton/editor";
import type { Editor } from "@tiptap/core";
import { act, fireEvent, screen, within } from "@testing-library/react";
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

function mountDoc(id: string, content: string) {
  let doc = makeDoc(id, "UX Doc", content);
  return mountIssues(<DocsPage selectedDocId={id} />, {
    respond: (url, method, body) => {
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
