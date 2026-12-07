import { createApiClient, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AppShell } from "../layout/app-shell";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, me, setup, workspace } from "../test-support";
import { ChatDetailPage } from "./chat-detail-page";

const now = "2026-12-01T00:00:00Z";

const runtimeMac = {
  id: "rt-mac",
  workspace_id: workspace.id,
  owner_user_id: "alice",
  machine_id: "machine-1",
  machine_name: "Mac Studio",
  cli_kind: "claude",
  cli_version: "2.1.0",
  max_concurrency: 2,
  boot_id: "boot-1",
  generation: 1,
  last_heartbeat_at: now,
  created_at: now,
  updated_at: now,
  online: true,
};

const coder = {
  ...activeAgent,
  id: "agent-coder",
  name: "Coder Bot",
  runtime_id: runtimeMac.id,
};

const members = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
];

const projects = [
  {
    id: "proj-1",
    name: "Core Platform",
    icon: "rocket",
    status: "in_progress",
    priority: "medium",
    lead: null,
    start_date: null,
    target_date: null,
    workflow_id: "wf-default",
    creator: { type: "member", id: "alice" },
    created_at: now,
    updated_at: now,
    progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
  },
];

function wireChat(overrides: Record<string, unknown> = {}) {
  return {
    id: "chat-synth",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    agent_id: coder.id,
    title: "重构鉴权网关讨论",
    visibility: "private",
    next_turn_seq: 15,
    pending_draft_recovery: null,
    archived_at: null,
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

function wireMessage(turnSeq: number, overrides: Record<string, unknown> = {}) {
  return {
    id: `msg-${turnSeq}`,
    workspace_id: workspace.id,
    chat_id: "chat-synth",
    turn_seq: turnSeq,
    role: turnSeq % 2 === 1 ? "user" : "assistant",
    author_type: turnSeq % 2 === 1 ? "member" : "agent",
    author_id: turnSeq % 2 === 1 ? "alice" : coder.id,
    body: `讨论轮次 #${turnSeq} 的核心方案说明`,
    run_id: null,
    steered_run_id: null,
    status: "committed",
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

function wireIssue(id: string, identifier: string, title: string) {
  return {
    id,
    workspace_id: workspace.id,
    project_id: "proj-1",
    parent_id: null,
    identifier,
    number: Number(identifier.split("-")[1] ?? "1"),
    title,
    description: "",
    status_key: "todo",
    priority: "high",
    assignee: { type: "agent", id: coder.id },
    creator: { type: "member", id: "alice" },
    start_date: null,
    due_date: null,
    position: 1000,
    revision: 1,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    labels: [],
    created_at: now,
    updated_at: now,
  };
}

test("ChatSynthesisDialog auto-synthesizes latest 12 turns, re-synthesizes on selection change, edits subtasks with dependencies, and shows atomic receipt", async () => {
  // 14 non-empty turns + 1 empty turn -> default selection should pick latest 12 non-empty (msg-3 .. msg-14).
  const messages = [
    ...Array.from({ length: 14 }, (_, idx) => wireMessage(idx + 1)),
    wireMessage(15, { id: "msg-empty", body: "   " }),
  ];

  const { writes } = mountSettings(<ChatDetailPage id="chat-synth" />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/chats/chat-synth" && method === "GET") {
      return Response.json({
        chat: wireChat(),
        messages,
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [coder] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members });
    if (path === "/api/projects") return Response.json({ projects });
    if (path === "/api/chats/chat-synth/synthesize-draft" && method === "POST") {
      const ids = (input.message_ids ?? []) as string[];
      return Response.json({
        draft: {
          title: ids.length === 11 ? "精简后的鉴权网关重构" : "鉴权网关统一重构",
          description: "整合 OAuth 与 API Key 鉴权中间件。",
          acceptance_criteria: "- 所有单元测试通过\n- 覆盖过期 Token 场景",
          suggested_subtasks: [
            { title: "定义统一鉴权接口", description: "拆出 AuthProvider", depends_on_indices: [] },
            { title: "迁移中间件实现", description: "", depends_on_indices: [0] },
          ],
          source_message_ids: ids,
        },
      });
    }
    if (path === "/api/chats/chat-synth/publish-issue-bundle" && method === "POST") {
      return Response.json({
        parent: wireIssue("iss-parent", "ACM-101", String(input.title)),
        subtasks: [
          wireIssue("iss-sub-1", "ACM-102", "定义统一鉴权接口 v2"),
          wireIssue("iss-sub-2", "ACM-103", "补齐回归集成测试"),
        ],
        dependencies_created: 1,
      }, { status: 201 });
    }
    return failure("not_found", 404);
  });

  // Open dialog from ChatDetailPage header button.
  fireEvent.click(await screen.findByRole("button", { name: t("chatMoreActions") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("chatSynthesisOpen") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("chatSynthesisDialogTitle") }));

  // Auto-synthesized with latest 12 non-empty messages.
  await waitFor(() => {
    expect((dialog.getByLabelText(t("issueTitle")) as HTMLInputElement).value).toBe("鉴权网关统一重构");
  });
  expect(writes[0]).toEqual({
    path: "/api/chats/chat-synth/synthesize-draft",
    method: "POST",
    body: {
      message_ids: Array.from({ length: 12 }, (_, idx) => `msg-${idx + 3}`),
    },
  });
  expect(dialog.getByText(t("chatSynthesisTurnsSelected", { selected: 12, total: 14 }))).toBeTruthy();

  // Uncheck msg-14 and re-synthesize.
  const turnsList = dialog.getByRole("list", { name: t("chatSynthesisTurnsLabel") });
  const checkboxes = within(turnsList).getAllByRole<HTMLInputElement>("checkbox");
  expect(checkboxes).toHaveLength(14);
  expect(checkboxes[0]?.checked).toBe(false);
  expect(checkboxes[1]?.checked).toBe(false);
  expect(checkboxes[2]?.checked).toBe(true);
  expect(checkboxes[13]?.checked).toBe(true);

  fireEvent.click(checkboxes[13]!);
  expect(dialog.getByText(t("chatSynthesisTurnsSelected", { selected: 11, total: 14 }))).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisResynthesize") }));
  await waitFor(() => {
    expect((dialog.getByLabelText(t("issueTitle")) as HTMLInputElement).value).toBe("精简后的鉴权网关重构");
  });

  // Edit parent metadata and subtasks (edit #1, remove #2, add new #2 depending on #1).
  const projectSelect = dialog.getByLabelText(t("runContextProject"));
  await within(projectSelect).findByRole("option", { name: "Core Platform" });
  fireEvent.change(projectSelect, { target: { value: "proj-1" } });
  fireEvent.change(dialog.getByLabelText(t("issuePriority")), { target: { value: "high" } });
  const assigneeSelect = dialog.getByLabelText(t("issueAssignee"));
  await within(assigneeSelect).findByRole("option", { name: /Coder Bot/u });
  fireEvent.change(assigneeSelect, { target: { value: `agent:${coder.id}` } });

  fireEvent.change(dialog.getByLabelText(t("chatSynthesisSubtaskTitleLabel", { index: 1 })), {
    target: { value: "定义统一鉴权接口 v2" },
  });
  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisSubtaskRemove", { index: 2 }) }));
  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisSubtasksAdd") }));
  fireEvent.change(dialog.getByLabelText(t("chatSynthesisSubtaskTitleLabel", { index: 2 })), {
    target: { value: "补齐回归集成测试" },
  });
  const subtask2Deps = dialog.getByRole("group", { name: t("chatSynthesisSubtaskDepLabel", { index: 2 }) });
  fireEvent.click(within(subtask2Deps).getByRole("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 1 }) }));

  // Submit atomic bundle.
  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisPublishSubmit") }));

  // Verify receipt banner with parent link and subtask links.
  expect(await dialog.findByText(t("chatSynthesisReceiptTitle"))).toBeTruthy();
  const parentLink = dialog.getByRole("link", { name: "ACM-101 · 精简后的鉴权网关重构" });
  expect(parentLink.getAttribute("href")).toBe(paths.issue(workspace.slug, "ACM-101"));
  expect(dialog.getByText(new RegExp(t("chatSynthesisReceiptSubtasks", { count: 2 }), "u"))).toBeTruthy();
  expect(dialog.getByText(new RegExp(t("chatSynthesisReceiptDeps", { count: 1 }), "u"))).toBeTruthy();
  expect(dialog.getByRole("link", { name: "ACM-102 · 定义统一鉴权接口 v2" }).getAttribute("href"))
    .toBe(paths.issue(workspace.slug, "ACM-102"));
  expect(dialog.getByRole("link", { name: "ACM-103 · 补齐回归集成测试" }).getAttribute("href"))
    .toBe(paths.issue(workspace.slug, "ACM-103"));

  // Check exact atomic publish payload (source_message_id should be latest selected = msg-13).
  expect(writes[2]).toEqual({
    path: "/api/chats/chat-synth/publish-issue-bundle",
    method: "POST",
    body: {
      source_message_id: "msg-13",
      title: "精简后的鉴权网关重构",
      description: "整合 OAuth 与 API Key 鉴权中间件。",
      acceptance_criteria: "- 所有单元测试通过\n- 覆盖过期 Token 场景",
      project_id: "proj-1",
      priority: "high",
      assignee_type: "agent",
      assignee_id: coder.id,
      subtasks: [
        { title: "定义统一鉴权接口 v2", description: "拆出 AuthProvider" },
        { title: "补齐回归集成测试", depends_on_indices: [0] },
      ],
    },
  });
});

test("QuickChatDrawer exposes synthesis action when active chat has messages and opens ChatSynthesisDialog", async () => {
  const chat = wireChat({ id: "chat-qc", title: "快速讨论" });
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const { pathname } = new URL(String(url));
    const method = init?.method ?? "GET";
    if (pathname === "/api/pins") return Response.json({ pins: [] });
    if (pathname === "/api/agents") return Response.json({ agents: [coder] });
    if (pathname === "/api/squads") return Response.json({ squads: [] });
    if (pathname === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (pathname === "/api/members") return Response.json({ members });
    if (pathname === "/api/projects") return Response.json({ projects });
    if (pathname === "/api/chats" && method === "GET") return Response.json({ chats: [chat], next_cursor: null });
    if (pathname === "/api/chats/chat-qc" && method === "GET") {
      return Response.json({
        chat,
        messages: [wireMessage(1, { id: "qc-1", chat_id: "chat-qc", body: "先定接口再拆分任务" })],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (pathname === "/api/chats/chat-qc/synthesize-draft" && method === "POST") {
      return Response.json({
        draft: {
          title: "接口定义与拆分",
          description: "来自快捷对话的提炼结果",
          acceptance_criteria: "",
          suggested_subtasks: [],
          source_message_ids: ["qc-1"],
        },
      });
    }
    return failure("not_found", 404);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <AppShell>content</AppShell>
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me, navigation: { pathname: paths.issues(workspace.slug) } },
  );

  await screen.findByText("content");
  fireEvent.click(screen.getByRole("button", { name: t("quickChatLauncher") }));
  const drawer = within(await screen.findByRole("region", { name: t("quickChatTitle") }));

  fireEvent.click(await drawer.findByRole("combobox", { name: t("quickChatSwitchLabel") }));
  fireEvent.click(await drawer.findByRole("option", { name: /^快速讨论/u }));

  fireEvent.click(await drawer.findByRole("button", { name: t("chatMoreActions") }));
  const openBtn = drawer.getByRole("menuitem", { name: t("chatSynthesisOpen") });
  fireEvent.click(openBtn);

  const dialog = within(await screen.findByRole("dialog", { name: t("chatSynthesisDialogTitle") }));
  await waitFor(() => {
    expect((dialog.getByLabelText(t("issueTitle")) as HTMLInputElement).value).toBe("接口定义与拆分");
  });
});

test("ChatSynthesisDialog preserves multi-predecessor diamond DAG dependencies across load, editing, row removal, blank-row skipping, and publish", async () => {
  const messages = [wireMessage(1), wireMessage(2)];

  const { writes } = mountSettings(<ChatDetailPage id="chat-synth" />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/chats/chat-synth" && method === "GET") {
      return Response.json({
        chat: wireChat({ next_turn_seq: 3 }),
        messages,
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [coder] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members });
    if (path === "/api/projects") return Response.json({ projects });
    if (path === "/api/chats/chat-synth/synthesize-draft" && method === "POST") {
      return Response.json({
        draft: {
          title: "菱形依赖发布流水线",
          description: "验证多前置依赖保留与索引重排",
          acceptance_criteria: "- 联调子任务同时依赖前后端子任务",
          suggested_subtasks: [
            { title: "临时前置准备", description: "", depends_on_indices: [] },
            { title: "后端接口实现", description: "API", depends_on_indices: [0] },
            { title: "前端页面实现", description: "UI", depends_on_indices: [0] },
            { title: "待清空草稿行", description: "", depends_on_indices: [1] },
            { title: "端到端联调验收", description: "E2E", depends_on_indices: [1, 2, 3, 2, 99] },
          ],
          source_message_ids: ["msg-1", "msg-2"],
        },
      });
    }
    if (path === "/api/chats/chat-synth/publish-issue-bundle" && method === "POST") {
      return Response.json({
        parent: wireIssue("iss-diamond", "ACM-201", String(input.title)),
        subtasks: [
          wireIssue("iss-d1", "ACM-202", "后端接口实现"),
          wireIssue("iss-d2", "ACM-203", "前端页面实现"),
          wireIssue("iss-d3", "ACM-204", "端到端联调验收"),
        ],
        dependencies_created: 2,
      }, { status: 201 });
    }
    return failure("not_found", 404);
  });

  fireEvent.click(await screen.findByRole("button", { name: t("chatMoreActions") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("chatSynthesisOpen") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("chatSynthesisDialogTitle") }));

  await waitFor(() => {
    expect((dialog.getByLabelText(t("issueTitle")) as HTMLInputElement).value).toBe("菱形依赖发布流水线");
  });

  // Initial load preserves ALL valid deduplicated predecessors on subtask #5 (indices 1, 2, 3 -> #2, #3, #4).
  const initialDeps5 = dialog.getByRole("group", { name: t("chatSynthesisSubtaskDepLabel", { index: 5 }) });
  expect(within(initialDeps5).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 1 }) }).checked).toBe(false);
  expect(within(initialDeps5).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 2 }) }).checked).toBe(true);
  expect(within(initialDeps5).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 3 }) }).checked).toBe(true);
  expect(within(initialDeps5).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 4 }) }).checked).toBe(true);

  // Remove subtask #1 -> remaining subtasks shift down and all predecessor indices remap cleanly.
  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisSubtaskRemove", { index: 1 }) }));

  const remappedDeps4 = dialog.getByRole("group", { name: t("chatSynthesisSubtaskDepLabel", { index: 4 }) });
  const dep1Box = within(remappedDeps4).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 1 }) });
  const dep2Box = within(remappedDeps4).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 2 }) });
  const dep3Box = within(remappedDeps4).getByRole<HTMLInputElement>("checkbox", { name: t("chatSynthesisSubtaskDepOption", { index: 3 }) });
  expect(dep1Box.checked).toBe(true);
  expect(dep2Box.checked).toBe(true);
  expect(dep3Box.checked).toBe(true);

  // Toggle predecessor #2 off and back on to verify multi-select interactive editing.
  fireEvent.click(dep2Box);
  expect(dep2Box.checked).toBe(false);
  expect(dep1Box.checked).toBe(true);
  fireEvent.click(dep2Box);
  expect(dep2Box.checked).toBe(true);

  // Blank out subtask #3 so submit skips it and drops its dependency while keeping both #1 and #2 -> [0, 1].
  fireEvent.change(dialog.getByLabelText(t("chatSynthesisSubtaskTitleLabel", { index: 3 })), {
    target: { value: "   " },
  });

  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisPublishSubmit") }));
  expect(await dialog.findByText(t("chatSynthesisReceiptTitle"))).toBeTruthy();

  expect(writes[1]).toEqual({
    path: "/api/chats/chat-synth/publish-issue-bundle",
    method: "POST",
    body: {
      source_message_id: "msg-2",
      title: "菱形依赖发布流水线",
      description: "验证多前置依赖保留与索引重排",
      acceptance_criteria: "- 联调子任务同时依赖前后端子任务",
      priority: "none",
      subtasks: [
        { title: "后端接口实现", description: "API" },
        { title: "前端页面实现", description: "UI" },
        { title: "端到端联调验收", description: "E2E", depends_on_indices: [0, 1] },
      ],
    },
  });
});

test("ChatSynthesisDialog renders and validates required task custom fields before publishing bundle", async () => {
  const messages = [wireMessage(1), wireMessage(2)];

  const { writes } = mountSettings(<ChatDetailPage id="chat-synth" />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/chats/chat-synth" && method === "GET") {
      return Response.json({
        chat: wireChat({ next_turn_seq: 3 }),
        messages,
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [coder] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members });
    if (path === "/api/projects") return Response.json({ projects });
    if (path === "/api/issue-types") {
      return Response.json({
        issue_types: [{
          id: "type-task",
          key: "task",
          name: "Task",
          color: "#64748b",
          icon: "task",
          description: "",
          default_assignee: null,
          workflow_id: null,
          acceptance_template: "",
          fields: [
            { key: "service_owner", name: "Service Owner", kind: "text", required: true, placeholder: "platform", options: [] },
          ],
          is_builtin: true,
          position: 0,
          created_at: now,
          updated_at: now,
        }],
      });
    }
    if (path === "/api/chats/chat-synth/synthesize-draft" && method === "POST") {
      return Response.json({
        draft: {
          title: "带必填字段的任务包",
          description: "描述",
          acceptance_criteria: "",
          suggested_subtasks: [{ title: "子任务 1", description: "", depends_on_indices: [] }],
          source_message_ids: ["msg-1", "msg-2"],
        },
      });
    }
    if (path === "/api/chats/chat-synth/publish-issue-bundle" && method === "POST") {
      return Response.json({
        parent: wireIssue("iss-req", "ACM-301", String(input.title)),
        subtasks: [wireIssue("iss-req-1", "ACM-302", "子任务 1")],
        dependencies_created: 0,
      }, { status: 201 });
    }
    return failure("not_found", 404);
  });

  fireEvent.click(await screen.findByRole("button", { name: t("chatMoreActions") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("chatSynthesisOpen") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("chatSynthesisDialogTitle") }));
  await waitFor(() => {
    expect((dialog.getByLabelText(t("issueTitle")) as HTMLInputElement).value).toBe("带必填字段的任务包");
  });

  const ownerField = await dialog.findByLabelText("Service Owner");
  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisPublishSubmit") }));
  expect(await dialog.findByText(t("issueTypeCfgRequiredField", { name: "Service Owner" }))).toBeTruthy();
  expect(writes.some(w => w.path.endsWith("/publish-issue-bundle"))).toBe(false);

  fireEvent.change(ownerField, { target: { value: "gateway-team" } });
  fireEvent.click(dialog.getByRole("button", { name: t("chatSynthesisPublishSubmit") }));
  expect(await dialog.findByText(t("chatSynthesisReceiptTitle"))).toBeTruthy();
  expect(writes.at(-1)).toEqual({
    path: "/api/chats/chat-synth/publish-issue-bundle",
    method: "POST",
    body: {
      source_message_id: "msg-2",
      title: "带必填字段的任务包",
      description: "描述",
      acceptance_criteria: "",
      priority: "none",
      custom_fields: { service_owner: "gateway-team" },
      subtasks: [{ title: "子任务 1" }],
    },
  });
});
