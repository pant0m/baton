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
  expect(within(dialog).queryByRole("button", { name: t("issueCreateSwitchToAgent") })).toBeNull();
  const projectChip = within(dialog).getByRole("button", { name: t("projects") });
  await waitFor(() => expect(projectChip.textContent).toContain("Atlas"));
  fireEvent.click(projectChip);
  const projectMenu = within(await within(dialog).findByRole("menu", { name: t("projects") }));
  expect(projectMenu.getByRole("menuitemradio", { name: "Atlas", checked: true })).toBeTruthy();
  expect(projectMenu.queryByRole("menuitemradio", { name: t("issueCreateNoProject") })).toBeNull();
  fireEvent.keyDown(projectMenu.getByRole("menuitemradio", { name: "Atlas" }), { key: "Escape" });

  const assigneeChip = within(dialog).getByRole("button", { name: t("issueAssignee") });
  expect(assigneeChip.textContent).toContain(t("issueCreateNoAssignee"));
  fireEvent.click(assigneeChip);
  const assigneeMenu = within(await within(dialog).findByRole("menu", { name: t("issueAssignee") }));
  await waitFor(() => expect(assigneeMenu.getByRole("menuitemradio", { name: "Alice" })).toBeTruthy());
  expect(assigneeMenu.queryByRole("menuitemradio", { name: new RegExp(activeAgent.name) })).toBeNull();
  expect(assigneeMenu.queryByRole("menuitemradio", { name: t("issueDefaultAssignee") })).toBeNull();
  fireEvent.keyDown(assigneeMenu.getByRole("menuitemradio", { name: "Alice" }), { key: "Escape" });

  fill(t("issueTitle"), "Report");
  fireEvent.click(within(dialog).getByRole("button", { name: t("issueCreate") }));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/issues", method: "POST", body: { title: "Report", project_id: project.id, assignee: null } },
  ]));
});
