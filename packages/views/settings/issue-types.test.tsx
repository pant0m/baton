import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, click, workspace } from "../test-support";
import { IssueTypesPage } from "./issue-types-page";
import { failure, mountSettings, step, workflow } from "./settings-test-support";

const now = "2026-12-01T00:00:00Z";

const triageFlow = {
  ...workflow([step("todo", 0), step("review", 1), step("done", 2)], false),
  id: "wf-triage",
  name: "Bug Triage Flow",
};

const defaultFlow = {
  ...workflow([step("todo", 0), step("done", 1)], true),
  id: "wf-default",
};

const squad = {
  id: "squad-qa",
  workspace_id: workspace.id,
  name: "QA Squad",
  description: "",
  instructions: "",
  mode: "direct_handoff",
  leader_agent_id: activeAgent.id,
  members: [],
  created_by: "alice",
  archived_at: null,
  created_at: now,
  updated_at: now,
};

function makeBuiltinTypes() {
  return [
    {
      id: "type-task",
      key: "task",
      name: "通用任务",
      color: "#64748b",
      icon: "task",
      description: "",
      default_assignee: null,
      workflow_id: null,
      acceptance_template: "",
      fields: [],
      is_builtin: true,
      position: 0,
      created_at: now,
      updated_at: now,
    },
    {
      id: "type-bug",
      key: "bug",
      name: "缺陷",
      color: "#dc2626",
      icon: "bug",
      description: "",
      default_assignee: null,
      workflow_id: null,
      acceptance_template: "- 根因定位清晰\n- 附带回归测试用例验证修复",
      fields: [
        { key: "repro_env", name: "复现环境", kind: "text", required: false, placeholder: "如 macOS", options: [] },
      ],
      is_builtin: true,
      position: 1,
      created_at: now,
      updated_at: now,
    },
    {
      id: "type-research",
      key: "research",
      name: "调研",
      color: "#8b5cf6",
      icon: "search",
      description: "",
      default_assignee: null,
      workflow_id: null,
      acceptance_template: "- 核心问题均有实证结论",
      fields: [],
      is_builtin: true,
      position: 2,
      created_at: now,
      updated_at: now,
    },
  ];
}

test("IssueTypesPage lists built-in types, creates custom types with dynamic fields, edits built-in types with locked key, and deletes custom types", async () => {
  let issueTypes: Record<string, unknown>[] = makeBuiltinTypes();

  const { writes } = mountSettings(<IssueTypesPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/issue-types" && method === "GET") {
      return Response.json({ issue_types: issueTypes });
    }
    if (path === "/api/workflows" && method === "GET") {
      return Response.json({ workflows: [defaultFlow, triageFlow] });
    }
    if (path === "/api/members" && method === "GET") {
      return Response.json({
        members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" }],
      });
    }
    if (path === "/api/agents" && method === "GET") {
      return Response.json({ agents: [activeAgent] });
    }
    if (path === "/api/squads" && method === "GET") {
      return Response.json({ squads: [squad] });
    }
    if (path === "/api/issue-types" && method === "POST") {
      const created = {
        id: "type-incident",
        key: (input.key as string | undefined) ?? "incident",
        name: input.name,
        color: input.color ?? "#3b82f6",
        icon: "task",
        description: "",
        default_assignee: input.default_assignee ?? null,
        workflow_id: input.workflow_id ?? null,
        acceptance_template: input.acceptance_template ?? "",
        fields: input.fields ?? [],
        is_builtin: false,
        position: 3,
        created_at: now,
        updated_at: now,
      };
      issueTypes = [...issueTypes, created];
      return Response.json({ issue_type: created }, { status: 201 });
    }
    if (path.startsWith("/api/issue-types/") && method === "PATCH") {
      const id = path.slice("/api/issue-types/".length);
      issueTypes = issueTypes.map(item => (item.id === id ? { ...item, ...input } : item));
      return Response.json({ issue_type: issueTypes.find(item => item.id === id) });
    }
    if (path.startsWith("/api/issue-types/") && method === "DELETE") {
      const id = path.slice("/api/issue-types/".length);
      issueTypes = issueTypes.filter(item => item.id !== id);
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });

  // Lists built-in types, badges, template preview, and field counts.
  expect(await screen.findByText("通用任务")).toBeTruthy();
  expect(screen.getByText("缺陷")).toBeTruthy();
  expect(screen.getByText("调研")).toBeTruthy();
  expect(screen.getAllByText(t("issueTypeCfgBuiltin"))).toHaveLength(3);
  expect(screen.getByText(t("issueTypeCfgFieldsCount", { count: 1 }))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("issueTypeCfgDeleteNamed", { name: "缺陷" }) })).toBeNull();

  // Create a custom issue type with dynamic custom fields.
  click(t("issueTypeCfgNew"));
  const createDialog = within(await screen.findByRole("dialog", { name: t("issueTypeCfgNew") }));

  // Submitting blank name validates name required.
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));
  expect(createDialog.getByText(t("issueTypeCfgNameRequired"))).toBeTruthy();

  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgNameLabel")), {
    target: { value: "线上事故" },
  });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgKeyLabel")), {
    target: { value: "incident" },
  });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgColorHexLabel")), {
    target: { value: "#f97316" },
  });
  await createDialog.findByRole("option", { name: activeAgent.name });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgAssigneeLabel")), {
    target: { value: `agent:${activeAgent.id}` },
  });
  await createDialog.findByRole("option", { name: triageFlow.name });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgWorkflowLabel")), {
    target: { value: triageFlow.id },
  });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgAcceptanceTemplateLabel")), {
    target: { value: "- 复盘报告归档\n- 监控告警补齐" },
  });

  // Add two custom fields, remove the second one, and configure the first as required select.
  fireEvent.click(createDialog.getByRole("button", { name: t("issueTypeCfgFieldsAdd") }));
  fireEvent.click(createDialog.getByRole("button", { name: t("issueTypeCfgFieldsAdd") }));
  const removeButtons = createDialog.getAllByRole("button", { name: t("issueTypeCfgFieldRemove") });
  expect(removeButtons).toHaveLength(2);
  fireEvent.click(removeButtons[1]!);

  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgFieldName")), {
    target: { value: "事故等级" },
  });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgFieldKey")), {
    target: { value: "severity_level" },
  });
  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgFieldKind")), {
    target: { value: "select" },
  });

  // Missing select options triggers field validation error.
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));
  expect(createDialog.getByText(t("issueTypeCfgFieldsValidationError"))).toBeTruthy();

  fireEvent.change(createDialog.getByLabelText(t("issueTypeCfgFieldOptions")), {
    target: { value: "P0, P1，P2" },
  });
  fireEvent.click(createDialog.getByRole("checkbox", { name: t("issueTypeCfgFieldRequired") }));
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("线上事故")).toBeTruthy();
  expect(screen.getByText(t("issueTypeCfgDefaultAssigneeBadge", { name: activeAgent.name }))).toBeTruthy();
  expect(screen.getByText(t("issueTypeCfgWorkflowBadge", { name: triageFlow.name }))).toBeTruthy();

  // Edit built-in "缺陷": key input is disabled and omitted from PATCH payload.
  fireEvent.click(screen.getByRole("button", { name: t("issueTypeCfgEditNamed", { name: "缺陷" }) }));
  const editDialog = within(await screen.findByRole("dialog", { name: t("issueTypeCfgEditTitle") }));
  const keyInput = editDialog.getByLabelText(t("issueTypeCfgKeyEditLabel")) as HTMLInputElement;
  expect(keyInput.disabled).toBe(true);
  expect(keyInput.value).toBe("bug");

  fireEvent.change(editDialog.getByLabelText(t("issueTypeCfgAssigneeLabel")), {
    target: { value: `squad:${squad.id}` },
  });
  fireEvent.change(editDialog.getByLabelText(t("issueTypeCfgWorkflowLabel")), {
    target: { value: triageFlow.id },
  });
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  // Delete custom "线上事故": confirm dialog warns issues revert to 通用任务.
  fireEvent.click(screen.getByRole("button", { name: t("issueTypeCfgDeleteNamed", { name: "线上事故" }) }));
  const confirm = within(await screen.findByRole("dialog", { name: t("issueTypeCfgConfirmDelete") }));
  expect(confirm.getByText(t("issueTypeCfgDeleteWarning", { name: "线上事故" }))).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: t("issueTypeCfgConfirmDelete") }));
  await waitFor(() => expect(screen.queryByText("线上事故")).toBeNull());

  expect(writes).toEqual([
    {
      path: "/api/issue-types",
      method: "POST",
      body: {
        key: "incident",
        name: "线上事故",
        color: "#f97316",
        default_assignee: { type: "agent", id: activeAgent.id },
        workflow_id: triageFlow.id,
        acceptance_template: "- 复盘报告归档\n- 监控告警补齐",
        fields: [
          {
            key: "severity_level",
            name: "事故等级",
            kind: "select",
            required: true,
            placeholder: "",
            options: ["P0", "P1", "P2"],
          },
        ],
      },
    },
    {
      path: "/api/issue-types/type-bug",
      method: "PATCH",
      body: {
        name: "缺陷",
        color: "#dc2626",
        default_assignee: { type: "squad", id: squad.id },
        workflow_id: triageFlow.id,
        acceptance_template: "- 根因定位清晰\n- 附带回归测试用例验证修复",
        fields: [
          {
            key: "repro_env",
            name: "复现环境",
            kind: "text",
            required: false,
            placeholder: "如 macOS",
            options: [],
          },
        ],
      },
    },
    {
      path: "/api/issue-types/type-incident",
      method: "DELETE",
      body: undefined,
    },
  ]);
});

test("IssueTypesPage is read-only for regular workspace members", async () => {
  mountSettings(
    <IssueTypesPage />,
    path => {
      if (path === "/api/issue-types") return Response.json({ issue_types: makeBuiltinTypes() });
      if (path === "/api/workflows") return Response.json({ workflows: [defaultFlow] });
      if (path === "/api/members") return Response.json({ members: [] });
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/squads") return Response.json({ squads: [] });
      return failure("not_found", 404);
    },
    "member",
  );

  expect(await screen.findByText(t("issueTypeCfgReadOnly"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("issueTypeCfgNew") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("issueTypeCfgEditNamed", { name: "缺陷" }) })).toBeNull();
});
