import {
  AgentListSchema, IssueDetailSchema, SquadListSchema, type Workspace,
} from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { format, t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { formatSquads, tSquads } from "../i18n/zh-squads";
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
  expect(within(platformCard).getByText(tSquads("squadModeLeaderDispatch"))).toBeTruthy();
  expect(within(platformCard).getByText(activeAgent.name)).toBeTruthy();
  expect(within(platformCard).getByText(formatSquads("squadMemberCount", { count: 3 }))).toBeTruthy();
  expect(within(platformCard).getByText(activeSquad.description)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Frontend" })).toBeTruthy();
  expect(screen.queryByText(archivedSquad.name)).toBeNull();

  // Mode filter narrows active cards cleanly.
  const modeGroup = screen.getByRole("group", { name: tSquads("squadModeFilter") });
  fireEvent.click(within(modeGroup).getByRole("button", { name: tSquads("squadModeDirectHandoff") }));
  expect(screen.queryByRole("link", { name: "Platform" })).toBeNull();
  expect(screen.getByRole("link", { name: "Frontend" })).toBeTruthy();
  fireEvent.click(within(modeGroup).getByRole("button", { name: tSquads("squadModeAll") }));
  expect(screen.getByRole("link", { name: "Platform" })).toBeTruthy();

  click(tSquads("squadArchived"));
  const archivedCard = screen.getByRole("link", { name: "Legacy Ops" }).closest("article")!;
  expect(within(archivedCard).getByText(tSquads("squadArchived"))).toBeTruthy();
  expect(screen.queryByText(activeSquad.name)).toBeNull();
  click(tSquads("squadActive"));
  expect(screen.getByText(activeSquad.name)).toBeTruthy();

  click(tSquads("squadCreate"));
  const dialog = within(screen.getByRole("dialog", { name: tSquads("squadCreate") }));
  fireEvent.change(dialog.getByLabelText(tSquads("squadName")), { target: { value: "  Release Squad  " } });
  fireEvent.change(dialog.getByLabelText(tSquads("squadDescription")), { target: { value: "Handles releases" } });
  fireEvent.change(dialog.getByLabelText(tSquads("squadInstructions")), { target: { value: "Ship safely" } });
  fireEvent.click(dialog.getByRole("radio", { name: new RegExp(tSquads("squadModeDirectHandoff"), "u") }));
  expect(dialog.getByText(tSquads("squadCapRulesHint"))).toBeTruthy();

  fireEvent.change(dialog.getByLabelText(tSquads("squadLeader")), { target: { value: activeAgent.id } });
  expect(dialog.getByRole("button", {
    name: formatSquads("squadMemberRemoveNamed", { name: activeAgent.name }),
  })).toHaveProperty("disabled", true);
  fireEvent.change(dialog.getByLabelText(formatSquads("squadMemberRoleNamed", { name: activeAgent.name })), {
    target: { value: "Release Lead" },
  });

  await dialog.findByRole("option", { name: bobMember.name });
  fireEvent.change(dialog.getByLabelText(tSquads("squadMemberSelect")), { target: { value: `member:${bobMember.user_id}` } });
  fireEvent.click(dialog.getByRole("button", { name: tSquads("squadMemberAdd") }));
  fireEvent.change(dialog.getByLabelText(formatSquads("squadMemberRoleNamed", { name: bobMember.name })), {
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
  expect(await screen.findByText(tSquads("squadActiveEmpty"))).toBeTruthy();
  expect(screen.getAllByRole("button", { name: tSquads("squadCreate") })).toHaveLength(1);
  click(tSquads("squadCreate"));
  expect(screen.getByRole("dialog", { name: tSquads("squadCreate") })).toBeTruthy();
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

  click(tSquads("squadEdit"));
  const dialog = within(screen.getByRole("dialog", { name: tSquads("squadEdit") }));
  const leaderRemove = dialog.getByRole("button", {
    name: formatSquads("squadMemberRemoveNamed", { name: activeAgent.name }),
  });
  expect(leaderRemove).toHaveProperty("disabled", true);
  expect(dialog.getByText(tSquads("squadLeaderProtectedHint"))).toBeTruthy();

  fireEvent.change(dialog.getByLabelText(tSquads("squadName")), { target: { value: "Platform Core" } });
  fireEvent.click(dialog.getByRole("radio", { name: new RegExp(tSquads("squadModeDirectHandoff"), "u") }));
  fireEvent.change(dialog.getByLabelText(tSquads("squadLeader")), { target: { value: secondActiveAgent.id } });

  expect(dialog.getByRole("button", {
    name: formatSquads("squadMemberRemoveNamed", { name: secondActiveAgent.name }),
  })).toHaveProperty("disabled", true);
  const formerLeaderRemove = dialog.getByRole("button", {
    name: formatSquads("squadMemberRemoveNamed", { name: activeAgent.name }),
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
  click(tSquads("squadArchive"));
  const dialog = within(screen.getByRole("dialog", { name: tSquads("squadConfirmArchive") }));
  expect(dialog.getByText(tSquads("squadArchiveIrreversible"))).toBeTruthy();
  expect(dialog.getByText(formatSquads("squadArchiveTransferLeader", { leader: activeAgent.name }))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toEqual([]);

  click(tSquads("squadArchive"));
  click(tSquads("squadConfirmArchive"));
  await screen.findByText(formatSquads("squadArchiveSuccess", { issues: 4, steps: 2 }));
  expect(screen.getByText(tSquads("squadArchived"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: tSquads("squadArchive") })).toBeNull();
  expect(writes).toEqual([{ path: `/api/squads/${activeSquad.id}/archive`, method: "POST", body: undefined }]);
});

test("SquadDetailPage explains assignee clearing when archiving a squad whose leader is already archived", async () => {
  mountSquads(<SquadDetailPage id={inactiveLeaderSquad.id} />);
  await screen.findByRole("heading", { name: inactiveLeaderSquad.name });
  expect(screen.getByText(tSquads("squadLeaderArchivedWarning"))).toBeTruthy();
  click(tSquads("squadArchive"));
  const dialog = within(screen.getByRole("dialog", { name: tSquads("squadConfirmArchive") }));
  expect(dialog.getByText(tSquads("squadArchiveTransferClear"))).toBeTruthy();
});

test("workspace members get read-only SquadsPage and SquadDetailPage without write controls", async () => {
  mountSquads(<><SquadsPage /><SquadDetailPage id={activeSquad.id} /></>, undefined, "member");
  await screen.findByRole("link", { name: activeSquad.name });
  await screen.findByRole("heading", { name: activeSquad.name });
  expect(screen.getByText("Tech Lead")).toBeTruthy();
  expect(screen.getByText("Product Owner")).toBeTruthy();
  expect(screen.queryByRole("button", { name: tSquads("squadCreate") })).toBeNull();
  expect(screen.queryByRole("button", { name: tSquads("squadArchive") })).toBeNull();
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
      members={[{ userId: aliceMember.user_id, name: aliceMember.name, email: aliceMember.email, role: "owner" }]}
      agents={parsedAgents} squads={parsedSquads} projects={[]} membersReady projectsReady
      lookupFeedback={null} apiBase="" save={save} />,
  );

  const picker = screen.getByLabelText(t("issueAssignee"));
  const archivedOption = within(picker).getByRole("option", {
    name: formatSquads("squadArchivedName", { name: archivedSquad.name }),
  });
  expect(archivedOption).toHaveProperty("selected", true);
  expect(archivedOption).toHaveProperty("disabled", true);
  expect(within(picker).queryByRole("option", {
    name: formatSquads("squadOptionLabel", { name: inactiveLeaderSquad.name }),
  })).toBeNull();
  expect(screen.getByText(archivedSquad.name)).toBeTruthy();

  const squadGroup = within(picker).getByRole("group", { name: tSquads("actorSquads") });
  expect(within(squadGroup).getByRole("option", {
    name: formatSquads("squadOptionLabel", { name: activeSquad.name }),
  })).toBeTruthy();

  fireEvent.change(picker, { target: { value: `squad:${activeSquad.id}` } });
  await waitFor(() => expect(save).toHaveBeenCalledWith({ assignee: { type: "squad", id: activeSquad.id } }));
});

test("IssueFilters supports squad:<id> filtering, activity text handles squad_archived, and HandoffConfirm renders squad copy", () => {
  const onChange = vi.fn();
  const parsedSquads = SquadListSchema.parse({ squads: [activeSquad, archivedSquad] }).squads;
  mountSquads(
    <>
      <IssueFilters filters={{}} projects={[]} members={[]} squads={parsedSquads}
        statusKeys={["todo"]} statusName={key => key} onChange={onChange} />
      <HandoffConfirm member="Platform" status="审核中" handlerType="squad" onClose={vi.fn()} onConfirm={vi.fn()} />
    </>,
  );

  const picker = screen.getByLabelText(t("issueAssignee"));
  fireEvent.change(picker, { target: { value: `squad:${activeSquad.id}` } });
  expect(onChange).toHaveBeenCalledWith({ assignee: `squad:${activeSquad.id}` });
  expect(within(picker).getByRole("option", {
    name: formatSquads("squadArchivedName", { name: archivedSquad.name }),
  })).toBeTruthy();

  expect(screen.getByText(formatSquads("issueHandoffSquadMove", { squad: "Platform", status: "审核中" }))).toBeTruthy();
  expect(assigneeActivityText({
    actor: "Alice", from: "小队 · Platform", to: "Dispatch Bot", reason: "squad_archived",
  })).toBe(formatSquads("issueActivityAssigneeSquadArchived", {
    actor: "Alice", from: "小队 · Platform", to: "Dispatch Bot",
  }));
});

test("AppShell renders unified Workforce, Chats, and Settings navigation links", async () => {
  mountSquads(<AppShell>workspace body</AppShell>);
  expect((await screen.findByRole("link", { name: t("navWorkforce") })).getAttribute("href")).toBe("/acme-inc/agents");
  expect(screen.getByRole("link", { name: tSquads("navChats") }).getAttribute("href")).toBe("/acme-inc/chats");
  expect(screen.getByRole("link", { name: t("settings") }).getAttribute("href")).toBe("/acme-inc/settings");
});

test("roster agents open the quick-chat drawer with that agent suggested, while people and standalone rosters get no button", async () => {
  const standalone = mountSquads(<SquadDetailPage id={activeSquad.id} />);
  await screen.findByRole("link", { name: secondActiveAgent.name });
  expect(screen.queryByRole("button", { name: format(tChats("quickChatWithNamedAgent"), { name: secondActiveAgent.name }) })).toBeNull();
  standalone.unmount();

  mountSquads(<AppShell><SquadDetailPage id={activeSquad.id} /></AppShell>, path => {
    if (path === "/api/chats") return Response.json({ chats: [], next_cursor: null });
  });
  const chat = await screen.findByRole("button", { name: format(tChats("quickChatWithNamedAgent"), { name: secondActiveAgent.name }) });
  expect(chat.textContent).toBe(tChats("quickChatRosterShort"));
  expect(screen.getByRole("button", { name: format(tChats("quickChatWithNamedAgent"), { name: activeAgent.name }) })).toBeTruthy();
  expect(screen.queryByRole("button", { name: format(tChats("quickChatWithNamedAgent"), { name: "Bob" }) })).toBeNull();

  fireEvent.click(chat);
  const drawer = screen.getByRole("region", { name: tChats("quickChatTitle") });
  const starts = await within(drawer).findAllByRole("button", { name: /^与 .+ 开始对话$/u });
  expect(starts[0]?.getAttribute("aria-label")).toBe(format(tChats("chatLaunchpadStartWith"), { name: secondActiveAgent.name }));
  expect(within(starts[0]!.closest("li")!).getByText(tChats("quickChatSuggested"))).toBeTruthy();
  expect(starts).toHaveLength(2);
});
