import {
  AgentListSchema, IssueDetailSchema, SquadListSchema, type Workspace,
} from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { HandoffConfirm } from "../issues/handoff-confirm";
import { assigneeActivityText } from "../issues/issue-display";
import { IssueFilters } from "../issues/issue-filters";
import { IssueSidebar } from "../issues/issue-sidebar";
import { AppShell } from "../layout/app-shell";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, archivedAgent, click, workspace } from "../test-support";
import { SquadDetailPage } from "./squad-detail-page";
import { SquadsPage } from "./squads-page";

const timestamp = "2026-11-27T00:00:00Z";
const secondActiveAgent = {
  ...activeAgent,
  id: "agent-beta",
  name: "Review Bot",
};
const aliceMember = { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" as const };
const bobMember = { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" as const };

const activeSquad = {
  id: "squad-1",
  workspace_id: workspace.id,
  name: "Platform",
  description: "Backend & infra collaboration",
  instructions: "Coordinate API and schema changes.",
  mode: "leader_dispatch",
  leader_agent_id: activeAgent.id,
  members: [
    { member_type: "agent", member_id: activeAgent.id, role: "Tech Lead", position: 0, is_leader: true, created_at: timestamp },
    { member_type: "agent", member_id: secondActiveAgent.id, role: "Code Reviewer", position: 1, is_leader: false, created_at: timestamp },
    { member_type: "member", member_id: bobMember.user_id, role: "Product Owner", position: 2, is_leader: false, created_at: timestamp },
  ],
  created_by: "alice",
  archived_at: null as string | null,
  created_at: timestamp,
  updated_at: timestamp,
};

const directSquad = {
  ...activeSquad,
  id: "squad-2",
  name: "Frontend",
  description: "UI delivery",
  mode: "direct_handoff",
  members: [
    { member_type: "agent", member_id: activeAgent.id, role: "Lead", position: 0, is_leader: true, created_at: timestamp },
  ],
};

const archivedSquad = {
  ...activeSquad,
  id: "squad-archived",
  name: "Legacy Ops",
  description: "Retired ops squad",
  archived_at: timestamp,
};

const inactiveLeaderSquad = {
  ...activeSquad,
  id: "squad-inactive-leader",
  name: "Orphaned Squad",
  leader_agent_id: archivedAgent.id,
  members: [
    { member_type: "agent", member_id: archivedAgent.id, role: "Former Lead", position: 0, is_leader: true, created_at: timestamp },
  ],
};

function mountSquads(
  children: ReactNode,
  respond?: (path: string, method: string, body: unknown) => Response | Promise<Response> | undefined,
  role: Workspace["role"] = "owner",
) {
  return mountSettings(children, (path, method, body) => {
    const custom = respond?.(path, method, body);
    if (custom) return custom;
    if (method !== "GET") return failure("unexpected", 500);
    if (path === "/api/squads") return Response.json({ squads: [activeSquad, directSquad, archivedSquad] });
    if (path === `/api/squads/${activeSquad.id}`) return Response.json({ squad: activeSquad });
    if (path === `/api/squads/${inactiveLeaderSquad.id}`) return Response.json({ squad: inactiveLeaderSquad });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, secondActiveAgent, archivedAgent] });
    if (path === "/api/members") return Response.json({ members: [aliceMember, bobMember] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/workflows") return Response.json({ workflows: [] });
    return failure("not_found", 404);
  }, role);
}

test("SquadsPage lists active squads, toggles archived squads, and creates a squad", async () => {
  const { writes, navigation } = mountSquads(<SquadsPage />, (path, method) => {
    if (path === "/api/squads" && method === "POST") {
      return Response.json({ squad: { ...directSquad, id: "squad-new", name: "Release Squad" } }, { status: 201 });
    }
  });

  const platformCard = (await screen.findByRole("link", { name: "Platform" })).closest("article")!;
  expect(within(platformCard).getByRole("link", { name: "Platform" }).getAttribute("href")).toBe("/acme-inc/squads/squad-1");
  expect(within(platformCard).getByText(t("squadModeLeaderDispatch"))).toBeTruthy();
  expect(within(platformCard).getByText(activeAgent.name)).toBeTruthy();
  expect(within(platformCard).getByText(t("squadMemberCount", { count: 3 }))).toBeTruthy();
  expect(within(platformCard).getByText(activeSquad.description)).toBeTruthy();
  expect(await within(platformCard).findByText(aliceMember.name)).toBeTruthy();
  expect(platformCard.querySelectorAll("[data-avatar-source]").length).toBeGreaterThanOrEqual(5);
  expect(screen.getByRole("link", { name: "Frontend" })).toBeTruthy();
  expect(screen.queryByText(archivedSquad.name)).toBeNull();

  // Mode filter narrows active cards cleanly.
  const modeGroup = screen.getByRole("group", { name: t("squadModeFilter") });
  fireEvent.click(within(modeGroup).getByRole("button", { name: t("squadModeDirectHandoff") }));
  expect(screen.queryByRole("link", { name: "Platform" })).toBeNull();
  expect(screen.getByRole("link", { name: "Frontend" })).toBeTruthy();
  fireEvent.click(within(modeGroup).getByRole("button", { name: t("squadModeAll") }));
  expect(screen.getByRole("link", { name: "Platform" })).toBeTruthy();

  click(t("squadArchived"));
  const archivedCard = screen.getByRole("link", { name: "Legacy Ops" }).closest("article")!;
  expect(within(archivedCard).getByText(t("squadArchived"))).toBeTruthy();
  expect(screen.queryByText(activeSquad.name)).toBeNull();
  click(t("squadActive"));
  expect(screen.getByText(activeSquad.name)).toBeTruthy();

  click(t("squadCreate"));
  const dialog = within(screen.getByRole("dialog", { name: t("squadCreate") }));
  fireEvent.change(dialog.getByLabelText(t("squadName")), { target: { value: "  Release Squad  " } });
  fireEvent.change(dialog.getByLabelText(t("squadDescription")), { target: { value: "Handles releases" } });
  fireEvent.change(dialog.getByLabelText(t("squadInstructions")), { target: { value: "Ship safely" } });
  fireEvent.click(dialog.getByRole("radio", { name: new RegExp(t("squadModeDirectHandoff"), "u") }));
  expect(dialog.getByText(t("squadCapRulesHint"))).toBeTruthy();

  fireEvent.change(dialog.getByLabelText(t("squadLeader")), { target: { value: activeAgent.id } });
  expect(dialog.getByRole("button", {
    name: t("squadMemberRemoveNamed", { name: activeAgent.name }),
  })).toHaveProperty("disabled", true);
  fireEvent.change(dialog.getByLabelText(t("squadMemberRoleNamed", { name: activeAgent.name })), {
    target: { value: "Release Lead" },
  });

  await dialog.findByRole("option", { name: bobMember.name });
  fireEvent.change(dialog.getByLabelText(t("squadMemberSelect")), { target: { value: `member:${bobMember.user_id}` } });
  fireEvent.click(dialog.getByRole("button", { name: t("squadMemberAdd") }));
  fireEvent.change(dialog.getByLabelText(t("squadMemberRoleNamed", { name: bobMember.name })), {
    target: { value: "Approver" },
  });

  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/squads/squad-new"));
  expect(writes).toEqual([{
    path: "/api/squads",
    method: "POST",
    body: {
      name: "Release Squad",
      description: "Handles releases",
      instructions: "Ship safely",
      mode: "direct_handoff",
      leader_agent_id: activeAgent.id,
      members: [
        { member_type: "agent", member_id: activeAgent.id, role: "Release Lead" },
        { member_type: "member", member_id: bobMember.user_id, role: "Approver" },
      ],
    },
  }]);
});

test("an empty squad list offers exactly one create action, inside the empty state", async () => {
  mountSquads(<SquadsPage />, (path, method) => path === "/api/squads" && method === "GET" ? Response.json({ squads: [] }) : undefined);
  expect(await screen.findByText(t("squadActiveEmpty"))).toBeTruthy();
  expect(screen.getAllByRole("button", { name: t("squadCreate") })).toHaveLength(1);
  click(t("squadCreate"));
  expect(screen.getByRole("dialog", { name: t("squadCreate") })).toBeTruthy();
});

test("SquadDetailPage edits fields, switches mode, protects current leader until changed, and saves", async () => {
  let stored = activeSquad;
  const { writes } = mountSquads(<SquadDetailPage id={activeSquad.id} />, (path, method, body) => {
    if (path === `/api/squads/${activeSquad.id}` && method === "PATCH" && body && typeof body === "object") {
      stored = { ...stored, ...(body as Partial<typeof stored>) };
      return Response.json({ squad: stored });
    }
    if (path === `/api/squads/${activeSquad.id}` && method === "GET") {
      return Response.json({ squad: stored });
    }
  });

  await screen.findByRole("heading", { name: activeSquad.name });
  // Org roster shows leader and teammates before opening edit dialog.
  expect(screen.getByText("Tech Lead")).toBeTruthy();
  expect(screen.getByText("Code Reviewer")).toBeTruthy();
  expect(screen.getByText("Product Owner")).toBeTruthy();

  click(t("squadEdit"));
  const dialog = within(screen.getByRole("dialog", { name: t("squadEdit") }));
  const leaderRemove = dialog.getByRole("button", {
    name: t("squadMemberRemoveNamed", { name: activeAgent.name }),
  });
  expect(leaderRemove).toHaveProperty("disabled", true);
  expect(dialog.getByText(t("squadLeaderProtectedHint"))).toBeTruthy();

  fireEvent.change(dialog.getByLabelText(t("squadName")), { target: { value: "Platform Core" } });
  fireEvent.click(dialog.getByRole("radio", { name: new RegExp(t("squadModeDirectHandoff"), "u") }));
  fireEvent.change(dialog.getByLabelText(t("squadLeader")), { target: { value: secondActiveAgent.id } });

  expect(dialog.getByRole("button", {
    name: t("squadMemberRemoveNamed", { name: secondActiveAgent.name }),
  })).toHaveProperty("disabled", true);
  const formerLeaderRemove = dialog.getByRole("button", {
    name: t("squadMemberRemoveNamed", { name: activeAgent.name }),
  });
  expect(formerLeaderRemove).toHaveProperty("disabled", false);
  fireEvent.click(formerLeaderRemove);

  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await screen.findByText(t("saved"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([{
    path: `/api/squads/${activeSquad.id}`,
    method: "PATCH",
    body: {
      name: "Platform Core",
      description: activeSquad.description,
      instructions: activeSquad.instructions,
      mode: "direct_handoff",
      leader_agent_id: secondActiveAgent.id,
      members: [
        { member_type: "agent", member_id: secondActiveAgent.id, role: "Code Reviewer" },
        { member_type: "member", member_id: bobMember.user_id, role: "Product Owner" },
      ],
    },
  }]);
});

test("SquadDetailPage roster tags each agent with the engine of its bound runtime", async () => {
  const runtime = (id: string, cliKind: string) => ({
    id, workspace_id: workspace.id, owner_user_id: "alice", machine_id: `machine-${id}`, machine_name: `Box ${id}`,
    cli_kind: cliKind, cli_version: "1.0.0", max_concurrency: 1, boot_id: "boot", generation: 1,
    last_heartbeat_at: timestamp, created_at: timestamp, updated_at: timestamp, online: true,
  });
  mountSquads(<SquadDetailPage id={activeSquad.id} />, path => {
    if (path === "/api/agents") {
      return Response.json({ agents: [{ ...activeAgent, runtime_id: "claude" }, { ...secondActiveAgent, runtime_id: "codex" }, archivedAgent] });
    }
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime("claude", "claude"), runtime("codex", "codex")] });
  });
  const card = (name: string) => screen.getByRole("link", { name }).parentElement!;
  await waitFor(() => expect(within(card(activeAgent.name)).getByText("Claude Code").className).toContain("text-warning-ink"));
  expect(within(card(secondActiveAgent.name)).getByText("Codex").className).toContain("text-success-ink");
  expect(within(card(secondActiveAgent.name)).queryByText("1.0.0")).toBeNull();
});

test("SquadDetailPage archives irreversibly with leader transfer confirmation and count feedback", async () => {
  let current = activeSquad;
  const { writes } = mountSquads(<SquadDetailPage id={activeSquad.id} />, (path, method) => {
    if (path === `/api/squads/${activeSquad.id}/archive` && method === "POST") {
      current = { ...activeSquad, archived_at: timestamp };
      return Response.json({ squad: current, transferred_issues: 4, transferred_workflow_steps: 2 });
    }
    if (path === `/api/squads/${activeSquad.id}` && method === "GET") {
      return Response.json({ squad: current });
    }
  }, "admin");

  await screen.findByRole("heading", { name: activeSquad.name });
  click(t("squadArchive"));
  const dialog = within(screen.getByRole("dialog", { name: t("squadConfirmArchive") }));
  expect(dialog.getByText(t("squadArchiveIrreversible"))).toBeTruthy();
  expect(dialog.getByText(t("squadArchiveTransferLeader", { leader: activeAgent.name }))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toEqual([]);

  click(t("squadArchive"));
  click(t("squadConfirmArchive"));
  await screen.findByText(t("squadArchiveSuccess", { issues: 4, steps: 2 }));
  expect(screen.getByText(t("squadArchived"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("squadArchive") })).toBeNull();
  expect(writes).toEqual([{ path: `/api/squads/${activeSquad.id}/archive`, method: "POST", body: undefined }]);
});

test("SquadDetailPage explains assignee clearing when archiving a squad whose leader is already archived", async () => {
  mountSquads(<SquadDetailPage id={inactiveLeaderSquad.id} />);
  await screen.findByRole("heading", { name: inactiveLeaderSquad.name });
  expect(screen.getByText(t("squadLeaderArchivedWarning"))).toBeTruthy();
  click(t("squadArchive"));
  const dialog = within(screen.getByRole("dialog", { name: t("squadConfirmArchive") }));
  expect(dialog.getByText(t("squadArchiveTransferClear"))).toBeTruthy();
});

test("workspace members get read-only SquadsPage and SquadDetailPage without write controls", async () => {
  mountSquads(<><SquadsPage /><SquadDetailPage id={activeSquad.id} /></>, undefined, "member");
  await screen.findByRole("link", { name: activeSquad.name });
  await screen.findByRole("heading", { name: activeSquad.name });
  expect(screen.getByText("Tech Lead")).toBeTruthy();
  expect(screen.getByText("Product Owner")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("squadCreate") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("squadArchive") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("save") })).toBeNull();
});

test("IssueSidebar assigns active squads, displays squad badge, and shows archived squad fallback", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const parsedAgents = AgentListSchema.parse({ agents: [activeAgent, secondActiveAgent, archivedAgent] }).agents;
  const parsedSquads = SquadListSchema.parse({
    squads: [activeSquad, archivedSquad, inactiveLeaderSquad],
  }).squads;
  const issue = IssueDetailSchema.parse({
    id: "issue-1", number: 1, identifier: "ACM-1", title: "Ship squads", description: "",
    status_key: "todo", priority: "none", assignee: { type: "squad", id: archivedSquad.id },
    creator: { type: "member", id: aliceMember.user_id }, project_id: null, parent_id: null,
    start_date: null, due_date: null, position: 0, revision: 1, created_at: timestamp, updated_at: timestamp,
    sub_issue_count: 0, sub_issue_done_count: 0, attachments: [],
  });

  mountSquads(
    <IssueSidebar issue={issue} statuses={[{ key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#123456" }]}
      members={[{ userId: aliceMember.user_id, name: aliceMember.name, email: aliceMember.email, avatar: "", role: "owner" }]}
      agents={parsedAgents} squads={parsedSquads} projects={[]} membersReady projectsReady
      lookupFeedback={null} apiBase="" save={save} />,
  );

  const picker = screen.getByRole("button", { name: t("issueAssignee") });
  expect(picker.textContent).toContain(t("squadArchivedName", { name: archivedSquad.name }));
  expect(screen.getByText(archivedSquad.name)).toBeTruthy();
  fireEvent.click(picker);
  const menu = within(await screen.findByRole("menu", { name: t("issueAssignee") }));
  const archivedOption = menu.getByRole("menuitemradio", { name: t("squadArchivedName", { name: archivedSquad.name }) });
  expect(archivedOption.getAttribute("aria-checked")).toBe("true");
  expect(archivedOption).toHaveProperty("disabled", true);
  expect(menu.queryByRole("menuitemradio", { name: t("squadOptionLabel", { name: inactiveLeaderSquad.name }) })).toBeNull();
  expect(menu.getByText(t("actorSquads"))).toBeTruthy();
  fireEvent.click(menu.getByRole("menuitemradio", { name: t("squadOptionLabel", { name: activeSquad.name }) }));
  const dialog = await screen.findByRole("dialog", {
    name: t("issueAssignStarts", { name: t("squadOptionLabel", { name: activeSquad.name }) }),
  });
  expect(save).not.toHaveBeenCalled();
  fireEvent.click(within(dialog).getByRole("button", { name: t("issueAssignWithoutStart") }));
  await waitFor(() => expect(save).toHaveBeenCalledWith({ assignee: { type: "squad", id: activeSquad.id }, statusKey: "backlog" }));
});

test("IssueFilters supports squad:<id> filtering, activity text handles squad_archived, and HandoffConfirm renders squad copy", async () => {
  const onChange = vi.fn();
  const parsedSquads = SquadListSchema.parse({ squads: [activeSquad, archivedSquad] }).squads;
  mountSquads(
    <>
      <IssueFilters filters={{}} projects={[]} members={[]} squads={parsedSquads}
        statusKeys={["todo"]} statusName={key => key} onChange={onChange} />
      <HandoffConfirm member="Platform" status="审核中" handlerType="squad" onClose={vi.fn()} onConfirm={vi.fn()} />
    </>,
  );

  fireEvent.click(screen.getByRole("button", { name: t("issueFilterButton") }));
  const menu = await screen.findByRole("dialog", { name: t("issueFilterButton") });
  fireEvent.click(within(menu).getByRole("button", { name: t("issueFilterFacetAssignee") }));
  expect(within(menu).getByRole("button", {
    name: t("squadArchivedName", { name: archivedSquad.name }),
  })).toBeTruthy();
  fireEvent.click(within(menu).getByRole("button", {
    name: t("squadOptionLabel", { name: activeSquad.name }),
  }));
  expect(onChange).toHaveBeenCalledWith({ assignee: `squad:${activeSquad.id}` });

  expect(screen.getByText(t("issueHandoffSquadMove", { squad: "Platform", status: "审核中" }))).toBeTruthy();
  expect(assigneeActivityText({
    actor: "Alice", from: "小队 · Platform", to: "Dispatch Bot", reason: "squad_archived",
  })).toBe(t("issueActivityAssigneeSquadArchived", {
    actor: "Alice", from: "小队 · Platform", to: "Dispatch Bot",
  }));
});

test("AppShell renders unified Workforce, Chats, and Settings navigation links", async () => {
  mountSquads(<AppShell>workspace body</AppShell>);
  expect((await screen.findByRole("link", { name: t("navWorkforce") })).getAttribute("href")).toBe("/acme-inc/agents");
  expect(screen.getByRole("link", { name: t("navChats") }).getAttribute("href")).toBe("/acme-inc/chats");
  expect(screen.getByRole("link", { name: t("settings") }).getAttribute("href")).toBe("/acme-inc/settings");
});

test("roster agents open the quick-chat drawer with that agent suggested, while people and standalone rosters get no button", async () => {
  const standalone = mountSquads(<SquadDetailPage id={activeSquad.id} />);
  await screen.findByRole("link", { name: secondActiveAgent.name });
  expect(screen.queryByRole("button", { name: t("quickChatWithNamedAgent", { name: secondActiveAgent.name }) })).toBeNull();
  standalone.unmount();

  mountSquads(<AppShell><SquadDetailPage id={activeSquad.id} /></AppShell>, path => {
    if (path === "/api/chats") return Response.json({ chats: [], next_cursor: null });
  });
  const chat = await screen.findByRole("button", { name: t("quickChatWithNamedAgent", { name: secondActiveAgent.name }) });
  expect(chat.textContent).toBe(t("quickChatRosterShort"));
  expect(screen.getByRole("button", { name: t("quickChatWithNamedAgent", { name: activeAgent.name }) })).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("quickChatWithNamedAgent", { name: "Bob" }) })).toBeNull();

  fireEvent.click(chat);
  const drawer = await screen.findByRole("region", { name: t("quickChatTitle") });
  const starts = await within(drawer).findAllByRole("button", { name: /^与 .+ 开始对话$/u });
  expect(starts[0]?.getAttribute("aria-label")).toBe(t("chatLaunchpadStartWith", { name: secondActiveAgent.name }));
  expect(within(starts[0]!.closest("li")!).getByText(t("quickChatSuggested"))).toBeTruthy();
  expect(starts).toHaveLength(2);
});

test("supports parallel_review and maker_checker modes across list filter, create/edit form, detail stages, and handoff outcomes", async () => {
  const parallelSquad = {
    ...activeSquad,
    id: "squad-parallel",
    name: "Security Council",
    mode: "parallel_review",
  };
  let makerCheckerSquad = {
    ...activeSquad,
    id: "squad-mc",
    name: "Code Factory",
    mode: "maker_checker",
  };

  const { writes, unmount } = mountSquads(<SquadsPage />, (path, method) => {
    if (path === "/api/squads" && method === "GET") {
      return Response.json({ squads: [activeSquad, directSquad, parallelSquad, makerCheckerSquad] });
    }
    if (path === "/api/squads" && method === "POST") {
      return Response.json({ squad: { ...parallelSquad, id: "squad-created", name: "Audit Panel" } }, { status: 201 });
    }
  });

  await screen.findByRole("link", { name: "Security Council" });
  expect(screen.getByRole("link", { name: "Code Factory" })).toBeTruthy();

  const modeGroup = screen.getByRole("group", { name: t("squadModeFilter") });
  fireEvent.click(within(modeGroup).getByRole("button", { name: t("squadModeParallelReview") }));
  expect(screen.getByRole("link", { name: "Security Council" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Code Factory" })).toBeNull();

  fireEvent.click(within(modeGroup).getByRole("button", { name: t("squadModeMakerChecker") }));
  expect(screen.getByRole("link", { name: "Code Factory" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Security Council" })).toBeNull();

  click(t("squadCreate"));
  const createDialog = within(screen.getByRole("dialog", { name: t("squadCreate") }));
  expect(createDialog.getByText(t("squadModeParallelReviewDesc"))).toBeTruthy();
  expect(createDialog.getByText(t("squadModeMakerCheckerDesc"))).toBeTruthy();
  fireEvent.change(createDialog.getByLabelText(t("squadName")), { target: { value: "Audit Panel" } });
  fireEvent.click(createDialog.getByRole("radio", { name: new RegExp(t("squadModeParallelReview"), "u") }));
  fireEvent.change(createDialog.getByLabelText(t("squadLeader")), { target: { value: activeAgent.id } });
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toMatchObject({ name: "Audit Panel", mode: "parallel_review" });
  unmount();

  const detail = mountSquads(<SquadDetailPage id={makerCheckerSquad.id} />, (path, method) => {
    if (path === `/api/squads/${makerCheckerSquad.id}` && method === "PATCH") {
      makerCheckerSquad = { ...makerCheckerSquad, mode: "parallel_review" };
      return Response.json({ squad: makerCheckerSquad });
    }
    if (path === `/api/squads/${makerCheckerSquad.id}`) return Response.json({ squad: makerCheckerSquad });
  });

  await screen.findByRole("heading", { name: "Code Factory" });
  expect(screen.getByText(t("squadModeMakerChecker"))).toBeTruthy();
  expect(screen.getByText(t("squadDiagramMakerCheckerPill"))).toBeTruthy();
  expect(screen.getByText(t("squadHandoffOutcomeMakerCheckerReview"))).toBeTruthy();
  expect(screen.getByText(t("squadHandoffOutcomeMakerCheckerReturn"))).toBeTruthy();
  expect(screen.getByText(t("squadHandoffOutcomeMakerCheckerPass"))).toBeTruthy();

  click(t("squadEdit"));
  const editDialog = within(screen.getByRole("dialog", { name: t("squadEdit") }));
  expect(editDialog.getByRole("radio", { name: new RegExp(t("squadModeMakerChecker"), "u") })).toHaveProperty("checked", true);
  fireEvent.click(editDialog.getByRole("radio", { name: new RegExp(t("squadModeParallelReview"), "u") }));
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(detail.writes[0]?.body).toMatchObject({ mode: "parallel_review" });
  expect(await screen.findByText(t("squadHandoffOutcomeParallelFanout"))).toBeTruthy();
  expect(screen.getByText(t("squadHandoffOutcomeParallelSynthesis"))).toBeTruthy();
});

test("SquadDetailPage renders compiled member brief previews and quick assign-work dialog", async () => {
  mountSquads(<SquadDetailPage id={activeSquad.id} />, (path, method) => {
    if (path === `/api/squads/${activeSquad.id}/brief-preview` && method === "GET") {
      return Response.json({
        members: [
          {
            member_type: "agent",
            member_id: secondActiveAgent.id,
            name: secondActiveAgent.name,
            role: "Code Reviewer",
            is_leader: false,
            brief_markdown: "# Reviewer Brief\nReview PRs carefully.",
          },
          {
            member_type: "agent",
            member_id: activeAgent.id,
            name: activeAgent.name,
            role: "Tech Lead",
            is_leader: true,
            brief_markdown: "# Leader Brief\nCoordinate the squad.",
          },
        ],
      });
    }
    if (path === "/api/projects") return Response.json({ projects: [] });
    if (path === "/api/statuses") return Response.json({ statuses: [] });
    if (path === "/api/labels") return Response.json({ labels: [] });
    if (path === "/api/agents/workload") return Response.json({ agents: [] });
  });

  await screen.findByRole("heading", { name: activeSquad.name });
  expect(screen.getByRole("heading", { name: t("squadBriefPreviewTitle") })).toBeTruthy();

  const tablist = await screen.findByRole("tablist", { name: t("squadBriefPreviewMemberTabs") });
  const tabs = within(tablist).getAllByRole("tab");
  expect(tabs).toHaveLength(2);
  // Leader tab is sorted first and selected by default.
  expect(tabs[0]?.textContent).toContain(activeAgent.name);
  expect(tabs[0]?.getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tabpanel").textContent).toContain("# Leader Brief");

  // Switching tab updates the compiled Markdown preview.
  fireEvent.click(tabs[1]!);
  expect(tabs[1]?.getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tabpanel").textContent).toContain("# Reviewer Brief");
  expect(screen.getByRole("button", { name: t("squadBriefPreviewCopy") })).toBeTruthy();

  // Clicking "分配工作" opens CreateIssueDialog pre-assigned to this squad.
  click(t("squadAssignWork"));
  const dialog = await screen.findByRole("dialog", { name: t("issueNew") });
  expect((within(dialog).getByLabelText(t("issueAssignee")) as HTMLSelectElement).value).toBe(`squad:${activeSquad.id}`);
});

test("SquadsPage shows overlapping member avatars with +N overflow and creator column", async () => {
  const largeSquad = {
    ...activeSquad,
    id: "squad-large",
    name: "Core Guild",
    created_by: aliceMember.user_id,
    members: [
      { member_type: "agent", member_id: activeAgent.id, role: "Lead", position: 0, is_leader: true, created_at: timestamp },
      { member_type: "agent", member_id: secondActiveAgent.id, role: "Reviewer", position: 1, is_leader: false, created_at: timestamp },
      { member_type: "member", member_id: aliceMember.user_id, role: "Sponsor", position: 2, is_leader: false, created_at: timestamp },
      { member_type: "member", member_id: bobMember.user_id, role: "PM", position: 3, is_leader: false, created_at: timestamp },
      { member_type: "agent", member_id: "agent-gamma", role: "QA", position: 4, is_leader: false, created_at: timestamp },
    ],
  };

  mountSquads(<SquadsPage />, (path, method) => {
    if (path === "/api/squads" && method === "GET") return Response.json({ squads: [largeSquad] });
  });

  const row = (await screen.findByRole("link", { name: "Core Guild" })).closest("article")!;
  expect(await within(row).findByText(aliceMember.name)).toBeTruthy();
  expect(within(row).getByText("+1")).toBeTruthy();
  expect(within(row).getByText(t("squadMemberCount", { count: 5 }))).toBeTruthy();
  expect(row.querySelector('[title*="Alice"]')).toBeTruthy();
});

test("SquadsPage hides admin-only Chief-of-Staff empty-state shortcut from regular members", async () => {
  const { QuickChatProvider } = await import("../platform/quick-chat");
  mountSquads(
    <QuickChatProvider>
      <SquadsPage />
    </QuickChatProvider>,
    path => {
      if (path === "/api/squads") return Response.json({ squads: [] });
    },
    "member",
  );
  expect(await screen.findByText(t("squadActiveEmpty"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^让.+帮你创建$/u })).toBeNull();
});

test("SquadDetailPage renders active task DAG swimlane section when orchestrated graphs exist", async () => {
  mountSquads(<SquadDetailPage id={activeSquad.id} />, (path, method) => {
    if (path === `/api/squads/${activeSquad.id}/active-graph` && method === "GET") {
      return Response.json({
        squad: { id: activeSquad.id, name: activeSquad.name, mode: activeSquad.mode },
        graphs: [
          {
            parent: {
              id: "parent-epic-1",
              identifier: "ACM-88",
              title: "Roll out failover router",
              status_key: "in_progress",
              assignee: { type: "squad", id: activeSquad.id },
            },
            squad: { id: activeSquad.id, name: activeSquad.name, mode: activeSquad.mode },
            nodes: [
              {
                id: "sub-a",
                identifier: "ACM-89",
                title: "Build backend endpoint",
                status_key: "done",
                status_category: "done",
                assignee: { type: "agent", id: activeAgent.id },
                latest_run: {
                  id: "run-a",
                  status: "completed",
                  agent_id: activeAgent.id,
                  route_index: 0,
                  effective_model: "claude-sonnet-4-6",
                  verification_passed: 2,
                  verification_total: 2,
                },
              },
              {
                id: "sub-b",
                identifier: "ACM-90",
                title: "Wire frontend DAG view",
                status_key: "in_progress",
                status_category: "started",
                assignee: { type: "agent", id: secondActiveAgent.id },
                latest_run: {
                  id: "run-b",
                  status: "running",
                  agent_id: secondActiveAgent.id,
                  route_index: 1,
                  effective_model: "gpt-5.4",
                  verification_passed: 0,
                  verification_total: 0,
                },
              },
            ],
            edges: [
              { from_id: "sub-a", to_id: "sub-b", state: "satisfied" },
            ],
          },
        ],
      });
    }
    if (path === "/api/statuses" && method === "GET") {
      return Response.json({
        statuses: [
          { key: "in_progress", name: "In Progress", category: "started", position: 1, is_builtin: true, color: "#3b82f6" },
          { key: "done", name: "Done", category: "done", position: 2, is_builtin: true, color: "#10b981" },
        ],
      });
    }
  });

  await screen.findByRole("heading", { name: activeSquad.name });
  const dagSection = within(await screen.findByRole("region", { name: t("squadActiveDagTitle") }));
  expect(dagSection.getByRole("link", { name: /ACM-88.*Roll out failover router/u }).getAttribute("href"))
    .toBe("/acme-inc/issues/ACM-88");
  expect(dagSection.getByText("Build backend endpoint")).toBeTruthy();
  expect(dagSection.getByText("Wire frontend DAG view")).toBeTruthy();
  expect(dagSection.getByText(t("dagFailoverBadge", { index: 1 }))).toBeTruthy();
});

test("roster uses the server workload even when the member cannot list its runtime", async () => {
  const issue = { id: "issue-1", identifier: "ACME-14", title: "Design review" };
  const workloads = [
    { online: false, active_run_count: 2, issue_count: 1, issues: [issue] },
    { online: true, active_run_count: 0, issue_count: 0, issues: [] },
    { online: false, active_run_count: 0, issue_count: 4, issues: [] },
  ];
  mountSquads(<SquadDetailPage id={activeSquad.id} />, path => {
    if (path === "/api/squads/squad-1") return Response.json({ squad: {
      ...activeSquad, members: activeSquad.members.map((member, index) => ({ ...member, workload: workloads[index] })),
    } });
  }, "member");
  expect(await screen.findByText(t("workloadWorking", { count: 2 }))).toBeTruthy();
  expect(screen.getByText(t("workloadIdle"))).toBeTruthy();
  expect(screen.getByText(t("workloadIssueCount", { count: 4 }))).toBeTruthy();
  expect(screen.getByRole("link", { name: /Design review/u }).getAttribute("href")).toBe("/acme-inc/issues/ACME-14");
});
