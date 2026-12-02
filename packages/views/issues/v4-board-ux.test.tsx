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
const chiefAgent = { ...activeAgent, id: "chief-1", name: "总管", is_chief_of_staff: true };

test("Kanban columns collapse into narrow vertical strips and expand back", async () => {
  const onboardingGuideStorage = createMemoryStorage();

  mountIssues(<AppShell><IssuesPage /></AppShell>, {
    issues: [issue(1, "todo", { title: "Implement v4 UX" })],
    defaultKeys: ["backlog", "todo", "done"],
    onboardingGuideStorage,
    navigation: { pathname: paths.issues(workspace.slug) },
    respond: (url) => {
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
    },
  });

  await screen.findByRole("link", { name: "Implement v4 UX" });

  // Collapse empty backlog column into a vertical strip and expand it back.
  const collapseBacklog = screen.getByRole("button", { name: t("issueColumnCollapse", { name: t("statusBacklog") }) });
  fireEvent.click(collapseBacklog);
  const expandBacklog = await screen.findByRole("button", { name: t("issueColumnExpand", { name: t("statusBacklog") }) });
  expect(expandBacklog.getAttribute("aria-expanded")).toBe("false");

  fireEvent.click(expandBacklog);
  expect(await screen.findByRole("button", { name: t("issueColumnCollapse", { name: t("statusBacklog") }) })).toBeTruthy();

  // Collapse todo column manually and expand it again.
  const collapseTodo = screen.getByRole("button", { name: t("issueColumnCollapse", { name: t("statusTodo") }) });
  fireEvent.click(collapseTodo);
  expect(screen.queryByRole("link", { name: "Implement v4 UX" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("issueColumnExpand", { name: t("statusTodo") }) }));
  expect(await screen.findByRole("link", { name: "Implement v4 UX" })).toBeTruthy();
});

test("Kanban board shows horizontal scroll controls only when columns overflow", async () => {
  const onboardingGuideStorage = createMemoryStorage();
  const { container } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Scrollable board task" })],
    defaultKeys: ["backlog", "todo", "in_progress", "review", "blocked", "done", "cancelled"],
    onboardingGuideStorage,
    respond: (url) => {
      if (url.pathname === "/api/statuses") {
        return Response.json({
          statuses: [
            { key: "backlog", name: "Backlog", category: "unstarted", position: 0, is_builtin: true, color: "#64748b" },
            { key: "todo", name: "Todo", category: "unstarted", position: 1, is_builtin: true, color: "#3b82f6" },
            { key: "in_progress", name: "In Progress", category: "started", position: 2, is_builtin: true, color: "#6366f1" },
            { key: "review", name: "Review", category: "started", position: 3, is_builtin: true, color: "#f59e0b" },
            { key: "blocked", name: "Blocked", category: "started", position: 4, is_builtin: true, color: "#ef4444" },
            { key: "done", name: "Done", category: "done", position: 5, is_builtin: true, color: "#22c55e" },
            { key: "cancelled", name: "Cancelled", category: "closed", position: 6, is_builtin: true, color: "#71717a" },
          ],
        });
      }
      if (url.pathname === "/api/agents") return Response.json({ agents: [] });
      if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [] });
    },
  });

  await screen.findByRole("link", { name: "Scrollable board task" });

  // No overflow initially in jsdom (clientWidth === scrollWidth === 0).
  expect(screen.queryByRole("button", { name: t("issueBoardScrollLeft") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("issueBoardScrollRight") })).toBeNull();

  const scroller = container.querySelector<HTMLDivElement>("[data-board-scroller]");
  if (!scroller) throw new Error("Board scroller missing");
  Object.defineProperty(scroller, "clientWidth", { configurable: true, value: 800 });
  Object.defineProperty(scroller, "scrollWidth", { configurable: true, value: 1900 });
  scroller.scrollLeft = 0;
  fireEvent.scroll(scroller);

  const rightButton = screen.getByRole("button", { name: t("issueBoardScrollRight") });
  expect(screen.queryByRole("button", { name: t("issueBoardScrollLeft") })).toBeNull();

  fireEvent.click(rightButton);
  fireEvent.scroll(scroller);
  expect(scroller.scrollLeft).toBeGreaterThan(0);
  const leftButton = screen.getByRole("button", { name: t("issueBoardScrollLeft") });
  expect(screen.getByRole("button", { name: t("issueBoardScrollRight") })).toBeTruthy();

  fireEvent.click(leftButton);
  scroller.scrollLeft = 0;
  fireEvent.scroll(scroller);
  expect(screen.queryByRole("button", { name: t("issueBoardScrollLeft") })).toBeNull();
});

test.each([
  ["projects", <ProjectsPage key="p" />, paths.projects(workspace.slug), "emptyAskChiefProjectPrompt"],
  ["squads", <SquadsPage key="sq" />, paths.squads(workspace.slug), "emptyAskChiefSquadPrompt"],
  ["skills", <SkillsPage key="sk" />, paths.skills(workspace.slug), "emptyAskChiefSkillPrompt"],
  ["workflows", null, paths.settingsWorkflows(workspace.slug), "emptyAskChiefWorkflowPrompt"],
] as const)("empty state on %s offers Chief of Staff shortcut that opens QuickChat with prefilled prompt", async (_name, page, pathname, promptKey) => {
  const chiefChat = {
    id: "chat-chief-empty", workspace_id: workspace.id, owner_user_id: "alice", agent_id: chiefAgent.id,
    title: "总管", visibility: "private", auto_mode: false, next_turn_seq: 0,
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

  const cta = await screen.findByRole("button", { name: "让总管帮你创建" });
  fireEvent.click(cta);

  const drawer = await screen.findByRole("region", { name: t("quickChatTitle") });
  await waitFor(() => {
    const composer = within(drawer).getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
    expect(composer.value).toBe(t(promptKey));
  });
});

test("project shortcut uses the default name when the agent list has no chief", async () => {
  mountIssues(<AppShell><ProjectsPage /></AppShell>, {
    navigation: { pathname: paths.projects(workspace.slug) },
    respond: url => {
      if (url.pathname === "/api/projects") return Response.json({ projects: [] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
    },
  });
  expect(await screen.findByRole("button", { name: "让接力官帮你创建" })).toBeTruthy();
});
