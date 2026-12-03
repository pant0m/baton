import { AgentSchema, StatusListSchema, type Agent, type ResolvedIssueWorkflow, type Status } from "@baton/core";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeAll, expect, test } from "vitest";
import { t } from "../i18n";
import { useIssueStartConfirmation } from "./issue-start-confirm";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const timestamp = "2026-12-04T00:00:00Z";
const chief: Agent = AgentSchema.parse({
  id: "agent-chief",
  workspace_id: "ws-1",
  name: "接力官",
  description: "",
  instructions: "",
  avatar_color: "#3077A7",
  avatar_seed: "chief",
  status: "online",
  runtime_id: "rt-1",
  model: "",
  reasoning_effort: "",
  thinking_level: "",
  max_concurrency: 1,
  custom_args: [],
  env_keys: [],
  skill_ids: [],
  is_chief_of_staff: true,
  visibility: "workspace",
  archived_at: null,
  created_by: "user-1",
  created_at: timestamp,
  updated_at: timestamp,
});

const loadedStatuses: readonly Status[] = StatusListSchema.parse({
  statuses: [
    { key: "backlog", name: "Backlog", category: "backlog", position: 0, is_builtin: true, color: "#667484" },
    { key: "todo", name: "Todo", category: "unstarted", position: 1, is_builtin: true, color: "#667484" },
  ],
}).statuses;

const defaultWorkflow: ResolvedIssueWorkflow = {
  workflowId: "wf-1",
  isScoped: false,
  steps: [
    {
      statusKey: "backlog",
      position: 0,
      handler: { type: "none", id: null },
      instructions: "",
      nextStatusKey: null,
      backStatusKey: null,
      effectiveNextStatusKey: "todo",
      requiresReview: false,
    },
    {
      statusKey: "todo",
      position: 1,
      handler: { type: "none", id: null },
      instructions: "",
      nextStatusKey: null,
      backStatusKey: null,
      effectiveNextStatusKey: null,
      requiresReview: false,
    },
  ],
};

function Harness({ statuses, agents }: { statuses: readonly Status[]; agents?: readonly Agent[] }) {
  const start = useIssueStartConfirmation(statuses, agents);
  return <>
    <button
      type="button"
      onClick={() => start.confirmBacklogExit(
        [{
          issue: {
            assignee: { type: "agent", id: chief.id },
            statusKey: "backlog",
            projectId: null,
            waitingCount: 0,
            startDeferred: false,
          },
          workflow: defaultWorkflow,
        }],
        "todo",
        () => {},
      )}
    >
      Trigger
    </button>
    {start.dialog}
  </>;
}

test("backlog exit confirmation localizes builtin status key and resolves assignee name once loaded", async () => {
  const { rerender } = render(<Harness statuses={[]} agents={undefined} />);
  fireEvent.click(screen.getByRole("button", { name: "Trigger" }));

  const dialog = await screen.findByRole("dialog", { name: t("issueBacklogStartTitle") });
  expect(dialog.textContent).toContain(t("statusTodo"));
  expect(dialog.textContent).not.toContain("todo");

  rerender(<Harness statuses={loadedStatuses} agents={[chief]} />);
  expect(dialog.textContent).toContain("接力官");
  expect(dialog.textContent).not.toContain(t("issueAgentUnavailable"));
});
