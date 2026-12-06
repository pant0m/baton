import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { localDateOnly } from "../shared/local-date";
import { issue, mountIssues, switchLayout } from "./issue-test-support";
import { IssuesPage } from "./issues-page";

test("the batch toolbar removes or clears labels and sets dates and the parent", async () => {
  const parent = issue(9, "todo", { title: "Epic" });
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Row one" }), issue(2, "todo", { title: "Row two" })],
    respond: (url, method, body) => {
      if (url.pathname === "/api/issues/batch" && method === "POST") {
        return Response.json({ updated_ids: (body as { issue_ids: string[] }).issue_ids, deleted_ids: [], skipped: [] });
      }
      if (url.pathname === "/api/issues/ACM-9" && method === "GET") return Response.json({ ...parent, attachments: [] });
    },
  });
  await screen.findByRole("link", { name: "Row one" });
  await switchLayout("issueListView");
  const ids = ["id-1", "id-2"];
  const lastBatch = () => writes.filter(write => write.path === "/api/issues/batch").at(-1)?.body;
  async function choose(label: Parameters<typeof t>[0], value: string) {
    fireEvent.click(await screen.findByRole("checkbox", { name: t("batchSelectAll") }));
    const toolbar = within(await screen.findByRole("toolbar", { name: t("batchToolbarLabel") }));
    fireEvent.change(await toolbar.findByLabelText(t(label)), { target: { value } });
  }
  async function expectBatch(fields: object) {
    await waitFor(() => expect(lastBatch()).toEqual({ issue_ids: ids, action: "update", ...fields }));
    await waitFor(() => expect(screen.queryByRole("toolbar", { name: t("batchToolbarLabel") })).toBeNull());
  }

  await choose("batchActionRemoveLabel", "bug");
  await expectBatch({ remove_label_ids: ["bug"] });
  await choose("batchActionRemoveLabel", "__clear__");
  await expectBatch({ clear_labels: true });

  await choose("batchActionStartDate", "1");
  await expectBatch({ start_date: localDateOnly(1) });
  await choose("batchActionDueDate", "__clear__");
  await expectBatch({ clear_due_date: true });
  await choose("batchActionDueDate", "__pick__");
  const dateDialog = within(await screen.findByRole("dialog", { name: t("cardPropDueDate") }));
  fireEvent.change(dateDialog.getByLabelText(t("cardPropDueDate")), { target: { value: "2027-01-15" } });
  fireEvent.click(dateDialog.getByRole("button", { name: t("save") }));
  await expectBatch({ due_date: "2027-01-15" });
  expect(screen.queryByRole("dialog")).toBeNull();

  await choose("batchActionParent", "__set__");
  const parentDialog = within(await screen.findByRole("dialog", { name: t("issueSetParent") }));
  fireEvent.change(parentDialog.getByLabelText(t("issueParent")), { target: { value: "ACM-9" } });
  fireEvent.click(parentDialog.getByRole("button", { name: t("save") }));
  await expectBatch({ parent_id: parent.id });
  await choose("batchActionParent", "__clear__");
  await expectBatch({ clear_parent: true });
});
