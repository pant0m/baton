import { screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure } from "../settings/settings-test-support";
import { click, fill } from "../test-support";
import { ProjectPage } from "./project-page";
import { branchWorkflow, mountProject, previewPath, project, projectPath, switchPath } from "./project-test-support";

const missing = (status_key: string, issue_count = 2) => ({ status_key, issue_count });
const reviewRow = () => t("workflowRemapRow", { name: "Review", count: 2 });
const blockedRow = () => t("workflowRemapRow", { name: t("statusBlocked"), count: 1 });
const select = () => screen.getByRole<HTMLSelectElement>("combobox", { name: t("workflows") });
const openSwitch = async (value = branchWorkflow.id) => {
  await screen.findByRole("combobox", { name: t("workflows") });
  fill(t("workflows"), value);
};
const put = (workflow_id: string | null, remap = {}) => ({ path: switchPath, method: "PUT", body: { workflow_id, remap } });
const switched = (workflowId = branchWorkflow.id) => Response.json({
  ...project, workflow_id: workflowId, uses_default: workflowId === "default",
});

test("workflow switch with nothing missing submits directly", async () => {
  const { writes, fetch } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === previewPath) return Response.json({ missing: [] });
    if (path === switchPath && method === "PUT") return switched("default");
  }, "member");
  await screen.findByRole("combobox", { name: t("workflows") });
  expect(select().options[0]?.textContent).toBe(t("workflowDefault"));
  await openSwitch("");
  await waitFor(() => expect(select().disabled).toBe(false));
  expect(writes).toEqual([put(null)]);
  expect(fetch.mock.calls.map(([url]) => String(url))).toContain(`https://baton.test${previewPath}?workflow_id=`);
  expect(select().value).toBe("");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("workflow switch with missing statuses requires a target for each before submit is enabled", async () => {
  const { writes, fetch } = mountProject(<ProjectPage id={project.id} />, path => {
    if (path === previewPath) return Response.json({ missing: [missing("review"), missing("blocked", 1)] });
    if (path === switchPath) return switched();
  });
  await openSwitch();
  const dialog = await screen.findByRole("dialog");
  const save = within(dialog).getByRole<HTMLButtonElement>("button", { name: t("workflowRemapSave") });
  expect(save.disabled).toBe(true);
  fill(reviewRow(), "todo");
  expect(save.disabled).toBe(true);
  fill(blockedRow(), "done");
  expect(save.disabled).toBe(false);
  click(t("workflowRemapSave"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([put("branch", { review: "todo", blocked: "done" })]);
  expect(fetch.mock.calls.map(([url]) => String(url))).toContain(`https://baton.test${previewPath}?workflow_id=branch`);
});

test.each([
  { type: "member", id: "bob" }, { type: "agent", id: "alice" },
])("a plain member who is not the lead does not see the workflow control ($type $id)", async lead => {
  const { fetch } = mountProject(<ProjectPage id={project.id} />, path => path === projectPath ?
    Response.json({ ...project, lead, creator: { type: "member", id: "bob" } }) : undefined, "member");
  await screen.findByRole("heading", { name: "Atlas" });
  expect(screen.queryByLabelText(t("workflows"))).toBeNull();
  expect(screen.queryByRole("button", { name: t("projectDelete") })).toBeNull();
  const headerBadge = await screen.findByRole("link", { name: t("workflowHeaderBadge", { name: "Delivery" }) });
  expect(headerBadge.getAttribute("href")).toBe("/acme-inc/settings/workflows/flow");
  const panel = screen.getByRole("complementary", { name: t("projectDetails") });
  expect(within(panel).getByRole("link", { name: "Delivery" }).getAttribute("href")).toBe("/acme-inc/settings/workflows/flow");
  const pathsFetched = fetch.mock.calls.map(([url]) => new URL(String(url)).pathname);
  expect(pathsFetched).not.toContain("/api/statuses");
  expect(pathsFetched).not.toContain(previewPath);
});

test("cancel closes the remap and resets the workflow select", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, path => path === previewPath ?
    Response.json({ missing: [missing("review")] }) : undefined);
  await openSwitch();
  await screen.findByRole("dialog");
  fill(reviewRow(), "done");
  click(t("cancel"));
  expect(select().value).toBe("flow");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([]);
});

test("a failed switch resets the select and shows the error", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, path => {
    if (path === previewPath) return Response.json({ missing: [] });
    if (path === switchPath) return failure("forbidden", 403);
  });
  await openSwitch();
  await screen.findByText(t("errorForbidden"));
  expect(select().value).toBe("flow");
  expect(writes).toEqual([put("branch")]);
});

test("steps_in_use shows only the outstanding rows and validation keeps selections for the next retry", async () => {
  let attempts = 0;
  const { writes } = mountProject(<ProjectPage id={project.id} />, path => {
    if (path === previewPath) return Response.json({ missing: [missing("review")] });
    if (path !== switchPath) return;
    attempts++;
    if (attempts === 1) return failure("steps_in_use", 409, { statuses: [missing("blocked", 1)] });
    if (attempts === 2) return failure("validation", 400, { field: "remap" });
    return switched();
  });
  await openSwitch();
  await screen.findByRole("dialog");
  fill(reviewRow(), "todo");
  click(t("workflowRemapSave"));
  await screen.findByLabelText(blockedRow());
  expect(screen.queryByLabelText(reviewRow())).toBeNull();
  fill(blockedRow(), "done");
  click(t("workflowRemapSave"));
  await screen.findByText(t("errorRemapInvalid"));
  expect(screen.getByRole<HTMLSelectElement>("combobox", { name: blockedRow() }).value).toBe("done");
  fill(blockedRow(), "todo");
  click(t("workflowRemapSave"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([
    put("branch", { review: "todo" }),
    put("branch", { review: "todo", blocked: "done" }),
    put("branch", { review: "todo", blocked: "todo" }),
  ]);
});
