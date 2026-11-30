import { createMemoryStorage, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { AppShell } from "../layout/app-shell";
import { ProjectsPage } from "../projects/projects-page";
import { SkillsPage } from "../skills/skills-page";
import { SquadsPage } from "../squads/squads-page";
import { activeAgent, workspace } from "../test-support";
import { issue, mountIssues } from "./issue-test-support";
import { IssuesPage } from "./issues-page";

const time = "2026-11-30T00:00:00Z";
const chiefAgent = { ...activeAgent, id: "chief-1", name: "接力官", is_chief_of_staff: true };

test("Kanban columns collapse into narrow vertical strips and Chief split view auto-collapses empty backlog", async () => {
  const onboardingGuideStorage = createMemoryStorage();
  const chiefChat = {
    id: "chat-chief-1", workspace_id: workspace.id, owner_user_id: "alice", agent_id: chiefAgent.id,
    title: "接力官会话", visibility: "private", auto_mode: false, next_turn_seq: 0,
    pending_draft_recovery: null, archived_at: null, created_at: time, updated_at: time,
  };

  mountIssues(<AppShell><IssuesPage /></AppShell>, {
    issues: [issue(1, "todo", { title: "Implement v4 UX" })],
    defaultKeys: ["backlog", "todo", "done"],
    onboardingGuideStorage,
    navigation: { pathname: paths.issues(workspace.slug) },
    respond: (url, method) => {
      if (url.pathname === "/api/statuses") {
        return Response.json({
          statuses: [
            { key: "backlog", name: "Backlog", category: "unstarted", position: 0, is_builtin: true, color: "#64748b" },
            { key: "todo", name: "Todo", category: "unstarted", position: 1, is_builtin: true, color: "#3b82f6" },
            { key: "done", name: "Done", category: "done", position: 2, is_builtin: true, color: "#22c55e" },
          ],
        });
      }
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [chiefAgent] });
      if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [] });
      if (url.pathname === "/api/chats" && method === "GET") return Response.json({ chats: [chiefChat], next_cursor: null });
      if (url.pathname === "/api/chats/chat-chief-1" && method === "GET") {
        return Response.json({ chat: chiefChat, messages: [], active_run: null, queued_runs: [], pending_draft_recovery: null });
      }
    },
  });

  await screen.findByRole("link", { name: "Implement v4 UX" });

  // Open Chief split workspace -> empty backlog auto-collapses into a vertical strip and Chief pane mounts!
  const splitButton = screen.getByRole("button", { name: t("issueChiefSplitToggle") });
  expect(splitButton.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(splitButton);
  expect(splitButton.getAttribute("aria-pressed")).toBe("true");

  expect(await screen.findByRole("region", { name: "接力官" })).toBeTruthy();
  const expandBacklog = await screen.findByRole("button", { name: t("issueColumnExpand", { name: t("statusBacklog") }) });
  expect(expandBacklog.getAttribute("aria-expanded")).toBe("false");

  // Click vertical strip to expand backlog back.
  fireEvent.click(expandBacklog);
  expect(await screen.findByRole("button", { name: t("issueColumnCollapse", { name: t("statusBacklog") }) })).toBeTruthy();

  // Collapse todo column manually and expand it again.
  const collapseTodo = screen.getByRole("button", { name: t("issueColumnCollapse", { name: t("statusTodo") }) });
  fireEvent.click(collapseTodo);
  expect(screen.queryByRole("link", { name: "Implement v4 UX" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("issueColumnExpand", { name: t("statusTodo") }) }));
  expect(await screen.findByRole("link", { name: "Implement v4 UX" })).toBeTruthy();
});

test.each([
  ["projects", <ProjectsPage key="p" />, paths.projects(workspace.slug), "emptyAskChiefProjectPrompt"],
  ["squads", <SquadsPage key="sq" />, paths.squads(workspace.slug), "emptyAskChiefSquadPrompt"],
  ["skills", <SkillsPage key="sk" />, paths.skills(workspace.slug), "emptyAskChiefSkillPrompt"],
  ["workflows", null, paths.settingsWorkflows(workspace.slug), "emptyAskChiefWorkflowPrompt"],
] as const)("empty state on %s offers Chief of Staff shortcut that opens QuickChat with prefilled prompt", async (_name, page, pathname, promptKey) => {
  const chiefChat = {
    id: "chat-chief-empty", workspace_id: workspace.id, owner_user_id: "alice", agent_id: chiefAgent.id,
    title: "接力官", visibility: "private", auto_mode: false, next_turn_seq: 0,
    pending_draft_recovery: null, archived_at: null, created_at: time, updated_at: time,
  };

  mountIssues(<AppShell>{page}</AppShell>, {
    navigation: { pathname },
    respond: (url, method) => {
      if (url.pathname === "/api/projects") return Response.json({ projects: [] });
      if (url.pathname === "/api/workflows") return Response.json({ workflows: [] });
      if (url.pathname === "/api/pins") return Response.json({ pins: [] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [chiefAgent] });
      if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [] });
      if (url.pathname === "/api/squads") return Response.json({ squads: [] });
      if (url.pathname === "/api/skills") return Response.json({ skills: [] });
      if (url.pathname === "/api/chats" && method === "GET") return Response.json({ chats: [chiefChat], next_cursor: null });
      if (url.pathname === "/api/chats/chat-chief-empty" && method === "GET") {
        return Response.json({ chat: chiefChat, messages: [], active_run: null, queued_runs: [], pending_draft_recovery: null });
      }
    },
  });

  const cta = await screen.findByRole("button", { name: t("emptyAskChiefCreate") });
  fireEvent.click(cta);

  const drawer = await screen.findByRole("region", { name: t("quickChatTitle") });
  await waitFor(() => {
    const composer = within(drawer).getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
    expect(composer.value).toBe(t(promptKey));
  });
});
