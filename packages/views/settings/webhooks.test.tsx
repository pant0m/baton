import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { activeAgent, click, fill } from "../test-support";
import { failure, mountSettings } from "./settings-test-support";
import { WebhooksPage } from "./webhooks-page";

const timestamp = "2026-11-30T01:00:00Z";

function makeWireWebhook(overrides: Record<string, unknown> = {}) {
  return {
    id: "wh-1",
    workspace_id: "one",
    name: "Feishu Approval Bot",
    kind: "feishu",
    target_url: "https://open.feishu.cn/open-apis/bot/v2/hook/demo",
    events: ["issue:review_requested", "run:failed"],
    enabled: true,
    inbound_token_prefix: "btn_wh_ab",
    inbound_path: "/api/webhooks/inbound/btn_wh_abcdef",
    last_delivery_status: null as number | null,
    last_delivery_error: "",
    last_triggered_at: null as string | null,
    created_at: timestamp,
    updated_at: timestamp,
    ...overrides,
  };
}

test("owners create a webhook, reveal and copy one-time secret and inbound URL, toggle, test, edit, and delete", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

  let webhooks: ReturnType<typeof makeWireWebhook>[] = [];
  const secretValue = "whsec_live_1234567890abcdef";
  const inboundUrlValue = "https://baton.test/api/webhooks/inbound/btn_wh_abcdef";

  const { writes } = mountSettings(<WebhooksPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/webhooks" && method === "GET") {
      return Response.json({ webhooks });
    }
    if (path === "/api/webhooks" && method === "POST") {
      const created = makeWireWebhook({
        name: input.name,
        kind: input.kind,
        target_url: input.target_url,
        events: input.events,
        enabled: input.enabled,
      });
      webhooks = [created];
      return Response.json({
        webhook: created,
        secret: secretValue,
        inbound_token: "btn_wh_abcdef",
        inbound_url: inboundUrlValue,
      }, { status: 201 });
    }
    if (path === "/api/webhooks/wh-1" && method === "PATCH") {
      webhooks = webhooks.map((item) => ({
        ...item,
        ...(typeof input.name === "string" ? { name: input.name } : {}),
        ...(typeof input.target_url === "string" ? { target_url: input.target_url } : {}),
        ...(Array.isArray(input.events) ? { events: input.events } : {}),
        ...(typeof input.enabled === "boolean" ? { enabled: input.enabled } : {}),
      }));
      return Response.json(webhooks[0]);
    }
    if (path === "/api/webhooks/wh-1/test" && method === "POST") {
      webhooks = webhooks.map((item) => ({
        ...item,
        last_delivery_status: 200,
        last_triggered_at: timestamp,
      }));
      return Response.json(webhooks[0]);
    }
    if (path === "/api/webhooks/wh-1" && method === "DELETE") {
      webhooks = [];
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });

  expect(await screen.findByText(t("webhooksEmpty"))).toBeTruthy();

  fireEvent.click(screen.getAllByRole("button", { name: t("webhookNew") })[0]!);
  const createDialog = within(screen.getByRole("dialog", { name: t("webhookNew") }));

  fill(t("webhookName"), "  Feishu Approval Bot  ");
  fireEvent.change(createDialog.getByLabelText(t("webhookKind")), { target: { value: "feishu" } });
  fill(t("webhookTargetUrl"), "https://open.feishu.cn/open-apis/bot/v2/hook/demo");
  fireEvent.click(createDialog.getByLabelText(t("webhookEventIssueCreated")));
  fireEvent.click(createDialog.getByRole("button", { name: t("webhookNew") }));

  const revealDialog = within(await screen.findByRole("dialog", { name: t("webhookCreatedTitle") }));
  expect(revealDialog.getByText(secretValue)).toBeTruthy();
  expect(revealDialog.getByText(inboundUrlValue)).toBeTruthy();

  fireEvent.click(revealDialog.getByRole("button", { name: t("webhookCopySecret") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(secretValue));

  fireEvent.click(revealDialog.getByRole("button", { name: t("webhookCopyInboundUrl") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(inboundUrlValue));

  fireEvent.click(revealDialog.getByRole("button", { name: t("close") }));
  expect(screen.queryByRole("dialog")).toBeNull();

  expect(await screen.findByText("Feishu Approval Bot")).toBeTruthy();
  expect(screen.getByText(t("webhookKindFeishu"))).toBeTruthy();
  expect(screen.getByText(t("webhookNeverTriggered"))).toBeTruthy();

  click(t("webhookTest"));
  expect(await screen.findByText(t("webhookDeliveryStatus", { status: 200 }))).toBeTruthy();
  expect(screen.getByText(t("webhookTestSent"))).toBeTruthy();

  fireEvent.click(screen.getByLabelText(t("webhookToggleEnabled", { name: "Feishu Approval Bot" })));
  expect(await screen.findByText(t("bindingDisabled"))).toBeTruthy();

  click(t("webhookDeleteNamed", { name: "Feishu Approval Bot" }));
  const deleteDialog = within(screen.getByRole("dialog", { name: t("webhookConfirmDelete") }));
  fireEvent.click(deleteDialog.getByRole("button", { name: t("webhookConfirmDelete") }));
  expect(await screen.findByText(t("webhooksEmpty"))).toBeTruthy();

  expect(writes).toEqual([
    {
      path: "/api/webhooks",
      method: "POST",
      body: {
        name: "Feishu Approval Bot",
        kind: "feishu",
        target_url: "https://open.feishu.cn/open-apis/bot/v2/hook/demo",
        events: ["issue:review_requested", "run:completed", "run:failed", "issue:created"],
        enabled: true,
      },
    },
    { path: "/api/webhooks/wh-1/test", method: "POST", body: undefined },
    { path: "/api/webhooks/wh-1", method: "PATCH", body: { enabled: false } },
    { path: "/api/webhooks/wh-1", method: "DELETE", body: undefined },
  ]);
});

test("members view webhooks read-only including failed HTTP status and delivery error", async () => {
  const failing = makeWireWebhook({
    name: "Generic Hook",
    kind: "generic",
    last_delivery_status: 502,
    last_delivery_error: "upstream gateway timeout",
    last_triggered_at: timestamp,
  });

  mountSettings(<WebhooksPage />, (path) => {
    if (path === "/api/webhooks") return Response.json({ webhooks: [failing] });
    return failure("not_found", 404);
  }, "member");

  expect(await screen.findByText(t("webhooksReadOnly"))).toBeTruthy();
  expect(await screen.findByText("Generic Hook")).toBeTruthy();
  expect(screen.getByText(t("webhookKindGeneric"))).toBeTruthy();
  expect(screen.getByText(t("webhookDeliveryStatus", { status: 502 }))).toBeTruthy();
  expect(screen.getByText("upstream gateway timeout")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("webhookNew") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("webhookTest") })).toBeNull();
});

test("WeChat messaging channel section lists connected agents, opens QR dialog, and disconnects channels", async () => {
  let channels = [{
    id: "ch-1",
    workspace_id: "one",
    agent_id: activeAgent.id,
    owner_user_id: "alice",
    provider: "weixin",
    external_bot_id: "wx-bot-1",
    external_user_id: "wx-user-1",
    active_chat_id: null,
    status: "connected",
    last_message_at: timestamp,
    last_error: "",
    created_at: timestamp,
    updated_at: timestamp,
  }];

  const { writes } = mountSettings(<WebhooksPage />, (path, method) => {
    if (path === "/api/webhooks" && method === "GET") return Response.json({ webhooks: [] });
    if (path === "/api/agents" && method === "GET") return Response.json({ agents: [activeAgent] });
    if (path === "/api/messaging-channels" && method === "GET") return Response.json({ channels });
    if (path === `/api/agents/${activeAgent.id}/weixin/qr` && method === "POST") {
      return Response.json({
        session_id: "sess-1",
        qrcode_content: "https://weixin.test/qr",
        qr_svg: "<svg><rect width='10' height='10'/></svg>",
        status: "wait",
        expires_in_seconds: 300,
      });
    }
    if (path === `/api/agents/${activeAgent.id}/weixin/qr/sess-1` && method === "GET") {
      return Response.json({ status: "wait", channel: null });
    }
    if (path === "/api/messaging-channels/ch-1" && method === "DELETE") {
      channels = [];
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });

  expect(await screen.findByText(t("weixinSectionTitle"))).toBeTruthy();
  expect(await screen.findByText(t("weixinChannelConnected"))).toBeTruthy();

  // Open WeChat QR scan dialog for selected agent.
  click(t("weixinConnectAction"));
  const qrDialog = await screen.findByRole("dialog");
  expect(within(qrDialog).getByText(t("weixinDialogTitle"))).toBeTruthy();
  fireEvent.click(within(qrDialog).getByRole("button", { name: t("close") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  // Disconnect existing channel.
  click(t("weixinChannelDisconnectNamed", { name: activeAgent.name }));
  const confirmDialog = within(screen.getByRole("dialog", { name: t("weixinChannelConfirmDisconnect") }));
  fireEvent.click(confirmDialog.getByRole("button", { name: t("weixinChannelConfirmDisconnect") }));
  expect(await screen.findByText(t("weixinChannelsEmpty"))).toBeTruthy();

  expect(writes).toContainEqual({
    path: "/api/messaging-channels/ch-1",
    method: "DELETE",
    body: undefined,
  });
});
