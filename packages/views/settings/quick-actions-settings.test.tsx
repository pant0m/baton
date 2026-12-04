import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, click, workspace } from "../test-support";
import { QuickActionsSettingsPage } from "./quick-actions-settings-page";
import { failure, library, mountSettings } from "./settings-test-support";

const now = "2026-12-01T00:00:00Z";

const privateAgent = {
  ...activeAgent,
  id: "agent-private",
  name: "Personal Helper",
  visibility: "private",
  created_by: "alice",
};

const squad = {
  id: "squad-sec",
  workspace_id: workspace.id,
  name: "Security Squad",
  description: "",
  instructions: "",
  mode: "parallel_review",
  leader_agent_id: activeAgent.id,
  members: [],
  created_by: "alice",
  archived_at: null,
  created_at: now,
  updated_at: now,
};

function makeQuickAction(overrides: Record<string, unknown> = {}) {
  return {
    id: "qa-1",
    workspace_id: workspace.id,
    name: "Request Security Review",
    description: "Run auth and injection audit",
    prompt: "Please audit the latest changes for auth and injection risks.",
    target_agent_id: null,
    target_squad_id: squad.id,
    target_status_key: "review",
    visibility: "workspace",
    use_count: 7,
    created_by: "alice",
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

test("QuickActionsSettingsPage lists, creates, edits, and deletes workspace and private quick actions", async () => {
  let quickActions = [
    makeQuickAction(),
    makeQuickAction({
      id: "qa-priv-1",
      name: "My Diff Summary",
      description: "Summarize changes for me",
      prompt: "Give me a concise diff summary.",
      target_agent_id: privateAgent.id,
      target_squad_id: null,
      target_status_key: "",
      visibility: "private",
      use_count: 2,
    }),
  ];

  const { writes } = mountSettings(<QuickActionsSettingsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/quick-actions" && method === "GET") return Response.json({ quick_actions: quickActions });
    if (path === "/api/statuses" && method === "GET") return Response.json({ statuses: library });
    if (path === "/api/agents" && method === "GET") return Response.json({ agents: [activeAgent, privateAgent] });
    if (path === "/api/squads" && method === "GET") return Response.json({ squads: [squad] });
    if (path === "/api/quick-actions" && method === "POST") {
      const created = makeQuickAction({
        id: "qa-2",
        name: input.name,
        description: input.description ?? "",
        prompt: input.prompt,
        target_agent_id: input.target_agent_id ?? null,
        target_squad_id: input.target_squad_id ?? null,
        target_status_key: input.target_status_key ?? "",
        visibility: input.visibility ?? "workspace",
        use_count: 0,
      });
      quickActions = [...quickActions, created];
      return Response.json({ quick_action: created }, { status: 201 });
    }
    if (path.startsWith("/api/quick-actions/") && method === "PATCH") {
      const id = path.slice("/api/quick-actions/".length);
      quickActions = quickActions.map(item => (item.id === id ? { ...item, ...input } : item));
      return Response.json({ quick_action: quickActions.find(item => item.id === id) });
    }
    if (path.startsWith("/api/quick-actions/") && method === "DELETE") {
      const id = path.slice("/api/quick-actions/".length);
      quickActions = quickActions.filter(item => item.id !== id);
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });

  // Separated into Mine and Workspace sections.
  const mineList = await screen.findByRole("list", { name: t("quickActionsSectionMine") });
  const workspaceList = screen.getByRole("list", { name: t("quickActionsSectionWorkspace") });
  expect(within(mineList).getByText("My Diff Summary")).toBeTruthy();
  expect(within(mineList).queryByText("Request Security Review")).toBeNull();
  expect(within(workspaceList).getByText("Request Security Review")).toBeTruthy();
  expect(within(workspaceList).queryByText("My Diff Summary")).toBeNull();
  expect(screen.getByText(t("quickActionUseCount", { count: 7 }))).toBeTruthy();
  expect(screen.getByText(t("squadOptionLabel", { name: squad.name }))).toBeTruthy();
  expect(screen.getByText(t("quickActionTargetStatusBadge", { status: "Review" }))).toBeTruthy();

  // Create a new workspace quick action (private agent is filtered out when visibility is workspace).
  click(t("quickActionCreateButton"));
  const createDialog = within(await screen.findByRole("dialog", { name: t("quickActionDialogCreateTitle") }));
  const actorSelect = createDialog.getByLabelText(t("quickActionTargetActorLabel"));
  expect(within(actorSelect).queryByRole("option", { name: privateAgent.name })).toBeNull();
  // Switching visibility to private reveals the creator's private agent.
  fireEvent.change(createDialog.getByLabelText(t("quickActionVisibilityLabel")), { target: { value: "private" } });
  expect(within(actorSelect).getByRole("option", { name: privateAgent.name })).toBeTruthy();
  // Switch back to workspace for creation test.
  fireEvent.change(createDialog.getByLabelText(t("quickActionVisibilityLabel")), { target: { value: "workspace" } });

  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));
  expect(createDialog.getByText(t("quickActionNameRequired"))).toBeTruthy();
  expect(createDialog.getByText(t("quickActionPromptRequired"))).toBeTruthy();

  fireEvent.change(createDialog.getByLabelText(t("quickActionNameLabel")), { target: { value: "Write Unit Tests" } });
  fireEvent.change(createDialog.getByLabelText(t("quickActionDescLabel")), { target: { value: "Backfill missing tests" } });
  fireEvent.change(createDialog.getByLabelText(t("quickActionPromptLabel")), { target: { value: "Add edge case tests." } });
  fireEvent.change(createDialog.getByLabelText(t("quickActionTargetActorLabel")), { target: { value: `agent:${activeAgent.id}` } });
  fireEvent.change(createDialog.getByLabelText(t("quickActionTargetStatusLabel")), { target: { value: "doing" } });
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("Write Unit Tests")).toBeTruthy();

  // Edit existing quick action.
  fireEvent.click(screen.getByRole("button", { name: t("quickActionEditNamed", { name: "Request Security Review" }) }));
  const editDialog = within(await screen.findByRole("dialog", { name: t("quickActionDialogEditTitle") }));
  fireEvent.change(editDialog.getByLabelText(t("quickActionNameLabel")), { target: { value: "Security Audit" } });
  fireEvent.change(editDialog.getByLabelText(t("quickActionTargetActorLabel")), { target: { value: `agent:${activeAgent.id}` } });
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("Security Audit")).toBeTruthy();

  // Delete quick action.
  fireEvent.click(screen.getByRole("button", { name: t("quickActionDeleteNamed", { name: "Write Unit Tests" }) }));
  const confirm = within(await screen.findByRole("dialog", { name: t("quickActionConfirmDelete") }));
  fireEvent.click(confirm.getByRole("button", { name: t("quickActionConfirmDelete") }));
  await waitFor(() => expect(screen.queryByText("Write Unit Tests")).toBeNull());

  expect(writes).toEqual([
    {
      path: "/api/quick-actions",
      method: "POST",
      body: {
        name: "Write Unit Tests",
        description: "Backfill missing tests",
        prompt: "Add edge case tests.",
        target_agent_id: activeAgent.id,
        target_status_key: "doing",
        visibility: "workspace",
      },
    },
    {
      path: "/api/quick-actions/qa-1",
      method: "PATCH",
      body: {
        name: "Security Audit",
        description: "Run auth and injection audit",
        prompt: "Please audit the latest changes for auth and injection risks.",
        target_agent_id: activeAgent.id,
        target_squad_id: null,
        target_status_key: "review",
        visibility: "workspace",
      },
    },
    {
      path: "/api/quick-actions/qa-2",
      method: "DELETE",
      body: undefined,
    },
  ]);
});

test("QuickActionsSettingsPage lets regular members manage private actions while keeping workspace actions read-only", async () => {
  let quickActions = [makeQuickAction()];
  const { writes } = mountSettings(<QuickActionsSettingsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/quick-actions" && method === "GET") return Response.json({ quick_actions: quickActions });
    if (path === "/api/statuses" && method === "GET") return Response.json({ statuses: library });
    if (path === "/api/agents" && method === "GET") return Response.json({ agents: [activeAgent, privateAgent] });
    if (path === "/api/squads" && method === "GET") return Response.json({ squads: [squad] });
    if (path === "/api/quick-actions" && method === "POST") {
      const created = makeQuickAction({
        id: "qa-member-priv",
        name: input.name,
        description: input.description ?? "",
        prompt: input.prompt,
        target_agent_id: input.target_agent_id ?? null,
        target_squad_id: null,
        target_status_key: "",
        visibility: input.visibility ?? "private",
        use_count: 0,
        created_by: "alice",
      });
      quickActions = [...quickActions, created];
      return Response.json({ quick_action: created }, { status: 201 });
    }
    if (path === "/api/quick-actions/qa-member-priv" && method === "DELETE") {
      quickActions = quickActions.filter(item => item.id !== "qa-member-priv");
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  }, "member");

  expect(await screen.findByText("Request Security Review")).toBeTruthy();
  expect(screen.getByText(t("quickActionsReadOnly"))).toBeTruthy();
  // Workspace quick action has no edit/delete buttons for member.
  expect(screen.queryByRole("button", { name: t("quickActionEditNamed", { name: "Request Security Review" }) })).toBeNull();
  expect(screen.queryByRole("button", { name: t("quickActionDeleteNamed", { name: "Request Security Review" }) })).toBeNull();

  // Member CAN create a private quick action; visibility defaults to and is locked to private.
  click(t("quickActionCreateButton"));
  const createDialog = within(await screen.findByRole("dialog", { name: t("quickActionDialogCreateTitle") }));
  const visibilitySelect = createDialog.getByLabelText(t("quickActionVisibilityLabel")) as HTMLSelectElement;
  expect(visibilitySelect.value).toBe("private");
  expect(visibilitySelect.disabled).toBe(true);

  fireEvent.change(createDialog.getByLabelText(t("quickActionNameLabel")), { target: { value: "My Triage" } });
  fireEvent.change(createDialog.getByLabelText(t("quickActionPromptLabel")), { target: { value: "Check open edge cases." } });
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const mineList = await screen.findByRole("list", { name: t("quickActionsSectionMine") });
  expect(within(mineList).getByText("My Triage")).toBeTruthy();

  // Member CAN edit/delete their own private quick action.
  expect(within(mineList).getByRole("button", { name: t("quickActionEditNamed", { name: "My Triage" }) })).toBeTruthy();
  fireEvent.click(within(mineList).getByRole("button", { name: t("quickActionDeleteNamed", { name: "My Triage" }) }));
  const confirm = within(await screen.findByRole("dialog", { name: t("quickActionConfirmDelete") }));
  fireEvent.click(confirm.getByRole("button", { name: t("quickActionConfirmDelete") }));
  await waitFor(() => expect(screen.queryByText("My Triage")).toBeNull());

  expect(writes).toEqual([
    {
      path: "/api/quick-actions",
      method: "POST",
      body: {
        name: "My Triage",
        prompt: "Check open edge cases.",
        visibility: "private",
      },
    },
    {
      path: "/api/quick-actions/qa-member-priv",
      method: "DELETE",
      body: undefined,
    },
  ]);
});
