import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { click, fill } from "../test-support";
import { failure, library, mountSettings, step, wireSteps, workflow, type WireStep } from "./settings-test-support";
import { WorkflowEditor } from "./workflow-editor";
import { WorkflowsPage } from "./workflows-page";

const full = ["backlog", "todo", "doing", "review", "blocked", "done", "cancelled"].map((key, i) => step(key, i));
const wd = workflow(full);
const row = (name: string) => within(screen.getByRole("group", { name }));
const move = (direction: "moveUp" | "moveDown", name: string) => format(t(direction), { name });

function edit(steps = full, save: (body: unknown) => Response = () => Response.json(workflow(steps))) {
  return mountSettings(<WorkflowEditor id="flow" />, (path, method, body) => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") return Response.json({ members: [] });
    return method === "GET" ? Response.json(workflow(steps)) : save(body);
  });
}

test("workflow editor keeps head and tail fixed and reorders only the middle", async () => {
  const { writes } = edit();
  await screen.findByRole("group", { name: "Doing" });
  for (const fixed of ["Backlog", "Todo", "Blocked", "Done", "Cancelled"]) {
    expect(row(fixed).queryByRole("button", { name: move("moveUp", fixed) })).toBeNull();
  }
  click(move("moveUp", "Review"));
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps([full[0]!, full[1]!, full[3]!, full[2]!, ...full.slice(4)]) } }]));
});

test("workflow editor shows the computed default for 'when done move to'", async () => {
  edit();
  await screen.findByRole("group", { name: "Review" });
  expect(within(row("Review").getByLabelText(t("workflowNext"))).getByRole("option", {
    name: format(t("workflowDefaultNext"), { name: "Done" }),
  })).toBeTruthy();
  expect(within(row("Done").getByLabelText(t("workflowNext"))).getByRole("option", {
    name: t("workflowDefaultNoNext"),
  })).toBeTruthy();
});

test("backlog, done and cancelled offer no handoff control", async () => {
  edit();
  await screen.findByRole("group", { name: "Doing" });
  expect(row("Doing").getByLabelText(t("workflowHandoff"))).toBeTruthy();
  for (const name of ["Backlog", "Done", "Cancelled"]) {
    expect(row(name).queryByLabelText(t("workflowHandoff"))).toBeNull();
  }
});

function remapEdit() {
  return edit(full, (body) => typeof body === "object" && body !== null && "remap" in body
    ? Response.json(workflow(full.filter(item => item.status_key !== "review")))
    : failure("steps_in_use", 409, { statuses: [{ status_key: "review", issue_count: 3 }] }));
}

async function openRemap() {
  await screen.findByRole("group", { name: "Doing" });
  fill(t("workflowName"), "Dispatch");
  fireEvent.click(screen.getByRole("checkbox", { name: "Review" }));
  click(t("save"));
  return screen.findByRole("dialog", { name: t("workflowRemap") });
}

test("saving with a removed in-use step opens the remap dialog and resubmits with the mapping", async () => {
  const { writes } = remapEdit();
  const dialog = within(await openRemap());
  const target = dialog.getByRole("combobox", { name: format(t("workflowRemapRow"), { name: "Review", count: 3 }) });
  expect(within(target).queryByRole("option", { name: "Review" })).toBeNull();
  expect(dialog.getByRole("button", { name: t("workflowRemapSave") })).toHaveProperty("disabled", true);
  fireEvent.change(target, { target: { value: "doing" } });
  click(t("workflowRemapSave"));
  const body = { name: "Dispatch", description: "", steps: wireSteps(full.filter(item => item.status_key !== "review")) };
  await waitFor(() => expect(writes).toEqual([
    { method: "PUT", path: "/api/workflows/flow", body },
    { method: "PUT", path: "/api/workflows/flow", body: { ...body, remap: { review: "doing" } } },
  ]));
});

test("cancel of the remap dialog keeps the edits", async () => {
  const { writes } = remapEdit();
  await openRemap();
  click(t("cancel"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByLabelText(t("workflowName"))).toHaveProperty("value", "Dispatch");
  expect(screen.getByRole("checkbox", { name: "Review" })).toHaveProperty("checked", false);
  expect(writes).toHaveLength(1);
});

test("validation errors appear on the offending step", async () => {
  const { writes } = edit(full, () => failure("validation", 400, { field: "steps[2].back_status_key" }));
  await screen.findByRole("group", { name: "Doing" });
  const doing = row("Doing");
  fireEvent.change(doing.getByLabelText(t("workflowNext")), { target: { value: "review" } });
  fireEvent.click(screen.getByRole("checkbox", { name: "Review" }));
  click(t("save"));
  const error = doing.getByRole("alert");
  expect(doing.getByLabelText(t("workflowNext")).getAttribute("aria-describedby")).toBe(error.id);
  expect(writes).toEqual([]);
  fireEvent.change(doing.getByLabelText(t("workflowNext")), { target: { value: "" } });
  fireEvent.change(doing.getByLabelText(t("workflowBack")), { target: { value: "todo" } });
  click(t("save"));
  const serverError = await doing.findByText(t("errorValidation"));
  expect(doing.getByLabelText(t("workflowBack")).getAttribute("aria-describedby")).toBe(serverError.id);
  expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow", body: {
    name: wd.name, description: "", steps: wireSteps(full.filter(item => item.status_key !== "review")
      .map(item => item.status_key === "doing" ? { ...item, back_status_key: "todo" } : item)),
  } }]);
});

test.each(["member", "agent", "squad", "future_handler"])("a stored %s handler is preserved on save", async (type) => {
  const steps = full.map(item => item.status_key === "doing" ? { ...item,
    handler: { type, id: "former" }, instructions: "Keep this",
  } : item);
  const { writes } = edit(steps);
  await screen.findByRole("group", { name: "Doing" });
  if (type === "member") expect(row("Doing").getByRole("option", { name: t("workflowFormerMember") })).toBeTruthy();
  else expect(row("Doing").queryByLabelText(t("workflowHandoff"))).toBeNull();
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(steps) } }]));
});

test("the Default workflow shows no delete and no step editing, and can update the description", async () => {
  const defaultFlow = workflow(full, true);
  const list = mountSettings(<WorkflowsPage />, path => Response.json(
    path === "/api/statuses" ? { statuses: library } :
      path === "/api/projects" ? { projects: [] } : { workflows: [defaultFlow] },
  ));
  await screen.findByRole("link", { name: defaultFlow.name });
  expect(screen.queryByRole("button", { name: /Default/ })).toBeNull();
  list.unmount();
  const { writes } = mountSettings(<WorkflowEditor id="flow" />, path => Response.json(
    path === "/api/statuses" ? { statuses: library } : defaultFlow,
  ));
  await screen.findByText(t("workflowDefaultExplanation"));
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(screen.queryByLabelText(t("workflowHandoff"))).toBeNull();
  expect(screen.queryByLabelText(t("workflowName"))).toBeNull();
  fill(t("workflowDescription"), "Updated");
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: defaultFlow.name, description: "Updated", steps: wireSteps(full) } }]));
});

test("creates a workflow with required steps and navigates after the response", async () => {
  let finish!: (response: Response) => void;
  const { navigation, writes } = mountSettings(<WorkflowEditor />, (path, method) => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (method === "GET") return Response.json({ members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "member" }] });
    return new Promise<Response>(resolve => { finish = resolve; });
  }, "admin");
  const required = ["Todo", "Done", "Cancelled"];
  await screen.findByRole("checkbox", { name: required[0] });
  for (const name of required) {
    expect(screen.getByRole("checkbox", { name })).toHaveProperty("checked", true);
    expect(screen.getByRole("checkbox", { name })).toHaveProperty("disabled", true);
  }
  fill(t("workflowName"), wd.name);
  fireEvent.change(row("Todo").getByLabelText(t("workflowHandoff")), { target: { value: "alice" } });
  fireEvent.change(row("Todo").getByLabelText(t("workflowInstructions")), { target: { value: "Handle this" } });
  click(t("save"));
  const steps: WireStep[] = [step("todo", 0, { type: "member", id: "alice" }), step("done", 1), step("cancelled", 2)];
  steps[0]!.instructions = "Handle this";
  await waitFor(() => expect(writes).toEqual([{ method: "POST", path: "/api/workflows",
    body: { name: wd.name, description: "", steps: wireSteps(steps) } }]));
  expect(navigation.push).not.toHaveBeenCalled();
  finish(Response.json(workflow(steps), { status: 201 }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/settings/workflows"));
});

test("workflow delete confirms and explains project usage conflicts", async () => {
  const { writes } = mountSettings(<WorkflowsPage />, (path, method) => {
    if (method === "DELETE") return failure("workflow_in_use");
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [] });
    return Response.json({ workflows: [wd] });
  });
  await screen.findByRole("link", { name: wd.name });
  click(format(t("deleteWorkflow"), { name: wd.name }));
  expect(writes).toEqual([]);
  click(t("confirmDeleteWorkflow"));
  await screen.findByText(t("errorWorkflowInUse"));
  expect(writes).toEqual([{ method: "DELETE", path: "/api/workflows/flow", body: undefined }]);
});

test("members see workflow details with no write controls", async () => {
  mountSettings(<WorkflowEditor id="flow" />, path => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    return Response.json(wd);
  }, "member");
  await screen.findByRole("heading", { name: wd.name });
  expect(screen.queryAllByRole("button")).toEqual([]);
  expect(screen.queryAllByRole("checkbox")).toEqual([]);
  expect(screen.queryAllByRole("combobox")).toEqual([]);
});

test("keyboard sorting moves a middle step and saves the new order", async () => {
  const { writes } = edit();
  await screen.findByRole("group", { name: "Review" });
  const rects = ["Doing", "Review"].map((name, i) => {
    const li = screen.getByRole("group", { name }).closest("li")!;
    const rect = new DOMRect(0, i * 100, 300, 92);
    li.getBoundingClientRect = () => rect;
    return li;
  });
  expect(rects).toHaveLength(2);
  const handle = screen.getByRole("button", { name: format(t("dragItem"), { name: "Review" }) });
  handle.focus();
  fireEvent.keyDown(handle, { key: " ", code: "Space" });
  await waitFor(() => expect(handle.getAttribute("aria-pressed")).toBe("true"));
  fireEvent.keyDown(handle, { key: "ArrowUp", code: "ArrowUp" });
  await screen.findByText(format(t("sortPosition"), { name: "Review", position: 1, count: 2 }));
  fireEvent.keyDown(handle, { key: " ", code: "Space" });
  await waitFor(() => expect(handle.getAttribute("aria-pressed")).not.toBe("true"));
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps([full[0]!, full[1]!, full[3]!, full[2]!, ...full.slice(4)]) } }]));
});

test("the list counts explicit and default project assignments and marks handoffs", async () => {
  const project = {
    id: "p1", name: "Website", icon: "", description: "", status: "planned", priority: "none", lead: null,
    start_date: null, target_date: null, workflow_id: "flow", uses_default: false,
    creator: { type: "member", id: "alice" }, created_at: wd.created_at, updated_at: wd.updated_at,
    progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
  };
  const defaultFlow = { ...workflow(full, true), id: "default" };
  const customFlow = workflow([step("todo", 0, { type: "member", id: "alice" })]);
  mountSettings(<WorkflowsPage />, path => Response.json(
    path === "/api/statuses" ? { statuses: library } :
      path === "/api/projects" ? { projects: [project, { ...project, id: "p2" },
        { ...project, id: "p3", workflow_id: "", uses_default: true }] } : { workflows: [defaultFlow, customFlow] },
  ));
  await screen.findByText(tdProjectCount(2));
  expect(screen.getByText(tdProjectCount(1))).toBeTruthy();
  expect(screen.getByText(t("workflowHandoffMarker"))).toBeTruthy();
});

function tdProjectCount(count: number) {
  return format(t("workflowProjectCount"), { count });
}

test("an unindexed handler error attaches to the sole assigned step", async () => {
  const steps = full.map(item => item.status_key === "review" ?
    { ...item, handler: { type: "member", id: "former" } } : item);
  const { writes } = edit(steps, () => failure("validation", 400, { field: "handler_id" }));
  await screen.findByRole("group", { name: "Review" });
  click(t("save"));
  const error = await row("Review").findByText(t("errorValidation"));
  expect(row("Review").getByLabelText(t("workflowHandoff")).getAttribute("aria-describedby")).toBe(error.id);
  expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(steps) } }]);
});

test("members get no create form on the direct new workflow route", async () => {
  const { fetch } = mountSettings(<WorkflowEditor />, () => failure("forbidden", 403), "member");
  await screen.findByText(t("errorForbidden"));
  expect(screen.queryByRole("button", { name: t("save") })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});
