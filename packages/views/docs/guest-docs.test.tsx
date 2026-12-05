import { fireEvent, screen, within } from "@testing-library/react";
import { beforeAll, expect, test } from "vitest";
import { t } from "../i18n";
import { mountIssues, project } from "../issues/issue-test-support";
import { workspace } from "../test-support";
import { DocsPage } from "./docs-page";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const timestamp = "2026-12-01T09:00:00.000Z";
// Written by the signed-in user, as when a former member returns as a guest.
const doc = {
  id: "doc-1", workspace_id: workspace.id, project_id: project.id, parent_id: null, folder_id: "f-eng", title: "Portal handbook",
  icon: "doc", position: 1000, revision: 1, created_by_type: "member", created_by_id: "alice", updated_by_type: "member",
  updated_by_id: "alice", archived_at: null, created_at: timestamp, updated_at: timestamp,
};
const folder = {
  id: "f-eng", workspace_id: workspace.id, parent_id: null, name: "Engineering", position: 1000,
  created_by_type: "member", created_by_id: "alice", created_at: timestamp, updated_at: timestamp,
};

test("a guest writes documents in their projects without organizing folders, moving or deleting", async () => {
  mountIssues(<DocsPage selectedDocId={doc.id} />, {
    role: "guest",
    respond: (url, method) => {
      if (method !== "GET") return undefined;
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [folder] });
      if (url.pathname === "/api/docs") return Response.json({ docs: [doc] });
      if (url.pathname === `/api/docs/${doc.id}`) return Response.json({ ...doc, content: "Steps", block_authors: [] });
      if (url.pathname.endsWith("/comments")) return Response.json({ comments: [] });
      if (url.pathname.endsWith("/revisions")) return Response.json({ revisions: [] });
    },
  });
  const sidebar = await screen.findByRole("complementary", { name: t("docsSidebarLabel") });
  expect(await within(sidebar).findByText("Portal handbook")).toBeTruthy();
  const menuItems = () => screen.getAllByRole("menuitem").map(item => item.textContent);

  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsCreateMenu") }));
  expect(menuItems()).toEqual([t("docsNewDoc")]);
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsFolderActions", { name: "Engineering" }) }));
  expect(menuItems()).toEqual([t("docsNewDoc")]);
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

  fireEvent.click(within(sidebar).getByRole("button", { name: t("docsDocActions", { title: "Portal handbook" }) }));
  expect(menuItems()).toEqual([t("docsNewSubdoc"), t("docsRenameAction"), t("docCopyLink")]);
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

  fireEvent.click(await screen.findByRole("button", { name: t("docMore") }));
  expect(screen.queryByRole("button", { name: t("docMoveAction") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("docDeleteAction") })).toBeNull();
  expect(screen.getByRole("button", { name: t("docArchiveAction") })).toBeTruthy();
});
