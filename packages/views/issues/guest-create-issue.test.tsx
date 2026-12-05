import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, click, fill } from "../test-support";
import { IssuesPage } from "./issues-page";
import { issue, mountIssues, project } from "./issue-test-support";

test("a guest creates issues inside their projects and assigns people only", async () => {
  const rows: ReturnType<typeof issue>[] = [];
  const { writes } = mountIssues(<IssuesPage />, {
    role: "guest",
    issues: rows,
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues" && method === "POST") {
        const row = issue(1, "todo", { title: "Report" });
        rows.push(row);
        return Response.json(row);
      }
    },
  });
  await screen.findByRole("region", { name: t("statusTodo") });
  click(t("issueNew"));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).queryByRole("radiogroup", { name: t("issueCreationMode") })).toBeNull();
  const projectSelect = within(dialog).getByLabelText(t("projects"));
  await within(dialog).findByRole("option", { name: "Atlas" });
  expect(projectSelect).toHaveProperty("value", project.id);
  expect(within(projectSelect).queryByRole("option", { name: t("issueCreateNoProject") })).toBeNull();
  const assignee = within(dialog).getByLabelText(t("issueAssignee"));
  expect(assignee).toHaveProperty("value", "none");
  await waitFor(() => expect(within(assignee).getByRole("option", { name: "Alice" })).toBeTruthy());
  expect(within(assignee).queryByRole("option", { name: new RegExp(activeAgent.name) })).toBeNull();
  expect(within(assignee).queryByRole("option", { name: t("issueDefaultAssignee") })).toBeNull();
  fill(t("issueTitle"), "Report");
  fireEvent.click(within(dialog).getByRole("button", { name: t("issueCreate") }));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/issues", method: "POST", body: { title: "Report", project_id: project.id, assignee: null } },
  ]));
});
