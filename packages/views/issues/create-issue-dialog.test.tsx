import { AgentSchema, paths, ProjectListItemSchema } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { activeAgent, archivedAgent, click, expectFieldError, fill, workspace } from "../test-support";
import AgentCreateIssuePanel from "./agent-create-issue-panel";
import { CreateIssueDialog } from "./create-issue-dialog";
import { IssueBoard, IssuesPage } from "./issues-page";
import { builtinIssueTypes, failure, issue, membersWithoutHandler, mountIssues, project, filterPill, toggleFilter } from "./issue-test-support";

async function open() {
  click(t("issueNew"));
  return screen.findByRole("dialog");
}

function field(dialog: HTMLElement, label: string, value: string) {
  fireEvent.change(within(dialog).getByLabelText(label), { target: { value } });
}

async function openChipMenu(dialog: HTMLElement, label: string) {
  fireEvent.click(within(dialog).getByRole("button", { name: label }));
  return within(dialog).findByRole("menu", { name: label });
}

async function chooseChip(dialog: HTMLElement, label: string, optionId: string) {
  const menu = await openChipMenu(dialog, label);
  const item = await waitFor(() => {
    const found = menu.querySelector<HTMLButtonElement>(`[data-menu-item-id="${optionId}"]`);
    if (!found) throw new Error(`Missing menu option ${optionId} in ${label}`);
    return found;
  });
  fireEvent.click(item);
}

function openMoreFields(dialog: HTMLElement) {
  const button = within(dialog).getByRole("button", { name: t("issueCreateMoreFields") });
  if (button.getAttribute("aria-expanded") !== "true") fireEvent.click(button);
}

test("create requires a trimmed title and announces the default starting step handoff", async () => {
  const { writes } = mountIssues(<IssueBoard projectId={project.id} />, { handoff: "todo" });
  const dialog = await open();
  expect(await within(dialog).findByText(t("issueHandoffCreate", { member: "Alice" }))).toBeTruthy();
  expect(within(dialog).getByRole("button", { name: t("projects") }).textContent).toContain("Atlas");
  fill(t("issueTitle"), "   ");
  click(t("issueCreate"));
  expectFieldError(t("issueTitle"), t("issueTitleRequired"));
  expect(writes).toEqual([]);
});

test("create omits all unchosen fields and shows the confirmed issue", async () => {
  const rows: ReturnType<typeof issue>[] = [];
  const { writes } = mountIssues(<IssuesPage />, {
    issues: rows,
    respond: (url, method) => {
      if (url.pathname === "/api/issues" && method === "POST") {
        const row = issue(1, "todo", { title: "Shipped" });
        rows.push(row);
        return Response.json(row);
      }
    },
  });
  await screen.findByRole("region", { name: t("statusTodo") });
  await open();
  fill(t("issueTitle"), "  Shipped  ");
  click(t("issueCreate"));
  expect(await screen.findByRole("link", { name: "Shipped" })).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: { title: "Shipped" } }]);
});

test("create sends explicit choices and resolved parent, retaining the draft after a failed request", async () => {
  const { writes, reads } = mountIssues(<IssuesPage />, {
    issues: [issue(8)], handoff: "done",
    respond: (_, method) => method === "POST" ? failure("status_not_in_workflow") : undefined,
  });
  const dialog = await open();
  await chooseChip(dialog, t("projects"), project.id);
  await chooseChip(dialog, t("issueStatus"), "done");
  expect(within(dialog).getByText(t("issueHandoffCreate", { member: "Alice" }))).toBeTruthy();
  await chooseChip(dialog, t("issueAssignee"), "member:alice");
  expect(within(dialog).queryByText(t("issueHandoffCreate", { member: "Alice" }))).toBeNull();
  await chooseChip(dialog, t("issuePriority"), "urgent");
  fill(t("issueTitle"), "Draft");
  fill(t("issueDescription"), "  **text**\n");
  openMoreFields(dialog);
  fill(t("issueParent"), "ACM-404");
  click(t("issueCreate"));
  await screen.findByText(t("issueParentMissing"));
  expectFieldError(t("issueParent"), t("issueParentMissing"));
  expect(writes).toEqual([]);
  fill(t("issueParent"), " ACM-8 ");
  click(t("issueCreate"));
  await within(dialog).findByText(t("errorStatusNotInWorkflow"));
  expect(reads.some(url => url.pathname === "/api/issues/ACM-8")).toBe(true);
  expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: {
    title: "Draft", project_id: project.id, status_key: "done", priority: "urgent",
    assignee: { type: "member", id: "alice" }, parent_id: "id-8", description: "  **text**\n",
  } }]);
  await waitFor(() => expect(within(dialog).getByLabelText(t("issueTitle"))).toHaveProperty("value", "Draft"));
});

test("create distinguishes deliberately unassigned and no project from omitted defaults", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(8, "todo", { project_id: project.id })],
    respond: (_, method) => method === "POST" ? Response.json(issue(9)) : undefined,
  });
  const dialog = await open();
  await chooseChip(dialog, t("projects"), "none");
  await chooseChip(dialog, t("issueAssignee"), "none");
  openMoreFields(dialog);
  fill(t("issueParent"), "ACM-8");
  fill(t("issueTitle"), "Independent");
  click(t("issueCreate"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: {
    title: "Independent", project_id: null, assignee: null, parent_id: "id-8",
  } }]));
});

test("create does not preview a handoff to a departed handler", async () => {
  mountIssues(<IssueBoard projectId={project.id} />, { handoff: "todo", respond: membersWithoutHandler });
  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();
  const menu = await openChipMenu(dialog, t("issueAssignee"));
  expect(await within(menu).findByRole("menuitemradio", { name: "Bob" })).toBeTruthy();
  fireEvent.keyDown(within(menu).getByRole("menuitemradio", { name: "Bob" }), { key: "Escape" });
  expect(dialog.querySelector("[aria-live=polite]")?.textContent).toBe("");
});

test("create on the fixed project board sends that project and no other unchosen fields", async () => {
  const { writes } = mountIssues(<IssueBoard projectId={project.id} />, {
    respond: (_, method) => method === "POST" ? Response.json(issue(1, "todo", { project_id: project.id })) : undefined,
  });
  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();
  expect(within(dialog).getByRole("button", { name: t("projects") })).toHaveProperty("disabled", true);
  fill(t("issueTitle"), "Fixed project draft");
  click(t("issueCreate"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: {
    title: "Fixed project draft", project_id: project.id,
  } }]);
});

test.each([true, false])("delegation picks the online chief only when available (%s)", async chiefOnline => {
  const chief = { ...activeAgent, id: "chief", name: "Chief", is_chief_of_staff: true };
  const { writes, navigation } = mountIssues(<IssueBoard projectId={project.id} />, {
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent, chief, archivedAgent] });
      if (url.pathname === "/api/agents/workload") return Response.json({
        agents: [{ agent_id: chief.id, online: chiefOnline, queued: 0, running: 0 }],
      });
      if (url.pathname === "/api/issues/delegate" && method === "POST") {
        return Response.json({ chat_id: "delegated-chat", run_id: "delegated-run" }, { status: 201 });
      }
    },
  });
  const dialog = within(await open());
  fireEvent.click(dialog.getByRole("button", { name: t("issueCreateSwitchToAgent") }));
  const agent = await dialog.findByLabelText("创建任务的智能体");
  await waitFor(() => expect(agent).toHaveProperty("value", chiefOnline ? chief.id : activeAgent.id));
  expect(dialog.getByLabelText(t("projects"))).toHaveProperty("value", project.id);
  fireEvent.change(dialog.getByLabelText("任务要求"), { target: { value: "  Plan the rollout  " } });
  fireEvent.click(dialog.getByRole("button", { name: "发起创建" }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/${workspace.slug}/chats/delegated-chat`));
  expect(writes).toEqual([{ path: "/api/issues/delegate", method: "POST", body: {
    agent_id: chiefOnline ? chief.id : activeAgent.id, project_id: project.id, prompt: "Plan the rollout",
  } }]);
});

test.each(["success", "failure"] as const)("delegation releases its parent after unmount on %s", async result => {
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const onPendingChange = vi.fn();
  const onClose = vi.fn();
  const { writes, navigation, unmount } = mountIssues(
    <AgentCreateIssuePanel agents={[AgentSchema.parse(activeAgent)]} workload={new Map()} projects={[]} feedback={null}
      onClose={onClose} onPendingChange={onPendingChange} />,
    { respond: (url, method) => url.pathname === "/api/issues/delegate" && method === "POST" ? pending : undefined },
  );
  await screen.findByLabelText(t("issueCreateAgentPrompt"));
  fill(t("issueCreateAgentPrompt"), "Plan the rollout");
  click(t("issueCreateAgentSubmit"));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/issues/delegate", method: "POST", body: { agent_id: activeAgent.id, prompt: "Plan the rollout" },
  }));
  unmount();
  expect(onPendingChange.mock.calls).toEqual([[true]]);

  finish(result === "success"
    ? Response.json({ chat_id: "delegated-chat", run_id: "delegated-run" }, { status: 201 })
    : failure("unexpected", 500));
  await waitFor(() => expect(onPendingChange.mock.calls).toEqual([[true], [false]]));
  if (result === "success") {
    expect(onClose).toHaveBeenCalledOnce();
    expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "delegated-chat"));
  } else {
    expect(navigation.push).not.toHaveBeenCalled();
  }
});

test("create groups assignees and sends an active agent without offering archived agents", async () => {
  const { reads, writes } = mountIssues(<IssuesPage />, { respond: (url, method) => {
    if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    if (url.pathname === "/api/issues" && method === "POST") return Response.json(issue(1));
  } });
  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();
  const menu = await openChipMenu(dialog, t("issueAssignee"));
  expect(await within(menu).findByRole("menuitemradio", { name: activeAgent.name })).toBeTruthy();
  expect(within(menu).getByText(t("agents"))).toBeTruthy();
  expect(within(menu).queryByRole("menuitemradio", { name: new RegExp(archivedAgent.name, "u") })).toBeNull();
  expect(within(menu).getByText(t("actorMembers"))).toBeTruthy();
  expect(within(menu).getByRole("menuitemradio", { name: "Alice" })).toBeTruthy();

  fireEvent.click(within(menu).getByRole("menuitemradio", { name: activeAgent.name }));
  expect(within(dialog).getByText(`创建后 ${activeAgent.name} 立即开始`)).toBeTruthy();
  fill(t("issueTitle"), "Assigned to agent");
  click(t("issueCreate"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: {
    title: "Assigned to agent", assignee: { type: "agent", id: activeAgent.id },
  } }]));
  expect(reads.some(url => url.pathname === "/api/agents" && url.searchParams.get("include_archived") === "true")).toBe(true);
});

test.each([false, true])("starts with the supplied assignee and respects a deliberate clear (%s)", async clear => {
  const initialAssignee = { type: "agent", id: activeAgent.id } as const;
  const { writes } = mountIssues(
    <CreateIssueDialog initialAssignee={initialAssignee} projects={[]} statusName={key => key} onClose={() => {}} />,
    { respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues" && method === "POST") return Response.json(issue(1));
    } },
  );
  const dialog = await screen.findByRole("dialog");
  await waitFor(() => expect(within(dialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain(activeAgent.name));
  const menu = await openChipMenu(dialog, t("issueAssignee"));
  expect(within(menu).getByRole("menuitemradio", { name: activeAgent.name, checked: true })).toBeTruthy();
  if (clear) {
    fireEvent.click(menu.querySelector<HTMLButtonElement>('[data-menu-item-id="none"]')!);
  } else {
    fireEvent.keyDown(within(menu).getByRole("menuitemradio", { name: activeAgent.name }), { key: "Escape" });
  }
  fill(t("issueTitle"), "From agent detail");
  click(t("issueCreate"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: {
    title: "From agent detail", assignee: clear ? null : initialAssignee,
  } }]));
});

test("create sends a squad assignee and omits archived squads from the picker", async () => {
  const timestamp = "2026-11-27T00:00:00Z";
  const squad = {
    id: "squad-1", workspace_id: workspace.id, name: "Platform", mode: "direct_handoff",
    leader_agent_id: activeAgent.id, members: [], created_by: "alice",
    archived_at: null, created_at: timestamp, updated_at: timestamp,
  };
  const archivedSquad = { ...squad, id: "squad-2", name: "Retired Squad", archived_at: timestamp };
  const { writes } = mountIssues(<IssuesPage />, { respond: (url, method) => {
    if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (url.pathname === "/api/squads") return Response.json({ squads: [squad, archivedSquad] });
    if (url.pathname === "/api/issues" && method === "POST") return Response.json(issue(1));
  } });
  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();
  const menu = await openChipMenu(dialog, t("issueAssignee"));
  const squadItem = await within(menu).findByRole("menuitemradio", { name: t("squadOptionLabel", { name: squad.name }) });
  expect(squadItem).toBeTruthy();
  expect(within(menu).queryByRole("menuitemradio", { name: /Retired Squad/u })).toBeNull();

  fireEvent.click(squadItem);
  fill(t("issueTitle"), "Assigned to squad");
  click(t("issueCreate"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues", method: "POST", body: {
    title: "Assigned to squad", assignee: { type: "squad", id: squad.id },
  } }]));
});

test("create sends the toggled workspace labels as label_ids", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    respond: (url, method) => url.pathname === "/api/issues" && method === "POST" ? Response.json(issue(1)) : undefined,
  });
  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();
  const menu = await openChipMenu(dialog, t("labels"));
  const uiItem = await within(menu).findByRole("menuitemcheckbox", { name: "UI" });
  const bugItem = within(menu).getByRole("menuitemcheckbox", { name: "Bug" });
  fireEvent.click(uiItem);
  fireEvent.click(bugItem);
  fireEvent.click(uiItem);
  fireEvent.click(uiItem);
  expect(bugItem.getAttribute("aria-checked")).toBe("true");
  fireEvent.keyDown(bugItem, { key: "Escape" });
  fill(t("issueTitle"), "Labelled");
  click(t("issueCreate"));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues", method: "POST", body: { title: "Labelled", label_ids: ["bug", "ui"] },
  }]));
});

test("the create dialog sends multiple prerequisite identifiers", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    respond: (url, method) => url.pathname === "/api/issues" && method === "POST" ? Response.json(issue(9)) : undefined,
  });
  const dialog = await open();
  fill(t("issueTitle"), "Release");
  openMoreFields(dialog);
  fill(t("issueDependencyCreate"), " ACM-2，ACM-3  ACM-4 ");
  click(t("issueCreate"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{
    path: "/api/issues", method: "POST", body: { title: "Release", depends_on: ["ACM-2", "ACM-3", "ACM-4"] },
  }]);
});

test("switching issue type renders dynamic custom fields, validates required fields, prefills assignee and acceptance template, and scopes workflow steps", async () => {
  const configuredTypes = [
    builtinIssueTypes[0]!,
    {
      ...builtinIssueTypes[1]!,
      name: "缺陷",
      default_assignee: { type: "agent", id: activeAgent.id },
      workflow_id: "custom",
      acceptance_template: "- 根因定位清晰\n- 附带回归测试",
      fields: [
        { key: "repro_env", name: "复现环境", kind: "text", required: true, placeholder: "如 macOS / Chrome", options: [] },
        { key: "repro_steps", name: "复现步骤", kind: "textarea", required: false, placeholder: "1. 打开...", options: [] },
        { key: "severity", name: "严重程度", kind: "select", required: true, placeholder: "", options: ["P0", "P1"] },
      ],
    },
    builtinIssueTypes[2]!,
  ];

  const { writes } = mountIssues(<IssuesPage />, {
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issue-types") return Response.json({ issue_types: configuredTypes });
      if (url.pathname === "/api/issues" && method === "POST") {
        return Response.json(issue(12, "todo", { issue_type_key: "bug", title: "Crash on login" }));
      }
    },
  });

  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();

  // Initially on "task": default workflow offers "Review", no custom fields shown.
  const initialStatusMenu = await openChipMenu(dialog, t("issueStatus"));
  expect(within(initialStatusMenu).getByRole("menuitemradio", { name: "Review" })).toBeTruthy();
  fireEvent.keyDown(within(initialStatusMenu).getByRole("menuitemradio", { name: "Review" }), { key: "Escape" });
  expect(within(dialog).queryByLabelText("复现环境")).toBeNull();

  // Switch to "bug": workflow steps narrow to "custom", assignee & acceptance criteria prefill, custom fields render.
  await chooseChip(dialog, t("issueTypeFieldLabel"), "bug");
  const bugStatusMenu = await openChipMenu(dialog, t("issueStatus"));
  expect(within(bugStatusMenu).queryByRole("menuitemradio", { name: "Review" })).toBeNull();
  fireEvent.keyDown(within(bugStatusMenu).getAllByRole("menuitemradio")[0]!, { key: "Escape" });

  await waitFor(() => expect(within(dialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain(activeAgent.name));
  expect((within(dialog).getByLabelText(t("issueTypeCfgAcceptanceLabel")) as HTMLTextAreaElement).value)
    .toBe("- 根因定位清晰\n- 附带回归测试");

  fill(t("issueTitle"), "Crash on login");
  click(t("issueCreate"));

  // Required custom fields block submission with field-level alerts.
  expectFieldError("复现环境", t("issueTypeCfgRequiredField", { name: "复现环境" }));
  expectFieldError("严重程度", t("issueTypeCfgRequiredField", { name: "严重程度" }));
  expect(writes).toEqual([]);

  field(dialog, "复现环境", "macOS 15 / Safari");
  field(dialog, "严重程度", "P0");
  click(t("issueCreate"));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{
    path: "/api/issues",
    method: "POST",
    body: {
      title: "Crash on login",
      assignee: { type: "agent", id: activeAgent.id },
      issue_type_key: "bug",
      custom_fields: { repro_env: "macOS 15 / Safari", severity: "P0" },
      acceptance_criteria: "- 根因定位清晰\n- 附带回归测试",
    },
  }]);
});

test("a manually chosen assignee is preserved when switching issue types", async () => {
  const configuredTypes = [
    builtinIssueTypes[0]!,
    {
      ...builtinIssueTypes[1]!,
      default_assignee: { type: "agent", id: activeAgent.id },
    },
  ];
  const { writes } = mountIssues(<IssuesPage />, {
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issue-types") return Response.json({ issue_types: configuredTypes });
      if (url.pathname === "/api/issues" && method === "POST") return Response.json(issue(15));
    },
  });

  await screen.findByRole("region", { name: t("statusTodo") });
  const dialog = await open();
  await chooseChip(dialog, t("issueAssignee"), "member:alice");
  await chooseChip(dialog, t("issueTypeFieldLabel"), "bug");
  expect(within(dialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain("Alice");

  fill(t("issueTitle"), "Keep manual assignee");
  click(t("issueCreate"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{
    path: "/api/issues",
    method: "POST",
    body: {
      title: "Keep manual assignee",
      assignee: { type: "member", id: "alice" },
      issue_type_key: "bug",
      acceptance_criteria: builtinIssueTypes[1]!.acceptance_template,
    },
  }]);
});

test("board cards show IssueTypeBadge only for non-task types and IssueFilters narrows and clears typeKey", async () => {
  const { reads } = mountIssues(<IssuesPage />, {
    issues: [
      issue(1, "todo", { title: "Plain task" }),
      issue(2, "todo", { title: "Login defect", issue_type_key: "bug" }),
    ],
  });

  const plainCard = (await screen.findByRole("link", { name: "Plain task" })).closest("li")!;
  const bugCard = (await screen.findByRole("link", { name: "Login defect" })).closest("li")!;
  expect(plainCard.querySelector("[data-issue-type]")).toBeNull();
  expect(await waitFor(() => bugCard.querySelector('[data-issue-type="bug"]')?.textContent)).toBe(builtinIssueTypes[1]!.name);

  await toggleFilter("issueTypeFieldLabel", builtinIssueTypes[1]!.name);

  await waitFor(() => expect(reads.some(url => url.searchParams.get("type_key") === "bug")).toBe(true));
  await waitFor(() => expect(screen.queryByRole("link", { name: "Plain task" })).toBeNull());
  expect(screen.getByRole("link", { name: "Login defect" })).toBeTruthy();

  click(t("issueClearFilters"));
  expect(await screen.findByRole("link", { name: "Plain task" })).toBeTruthy();
  expect(filterPill("issueTypeFieldLabel", builtinIssueTypes[1]!.name)).toBeNull();
});

test("creation waits only for unfinished prerequisites", async () => {
  mountIssues(<IssuesPage />, {
    issues: [issue(8, "todo"), issue(9, "done")],
    respond: url => url.pathname === "/api/agents" ? Response.json({ agents: [activeAgent] }) : undefined,
  });
  const dialog = await open();
  await chooseChip(dialog, t("issueAssignee"), `agent:${activeAgent.id}`);
  const starts = `创建后 ${activeAgent.name} 立即开始`;
  expect(within(dialog).getByText(starts)).toBeTruthy();
  openMoreFields(dialog);
  fill(t("issueDependencyCreate"), "ACM-8, ACM-9");
  expect(within(dialog).queryByText(starts)).toBeNull();
  expect(await within(dialog).findByText(`前置任务完成后，${activeAgent.name} 才能开始。`)).toBeTruthy();
  fill(t("issueDependencyCreate"), "ACM-9");
  expect(await within(dialog).findByText(starts)).toBeTruthy();
});

test("composer supports create-more mode, Cmd+Enter submit, expand toggle, and copying parent fields", async () => {
  let nextNum = 20;
  const parentIssue = issue(5, "todo", {
    title: "Parent epic",
    priority: "high",
    assignee: { type: "member", id: "alice" },
    labels: [{ id: "bug", name: "Bug", color: "#ef4444" }],
    project_id: project.id,
  });
  const { writes } = mountIssues(
    <CreateIssueDialog
      initialParent="ACM-5"
      projects={[ProjectListItemSchema.parse(project)]}
      members={[{ userId: "alice", name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }]}
      statusName={key => key}
      onClose={() => {}}
    />,
    {
      issues: [parentIssue],
      respond: (url, method, body) => {
        if (url.pathname === "/api/issues/ACM-5" && method === "GET") return Response.json(parentIssue);
        if (url.pathname === "/api/issues" && method === "POST") {
          const payload = body as { title: string };
          return Response.json(issue(nextNum++, "todo", { title: payload.title }), { status: 201 });
        }
      },
    },
  );

  const dialog = await screen.findByRole("dialog", { name: t("issueNew") });

  // Expand / collapse width toggle.
  fireEvent.click(within(dialog).getByRole("button", { name: t("issueCreateExpand") }));
  expect(within(dialog).getByRole("button", { name: t("issueCreateCollapse") })).toBeTruthy();

  // Copy parent fields copies priority, labels, and assignee from ACM-5.
  const copyBtn = await within(dialog).findByRole("button", { name: t("issueCreateCopyParentFields") });
  fireEvent.click(copyBtn);
  expect(within(dialog).getByRole("button", { name: t("issuePriority") }).textContent).toContain(t("issuePriorityHigh"));
  expect(within(dialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain("Alice");
  expect(within(dialog).getByRole("button", { name: t("labels") }).textContent).toContain("Bug");

  // Enable "继续创建" and submit via Cmd+Enter.
  const toggle = within(dialog).getByRole("switch", { name: t("issueCreateContinue") });
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-checked")).toBe("true");

  const titleInput = within(dialog).getByLabelText(t("issueTitle"));
  fireEvent.change(titleInput, { target: { value: "First batch task" } });
  fireEvent.change(within(dialog).getByLabelText(t("issueDescription")), { target: { value: "Details" } });
  fireEvent.keyDown(titleInput, { key: "Enter", metaKey: true });

  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    path: "/api/issues",
    method: "POST",
    body: {
      title: "First batch task",
      description: "Details",
      priority: "high",
      assignee: { type: "member", id: "alice" },
      label_ids: ["bug"],
      project_id: project.id,
      parent_id: "id-5",
    },
  });

  // Dialog remains open with title/description cleared and priority/assignee preserved.
  expect(await within(dialog).findByText(t("issueCreateCreatedAnother", { identifier: "ACM-20" }))).toBeTruthy();
  expect(titleInput).toHaveProperty("value", "");
  expect(within(dialog).getByLabelText(t("issueDescription"))).toHaveProperty("value", "");
  expect(within(dialog).getByRole("button", { name: t("issuePriority") }).textContent).toContain(t("issuePriorityHigh"));
  expect(within(dialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain("Alice");

  // Clear parent pill.
  fireEvent.click(within(dialog).getByRole("button", { name: t("issueCreateClearParent") }));
  expect(within(dialog).queryByText(t("issueCreateSubtaskOf", { identifier: "ACM-5" }))).toBeNull();
});
