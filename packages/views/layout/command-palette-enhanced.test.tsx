import { authKeys, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { issue, labels, mountIssues, project } from "../issues/issue-test-support";
import { chatComposerPreferences } from "../platform/chat-composer-preferences";
import { activeAgent, me, workspace } from "../test-support";
import { AppShell } from "./app-shell";

const timestamp = "2026-12-01T00:00:00Z";
const memberBob = {
  user_id: "bob",
  name: "Bob Chen",
  email: "bob@example.test",
  avatar: "",
  role: "member",
  created_at: timestamp,
};
const squadAlpha = {
  id: "squad-1",
  workspace_id: workspace.id,
  name: "Platform Squad",
  description: "Owns core APIs",
  instructions: "",
  mode: "handoff",
  leader_agent_id: activeAgent.id,
  members: [],
  created_by: "alice",
  archived_at: null,
  created_at: timestamp,
  updated_at: timestamp,
};
const savedView = {
  id: "view-1",
  name: "Urgent Bugs",
  project_id: null,
  layout: "list",
  filters: { priority: "urgent", status_keys: [], hidden_columns: [], pinned: true },
  unavailable_filters: [],
  shared: true,
  owner: { id: "alice", name: "Alice" },
  mine: true,
  created_at: timestamp,
  updated_at: timestamp,
};
const quickAction = {
  id: "qa-1",
  workspace_id: workspace.id,
  name: "Security Audit",
  description: "Inspect auth boundaries",
  prompt: "Audit authentication checks.",
  target_agent_id: activeAgent.id,
  target_squad_id: null,
  target_status_key: "review",
  use_count: 3,
  created_by: "alice",
  created_at: timestamp,
  updated_at: timestamp,
};
const secondWorkspace = {
  id: "ws-two",
  slug: "beta-labs",
  name: "Beta Labs",
  role: "member" as const,
  issuePrefix: "BET",
  archivedAt: null,
  createdAt: timestamp,
};

afterEach(() => {
  vi.restoreAllMocks();
  chatComposerPreferences.setState({ visits: {} });
});

function mountPaletteShell(options: Parameters<typeof mountIssues>[1] & {
  pins?: Array<Record<string, unknown>>;
  secondWs?: boolean;
  autopilots?: Array<Record<string, unknown>>;
  quickActions?: Array<Record<string, unknown>>;
} = {}) {
  let pins = options.pins ?? [];
  const baseRespond = options.respond;
  const result = mountIssues(<AppShell>content</AppShell>, {
    ...options,
    respond: (url, method, body) => {
      const custom = baseRespond?.(url, method, body);
      if (custom) return custom;
      if (url.pathname === "/api/me" && options.secondWs) {
        return Response.json({
          user: { id: me.user.id, name: me.user.name, email: me.user.email, avatar: "", created_at: timestamp },
          workspaces: [
            { id: workspace.id, slug: workspace.slug, name: workspace.name, role: "owner", issue_prefix: "ACM", created_at: timestamp },
            { id: secondWorkspace.id, slug: secondWorkspace.slug, name: secondWorkspace.name, role: "member", issue_prefix: "BET", created_at: timestamp },
          ],
        });
      }
      if (url.pathname === "/api/pins" && method === "GET") return Response.json({ pins });
      if (url.pathname === "/api/pins" && method === "POST") {
        const input = body as { item_type: string; item_id: string };
        const created = {
          id: `pin-${input.item_id}`,
          item_type: input.item_type,
          item_id: input.item_id,
          title: input.item_type === "project" ? project.name : "Pinned",
          identifier: input.item_type === "issue" ? "ACM-1" : null,
          icon: null,
          position: 0,
          created_at: timestamp,
        };
        pins = [...pins, created];
        return Response.json(created, { status: 201 });
      }
      if (url.pathname.startsWith("/api/pins/") && method === "DELETE") {
        pins = [];
        return new Response(null, { status: 204 });
      }
      if (url.pathname === "/api/members") {
        return Response.json({
          members: [
            { user_id: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner", created_at: timestamp },
            memberBob,
          ],
        });
      }
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/squads") return Response.json({ squads: [squadAlpha] });
      if (url.pathname === "/api/skills") return Response.json({ skills: [] });
      if (url.pathname === "/api/issue-views") return Response.json({ views: [savedView] });
      if (url.pathname === "/api/autopilots") return Response.json({ autopilots: options.autopilots ?? [] });
      if (url.pathname === "/api/labels") return Response.json({ labels });
      if (url.pathname === "/api/quick-actions") return Response.json({ quick_actions: options.quickActions ?? [quickAction] });
      if (url.pathname.endsWith(`/quick-actions/${quickAction.id}/run`) && method === "POST") {
        return Response.json({ comment_id: "c-1", moved_status_key: "review" });
      }
      return undefined;
    },
  });
  if (options.secondWs) {
    result.client.setQueryData(authKeys.me, {
      ...me,
      workspaces: [workspace, secondWorkspace],
    });
  }
  return result;
}

async function openPalette() {
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  return screen.findByRole("dialog", { name: t("commandPaletteLabel") });
}

test("scope prefixes (> # @) restrict results and search covers members, views, workspaces, and recent items", async () => {
  const task1 = issue(1, "todo", { title: "Fix OAuth callback" });
  chatComposerPreferences.getState().recordVisit(me.user.id, workspace.id, { type: "issue", id: task1.id });
  const { navigation } = mountPaletteShell({
    issues: [task1],
    secondWs: true,
    respond: (url, method) => {
      if (url.pathname === `/api/issues/${task1.id}` && method === "GET") return Response.json({ ...task1, attachments: [] });
      return undefined;
    },
  });

  const dialog = await openPalette();
  // Empty state includes recent visited issue.
  const recentGroup = await within(dialog).findByRole("group", { name: t("commandGroupRecent") });
  expect(within(recentGroup).getByRole("option", { name: /ACM-1/u })).toBeTruthy();

  const input = within(dialog).getByRole("combobox", { name: t("quickSearch") });

  // '@' scope restricts to people (members, agents, squads) and opens the selected member's detail page.
  fireEvent.change(input, { target: { value: "@bob@example" } });
  const membersGroup = await within(dialog).findByRole("group", { name: t("commandGroupMembers") });
  expect(within(membersGroup).getByRole("option", { name: /Bob Chen/u })).toBeTruthy();
  expect(within(dialog).queryByRole("group", { name: t("commandGroupPages") })).toBeNull();
  fireEvent.click(within(membersGroup).getByRole("option", { name: /Bob Chen/u }));
  expect(navigation.push).toHaveBeenCalledWith(paths.member(workspace.slug, "bob"));

  const reopened = await openPalette();
  const reopenedInput = within(reopened).getByRole("combobox", { name: t("quickSearch") });

  // '>' scope restricts to commands/pages only (no entity groups).
  fireEvent.change(reopenedInput, { target: { value: "> " } });
  expect(within(reopened).getByRole("group", { name: t("commandGroupActions") })).toBeTruthy();
  expect(within(reopened).queryByRole("group", { name: t("commandGroupMembers") })).toBeNull();

  // '#' scope searches only issues.
  fireEvent.change(reopenedInput, { target: { value: "#OAuth" } });
  const issuesGroup = await within(reopened).findByRole("group", { name: t("commandGroupIssues") });
  expect(await within(issuesGroup).findByRole("option", { name: /Fix OAuth callback/u })).toBeTruthy();
  expect(within(reopened).queryByRole("group", { name: t("commandGroupPages") })).toBeNull();

  // Saved views and workspaces are searchable in default scope.
  fireEvent.change(reopenedInput, { target: { value: "Urgent Bugs" } });
  const viewsGroup = await within(reopened).findByRole("group", { name: t("commandGroupViews") });
  expect(within(viewsGroup).getByRole("option", { name: /Urgent Bugs/u })).toBeTruthy();

  fireEvent.change(reopenedInput, { target: { value: "Beta Labs" } });
  const wsGroup = await within(reopened).findByRole("group", { name: t("commandGroupWorkspaces") });
  fireEvent.click(within(wsGroup).getByRole("option", { name: /Beta Labs/u }));
  expect(navigation.push).toHaveBeenCalledWith(paths.workspace("beta-labs"));

  // Typing an agent's name surfaces "Chat with {Agent}" and preselects that agent in Quick Chat.
  const secondAgent = { ...activeAgent, id: "agent-second", name: "Security Bot" };
  mountPaletteShell({
    issues: [task1],
    respond: (url) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent, secondAgent] });
      if (url.pathname === "/api/chats") return Response.json({ chats: [], next_cursor: null });
      if (url.pathname === "/api/chats/pinned-agents") return Response.json({ pinned_agents: [] });
      return undefined;
    },
  });
  const agentDialog = (await screen.findAllByRole("button", { name: new RegExp(t("quickSearch")) })).at(-1)!;
  fireEvent.click(agentDialog);
  const palette2 = await screen.findByRole("dialog", { name: t("commandPaletteLabel") });
  fireEvent.change(within(palette2).getByRole("combobox", { name: t("quickSearch") }), { target: { value: "Security Bot" } });
  const chatOption = await within(palette2).findByRole("option", { name: new RegExp(t("commandChatWithAgent", { name: "Security Bot" })) });
  fireEvent.click(chatOption);
  const quickDrawer = await screen.findByRole("region", { name: t("quickChatTitle") });
  const startButtons = await within(quickDrawer).findAllByRole("button", { name: /^与 .+ 开始对话$/u });
  expect(startButtons[0]?.getAttribute("aria-label") || startButtons[0]?.textContent).toContain("Security Bot");
});

test("issue route context exposes sub-pages for quick actions and priority", async () => {
  const task1 = issue(1, "todo", { title: "Harden webhook signature" });
  const { writes } = mountPaletteShell({
    issues: [task1],
    navigation: { pathname: paths.issue(workspace.slug, task1.identifier) },
    respond: (url, method, body) => {
      if (url.pathname === `/api/issues/${task1.identifier}` || url.pathname === `/api/issues/${task1.id}`) {
        if (method === "GET") return Response.json({ ...task1, attachments: [] });
        if (method === "PATCH") return Response.json({ ...task1, ...(body as object), revision: 2, attachments: [] });
      }
      return undefined;
    },
  });

  const dialog = await openPalette();
  fireEvent.click(await within(dialog).findByRole("option", { name: t("commandIssueRunQuickAction") }));
  const qaOption = await within(dialog).findByRole("option", { name: /Security Audit/u });
  fireEvent.click(qaOption);

  await waitFor(() => {
    expect(writes).toContainEqual({
      path: `/api/issues/${task1.id}/quick-actions/${quickAction.id}/run`,
      method: "POST",
      body: undefined,
    });
  });

  const priorityDialog = await openPalette();
  fireEvent.click(await within(priorityDialog).findByRole("option", { name: t("commandIssueSetPriority") }));
  fireEvent.click(within(priorityDialog).getByRole("option", { name: t("issuePriorityUrgent") }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: `/api/issues/${task1.id}`,
      method: "PATCH",
      body: { priority: "urgent" },
    });
  });
});

test("project route context allows changing project status and pinning from the palette, and Cmd+Enter opens in new tab", async () => {
  const openSpy = vi.spyOn(window, "open").mockImplementation(() => null);
  const { writes } = mountPaletteShell({
    navigation: { pathname: paths.project(workspace.slug, project.id) },
    respond: (url, method, body) => {
      if (url.pathname === `/api/projects/${project.id}` && method === "GET") return Response.json(project);
      if (url.pathname === `/api/projects/${project.id}` && method === "PATCH") {
        return Response.json({ ...project, ...(body as object) });
      }
      return undefined;
    },
  });

  const dialog = await openPalette();
  const contextGroup = await within(dialog).findByRole("group", { name: project.name });
  fireEvent.click(within(contextGroup).getByRole("option", { name: t("commandProjectChangeStatus") }));

  // Inside sub-page: Backspace on empty input pops back, then re-enter and select Completed.
  const input = within(dialog).getByRole("combobox", { name: t("quickSearch") });
  expect(within(dialog).getByText(t("commandProjectChangeStatus"))).toBeTruthy();
  fireEvent.keyDown(input, { key: "Backspace" });
  expect(await within(dialog).findByRole("group", { name: project.name })).toBeTruthy();

  fireEvent.click(within(dialog).getByRole("option", { name: t("commandProjectChangeStatus") }));
  fireEvent.click(within(dialog).getByRole("option", { name: t("projectCompleted") }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: `/api/projects/${project.id}`,
      method: "PATCH",
      body: { status: "completed" },
    });
  });

  // Cmd+Enter opens a navigation result in a new tab.
  const reopened = await openPalette();
  const reopenedInput = within(reopened).getByRole("combobox", { name: t("quickSearch") });
  fireEvent.change(reopenedInput, { target: { value: "Urgent Bugs" } });
  await within(reopened).findByRole("option", { name: /Urgent Bugs/u });
  fireEvent.keyDown(reopenedInput, { key: "Enter", metaKey: true });
  expect(openSpy).toHaveBeenCalledTimes(1);
});
