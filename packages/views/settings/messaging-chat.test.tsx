import { createApiClient, paths, type Workspace } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { AgentIMChannelsSection } from "../agents/im-channel-dialog";
import { formatDateTimeShort, t } from "../i18n";
import { MessageDraftPage } from "../issues/message-draft-page";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { MessagingBindPage } from "./messaging-bind-page";
import { MessagingBindingsCard } from "./messaging-bindings-card";
import "./settings-test-support";

const code = "c".repeat(43);
const timestamp = "2026-12-06T08:00:00Z";

function mount(children: ReactNode, respond: (path: string, method: string, body: unknown) => Response | undefined, {
  role = "member", search = "",
}: { role?: Workspace["role"]; search?: string } = {}) {
  const requests: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    requests.push({ path: url.pathname, method, body });
    return respond(url.pathname, method, body) ?? Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    requests,
    ...setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard></AuthGuard>, {
      api, cachedMe: { ...me, workspaces: [{ ...workspace, role }] }, navigation: { search },
    }),
  };
}

test("the binding page names the platform, agent and chat account before binding", async () => {
  const { requests } = mount(<MessagingBindPage />, (path, method) => {
    if (path === "/api/me/messaging-bindings/preview" && method === "POST") {
      return Response.json({ provider: "feishu", sender_id: "ou_member", agent_id: "agent", agent_name: "Helper", state: "ready" });
    }
    if (path === "/api/me/messaging-bindings" && method === "POST") return new Response(null, { status: 204 });
    if (path === "/api/me/messaging-bindings" && method === "GET") return Response.json({ bindings: [] });
  }, { search: `?code=${code}` });
  expect(await screen.findByText(t("imProviderFeishu"))).toBeTruthy();
  expect(screen.getByText("Helper")).toBeTruthy();
  expect(screen.getByText("ou_member")).toBeTruthy();
  expect(requests).toContainEqual({ path: "/api/me/messaging-bindings/preview", method: "POST", body: { code } });
  fireEvent.click(screen.getByRole("button", { name: t("imBindSubmit") }));
  expect(await screen.findByText(t("imBindingDone"))).toBeTruthy();
});

test.each([
  ["bound", "imBindAlreadyBound"],
  ["forbidden", "imBindNoAgentAccess"],
] as const)("a %s binding link explains itself", async (state, message) => {
  mount(<MessagingBindPage />, path => {
    if (path === "/api/me/messaging-bindings/preview") {
      return Response.json({ provider: "slack", sender_id: "U1", ...(state === "bound" ? { agent_id: "agent", agent_name: "Helper" } : {}), state });
    }
  }, { search: `?code=${code}` });
  expect(await screen.findByText(t(message))).toBeTruthy();
  expect(screen.queryByText(t("imBindInvalid"))).toBeNull();
  const submit = screen.queryByRole("button", { name: t("imBindSubmit") });
  expect(submit === null || submit.hasAttribute("disabled")).toBe(true);
});

test("guests are told they cannot bind without previewing the code", async () => {
  const { requests } = mount(<MessagingBindPage />, () => undefined, { role: "guest", search: `?code=${code}` });
  expect(await screen.findByText(t("imBindGuest"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("imBindSubmit") }).hasAttribute("disabled")).toBe(true);
  expect(requests.some(request => request.path.startsWith("/api/me/messaging-bindings"))).toBe(false);
});

test("the binding list shows platform, agent and time and confirms before unlinking", async () => {
  let bindings = [
    { id: "b1", provider: "feishu", sender_id: "ou_member", agent_id: "a1", agent_name: "Helper", created_at: timestamp, agent_available: true },
    { id: "b2", provider: "slack", sender_id: "U1", agent_id: "a2", agent_name: "Private", created_at: timestamp, agent_available: false },
  ];
  const { requests } = mount(<MessagingBindingsCard />, (path, method) => {
    if (path === "/api/me/messaging-bindings" && method === "GET") return Response.json({ bindings });
    if (path === "/api/me/messaging-bindings/b1" && method === "DELETE") {
      bindings = bindings.filter(binding => binding.id !== "b1");
      return new Response(null, { status: 204 });
    }
  });
  const first = (await screen.findByText("ou_member")).closest("li")!;
  expect(within(first).getByText(t("imProviderFeishu"))).toBeTruthy();
  expect(within(first).getByText("Helper")).toBeTruthy();
  expect(within(first).getByText(t("imBindingsBoundAt", { time: formatDateTimeShort(timestamp) }))).toBeTruthy();
  expect(within(screen.getByText("U1").closest("li")!).getByText(t("imBindingAgentUnavailable"))).toBeTruthy();
  expect(screen.getByText(t("imUsageNoteSelf"))).toBeTruthy();
  expect(screen.queryByText(t("imUsageNote"))).toBeNull();
  fireEvent.click(within(first).getByRole("button", { name: t("imUnbind") }));
  expect(requests.some(request => request.method === "DELETE")).toBe(false);
  const confirm = within(await screen.findByRole("dialog", { name: t("imUnbindConfirmTitle") }));
  fireEvent.click(confirm.getByRole("button", { name: t("imUnbind") }));
  await waitFor(() => expect(screen.queryByText("ou_member")).toBeNull());
  expect(requests).toContainEqual({ path: "/api/me/messaging-bindings/b1", method: "DELETE", body: undefined });
});

test("a created draft shows the issue's identifier and current title", async () => {
  mount(<MessageDraftPage id="draft" />, path => {
    if (path === "/api/message-drafts/draft") {
      return Response.json({ id: "draft", provider: "slack", title: "Original", description: "", status: "created",
        issue_id: "issue", issue_identifier: "BAT-7", issue_title: "Renamed", expires_at: timestamp });
    }
  });
  const link = await screen.findByRole("link", { name: /BAT-7/ });
  expect(link.textContent).toContain("Renamed");
  expect(link.getAttribute("href")).toBe(paths.issue(workspace.slug, "BAT-7"));
  expect(screen.queryByText("Original")).toBeNull();
});

function channel(provider: string, overrides: Record<string, unknown> = {}) {
  return {
    id: `ch-${provider}`, workspace_id: workspace.id, agent_id: "agent", owner_user_id: me.user.id, provider,
    app_id: "", base_url: "", webhook_url: `https://baton.test/api/im/inbound/${provider}/bat_im_token`,
    has_bot_token: true, has_signing_secret: false, external_bot_id: "", external_user_id: "", active_chat_id: null,
    status: "connected", last_message_at: null, last_error: "", created_at: timestamp, updated_at: timestamp, ...overrides,
  };
}

test("channel cards warn about missing group identifiers and only report real disconnections", async () => {
  const { parseMessagingChannelResponse } = await import("@baton/core");
  const channels = [
    channel("feishu"),
    channel("telegram", { external_bot_id: "helper_bot" }),
    channel("slack"),
    channel("wecom", { status: "disconnected" }),
  ].map(parseMessagingChannelResponse);
  mount(<AgentIMChannelsSection agentId="agent" agentName="Helper" canManage channels={channels} />, () => undefined, { role: "owner" });
  const card = (provider: string) => within(document.querySelector<HTMLElement>(`[data-im-provider="${provider}"]`)!);
  expect(card("feishu").getByText(t("imBotMentionMissing"))).toBeTruthy();
  expect(card("telegram").queryByText(t("imBotMentionMissing"))).toBeNull();
  expect(card("slack").queryByText(t("imBotMentionMissing"))).toBeNull();
  expect(card("wecom").getByText(t("agentSettingsChannelStatusDisconnected"))).toBeTruthy();
  expect(card("dingtalk").getByText(t("imChannelStatusNotConfigured"))).toBeTruthy();
  expect(card("dingtalk").queryByText(t("agentSettingsChannelStatusDisconnected"))).toBeNull();
  expect(screen.getByText(t("imUsageNote"))).toBeTruthy();
  expect(card("feishu").getByRole("button", { name: t("imChannelCopyWebhook") })).toBeTruthy();
});

test("a Slack channel can name its bot user so group mentions are found anywhere", async () => {
  const { parseMessagingChannelResponse } = await import("@baton/core");
  const { requests } = mount(<AgentIMChannelsSection agentId="agent" agentName="Helper" canManage channels={[parseMessagingChannelResponse(channel("slack"))]} />, (_path, method) => {
    if (method === "PUT") return Response.json(channel("slack", { external_bot_id: "U0BOT" }));
  }, { role: "owner" });
  const card = within(document.querySelector<HTMLElement>("[data-im-provider=\"slack\"]")!);
  fireEvent.click(card.getByRole("button", { name: t("imChannelConnectNamed", { provider: "Slack" }) }));
  const field = await screen.findByLabelText(t("imBotMentionId"));
  expect(screen.getByText(t("imMentionSlack"))).toBeTruthy();
  fireEvent.change(field, { target: { value: " U0BOT " } });
  fireEvent.submit(field.closest("form")!);
  await waitFor(() => expect(requests.some(request => request.method === "PUT")).toBe(true));
  expect(requests.find(request => request.method === "PUT")?.body).toMatchObject({ external_bot_id: "U0BOT" });
});
