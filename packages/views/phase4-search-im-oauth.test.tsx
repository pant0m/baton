import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { AgentDetailPage } from "./agents/agent-detail-page";
import { t } from "./i18n";
import { CommandPalette } from "./layout/command-palette";
import { MCPSettingsPage } from "./mcp/mcp-settings-page";
import { AutopilotsPage } from "./settings/autopilots-page";
import { failure, mountSettings } from "./settings/settings-test-support";
import { activeAgent, click, fill, workspace } from "./test-support";

const now = "2026-12-01T08:00:00Z";

test("CommandPalette renders category pills, highlights code-point matchRanges with <mark>, guards IME Enter, and navigates across all 5 kinds", async () => {
  const onClose = vi.fn();
  const onCreateIssue = vi.fn();
  const searchQueries: Array<{ q: string | null; category: string | null; limit: string | null }> = [];

  const allResults = [
    {
      kind: "issue",
      id: "iss-10",
      title: "Fix PKCE Redirect",
      subtitle: "In Progress",
      // Rocket emoji is 2 UTF-16 code units but 1 Unicode code point: indices [2, 6] slice "PKCE".
      snippet: "\u{1F680} PKCE token exchange",
      match_ranges: [[2, 6]],
      issue_identifier: "ACM-10",
      doc_id: null,
      chat_id: null,
      project_id: null,
      updated_at: now,
    },
    {
      kind: "comment",
      id: "cmt-11",
      title: "ACM-11",
      subtitle: "Comment on ACM-11",
      snippet: "Reviewed PKCE callback",
      match_ranges: [[9, 13]],
      issue_identifier: "ACM-11",
      doc_id: null,
      chat_id: null,
      project_id: null,
      updated_at: now,
    },
    {
      kind: "doc",
      id: "doc-row-7",
      title: "Auth Spec",
      subtitle: "Architecture",
      snippet: "Remote MCP PKCE design",
      match_ranges: [[11, 15]],
      issue_identifier: null,
      doc_id: "doc-7",
      chat_id: null,
      project_id: null,
      updated_at: now,
    },
    {
      kind: "chat",
      id: "chat-row-3",
      title: "Security Review",
      subtitle: "With Atlas",
      snippet: "Discussed PKCE state parameter",
      match_ranges: [[10, 14]],
      issue_identifier: null,
      doc_id: null,
      chat_id: "chat-3",
      project_id: null,
      updated_at: now,
    },
    {
      kind: "project",
      id: "proj-row-2",
      title: "Identity Core",
      subtitle: "Active",
      snippet: "PKCE rollout milestone",
      match_ranges: [[0, 4]],
      issue_identifier: null,
      doc_id: null,
      chat_id: null,
      project_id: "proj-2",
      updated_at: now,
    },
  ];

  const { navigation } = mountSettings(
    <CommandPalette onClose={onClose} onCreateIssue={onCreateIssue} />,
    (path, method, _body, search) => {
      if (path === "/api/search" && method === "GET") {
        const q = search.get("q");
        const category = search.get("category");
        const limit = search.get("limit");
        searchQueries.push({ q, category, limit });
        const filtered = category ? allResults.filter(item => item.kind === category) : allResults;
        return Response.json({ query: q ?? "", results: filtered });
      }
      if (path === "/api/statuses") return Response.json({ statuses: [] });
      if (path === "/api/projects") return Response.json({ projects: [] });
      if (path === "/api/skills") return Response.json({ skills: [] });
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/squads") return Response.json({ squads: [] });
      return failure("not_found", 404);
    },
  );

  // Category filter pills are hidden when query is blank.
  expect(screen.queryByRole("group", { name: t("commandSearchFilterLabel") })).toBeNull();

  const input = screen.getByRole("combobox", { name: t("quickSearch") });
  fireEvent.change(input, { target: { value: "PKCE" } });

  // Category filter pills appear as soon as query.trim().length > 0.
  const filterGroup = screen.getByRole("group", { name: t("commandSearchFilterLabel") });
  expect(within(filterGroup).getByRole("button", { name: t("commandSearchCategoryAll") }).getAttribute("aria-pressed")).toBe("true");
  for (const key of [
    "commandSearchCategoryIssues",
    "commandSearchCategoryComments",
    "commandSearchCategoryDocs",
    "commandSearchCategoryChats",
    "commandSearchCategoryProjects",
  ] as const) {
    expect(within(filterGroup).getByRole("button", { name: t(key) })).toBeTruthy();
  }

  expect(await screen.findByRole("option", { name: /Fix PKCE Redirect/u })).toBeTruthy();
  expect(searchQueries.at(-1)).toEqual({ q: "PKCE", category: null, limit: "24" });

  // Verify UTF-8 code-point slicing highlighted "PKCE" inside <mark> even after astral rocket emoji.
  const marks = document.querySelectorAll("mark");
  expect(marks.length).toBeGreaterThanOrEqual(5);
  expect(Array.from(marks).every(mark => mark.textContent === "PKCE")).toBe(true);
  expect(marks[0]?.className).toContain("bg-warning-surface");

  // Guard Enter during IME composition: must NOT navigate.
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });
  expect(navigation.push).not.toHaveBeenCalled();

  // Normal Enter navigates to the first active result (Issue ACM-10).
  fireEvent.keyDown(input, { key: "Enter" });
  expect(navigation.push).toHaveBeenLastCalledWith("/acme-inc/issues/ACM-10");

  // Click Comment, Chat, and Project rows to verify direct navigation targets.
  fireEvent.click(screen.getByText("Comment on ACM-11"));
  expect(navigation.push).toHaveBeenLastCalledWith("/acme-inc/issues/ACM-11#comment-cmt-11");

  fireEvent.click(screen.getByText("Security Review"));
  expect(navigation.push).toHaveBeenLastCalledWith("/acme-inc/chats/chat-3");

  fireEvent.click(screen.getByText("Identity Core"));
  expect(navigation.push).toHaveBeenLastCalledWith("/acme-inc/projects/proj-2");

  // Switch category pill to Docs -> queries category=doc and jumps to doc path on Enter.
  fireEvent.click(within(filterGroup).getByRole("button", { name: t("commandSearchCategoryDocs") }));
  await waitFor(() => expect(searchQueries).toContainEqual({ q: "PKCE", category: "doc", limit: "24" }));
  await waitFor(() => expect(screen.queryByRole("option", { name: /Fix PKCE Redirect/u })).toBeNull());
  expect(screen.getByText("Auth Spec")).toBeTruthy();

  fireEvent.keyDown(input, { key: "Enter" });
  expect(navigation.push).toHaveBeenLastCalledWith("/acme-inc/docs/doc-7");
});

test("AgentDetailPage renders all 5 bidirectional IM platforms, connects credentials, rotates webhook token, and disconnects", async () => {
  const agentRecord = {
    id: "atlas",
    workspace_id: workspace.id,
    runtime_id: null,
    name: "Atlas",
    description: "Handles IM chatops",
    instructions: "",
    model: "",
    thinking_level: "",
    env_var_keys: [],
    custom_args: [],
    max_concurrency: 2,
    archived_at: null,
    created_by: "alice",
    created_at: now,
    updated_at: now,
  };

  let channels: Array<Record<string, unknown>> = [
    {
      id: "ch-feishu",
      workspace_id: workspace.id,
      agent_id: agentRecord.id,
      owner_user_id: "alice",
      provider: "feishu",
      app_id: "cli_feishu_01",
      base_url: "https://open.feishu.cn",
      webhook_url: "https://baton.test/api/webhooks/im/feishu/tok_initial",
      has_bot_token: true,
      has_signing_secret: true,
      status: "connected",
      last_message_at: now,
      last_error: "",
      created_at: now,
      updated_at: now,
    },
    {
      id: "ch-slack",
      workspace_id: workspace.id,
      agent_id: agentRecord.id,
      owner_user_id: "alice",
      provider: "slack",
      app_id: "A01SLACK",
      base_url: "",
      webhook_url: "https://baton.test/api/webhooks/im/slack/tok_slack",
      has_bot_token: true,
      has_signing_secret: false,
      status: "error",
      last_message_at: null,
      last_error: "invalid_auth: token revoked",
      created_at: now,
      updated_at: now,
    },
  ];

  const { writes, client } = mountSettings(<AgentDetailPage id={agentRecord.id} />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === `/api/agents/${agentRecord.id}` && method === "GET") return Response.json(agentRecord);
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/runs") return Response.json({ runs: [], next_cursor: null });
    if (path === "/api/members") return Response.json({ members: [] });
    if (path === "/api/skills" || path === `/api/agents/${agentRecord.id}/skills`) return Response.json({ skills: [] });
    if (path === "/api/mcp-servers" || path === `/api/agents/${agentRecord.id}/mcp-servers`) return Response.json({ mcp_servers: [] });
    if (path === `/api/agents/${agentRecord.id}/private-mcp-servers`) return Response.json({ private_mcp_servers: [] });
    if (path === "/api/messaging-channels" && method === "GET") return Response.json({ channels });

    if (path.startsWith(`/api/agents/${agentRecord.id}/messaging-channels/`) && method === "PUT") {
      const provider = path.split("/").pop()!;
      const existing = channels.find(ch => ch.provider === provider);
      if (input.rotate_webhook_token && existing) {
        const rotated = {
          ...existing,
          webhook_url: `https://baton.test/api/webhooks/im/${provider}/tok_rotated`,
        };
        channels = channels.map(ch => (ch.provider === provider ? rotated : ch));
        return Response.json({ channel: rotated });
      }
      const saved = {
        id: existing ? String(existing.id) : `ch-${provider}`,
        workspace_id: workspace.id,
        agent_id: agentRecord.id,
        owner_user_id: "alice",
        provider,
        app_id: String(input.app_id ?? ""),
        base_url: String(input.base_url ?? ""),
        webhook_url: `https://baton.test/api/webhooks/im/${provider}/tok_new`,
        has_bot_token: true,
        has_signing_secret: Boolean(input.signing_secret),
        status: "connected",
        last_message_at: null,
        last_error: "",
        created_at: now,
        updated_at: now,
      };
      channels = [...channels.filter(ch => ch.provider !== provider), saved];
      return Response.json({ channel: saved });
    }

    if (path.startsWith("/api/messaging-channels/") && method === "DELETE") {
      const id = path.slice("/api/messaging-channels/".length);
      channels = channels.filter(ch => ch.id !== id);
      return new Response(null, { status: 204 });
    }

    return failure("not_found", 404);
  });

  await screen.findByRole("heading", { name: "Atlas" });
  expect(await screen.findByText("https://baton.test/api/webhooks/im/feishu/tok_initial")).toBeTruthy();
  expect(screen.getByText("invalid_auth: token revoked")).toBeTruthy();

  // Connected platforms show as cards; the rest stay folded behind the add menu until needed.
  for (const provider of ["feishu", "slack"]) {
    expect(document.querySelector(`[data-im-provider="${provider}"]`)).toBeTruthy();
  }
  for (const provider of ["wecom", "dingtalk", "telegram"]) {
    expect(document.querySelector(`[data-im-provider="${provider}"]`)).toBeNull();
  }
  fireEvent.click(screen.getByRole("button", { name: t("imChannelAddButton") }));
  const addMenu = within(screen.getByRole("menu", { name: t("imChannelAddButton") }));
  expect(addMenu.getAllByRole("menuitem").map(item => item.textContent)).toEqual([
    t("imProviderWecom"), t("imProviderDingtalk"), t("imProviderTelegram"),
  ]);
  fireEvent.keyDown(screen.getByRole("menu", { name: t("imChannelAddButton") }), { key: "Escape" });

  // Rotate Feishu inbound webhook token.
  fireEvent.click(screen.getByRole("button", { name: t("imChannelRotateTokenNamed", { provider: t("imProviderFeishu") }) }));
  expect(await screen.findByText("https://baton.test/api/webhooks/im/feishu/tok_rotated")).toBeTruthy();

  // Connect Telegram via IMChannelConnectDialog.
  fireEvent.click(screen.getByRole("button", { name: t("imChannelAddButton") }));
  fireEvent.click(within(screen.getByRole("menu", { name: t("imChannelAddButton") })).getByRole("menuitem", { name: t("imProviderTelegram") }));
  const connectDialog = within(await screen.findByRole("dialog", {
    name: t("imChannelDialogTitle", { provider: t("imProviderTelegram") }),
  }));
  fireEvent.change(connectDialog.getByLabelText(t("imChannelAppIdLabel")), { target: { value: "tg_bot_app" } });
  const botTokenInput = connectDialog.getByLabelText(t("imChannelBotTokenLabel"));
  expect(botTokenInput).toHaveProperty("type", "password");
  fireEvent.change(botTokenInput, { target: { value: "123456:SECRET-BOT-TOKEN" } });
  const signingInput = connectDialog.getByLabelText(t("imChannelSigningSecretLabel"));
  expect(signingInput).toHaveProperty("type", "password");
  fireEvent.change(signingInput, { target: { value: "tg-webhook-secret" } });
  fireEvent.change(connectDialog.getByLabelText(t("imChannelBaseUrlLabel")), { target: { value: "https://api.telegram.org" } });
  fireEvent.click(connectDialog.getByRole("button", { name: t("imChannelSaveSubmit") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("https://baton.test/api/webhooks/im/telegram/tok_new")).toBeTruthy();

  // Secrets must not enter TanStack's mutation cache.
  expect(JSON.stringify(client.getMutationCache().getAll())).not.toContain("SECRET-BOT-TOKEN");

  // Disconnect Slack channel.
  fireEvent.click(screen.getByRole("button", { name: t("imChannelDisconnectNamed", { provider: t("imProviderSlack") }) }));
  const confirm = within(await screen.findByRole("dialog", { name: t("agentSettingsChannelDisconnectConfirm") }));
  fireEvent.click(confirm.getByRole("button", { name: t("agentSettingsChannelDisconnectConfirm") }));
  await waitFor(() => expect(screen.queryByText("invalid_auth: token revoked")).toBeNull());

  expect(writes).toEqual([
    {
      path: "/api/agents/atlas/messaging-channels/feishu",
      method: "PUT",
      body: { rotate_webhook_token: true },
    },
    {
      path: "/api/agents/atlas/messaging-channels/telegram",
      method: "PUT",
      body: {
        app_id: "tg_bot_app",
        bot_token: "123456:SECRET-BOT-TOKEN",
        signing_secret: "tg-webhook-secret",
        base_url: "https://api.telegram.org",
      },
    },
    {
      path: "/api/messaging-channels/ch-slack",
      method: "DELETE",
      body: undefined,
    },
  ]);
});

test("AutopilotsPage configures comment phrase (>= 3 chars), multi-condition triggers, edits autopilots, and renders all 5 trigger source badges", async () => {
  let autopilots: Array<Record<string, unknown>> = [
    {
      id: "ap-multi",
      workspace_id: workspace.id,
      name: "Release Gate",
      description: "Verify when moved to review or /verify comment",
      trigger_kind: "multi",
      enabled: true,
      cron_expression: "0 9 * * 1-5",
      timezone: "UTC",
      webhook_token: "",
      payload_filter_path: "",
      payload_filter_value: "",
      conditions: {
        enable_schedule: true,
        enable_webhook: false,
        status_trigger: { enabled: true, from_status_key: "in_progress", to_status_key: "in_review" },
        comment_trigger: { enabled: true, phrase: "/verify" },
      },
      project_id: null,
      assignee_type: "agent",
      assignee_id: activeAgent.id,
      issue_title_template: "Verify {{issue.identifier}}",
      issue_description_template: "",
      last_run_at: now,
      next_run_at: null,
      run_count: 5,
      created_by: "alice",
      created_at: now,
      updated_at: now,
    },
  ];

  const runs = [
    { id: "r-1", workspace_id: workspace.id, autopilot_id: "ap-multi", trigger_source: "schedule", status: "completed", issue_id: "i-1", issue_identifier: "ACM-1", created_at: now },
    { id: "r-2", workspace_id: workspace.id, autopilot_id: "ap-multi", trigger_source: "webhook", status: "completed", issue_id: "i-2", issue_identifier: "ACM-2", created_at: now },
    { id: "r-3", workspace_id: workspace.id, autopilot_id: "ap-multi", trigger_source: "status_change", status: "completed", issue_id: "i-3", issue_identifier: "ACM-3", created_at: now },
    { id: "r-4", workspace_id: workspace.id, autopilot_id: "ap-multi", trigger_source: "comment_phrase", status: "completed", issue_id: "i-4", issue_identifier: "ACM-4", created_at: now },
    { id: "r-5", workspace_id: workspace.id, autopilot_id: "ap-multi", trigger_source: "manual", status: "completed", issue_id: "i-5", issue_identifier: "ACM-5", created_at: now },
  ];

  const { writes } = mountSettings(<AutopilotsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/autopilots" && method === "GET") return Response.json({ autopilots });
    if (path === "/api/projects" && method === "GET") return Response.json({ projects: [] });
    if (path === "/api/statuses" && method === "GET") return Response.json({ statuses: [] });
    if (path === "/api/agents" && method === "GET") return Response.json({ agents: [activeAgent] });
    if (path === "/api/squads" && method === "GET") return Response.json({ squads: [] });
    if (path === "/api/autopilots/cron-preview" && method === "GET") {
      return Response.json({ valid: true, next_runs: [now], error: "" });
    }
    if (path === "/api/autopilots/ap-multi/runs" && method === "GET") {
      return Response.json({ runs });
    }
    if (path === "/api/autopilots" && method === "POST") {
      const created = {
        ...autopilots[0],
        id: "ap-phrase",
        name: input.name,
        trigger_kind: input.trigger_kind,
        conditions: input.conditions ?? null,
        issue_title_template: input.issue_title_template,
      };
      autopilots = [created, ...autopilots];
      return Response.json({ autopilot: created }, { status: 201 });
    }
    if (path === "/api/autopilots/ap-multi" && method === "PATCH") {
      autopilots = autopilots.map(item => (item.id === "ap-multi" ? { ...item, ...input } : item));
      return Response.json({ autopilot: autopilots.find(item => item.id === "ap-multi") });
    }
    return failure("not_found", 404);
  });

  expect(await screen.findByText("Release Gate")).toBeTruthy();
  expect(screen.getByText(t("autopilotTriggerMulti"))).toBeTruthy();

  // Expand run history and verify all 5 trigger source badges.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotRunsNamed", { name: "Release Gate" }) }));
  const runsList = within(await screen.findByRole("list", { name: t("autopilotRunsButton") }));
  expect(runsList.getByText(t("autopilotRunSourceSchedule"))).toBeTruthy();
  expect(runsList.getByText(t("autopilotRunSourceWebhook"))).toBeTruthy();
  expect(runsList.getByText(t("autopilotRunSourceStatusChange"))).toBeTruthy();
  expect(runsList.getByText(t("autopilotRunSourceCommentPhrase"))).toBeTruthy();
  expect(runsList.getByText(t("autopilotRunSourceManual"))).toBeTruthy();

  // Create a Comment Phrase autopilot, checking >= 3 chars validation first.
  click(t("autopilotCreateButton"));
  const createDialog = within(await screen.findByRole("dialog", { name: t("autopilotDialogTitle") }));
  fireEvent.click(createDialog.getByRole("button", { name: t("autopilotTriggerKindCommentPhrase") }));
  fireEvent.change(createDialog.getByLabelText(t("autopilotNameLabel")), { target: { value: "Deploy Command" } });
  fireEvent.change(createDialog.getByLabelText(t("autopilotCommentPhraseLabel")), { target: { value: "ab" } });
  fireEvent.change(createDialog.getByLabelText(t("autopilotTitleTemplateLabel")), { target: { value: "Deploy {{issue.identifier}}" } });
  fireEvent.click(createDialog.getByRole("button", { name: t("autopilotCreateSubmit") }));
  expect(await createDialog.findByText(t("autopilotCommentPhraseTooShort"))).toBeTruthy();

  fireEvent.change(createDialog.getByLabelText(t("autopilotCommentPhraseLabel")), { target: { value: "/deploy" } });
  fireEvent.click(createDialog.getByRole("button", { name: t("autopilotCreateSubmit") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("Deploy Command")).toBeTruthy();

  // Edit existing multi-condition autopilot to status transition.
  fireEvent.click(screen.getByRole("button", { name: t("autopilotEditNamed", { name: "Release Gate" }) }));
  const editDialog = within(await screen.findByRole("dialog", { name: t("autopilotEditDialogTitle") }));
  fireEvent.click(editDialog.getByRole("button", { name: t("autopilotTriggerKindIssueStatus") }));
  fireEvent.change(editDialog.getByLabelText(t("autopilotStatusFromLabel")), { target: { value: "todo" } });
  fireEvent.change(editDialog.getByLabelText(t("autopilotStatusToLabel")), { target: { value: "done" } });
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  expect(writes).toEqual([
    {
      path: "/api/autopilots",
      method: "POST",
      body: {
        name: "Deploy Command",
        execution_mode: "create_issue",
        trigger_kind: "comment_phrase",
        enabled: true,
        conditions: { comment_trigger: { enabled: true, phrase: "/deploy" } },
        project_id: null,
        assignee_type: "",
        assignee_id: null,
        issue_title_template: "Deploy {{issue.identifier}}",
      },
    },
    {
      path: "/api/autopilots/ap-multi",
      method: "PATCH",
      body: {
        name: "Release Gate",
        description: "Verify when moved to review or /verify comment",
        execution_mode: "create_issue",
        trigger_kind: "issue_status",
        enabled: true,
        conditions: {
          status_trigger: { enabled: true, from_status_key: "todo", to_status_key: "done" },
        },
        project_id: null,
        assignee_type: "agent",
        assignee_id: activeAgent.id,
        issue_title_template: "Verify {{issue.identifier}}",
      },
    },
  ]);
});

test("MCPSettingsPage configures remote HTTP OAuth 2.0 (PKCE), displays status badges, opens authorizeUrl, and disconnects OAuth", async () => {
  const openSpy = vi.spyOn(window, "open").mockImplementation(() => null);
  try {
    let servers: Array<Record<string, unknown>> = [
      {
        id: "mcp-expired",
        name: "linear-remote",
        transport: "sse",
        description: "Expired token server",
        env_keys: [],
        header_keys: [],
        assigned_agent_count: 1,
        oauth_enabled: true,
        oauth_status: "expired",
        oauth_client_id: "cid_lin",
        oauth_auth_url: "https://linear.example/oauth/authorize",
        oauth_token_url: "https://linear.example/oauth/token",
        oauth_scopes: "read write",
        oauth_expires_at: now,
        oauth_last_error: "refresh_token expired",
        created_at: now,
        updated_at: now,
      },
    ];

    const { writes, client } = mountSettings(<MCPSettingsPage />, (path, method, body) => {
      const input = (body ?? {}) as Record<string, unknown>;
      const oauth = (input.oauth ?? {}) as Record<string, unknown>;
      if (path === "/api/mcp-servers" && method === "GET") return Response.json({ mcp_servers: servers });
      if (path === "/api/mcp-servers" && method === "POST") {
        const created = {
          id: "mcp-oauth",
          name: input.name,
          transport: input.transport,
          description: input.description ?? "",
          env_keys: [],
          header_keys: [],
          assigned_agent_count: 0,
          oauth_enabled: Boolean(oauth.enabled),
          oauth_status: "pending",
          oauth_client_id: oauth.client_id ?? "",
          oauth_auth_url: oauth.auth_url ?? "",
          oauth_token_url: oauth.token_url ?? "",
          oauth_scopes: oauth.scopes ?? "",
          oauth_expires_at: null,
          oauth_last_error: "",
          created_at: now,
          updated_at: now,
        };
        servers = [created, ...servers];
        return Response.json(created, { status: 201 });
      }
      if (path === "/api/mcp-servers/mcp-oauth/oauth/start" && method === "POST") {
        servers = servers.map(s => (s.id === "mcp-oauth" ? { ...s, oauth_status: "connected" } : s));
        return Response.json({
          authorize_url: "https://github.example/login/oauth/authorize?state=pkce_state_1",
          state: "pkce_state_1",
        });
      }
      if (path === "/api/mcp-servers/mcp-oauth/oauth/disconnect" && method === "POST") {
        const updated = { ...servers.find(s => s.id === "mcp-oauth")!, oauth_status: "none" };
        servers = servers.map(s => (s.id === "mcp-oauth" ? updated : s));
        return Response.json(updated);
      }
      return failure("not_found", 404);
    });

    expect(await screen.findByText("linear-remote")).toBeTruthy();
    expect(screen.getByText(t("mcpOAuthStatusExpired"))).toBeTruthy();
    expect(screen.getByText("refresh_token expired")).toBeTruthy();

    // Create new HTTP MCP server with OAuth 2.0 PKCE enabled.
    click(t("mcpCreate"));
    fill(t("mcpName"), "github-mcp");
    fill(t("mcpTransport"), "http");
    fill(t("mcpUrl"), "https://api.githubcopilot.com/mcp/");

    fireEvent.click(screen.getByRole("checkbox", { name: t("mcpOAuthEnable") }));
    fill(t("mcpOAuthClientId"), "iv1_client_id");
    const secretField = screen.getByLabelText(t("mcpOAuthClientSecret"));
    expect(secretField).toHaveProperty("type", "password");
    fill(t("mcpOAuthClientSecret"), "super-secret-oauth");
    fill(t("mcpOAuthAuthUrl"), "https://github.example/login/oauth/authorize");
    fill(t("mcpOAuthTokenUrl"), "https://github.example/login/oauth/access_token");
    fill(t("mcpOAuthScopes"), "repo read:org");
    click(t("save"));

    expect(await screen.findByText("github-mcp")).toBeTruthy();
    expect(screen.getByText(t("mcpOAuthStatusPending"))).toBeTruthy();
    expect(JSON.stringify(client.getMutationCache().getAll())).not.toContain("super-secret-oauth");

    // Click Authorize OAuth -> calls startMCPOAuth and opens authorizeUrl.
    fireEvent.click(screen.getByRole("button", { name: t("mcpOAuthAuthorizeNamed", { name: "github-mcp" }) }));
    await waitFor(() =>
      expect(openSpy).toHaveBeenCalledWith(
        "https://github.example/login/oauth/authorize?state=pkce_state_1",
        "_blank",
        "noopener,noreferrer",
      ),
    );
    expect(await screen.findByText(t("mcpOAuthStatusConnected"))).toBeTruthy();

    // Click Disconnect OAuth -> calls disconnectMCPOAuth and transitions status to Not Connected.
    fireEvent.click(screen.getByRole("button", { name: t("mcpOAuthDisconnectNamed", { name: "github-mcp" }) }));
    expect(await screen.findByText(t("mcpOAuthStatusNotConnected"))).toBeTruthy();

    expect(writes).toEqual([
      {
        path: "/api/mcp-servers",
        method: "POST",
        body: {
          name: "github-mcp",
          description: "",
          transport: "http",
          url: "https://api.githubcopilot.com/mcp/",
          oauth: {
            enabled: true,
            client_id: "iv1_client_id",
            client_secret: "super-secret-oauth",
            auth_url: "https://github.example/login/oauth/authorize",
            token_url: "https://github.example/login/oauth/access_token",
            scopes: "repo read:org",
          },
        },
      },
      {
        path: "/api/mcp-servers/mcp-oauth/oauth/start",
        method: "POST",
        body: undefined,
      },
      {
        path: "/api/mcp-servers/mcp-oauth/oauth/disconnect",
        method: "POST",
        body: undefined,
      },
    ]);
  } finally {
    openSpy.mockRestore();
  }
});
