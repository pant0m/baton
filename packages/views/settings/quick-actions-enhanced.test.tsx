import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, archivedAgent, click, workspace } from "../test-support";
import { QuickActionsSettingsPage } from "./quick-actions-settings-page";
import { failure, library, mountSettings } from "./settings-test-support";

const now = "2026-12-01T00:00:00Z";

function makeQuickAction(overrides: Record<string, unknown> = {}) {
  return {
    id: "qa-1",
    workspace_id: workspace.id,
    name: "Audit Auth",
    description: "Check boundaries",
    prompt: "Review authentication boundaries.",
    target_agent_id: archivedAgent.id,
    target_squad_id: null,
    target_status_key: "review",
    use_count: 2,
    created_by: "alice",
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

test("QuickActionsSettingsPage warns on archived targets and validates prompt guardrails before submit", async () => {
  const { writes } = mountSettings(<QuickActionsSettingsPage />, path => {
    if (path === "/api/quick-actions") return Response.json({ quick_actions: [makeQuickAction()] });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    return failure("not_found", 404);
  });

  // Row shows missing/archived target warning badge.
  expect(await screen.findByText("Audit Auth")).toBeTruthy();
  expect(screen.getByText(t("quickActionMissingTarget"))).toBeTruthy();

  // Open create dialog and test mustache template & embedded mention validation.
  click(t("quickActionCreateButton"));
  const dialog = within(await screen.findByRole("dialog", { name: t("quickActionDialogCreateTitle") }));
  fireEvent.change(dialog.getByLabelText(t("quickActionNameLabel")), { target: { value: "Bad Template" } });
  fireEvent.change(dialog.getByLabelText(t("quickActionPromptLabel")), {
    target: { value: "Summarize {{issue_title}} right now." },
  });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(dialog.getByText(t("quickActionPromptTemplateUnsupported"))).toBeTruthy();
  expect(writes).toEqual([]);

  fireEvent.change(dialog.getByLabelText(t("quickActionPromptLabel")), {
    target: { value: "Ping [@Bot](mention://agent/00000000-0000-0000-0000-000000000001)." },
  });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(dialog.getByText(t("quickActionPromptMentionUnsupported")).textContent).toMatch(/成员.*智能体.*小队.*@all/u);
  expect(writes).toEqual([]);

  fireEvent.change(dialog.getByLabelText(t("quickActionPromptLabel")), { target: { value: "Notify [@all](mention://all)." } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(dialog.getByText(t("quickActionPromptMentionUnsupported"))).toBeTruthy();
  expect(writes).toEqual([]);
});
