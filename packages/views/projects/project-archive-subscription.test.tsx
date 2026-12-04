import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { InboxPage } from "../inbox/inbox-page";
import { me, workspace } from "../test-support";
import { ProjectActivityTab } from "./project-activity-tab";
import { ProjectPage } from "./project-page";
import { ProjectsPage } from "./projects-page";
import { mountProject, project, projectPath, projectsPath } from "./project-test-support";

test("ProjectsPage archives from row menu with paused autopilot notice, moves to Archived scope, and restores", async () => {
  let state: typeof project & { archived_at: string | null; archived_by: string | null } = {
    ...project,
    archived_at: null,
    archived_by: null,
  };
  mountProject(<ProjectsPage />, (path, method) => {
    if (path === projectsPath && method === "GET") return Response.json({ projects: [state] });
    if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (path === `${projectPath}/archive` && method === "POST") {
      state = { ...state, archived_at: "2026-12-01T10:00:00Z", archived_by: "alice" };
      return Response.json({ ...state, paused_autopilot_ids: ["ap-1", "ap-2"] });
    }
    if (path === `${projectPath}/restore` && method === "POST") {
      state = { ...state, archived_at: null, archived_by: null };
      return Response.json(state);
    }
  });

  await screen.findByRole("link", { name: "Atlas" });
  const scopes = screen.getByRole("group", { name: t("projectScopeLabel") });
  expect(within(scopes).getByRole("button", { name: t("projectScopeArchived") }).textContent).toContain("0");

  fireEvent.click(screen.getByRole("button", { name: t("projectRowActionsNamed", { name: "Atlas" }) }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("projectArchive") }));

  await screen.findByText(t("projectArchivedPausedAutopilots", { count: 2 }));
  await waitFor(() => expect(screen.queryByRole("link", { name: "Atlas" })).toBeNull());
  expect(within(scopes).getByRole("button", { name: t("projectScopeArchived") }).textContent).toContain("1");

  fireEvent.click(within(scopes).getByRole("button", { name: t("projectScopeArchived") }));
  await screen.findByRole("link", { name: "Atlas" });

  fireEvent.click(screen.getByRole("button", { name: t("projectRowActionsNamed", { name: "Atlas" }) }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("projectRestore") }));

  await screen.findByText(t("projectRestoredNotice"));
  await waitFor(() => expect(screen.queryByRole("link", { name: "Atlas" })).toBeNull());
  fireEvent.click(within(scopes).getByRole("button", { name: new RegExp(`^${t("projectScopeAll")}`, "u") }));
  await screen.findByRole("link", { name: "Atlas" });
});

test("ProjectPage supports Subscribe toggle with count, archived banner with Restore, and hides archive controls from non-editors", async () => {
  let state: typeof project & { archived_at: string | null; archived_by: string | null } = {
    ...project,
    archived_at: null,
    archived_by: null,
  };
  let subscription = { subscribed: false, subscriber_count: 1 };

  const respond = (path: string, method: string) => {
    if (path === projectPath && method === "GET") return Response.json(state);
    if (path === projectsPath && method === "GET") return Response.json({ projects: [state] });
    if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (path.startsWith("/api/issues") && method === "GET") return Response.json({ issues: [], next_cursor: null });
    if (path === `${projectPath}/activities` && method === "GET") return Response.json({ activities: [] });
    if (path === `${projectPath}/subscription` && method === "GET") return Response.json(subscription);
    if (path === `${projectPath}/subscription` && method === "PUT") {
      subscription = { subscribed: true, subscriber_count: 2 };
      return Response.json(subscription);
    }
    if (path === `${projectPath}/subscription` && method === "DELETE") {
      subscription = { subscribed: false, subscriber_count: 1 };
      return Response.json(subscription);
    }
    if (path === `${projectPath}/archive` && method === "POST") {
      state = { ...state, archived_at: "2026-12-01T10:00:00Z", archived_by: "alice" };
      return Response.json({ ...state, paused_autopilot_ids: [] });
    }
    if (path === `${projectPath}/restore` && method === "POST") {
      state = { ...state, archived_at: null, archived_by: null };
      return Response.json(state);
    }
  };

  const first = mountProject(<ProjectPage id={project.id} />, respond, "owner");

  await screen.findByRole("heading", { name: "Atlas" });
  const subButton = await screen.findByRole("button", { name: new RegExp(`^${t("projectSubscribe")}.*1`, "u") });
  expect(subButton.getAttribute("aria-pressed")).toBe("false");

  fireEvent.click(subButton);
  const subscribedButton = await screen.findByRole("button", { name: new RegExp(`^${t("projectSubscribed")}.*2`, "u") });
  expect(subscribedButton.getAttribute("aria-pressed")).toBe("true");

  fireEvent.click(subscribedButton);
  await screen.findByRole("button", { name: new RegExp(`^${t("projectSubscribe")}.*1`, "u") });

  // Archive from header menu -> banner appears with Restore button -> click Restore.
  fireEvent.click(screen.getByRole("button", { name: t("projectRowActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("projectArchive") }));

  await screen.findByText(t("projectArchivedBanner"));
  const restoreButton = screen.getByRole("button", { name: t("projectRestore") });
  fireEvent.click(restoreButton);
  await waitFor(() => expect(screen.queryByText(t("projectArchivedBanner"))).toBeNull());
  first.unmount();

  // Regular member who is neither lead nor creator sees the archived banner without Restore and no Archive/Restore menu item.
  const archivedOther = {
    ...project,
    creator: { type: "member", id: "bob" },
    lead: { type: "member", id: "bob" },
    archived_at: "2026-12-01T10:00:00Z",
    archived_by: "bob",
  };
  mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === projectPath && method === "GET") return Response.json(archivedOther);
    if (path === `${projectPath}/subscription` && method === "GET") return Response.json({ subscribed: false, subscriber_count: 0 });
    if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (path.startsWith("/api/issues") && method === "GET") return Response.json({ issues: [], next_cursor: null });
    if (path === `${projectPath}/activities` && method === "GET") return Response.json({ activities: [] });
  }, "member");

  await screen.findByText(t("projectArchivedBanner"));
  expect(screen.queryByRole("button", { name: t("projectRestore") })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: t("projectRowActions") }));
  expect(screen.queryByRole("menuitem", { name: t("projectRestore") })).toBeNull();
});

test("ProjectActivityTab renders project_archived and project_restored entries without an issue", async () => {
  mountProject(
    <ProjectActivityTab
      projectId={project.id}
      members={[{ userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner", createdAt: "2026-11-27T00:00:00Z" }]}
    />,
    (path, method) => {
      if (path === `${projectPath}/activities` && method === "GET") {
        return Response.json({
          activities: [
            {
              id: "63a17227-fce8-456a-84c3-e97cecc7e1b1",
              issue_id: null,
              issue_identifier: "",
              issue_title: "",
              actor: { type: "member", id: "alice" },
              action: "project_restored",
              details: {},
              created_at: "2026-12-01T12:00:00Z",
            },
            {
              id: "63a17227-fce8-456a-84c3-e97cecc7e1b2",
              issue_id: null,
              issue_identifier: "",
              issue_title: "",
              actor: { type: "member", id: "alice" },
              action: "project_archived",
              details: { paused_autopilot_ids: ["ap-1"] },
              created_at: "2026-12-01T11:00:00Z",
            },
          ],
        });
      }
      if (path === "/api/agents" && method === "GET") return Response.json({ agents: [] });
    },
  );

  await screen.findByText(t("projectActivityRestored", { actor: "Alice" }));
  expect(screen.getByText(t("projectActivityArchivedPaused", { actor: "Alice", count: 1 }))).toBeTruthy();
});

test("InboxPage renders project-level inbox items and links them to the project page", async () => {
  mountProject(<InboxPage />, (path, method) => {
    if (path.startsWith("/api/inbox") && method === "GET") {
      return Response.json({
        items: [{
          id: "inb-proj-1",
          workspace_id: workspace.id,
          user_id: me.user.id,
          issue_id: null,
          issue_identifier: "",
          issue_title: "",
          kind: "project_archived",
          title: "Atlas",
          body: "",
          actor_type: "member",
          actor_id: "bob",
          actor_name: "Bob",
          details: { project_id: project.id, project_name: "Atlas" },
          read_at: null,
          archived_at: null,
          snoozed_until: null,
          returned_at: null,
          created_at: "2026-12-01T11:00:00Z",
        }],
        unread_count: 1,
      });
    }
    if (path === "/api/reviews/mine" && method === "GET") return Response.json({ reviews: [] });
  });

  await screen.findByText(t("inboxKindProjectArchived"));
  fireEvent.click(screen.getByRole("button", { name: "Atlas" }));
  const openLink = await screen.findByRole("link", { name: t("inboxOpenItem") });
  expect(openLink.getAttribute("href")).toBe(paths.project(workspace.slug, project.id));
});
