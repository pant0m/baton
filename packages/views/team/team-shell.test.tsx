import { createApiClient, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";
import { AgentDetailPage } from "../agents/agent-detail-page";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { mountSettings } from "../settings/settings-test-support";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, archivedAgent, me, setup, workspace } from "../test-support";
import { MemberDetailPage } from "./member-detail-page";
import { TeamMembersPage } from "./team-members-page";
import { TeamShell, type TeamSection } from "../shared/team-shell";
import { TeamUsagePage } from "./team-usage-page";

const timestamp = new Date().toISOString();
const activeSquad = {
  id: "squad-1", workspace_id: workspace.id, name: "Platform", description: "", instructions: "",
  mode: "leader_dispatch", leader_agent_id: activeAgent.id, members: [],
  created_by: "alice", archived_at: null, created_at: timestamp, updated_at: timestamp,
};
const archivedSquad = { ...activeSquad, id: "squad-2", name: "Old", archived_at: timestamp };
const skill = {
  id: "skill-1", workspace_id: workspace.id, name: "review", description: "Check PRs", source_kind: "manual",
  source_url: "", source_ref: "", created_by: "alice", created_at: timestamp, updated_at: timestamp,
};
const secondSkill = { ...skill, id: "skill-2", name: "release" };
const onlineRuntime = {
  id: "rt-1", workspace_id: workspace.id, owner_user_id: "alice", machine_id: "m-1", machine_name: "Mac Studio",
  cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 4, boot_id: "b-1", generation: 1,
  last_heartbeat_at: timestamp, created_at: timestamp, updated_at: timestamp, online: true,
};
const offlineRuntime = { ...onlineRuntime, id: "rt-2", machine_id: "m-2", machine_name: "Old Box", online: false };

function respondTeam(path: string, runtimes = [onlineRuntime, offlineRuntime]) {
  switch (path) {
    case "/api/agents":
      return Response.json({ agents: [activeAgent, { ...activeAgent, id: "a-2", name: "Helper" }, archivedAgent] });
    case "/api/squads":
      return Response.json({ squads: [activeSquad, archivedSquad] });
    case "/api/members":
      return Response.json({
        members: [
          { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner", created_at: timestamp },
          { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member", created_at: timestamp },
        ],
      });
    case "/api/invites":
      return Response.json({ invites: [] });
    case "/api/skills":
      return Response.json({ skills: [skill] });
    case "/api/runtimes":
      return Response.json({ runtimes });
    case "/api/usage/summary":
      return Response.json({
        range: "30d", scope: "issue",
        totals: { run_count: 0, completed_runs: 0, failed_runs: 0, cancelled_runs: 0, input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 0, cost_usd: null, cost_reported_rows: 0, cost_total_rows: 0 },
        daily: [], by_model: [], by_agent: [],
      });
    case "/api/usage/budget":
      return Response.json({
        configured: false, period: "30d", token_limit: null, cost_usd_limit: null,
        current: { scope: "issue", total_tokens: 0, cost_usd: null, cost_reported_rows: 0, cost_total_rows: 0 },
      });
    default:
      return Response.json({}, { status: 404 });
  }
}

describe("TeamShell", () => {
  test("renders grouped navigation with live counts, emerald online badge, and quick invite link", async () => {
    mountSettings(
      <TeamShell activeSection="agents"><div>Team content</div></TeamShell>,
      path => respondTeam(path),
    );

    const nav = await screen.findByRole("navigation", { name: t("workforceNav") });
    expect(screen.getByText(t("navWorkforce"))).toBeTruthy();
    expect(screen.getByText(t("teamGroupAgents"))).toBeTruthy();
    expect(screen.getByText(t("teamGroupSquadsAndMembers"))).toBeTruthy();
    expect(screen.getByText(t("teamGroupResources"))).toBeTruthy();

    const quickInvite = screen.getByRole("link", { name: t("teamInviteQuick") });
    expect(quickInvite.getAttribute("href")).toBe(paths.members(workspace.slug));

    const agentsLink = within(nav).getByRole("link", { name: t("teamAllAgents") });
    expect(agentsLink.getAttribute("href")).toBe(paths.agents(workspace.slug));
    expect(await within(agentsLink).findByText("2")).toBeTruthy();

    const squadsLink = within(nav).getByRole("link", { name: t("navSquads") });
    expect(squadsLink.getAttribute("href")).toBe(paths.squads(workspace.slug));
    expect(await within(squadsLink).findByText("1")).toBeTruthy();

    const membersLink = within(nav).getByRole("link", { name: t("teamNavMembers") });
    expect(membersLink.getAttribute("href")).toBe(paths.members(workspace.slug));
    expect(await within(membersLink).findByText("2")).toBeTruthy();

    const skillsLink = within(nav).getByRole("link", { name: t("teamNavSkills") });
    expect(skillsLink.getAttribute("href")).toBe(paths.skills(workspace.slug));
    expect(await within(skillsLink).findByText("1")).toBeTruthy();

    const runtimesLink = within(nav).getByRole("link", { name: t("runtimes") });
    expect(runtimesLink.getAttribute("href")).toBe(paths.runtimes(workspace.slug));
    expect(await within(runtimesLink).findByText(t("teamRuntimesOnline", { count: 1 }))).toBeTruthy();

    const usageLink = within(nav).getByRole("link", { name: t("teamNavUsage") });
    expect(usageLink.getAttribute("href")).toBe(paths.usage(workspace.slug));
    expect(screen.getByText("Team content")).toBeTruthy();
  });

  test("omits online runtime badge when no runtime is online", async () => {
    mountSettings(
      <TeamShell activeSection="runtimes"><div>Offline state</div></TeamShell>,
      path => respondTeam(path, [offlineRuntime]),
    );
    const nav = await screen.findByRole("navigation", { name: t("workforceNav") });
    await within(within(nav).getByRole("link", { name: t("teamAllAgents") })).findByText("2");
    expect(within(nav).queryByText(/个在线/u)).toBeNull();
  });

  test.each([
    ["agents", paths.agents(workspace.slug), "teamAllAgents"],
    ["squads", paths.squads(workspace.slug), "navSquads"],
    ["members", paths.members(workspace.slug), "teamNavMembers"],
    ["skills", paths.skills(workspace.slug), "teamNavSkills"],
    ["runtimes", paths.runtimes(workspace.slug), "runtimes"],
    ["usage", paths.usage(workspace.slug), "teamNavUsage"],
  ] as const)("marks %s link current when pathname matches", async (section: TeamSection, pathname, labelKey) => {
    const api = createApiClient({
      baseUrl: "https://baton.test",
      fetch: async url => respondTeam(new URL(String(url)).pathname),
      getWorkspaceId: () => workspace.id,
    });
    setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}><TeamShell activeSection={section}><div>Body</div></TeamShell></WorkspaceGuard></AuthGuard>,
      { api, cachedMe: me, navigation: { pathname } },
    );
    const nav = await screen.findByRole("navigation", { name: t("workforceNav") });
    expect(within(nav).getByRole("link", { name: t(labelKey) }).getAttribute("aria-current")).toBe("page");
  });

  test("TeamMembersPage and TeamUsagePage render inside TeamShell", async () => {
    const membersView = mountSettings(<TeamMembersPage />, path => respondTeam(path));
    expect(await screen.findByRole("heading", { name: t("settingsNavMembers"), level: 1 })).toBeTruthy();
    expect(screen.getByRole("navigation", { name: t("workforceNav") })).toBeTruthy();
    const aliceRow = await screen.findByRole("row", { name: /Alice/u });
    expect(aliceRow.querySelector("[data-avatar-source]")).toBeTruthy();
    expect(within(aliceRow).getByText(t("roleOwner"))).toBeTruthy();
    membersView.unmount();

    mountSettings(<TeamUsagePage />, path => respondTeam(path));
    expect(await screen.findByRole("heading", { name: t("usage"), level: 1 })).toBeTruthy();
    expect(screen.getByRole("navigation", { name: t("workforceNav") })).toBeTruthy();
  });

  test("AgentDetailPage shows polished sidebar properties, compact skill chips, and quick edit actions", async () => {
    const detailAgent = {
      ...activeAgent,
      id: "agent-detail-1",
      name: "Navigator",
      runtime_id: onlineRuntime.id,
      instructions: "Coordinate release checks.",
    };
    const recentRun = {
      id: "run-1", workspace_id: workspace.id, issue_id: null, agent_id: detailAgent.id, runtime_id: onlineRuntime.id,
      status: "completed", trigger_kind: "assign", triggered_by_type: "member", triggered_by_id: "alice",
      attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", claimed_at: timestamp,
      started_at: timestamp, finished_at: timestamp, last_heartbeat_at: timestamp, created_at: timestamp, updated_at: timestamp,
    };

    mountSettings(<AgentDetailPage id={detailAgent.id} />, (path, _method, _body, search) => {
      if (path === `/api/agents/${detailAgent.id}`) return Response.json(detailAgent);
      if (path === `/api/agents/${detailAgent.id}/skills`) {
        return Response.json({
          skills: [{
            workspace_id: workspace.id, agent_id: detailAgent.id, skill_id: skill.id,
            name: skill.name, description: skill.description, source_kind: skill.source_kind,
            enabled: false, created_at: timestamp, updated_at: timestamp,
          }],
        });
      }
      if (path === "/api/skills") return Response.json({ skills: [skill, secondSkill] });
      if (path === `/api/agents/${detailAgent.id}/mcp-servers` || path === "/api/mcp-servers") {
        return Response.json({ mcp_servers: [] });
      }
      if (path === `/api/agents/${detailAgent.id}/private-mcp-servers`) {
        return Response.json({ private_mcp_servers: [] });
      }
      if (path === "/api/runs") {
        const status = search.get("status");
        return Response.json({ runs: status ? [] : [recentRun], next_cursor: null });
      }
      return respondTeam(path);
    });

    await screen.findByRole("heading", { name: detailAgent.name });
    expect(screen.getByRole("navigation", { name: t("workforceNav") })).toBeTruthy();
    expect(await screen.findByText(t("agentStatusOnlineIdle"))).toBeTruthy();
    expect(screen.getByText(t("agentRunsLast7dCount", { count: 1 }))).toBeTruthy();
    expect(screen.getByRole("button", { name: t("agentInstructionsEdit") })).toBeTruthy();
    expect(screen.getByRole("button", { name: t("agentAllSettings") })).toBeTruthy();

    // Bound skills render as compact chips with hidden picker & switches until 管理 / + 添加 are clicked.
    const skillLink = await screen.findByRole("link", { name: skill.name });
    expect(skillLink.getAttribute("href")).toBe(paths.skill(workspace.slug, skill.id));
    expect(screen.getByText(t("bindingDisabled"))).toBeTruthy();
    expect(screen.queryByRole("switch", { name: t("bindingToggleNamed", { name: skill.name }) })).toBeNull();
    expect(screen.queryByRole("combobox", { name: t("agentBindSkill") })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: t("agentSkillsManage") }));
    expect(screen.getByRole("switch", { name: t("bindingToggleNamed", { name: skill.name }) })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("agentSkillsAdd") }));
    expect(screen.getByRole("combobox", { name: t("agentBindSkill") })).toBeTruthy();

    // Clicking 全部设置 opens the edit dialog directly.
    fireEvent.click(screen.getByRole("button", { name: t("agentAllSettings") }));
    expect(screen.getByRole("dialog", { name: t("agentEdit") })).toBeTruthy();
  });

  test("TeamMembersPage lets non-sole-owner members leave the workspace with confirmation", async () => {
    const { writes, navigation } = mountSettings(<TeamMembersPage />, (path, method) => {
      if (path === "/api/me") return Response.json({ user: me.user, workspaces: [] });
      if (path === "/api/members/alice/departure-impact") return Response.json({
        autopilots: 0, workflows: 0, pending_reviews: 0, squads: 0, private_agents: 0, runtimes: 0, workspace_agents: 0,
      });
      if (path === "/api/members" && method === "GET") {
        return Response.json({
          members: [
            { user_id: "owner-1", name: "Owner", email: "owner@example.test", role: "owner", created_at: timestamp },
            { user_id: "alice", name: "Alice", email: "alice@example.test", role: "admin", created_at: timestamp },
          ],
        });
      }
      if (path === "/api/workspace/invites" && method === "GET") {
        return Response.json({ invites: [] });
      }
      if (path === "/api/members/alice" && method === "DELETE") {
        return new Response(null, { status: 204 });
      }
      return respondTeam(path);
    }, "admin");

    const leaveButton = await screen.findByRole("button", { name: t("memberLeaveWorkspace") });
    fireEvent.click(leaveButton);
    const confirm = await screen.findByRole("dialog", { name: t("memberConfirmLeaveWorkspace") });
    const submit = within(confirm).getByRole<HTMLButtonElement>("button", { name: t("memberConfirmLeaveWorkspace") });
    await waitFor(() => expect(submit.disabled).toBe(false));
    fireEvent.click(submit);
    await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/onboarding"));
    expect(writes).toEqual([{ path: "/api/members/alice", method: "DELETE", body: undefined }]);
    expect(screen.queryByRole("heading", { name: t("settingsNavMembers"), level: 1 })).toBeNull();
  });
});

test("member directory filters by role and searches names and email without changing the detail link", async () => {
  mountSettings(<TeamMembersPage />, path => path === "/api/members" ? Response.json({ members: [
    { user_id: "alex", name: "Alex", email: "a@example.test", role: "member", created_at: timestamp },
    { user_id: "lee", name: "Lee", email: "external@example.test", role: "guest", created_at: timestamp },
  ] }) : respondTeam(path));
  const lee = await screen.findByRole("link", { name: "Lee" });
  expect(lee.getAttribute("href")).toBe(paths.member(workspace.slug, "lee"));
  const filters = within(screen.getByRole("group", { name: t("membersFilter") }));
  fireEvent.click(filters.getByRole("button", { name: t("membersFilterMembers") }));
  expect(screen.queryByRole("link", { name: "Lee" })).toBeNull();
  fireEvent.click(filters.getByRole("button", { name: t("membersFilterGuests") }));
  expect(screen.queryByRole("link", { name: "Alex" })).toBeNull();
  fireEvent.click(filters.getByRole("button", { name: t("membersFilterAll") }));
  fireEvent.change(screen.getByRole("searchbox", { name: t("membersSearch") }), { target: { value: " ExTeRnAl " } });
  expect(screen.getByRole("link", { name: "Lee" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Alex" })).toBeNull();
  fireEvent.click(filters.getByRole("button", { name: t("membersPendingInvitesTitle") }));
  expect(screen.queryByRole("link", { name: "Lee" })).toBeNull();
});

test("member detail links visible work and redirects guests before loading the profile", async () => {
  const overviewPath = "/api/members/bob/overview";
  const respond = (path: string) => path === overviewPath ? Response.json({
    member: { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member", created_at: timestamp },
    issues: [{ id: "issue-1", identifier: "ACME-9", title: "Review release" }],
    agents: [{ id: "reviewer", name: "Reviewer", online: true, active_run_count: 2 }],
  }) : respondTeam(path);
  const member = mountSettings(<MemberDetailPage userId="bob" />, respond, "member");
  expect(await screen.findByRole("heading", { name: "Bob" })).toBeTruthy();
  expect(screen.getByRole("link", { name: /Review release/u }).getAttribute("href")).toBe(paths.issue(workspace.slug, "ACME-9"));
  expect(screen.getByRole("link", { name: /Reviewer/u }).getAttribute("href")).toBe(paths.agent(workspace.slug, "reviewer"));
  expect(screen.getByText(t("workloadWorking", { count: 2 }))).toBeTruthy();
  member.unmount();
  const guest = mountSettings(<MemberDetailPage userId="bob" />, respond, "guest");
  expect(guest.navigation.replace).toHaveBeenCalledWith(paths.projects(workspace.slug));
  expect(guest.fetch.mock.calls.some(([url]) => String(url).includes(overviewPath))).toBe(false);
});
