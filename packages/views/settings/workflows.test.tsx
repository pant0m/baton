import { AgentListSchema, SquadListSchema, StatusListSchema, WorkflowSchema, paths, workKeys } from "@baton/core";
import { useState } from "react";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, archivedAgent, click, fill, workspace } from "../test-support";
import { failure, library, mountSettings, status, step, wireSteps, workflow, type WireStep } from "./settings-test-support";
import { WorkflowEditor } from "./workflow-editor";
import { WorkflowsPage } from "./workflows-page";

const alice = { user_id: "alice", name: "Alice", email: "alice@example.test", role: "member" };
const squadTime = "2026-11-27T00:00:00Z";
const activeSquad = {
  id: "active-squad", workspace_id: workspace.id, name: "Review Squad", description: "", instructions: "",
  mode: "direct_handoff", leader_agent_id: activeAgent.id,
  members: [{ member_type: "agent", member_id: activeAgent.id, role: "Lead", position: 0, is_leader: true, created_at: squadTime }],
  created_by: "alice", archived_at: null as string | null, created_at: squadTime, updated_at: squadTime,
};
const archivedSquad = { ...activeSquad, id: "archived-squad", name: "Retired Squad", archived_at: squadTime };
const inactiveLeaderSquad = {
  ...activeSquad, id: "inactive-leader-squad", name: "Stale Squad", leader_agent_id: archivedAgent.id,
  members: [{ member_type: "agent", member_id: archivedAgent.id, role: "Lead", position: 0, is_leader: true, created_at: squadTime }],
};

const full = ["backlog", "todo", "doing", "review", "blocked", "done", "cancelled"].map((key, i) => step(key, i));
const wd = workflow(full);
const defaultHandoffHelp = "交接只对使用此工作流的项目和任务类型生效；没有项目的任务只使用它的步骤，不触发交接。";
const row = (name: string) => within(screen.getByRole("group", { name }));
const move = (direction: "moveUp" | "moveDown", name: string) => t(direction, { name });

function edit(steps = full, save: (body: unknown) => Response = () => Response.json(workflow(steps))) {
  return mountSettings(<WorkflowEditor id="flow" />, (path, method, body) => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") return Response.json({ members: [alice] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    if (path === "/api/squads") return Response.json({ squads: [activeSquad, archivedSquad, inactiveLeaderSquad] });
    return method === "GET" ? Response.json(workflow(steps)) : save(body);
  });
}

test("workflow editor keeps head and tail fixed and reorders only the middle", async () => {
  const { writes } = edit();
  await screen.findByRole("group", { name: "Doing" });
  for (const fixed of [t("statusBacklog"), t("statusTodo"), t("statusBlocked"), t("statusDone"), t("statusCancelled")]) {
    expect(row(fixed).queryByRole("button", { name: move("moveUp", fixed) })).toBeNull();
  }
  click(move("moveUp", "Review"));
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps([full[0]!, full[1]!, full[3]!, full[2]!, ...full.slice(4)]) } }]));
});

test("workflow editor shows the computed default for 'when done move to' and hides transitions on clean terminal steps", async () => {
  const customDone = status("shipped", "Shipped", "done", 1);
  const steps = [...full.slice(0, 4), step("shipped", 4), ...full.slice(4).map(item => ({ ...item, position: item.position + 1 }))];
  mountSettings(<WorkflowEditor id="flow" />, path => {
    if (path === "/api/statuses") return Response.json({ statuses: [...library, customDone] });
    if (path === "/api/members") return Response.json({ members: [alice] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    if (path === "/api/squads") return Response.json({ squads: [activeSquad] });
    return Response.json(workflow(steps));
  });
  await screen.findByRole("group", { name: "Review" });
  expect(within(row("Review").getByLabelText(t("workflowNext"))).getByRole("option", {
    name: t("workflowDefaultNext", { name: "Shipped" }),
  })).toBeTruthy();
  expect(within(row("Shipped").getByLabelText(t("workflowNext"))).getByRole("option", {
    name: t("workflowDefaultNoNext"),
  })).toBeTruthy();
  expect(row(t("statusBlocked")).getByLabelText(t("workflowNext"))).toBeTruthy();
  for (const terminal of [t("statusDone"), t("statusCancelled")]) {
    expect(row(terminal).queryByLabelText(t("workflowNext"))).toBeNull();
    expect(row(terminal).queryByLabelText(t("workflowBack"))).toBeNull();
  }
});

test("backlog, done and cancelled offer no handoff control", async () => {
  edit();
  await screen.findByRole("group", { name: "Doing" });
  expect(row("Doing").getByLabelText(t("workflowHandoff"))).toBeTruthy();
  expect(screen.queryByText(defaultHandoffHelp)).toBeNull();
  for (const name of [t("statusBacklog"), t("statusDone"), t("statusCancelled")]) {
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
  const target = dialog.getByRole("combobox", { name: t("workflowRemapRow", { name: "Review", count: 3 }) });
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
  else if (type === "agent") expect(row("Doing").getByRole("option", { name: t("issueAgentUnavailable") })).toHaveProperty("disabled", true);
  else if (type === "squad") expect(row("Doing").getByRole("option", { name: t("squadUnavailable") })).toHaveProperty("disabled", true);
  else expect(row("Doing").queryByLabelText(t("workflowHandoff"))).toBeNull();
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(steps) } }]));
});

test("the workspace default workflow shows its name and default badge without a delete control", async () => {
  const defaultFlow = { ...workflow(full, true), name: "Release" };
  mountSettings(<WorkflowsPage />, path => Response.json(
    path === "/api/statuses" ? { statuses: library } :
      path === "/api/projects" ? { projects: [] } : { workflows: [defaultFlow] },
  ));
  const defaultRow = within((await screen.findByRole("link", { name: defaultFlow.name })).closest("li")!);
  expect(defaultRow.getByText(t("workflowDefault"))).toBeTruthy();
  expect(screen.getByRole("link", { name: t("workflowNew") }).getAttribute("href"))
    .toBe(paths.settingsWorkflowNew(workspace.slug));
  expect(defaultRow.queryByRole("button", { name: t("deleteWorkflow", { name: defaultFlow.name }) })).toBeNull();
});

test.each([["Default", false], ["Release", true]] as const)(
  "the default workflow %s saves its edited name, steps, and handoff",
  async (name, hasHandoff) => {
    const later = step("later", 3);
    const statuses = [...library, status("later", "Later", "started", 4)];
    const configured = hasHandoff
      ? full.map(item => item.status_key === "doing" ? { ...item,
        handler: { type: "agent", id: activeAgent.id }, instructions: "Build the release",
      } : item)
      : full;
    const initial = { ...workflow(configured, true), name };
    const edited = full.flatMap(item => {
      if (item.status_key === "review") return [later];
      if (item.status_key !== "doing") return [item];
      return [{ ...item, handler: { type: "member", id: "alice" }, instructions: "Check the release",
        next_status_key: "done", back_status_key: "todo", requires_review: true }];
    });
    const { writes } = mountSettings(<WorkflowEditor id="flow" />, (path, method) => {
      if (path === "/api/statuses") return Response.json({ statuses });
      if (path === "/api/members") return Response.json({ members: [alice] });
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/squads") return Response.json({ squads: [] });
      return Response.json(method === "PUT" ? { ...initial, name: "Dispatch", steps: edited } : initial);
    });

    expect(await screen.findByLabelText(t("workflowName"))).toHaveProperty("value", name);
    expect(screen.getByRole("heading", { level: 1, name })).toBeTruthy();
    expect(screen.getByText(t("workflowDefault"))).toBeTruthy();
    expect(screen.getByText(defaultHandoffHelp)).toBeTruthy();
    expect(screen.queryByText(/每个步骤均不交接/)).toBeNull();
    const doing = row("Doing");
    const handoff = doing.getByLabelText(t("workflowHandoff"));
    if (hasHandoff) {
      await within(handoff).findByRole("option", { name: activeAgent.name });
      expect(doing.getByLabelText(t("workflowInstructions"))).toHaveProperty("value", "Build the release");
    }
    expect(handoff).toHaveProperty("value", hasHandoff ? `agent:${activeAgent.id}` : "");

    fill(t("workflowName"), "Dispatch");
    fireEvent.click(screen.getByRole("checkbox", { name: "Review" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Later" }));
    fireEvent.change(handoff, { target: { value: "member:alice" } });
    fireEvent.click(doing.getByLabelText(t("reviewRequiredStep")));
    fill(t("reviewStepCriteria"), "Check the release");
    fireEvent.change(doing.getByLabelText(t("workflowNext")), { target: { value: "done" } });
    fireEvent.change(doing.getByLabelText(t("workflowBack")), { target: { value: "todo" } });
    click(t("save"));

    await screen.findByText(t("saved"));
    expect(screen.getByRole("heading", { level: 1, name: "Dispatch" })).toBeTruthy();
    const steps = wireSteps(edited).map(item => item.status_key === "doing" ? { ...item, requires_review: true } : item);
    expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow", body: { name: "Dispatch", description: "", steps } }]);
  },
);

test("an ordinary workflow can be renamed to Default", async () => {
  const { writes } = edit();
  await screen.findByLabelText(t("workflowName"));
  fill(t("workflowName"), "Default");
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: "Default", description: "", steps: wireSteps(full) } }]));
});

test("creates a workflow with required steps and navigates after the response", async () => {
  let finish!: (response: Response) => void;
  const { navigation, writes } = mountSettings(<WorkflowEditor />, (path, method) => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (method === "GET") return Response.json({ members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "member" }] });
    return new Promise<Response>(resolve => { finish = resolve; });
  }, "admin");
  const required = [t("statusTodo"), t("statusDone"), t("statusCancelled")];
  await screen.findByRole("checkbox", { name: required[0] });
  for (const name of required) {
    expect(screen.getByRole("checkbox", { name })).toHaveProperty("checked", true);
    expect(screen.getByRole("checkbox", { name })).toHaveProperty("disabled", true);
  }
  fill(t("workflowName"), wd.name + "\t");
  fireEvent.change(row(t("statusTodo")).getByLabelText(t("workflowHandoff")), { target: { value: "member:alice" } });
  fireEvent.change(row(t("statusTodo")).getByLabelText(t("workflowInstructions")), { target: { value: "Handle this" } });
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
  click(t("deleteWorkflow", { name: wd.name }));
  expect(writes).toEqual([]);
  click(t("confirmDeleteWorkflow"));
  await screen.findByText(t("errorWorkflowInUse"));
  expect(writes).toEqual([{ method: "DELETE", path: "/api/workflows/flow", body: undefined }]);
});

test.each([false, true])("members see named and former handlers with no write controls (default: %s)", async isDefault => {
  const steps = full.map(item => ({
    ...item,
    handler: item.status_key === "review" ? { type: "member", id: "alice" } :
      item.status_key === "doing" ? { type: "member", id: "former" } : item.handler,
  }));
  const { fetch } = mountSettings(<WorkflowEditor id="flow" />, path => {
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") return Response.json({ members: [alice] });
    return Response.json(workflow(steps, isDefault));
  }, "member");
  await screen.findByText("Alice");
  expect(screen.getByText(t("workflowFormerMember"))).toBeTruthy();
  expect(fetch.mock.calls.some(([url]) => String(url).endsWith("/api/members"))).toBe(true);
  expect(screen.queryAllByRole("button")).toEqual([]);
  expect(screen.queryAllByRole("checkbox")).toEqual([]);
  expect(screen.queryAllByRole("combobox")).toEqual([]);
  expect(screen.queryAllByRole("textbox")).toEqual([]);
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
  const handle = screen.getByRole("button", { name: t("dragItem", { name: "Review" }) });
  handle.focus();
  fireEvent.keyDown(handle, { key: " ", code: "Space" });
  await waitFor(() => expect(handle.getAttribute("aria-pressed")).toBe("true"));
  fireEvent.keyDown(handle, { key: "ArrowUp", code: "ArrowUp" });
  await screen.findByText(t("sortPosition", { name: "Review", position: 1, count: 2 }));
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
  const customRow = within((await screen.findByRole("link", { name: customFlow.name })).closest("li")!);
  const defaultRow = within(screen.getByRole("link", { name: defaultFlow.name }).closest("li")!);
  expect(await customRow.findByText(tdProjectCount(2))).toBeTruthy();
  expect(defaultRow.getByText(tdProjectCount(1))).toBeTruthy();
  expect(customRow.getByText(t("workflowHandoffMarker"))).toBeTruthy();
});

function tdProjectCount(count: number) {
  return t("workflowProjectCount", { count });
}

test("a bare handler error marks all former members and skips current members", async () => {
  const steps = full.map(item => ["review", "doing", "todo"].includes(item.status_key) ?
    { ...item, handler: { type: "member", id: item.status_key === "doing" ? "alice" : "former" } } : item);
  const { writes } = edit(steps, () => failure("validation", 400, { field: "handler_id" }));
  await screen.findByRole("group", { name: "Review" });
  click(t("save"));
  for (const name of ["Review", t("statusTodo")]) {
    const error = await row(name).findByText(t("errorWorkflowFormerHandler"));
    expect(row(name).getByLabelText(t("workflowHandoff")).getAttribute("aria-describedby")).toBe(error.id);
  }
  expect(row("Doing").queryByRole("alert")).toBeNull();
  expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(steps) } }]);
});

test("members get no create form on the direct new workflow route", async () => {
  const { fetch } = mountSettings(<WorkflowEditor />, () => failure("forbidden", 403), "member");
  await screen.findByText(t("errorForbidden"));
  expect(screen.queryByRole("button", { name: t("save") })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

test("a second steps_in_use lists new rows and accumulates previous mappings", async () => {
  let round = 0;
  const remaining = full.filter(item => !["review", "blocked"].includes(item.status_key));
  const { writes } = edit(full, () => {
    round++;
    if (round === 1) return failure("steps_in_use", 409, { statuses: [{ status_key: "review", issue_count: 3 }] });
    if (round === 2) return failure("steps_in_use", 409, { statuses: [{ status_key: "blocked", issue_count: 2 }] });
    return Response.json(workflow(remaining));
  });
  await screen.findByRole("group", { name: "Doing" });
  fireEvent.click(screen.getByRole("checkbox", { name: t("statusBlocked") }));
  const dialog = within(await openRemap());
  fireEvent.change(dialog.getByRole("combobox"), { target: { value: "doing" } });
  click(t("workflowRemapSave"));
  const newTarget = await dialog.findByRole("combobox", {
    name: t("workflowRemapRow", { name: t("statusBlocked"), count: 2 }),
  });
  expect(dialog.getAllByRole("combobox")).toEqual([newTarget]);
  fireEvent.change(newTarget, { target: { value: "todo" } });
  click(t("workflowRemapSave"));
  const body = { name: "Dispatch", description: "", steps: wireSteps(remaining) };
  await waitFor(() => expect(writes.map(write => write.body)).toEqual([
    body, { ...body, remap: { review: "doing" } }, { ...body, remap: { review: "doing", blocked: "todo" } },
  ]));
});

test.each(["remap validation", "other failure"])("a second save handles %s and retains the draft", async kind => {
  const validation = kind === "remap validation";
  let round = 0;
  const { writes } = edit(full, () => ++round === 1
    ? failure("steps_in_use", 409, { statuses: [{ status_key: "review", issue_count: 3 }] })
    : validation ? failure("validation", 400, { field: "remap" }) : failure("network", 503));
  const dialog = within(await openRemap());
  fireEvent.change(dialog.getByRole("combobox"), { target: { value: "doing" } });
  click(t("workflowRemapSave"));
  if (validation) {
    await dialog.findByText(t("errorRemapInvalid"));
    expect(dialog.getByRole("combobox")).toHaveProperty("value", "doing");
    click(t("cancel"));
  } else {
    await screen.findByText(t("errorNetwork"));
    expect(screen.queryByRole("dialog")).toBeNull();
  }
  expect(screen.getByLabelText(t("workflowName"))).toHaveProperty("value", "Dispatch");
  expect(screen.getByRole("checkbox", { name: "Review" })).toHaveProperty("checked", false);
  expect(writes[1]?.body).toEqual({ name: "Dispatch", description: "",
    steps: wireSteps(full.filter(item => item.status_key !== "review")), remap: { review: "doing" } });
});

test("the editor waits for a fresh workflow before initializing the draft", async () => {
  let finish!: (response: Response) => void;
  function OpenEditor() {
    const [open, setOpen] = useState(false);
    return open ? <WorkflowEditor id="flow" /> : <button onClick={() => setOpen(true)}>Open</button>;
  }
  const { client } = mountSettings(<OpenEditor />, path => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") return Response.json({ members: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    return new Promise<Response>(resolve => { finish = resolve; });
  });
  client.setQueryData(workKeys.workflow(workspace.id, "flow"), WorkflowSchema.parse(wd));
  client.setQueryData(workKeys.statuses(workspace.id), StatusListSchema.parse({ statuses: library }));
  client.setQueryData(workKeys.members(workspace.id), { members: [] });
  click("Open");
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(screen.getAllByText(t("loading"))).toHaveLength(1);
  await waitFor(() => expect(finish).toBeTypeOf("function"));
  finish(Response.json({ ...wd, name: "Current", description: "Fresh description" }));
  expect(await screen.findByLabelText(t("workflowName"))).toHaveProperty("value", "Current");
  expect(screen.getByLabelText(t("workflowDescription"))).toHaveProperty("value", "Fresh description");
});

test("a member sees the workflow list without create or delete controls", async () => {
  mountSettings(<WorkflowsPage />, path => Response.json(
    path === "/api/statuses" ? { statuses: library } :
      path === "/api/projects" ? { projects: [] } : { workflows: [wd] },
  ), "member");
  const workflowRow = within((await screen.findByRole("link", { name: wd.name })).closest("li")!);
  expect(workflowRow.getByText(t("statusTodo"))).toBeTruthy();
  expect(workflowRow.getByText("Review")).toBeTruthy();
  expect(screen.queryByRole("link", { name: t("workflowNew") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("deleteWorkflow", { name: wd.name }) })).toBeNull();
});

test("clearing a handoff omits the old instructions from the replacement", async () => {
  const steps = full.map(item => item.status_key === "review" ?
    { ...item, handler: { type: "member", id: "former" }, instructions: "Discard this" } : item);
  const { writes } = edit(steps);
  await screen.findByRole("group", { name: "Review" });
  fireEvent.change(row("Review").getByLabelText(t("workflowHandoff")), { target: { value: "" } });
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(full) } }]));
});

test("removed next and back targets show the localized status name or its missing key", async () => {
  edit(full.map(item => item.status_key === "review"
    ? { ...item, next_status_key: "blocked", back_status_key: "missing" } : item));
  await screen.findByRole("group", { name: "Review" });
  fireEvent.click(screen.getByRole("checkbox", { name: t("statusBlocked") }));
  expect(within(row("Review").getByLabelText(t("workflowNext"))).getByRole("option", {
    name: t("workflowMissingTarget", { name: t("statusBlocked") }),
  })).toHaveProperty("disabled", true);
  expect(within(row("Review").getByLabelText(t("workflowBack"))).getByRole("option", {
    name: t("workflowMissingTarget", { name: "missing" }),
  })).toHaveProperty("disabled", true);
});

test("project count failure keeps the workflow list visible through retry", async () => {
  let reads = 0;
  let finish!: (response: Response) => void;
  mountSettings(<WorkflowsPage />, path => {
    if (path === "/api/projects") {
      if (++reads === 1) return failure("network", 503);
      return new Promise<Response>(resolve => { finish = resolve; });
    }
    if (path === "/api/statuses") return Response.json({ statuses: library });
    return Response.json({ workflows: [wd] });
  });
  const workflowRow = within((await screen.findByRole("link", { name: wd.name })).closest("li")!);
  await screen.findByRole("alert");
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(workflowRow.getByText(t("workflowProjectCountUnavailable"))).toBeTruthy();
  click(t("retry"));
  await waitFor(() => expect(finish).toBeTypeOf("function"));
  expect(workflowRow.getByRole("link", { name: wd.name }).isConnected).toBe(true);
  finish(Response.json({ projects: [] }));
  expect(await workflowRow.findByText(tdProjectCount(0))).toBeTruthy();
});

test("multiple failed list queries share an error block and retry together", async () => {
  const reads: string[] = [];
  mountSettings(<WorkflowsPage />, path => {
    reads.push(path);
    return failure("network", 503);
  });
  await waitFor(() => expect(reads).toHaveLength(3));
  await screen.findByRole("alert");
  expect(screen.getAllByRole("button", { name: t("retry") })).toHaveLength(1);
  click(t("retry"));
  await waitFor(() => expect(reads.sort()).toEqual([
    "/api/projects", "/api/projects", "/api/statuses", "/api/statuses", "/api/workflows", "/api/workflows",
  ]));
});

test.each([
  ["next_status_key", "workflowNext"],
  ["instructions", "workflowInstructions"],
  ["steps[2].handler_id", "workflowHandoff"],
] as const)("server field %s links to the matching control", async (field, label) => {
  const steps = full.map(item => item.status_key === "review" ? {
    ...item, next_status_key: "done", instructions: "Review this", handler: { type: "member", id: "former" },
  } : item);
  const { writes } = edit(steps, () => failure("validation", 400, { field }));
  await screen.findByRole("group", { name: "Review" });
  click(move("moveUp", "Review"));
  click(t("save"));
  const reordered = [steps[0]!, steps[1]!, steps[3]!, steps[2]!, ...steps.slice(4)];
  const error = await row("Review").findByText(t(field.endsWith("handler_id") ? "errorWorkflowFormerHandler" : "errorValidation"));
  expect(row("Review").getByLabelText(t(label)).getAttribute("aria-describedby")).toBe(error.id);
  expect(writes[0]?.body).toEqual({ name: wd.name, description: "", steps: wireSteps(reordered) });
});

test("bare handler validation falls back to the step list when all members are current", async () => {
  const steps = full.map(item => item.status_key === "review"
    ? { ...item, handler: { type: "member", id: "alice" } } : item);
  const { writes } = edit(steps, () => failure("validation", 400, { field: "handler_id" }));
  await screen.findByRole("group", { name: "Review" });
  click(t("save"));
  await screen.findByText(t("errorValidation"));
  expect(row("Review").queryByRole("alert")).toBeNull();
  expect(writes[0]?.body).toEqual({ name: wd.name, description: "", steps: wireSteps(steps) });
});

test("local name messages distinguish controls and length", async () => {
  const { writes } = edit();
  await screen.findByLabelText(t("workflowName"));
  for (const [name, key] of [
    ["De\tlivery", "workflowNameControl"], [" \t", "workflowNameRequired"], ["a".repeat(65), "workflowNameInvalid"],
  ] as const) {
    fill(t("workflowName"), name);
    click(t("save"));
    const message = t(key);
    expect(message).toBeTypeOf("string");
    expect(screen.getByLabelText(t("workflowName")).getAttribute("aria-describedby"))
      .toBe(screen.getByText(message).id);
  }
  expect(writes).toEqual([]);
});

test("server workflow name validation gives an actionable field message", async () => {
  const { writes } = edit(full, () => failure("validation", 400, { field: "name" }));
  await screen.findByLabelText(t("workflowName"));
  click(t("save"));
  const error = await screen.findByText(t("errorNameUnavailable"));
  expect(screen.getByLabelText(t("workflowName")).getAttribute("aria-describedby")).toBe(error.id);
  expect(writes[0]?.body).toEqual({ name: wd.name, description: "", steps: wireSteps(full) });
});

test("unsupported legacy handoffs receive a specific save error", async () => {
  const steps = full.map(item => item.status_key === "review"
    ? { ...item, handler: { type: "agent", id: "agent-id" } } : item);
  const { writes } = edit(steps, () => failure("not_supported_yet", 400));
  await screen.findByRole("group", { name: "Review" });
  click(t("save"));
  await screen.findByText(t("errorWorkflowUnsupportedHandoff"));
  expect(writes[0]?.body).toEqual({ name: wd.name, description: "", steps: wireSteps(steps) });
});

test.each(["member", "owner"] as const)("workflow details after a member lookup failure for %s", async role => {
  let memberReads = 0;
  const steps = full.map(item => item.status_key === "review"
    ? { ...item, handler: { type: "member", id: "alice" } } : item);
  mountSettings(<WorkflowEditor id="flow" />, path => {
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") {
      return ++memberReads === 1 ? failure("request_failed", 503) : Response.json({ members: [alice] });
    }
    return Response.json(workflow(steps));
  }, role);

  const retry = await screen.findByRole("button", { name: t("retry") });
  if (role === "member") {
    expect(screen.getByText(t("workflowMemberNamesUnavailable"))).toBeTruthy();
    expect(screen.getByText(t("workflowFormerMember"))).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
  } else {
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByText(t("workflowFormerMember"))).toBeNull();
  }
  fireEvent.click(retry);
  if (role === "member") {
    await screen.findByText("Alice");
    expect(screen.queryByText(t("workflowMemberNamesUnavailable"))).toBeNull();
  } else {
    await screen.findByLabelText(t("workflowName"));
  }
  expect(memberReads).toBe(2);
});

test("a read-only workflow keeps known member names after a background lookup fails", async () => {
  let fail = false;
  const steps = full.map(item => item.status_key === "review"
    ? { ...item, handler: { type: "member", id: "alice" } } : item);
  const { client } = mountSettings(<WorkflowEditor id="flow" />, path => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/members") return fail ? failure("request_failed", 503) : Response.json({ members: [alice] });
    return Response.json(workflow(steps));
  }, "member");

  await screen.findByText("Alice");
  fail = true;
  await act(async () => client.invalidateQueries({ queryKey: workKeys.members(workspace.id), exact: true }));
  await screen.findByText(t("workflowMemberNamesUnavailable"));
  expect(screen.getByText("Alice")).toBeTruthy();
  expect(screen.queryByText(t("workflowFormerMember"))).toBeNull();
});

test("workflow steps preserve the selected archived agent and offer only active agents for new handoffs", async () => {
  const steps = full.map(item => item.status_key === "doing" ? { ...item,
    handler: { type: "agent", id: archivedAgent.id }, instructions: "Keep this",
  } : item);
  const { writes } = edit(steps);
  const archivedLabel = t("agentArchivedName", { name: archivedAgent.name });
  await screen.findByRole("group", { name: "Doing" });
  const archived = await row("Doing").findByRole("option", { name: archivedLabel });
  expect(archived).toHaveProperty("disabled", true);
  expect(archived).toHaveProperty("selected", true);
  expect(row("Review").queryByRole("option", { name: archivedLabel })).toBeNull();
  const reviewPicker = row("Review").getByLabelText(t("workflowHandoff"));
  expect(within(reviewPicker).getByRole("group", { name: t("actorMembers") })).toBeTruthy();
  expect(within(reviewPicker).getByRole("group", { name: t("agents") })).toBeTruthy();
  fireEvent.change(reviewPicker, { target: { value: `agent:${activeAgent.id}` } });
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ method: "PUT", path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(steps.map(item => item.status_key === "review" ?
      { ...item, handler: { type: "agent", id: activeAgent.id } } : item)) },
  }]));
});

test("archiving a new workflow handler requires another selection before saving", async () => {
  const { client, writes } = edit();
  const review = await screen.findByRole("group", { name: "Review" });
  const picker = within(review).getByRole("combobox", { name: t("workflowHandoff") });
  await within(picker).findByRole("option", { name: activeAgent.name });
  fireEvent.change(picker, { target: { value: `agent:${activeAgent.id}` } });
  await act(async () => {
    client.setQueryData(workKeys.agents(workspace.id, true),
      AgentListSchema.parse({ agents: [{ ...activeAgent, archived_at: archivedAgent.archived_at }] }));
  });
  expect(await row("Review").findByText(t("workflowArchivedNewHandler"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("save") })).toHaveProperty("disabled", true);
  expect(writes).toEqual([]);
  fireEvent.change(picker, { target: { value: "" } });
  click(t("save"));
  await waitFor(() => expect(writes).toHaveLength(1));
});

test("workflow agent lookup failure can be retried and leaves ordinary edits available", async () => {
  let fail = true;
  const { writes } = mountSettings(<WorkflowEditor id="flow" />, (path, method) => {
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") return Response.json({ members: [alice] });
    if (path === "/api/agents") return fail ? failure("network", 503) : Response.json({ agents: [activeAgent] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    return Response.json(method === "GET" ? wd : { ...wd, name: "Updated workflow" });
  });
  await screen.findByText(t("errorNetwork"));
  fill(t("workflowName"), "Updated workflow");
  fail = false;
  click(t("retry"));
  await row("Review").findByRole("option", { name: activeAgent.name });
  click(t("save"));
  await waitFor(() => expect(writes[0]?.body).toMatchObject({ name: "Updated workflow" }));
});

test("workflow editor unlocks squad handlers on non-terminal steps including in_review and displays archived squads gracefully", async () => {
  const withInReview = [
    ...library,
    status("in_review", "In Review", "started", 3, true),
  ];
  const steps: WireStep[] = [
    step("backlog", 0),
    step("todo", 1),
    { ...step("doing", 2, { type: "squad", id: archivedSquad.id }), instructions: "Historical squad step" },
    step("in_review", 3),
    step("done", 4),
    step("cancelled", 5),
  ];
  const { writes } = mountSettings(<WorkflowEditor id="flow" />, (path, method) => {
    if (path === "/api/statuses") return Response.json({ statuses: withInReview });
    if (path === "/api/members") return Response.json({ members: [alice] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    if (path === "/api/squads") return Response.json({ squads: [activeSquad, archivedSquad, inactiveLeaderSquad] });
    return Response.json(method === "GET" ? workflow(steps) : workflow(steps));
  });

  await screen.findByRole("group", { name: t("statusInReview") });
  const archivedLabel = t("squadArchivedName", { name: archivedSquad.name });
  const doingArchived = await row("Doing").findByRole("option", { name: archivedLabel });
  expect(doingArchived).toHaveProperty("disabled", true);
  expect(doingArchived).toHaveProperty("selected", true);

  const reviewPicker = row(t("statusInReview")).getByLabelText(t("workflowHandoff"));
  const activeSquadLabel = t("squadOptionLabel", { name: activeSquad.name });
  expect(within(reviewPicker).getByRole("group", { name: t("actorSquads") })).toBeTruthy();
  expect(within(reviewPicker).getByRole("option", { name: activeSquadLabel })).toBeTruthy();
  expect(within(reviewPicker).queryByRole("option", { name: archivedLabel })).toBeNull();
  expect(within(reviewPicker).queryByRole("option", {
    name: t("squadOptionLabel", { name: inactiveLeaderSquad.name }),
  })).toBeNull();

  fireEvent.change(reviewPicker, { target: { value: `squad:${activeSquad.id}` } });
  fireEvent.change(row(t("statusInReview")).getByLabelText(t("workflowInstructions")), {
    target: { value: "Review PR carefully" },
  });
  click(t("save"));

  const expected = steps.map(item => item.status_key === "in_review"
    ? { ...item, handler: { type: "squad", id: activeSquad.id }, instructions: "Review PR carefully" }
    : item);
  await waitFor(() => expect(writes).toEqual([{
    method: "PUT",
    path: "/api/workflows/flow",
    body: { name: wd.name, description: "", steps: wireSteps(expected) },
  }]));
});

test("archiving a newly selected squad workflow handler blocks saving until changed", async () => {
  const { client, writes } = edit();
  const review = await screen.findByRole("group", { name: "Review" });
  const picker = within(review).getByRole("combobox", { name: t("workflowHandoff") });
  await within(picker).findByRole("option", { name: t("squadOptionLabel", { name: activeSquad.name }) });
  fireEvent.change(picker, { target: { value: `squad:${activeSquad.id}` } });
  await act(async () => {
    client.setQueryData(workKeys.squads(workspace.id, true),
      SquadListSchema.parse({ squads: [{ ...activeSquad, archived_at: squadTime }] }));
  });
  expect(await row("Review").findByText(t("workflowArchivedNewSquadHandler"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("save") })).toHaveProperty("disabled", true);
  expect(writes).toEqual([]);
  fireEvent.change(picker, { target: { value: "" } });
  click(t("save"));
  await waitFor(() => expect(writes).toHaveLength(1));
});

test("ReadonlyWorkflow displays human review gate badge and criteria for non-admin members", async () => {
  const steps = full.map(item => (
    item.status_key === "review"
      ? {
        ...item,
        requires_review: true,
        handler: { type: "member", id: "alice" },
        instructions: "Confirm tests pass and migrations are backwards compatible.",
      }
      : item
  ));
  mountSettings(<WorkflowEditor id="flow" />, path => {
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/members") return Response.json({ members: [alice] });
    return Response.json(workflow(steps));
  }, "member");

  expect(await screen.findByText(t("workflowReviewGateBadge"))).toBeTruthy();
  expect(screen.getByText(t("reviewStepCriteria"))).toBeTruthy();
  expect(screen.getByText("Confirm tests pass and migrations are backwards compatible.")).toBeTruthy();
});
