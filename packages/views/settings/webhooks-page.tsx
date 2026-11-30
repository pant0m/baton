"use client";

import {
  ApiError, knownWebhookEvents, messagingChannelsQueryOptions, refreshMessagingChannels, refreshWebhooks,
  useDeleteMessagingChannelMutation, useDeleteWebhookMutation, useTestWebhookMutation, useUpdateWebhookMutation,
  webhooksQueryOptions, type CreatedWebhook, type KnownWebhookEvent, type MessagingChannel, type Webhook,
  type WebhookKind, type WritableWebhookKind,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, Checkbox, ConfirmDialog, CopyButton, Dialog, DialogBody, DialogFooter, DialogForm,
  EmptyState, Field, Input, PlusIcon, Select, SpeechIcon,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState, type FormEvent } from "react";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { agentName, useWorkspaceAgents } from "../shared/actor-options";
import { canManageAgents } from "../shared/agent-display";
import { errorMessage, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { WeixinConnectDialog } from "../shared/weixin-connect-dialog";

const kindCopy: Record<WebhookKind, MessageKey> = {
  slack: "webhookKindSlack",
  feishu: "webhookKindFeishu",
  telegram: "webhookKindTelegram",
  generic: "webhookKindGeneric",
  unknown: "webhookKindUnknown",
};

const writableKinds: readonly WritableWebhookKind[] = ["slack", "feishu", "telegram", "generic"];

const eventCopy: Record<KnownWebhookEvent, MessageKey> = {
  "issue:review_requested": "webhookEventReviewRequested",
  "run:completed": "webhookEventRunCompleted",
  "run:failed": "webhookEventRunFailed",
  "issue:created": "webhookEventIssueCreated",
};

function isKnownWebhookEvent(value: string): value is KnownWebhookEvent {
  return (knownWebhookEvents as readonly string[]).includes(value);
}

function isValidTargetUrl(value: string): boolean {
  if (!/^https?:\/\//iu.test(value)) return false;
  try {
    const parsed = new URL(value);
    return (parsed.protocol === "http:" || parsed.protocol === "https:") && Boolean(parsed.host);
  } catch {
    return false;
  }
}

function WeixinGlyph() {
  return (
    <span
      aria-hidden="true"
      className="inline-flex size-8 shrink-0 items-center justify-center rounded-control bg-[#07C160]/12 text-[#07C160]"
    >
      <svg viewBox="0 0 24 24" fill="currentColor" className="size-4.5">
        <path d="M9.5 4C5.36 4 2 6.84 2 10.35c0 2 1.09 3.78 2.8 4.94l-.7 2.11 2.45-1.22c.93.26 1.92.41 2.95.41.32 0 .64-.02.95-.05a5.88 5.88 0 0 1-.27-1.76c0-3.41 3.1-6.18 6.92-6.18.23 0 .45.01.67.03C16.92 5.95 13.55 4 9.5 4Zm-2.55 5.1a1 1 0 1 1 0-2 1 1 0 0 1 0 2Zm5.1 0a1 1 0 1 1 0-2 1 1 0 0 1 0 2Z" />
        <path d="M16.9 9.7c-3.37 0-6.1 2.34-6.1 5.22s2.73 5.22 6.1 5.22c.82 0 1.6-.14 2.32-.39l1.94.97-.55-1.67c1.43-.95 2.39-2.44 2.39-4.13 0-2.88-2.73-5.22-6.1-5.22Zm-2.1 4.28a.85.85 0 1 1 0-1.7.85.85 0 0 1 0 1.7Zm4.2 0a.85.85 0 1 1 0-1.7.85.85 0 0 1 0 1.7Z" />
      </svg>
    </span>
  );
}

type WebhookDialog =
  | { type: "create" }
  | { type: "edit"; webhook: Webhook }
  | { type: "delete"; webhook: Webhook };

export function WebhooksPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = canManageAgents(workspace.role);
  const query = useQuery(webhooksQueryOptions(api, workspace.id));
  const updateMutation = useUpdateWebhookMutation(api, workspace.id);
  const testMutation = useTestWebhookMutation(api, workspace.id);
  const [dialog, setDialog] = useState<WebhookDialog>();
  const [togglingId, setTogglingId] = useState<string>();
  const [testingId, setTestingId] = useState<string>();
  const [testedId, setTestedId] = useState<string>();
  const [rowError, setRowError] = useState<{ id: string; message: string }>();
  const webhooks = query.data?.webhooks;
  const close = () => setDialog(undefined);

  async function toggleEnabled(webhook: Webhook) {
    if (!canManage || updateMutation.isPending) return;
    setRowError(undefined);
    setTogglingId(webhook.id);
    try {
      await updateMutation.mutateAsync({ id: webhook.id, input: { enabled: !webhook.enabled } });
    } catch (cause) {
      setRowError({ id: webhook.id, message: errorMessage(cause) });
    } finally {
      setTogglingId(undefined);
    }
  }

  async function triggerTest(webhook: Webhook) {
    if (!canManage || testMutation.isPending) return;
    setRowError(undefined);
    setTestedId(undefined);
    setTestingId(webhook.id);
    try {
      await testMutation.mutateAsync(webhook.id);
      setTestedId(webhook.id);
    } catch (cause) {
      setRowError({ id: webhook.id, message: errorMessage(cause) });
    } finally {
      setTestingId(undefined);
    }
  }

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid max-w-2xl gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsWebhooks")}</h1>
          <p className="text-[13.5px] text-muted">{t("webhooksIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setDialog({ type: "create" })}>
            <PlusIcon />
            {t("webhookNew")}
          </Button>
        )}
      </header>

      <WeixinChannelsSection canManage={canManage} />

      <div className="grid gap-4">
        <h2 className="text-heading font-semibold tracking-tight">{t("webhooksSectionTitle")}</h2>
        {!canManage && <Callout tone="info">{t("webhooksReadOnly")}</Callout>}
        <LoadFeedback queries={[query]} />
        {webhooks?.length === 0 && (
          <EmptyState
            icon={<SpeechIcon />}
            title={t("webhooksEmpty")}
            description={t("webhooksEmptyHint")}
            action={canManage ? (
              <Button variant="secondary" size="sm" onClick={() => setDialog({ type: "create" })}>
                {t("webhookNew")}
              </Button>
            ) : undefined}
          />
        )}
        {!!webhooks?.length && (
          <ul
            aria-label={t("settingsWebhooks")}
            className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
          >
            {webhooks.map((webhook) => {
              const okStatus = webhook.lastDeliveryStatus !== null
                && webhook.lastDeliveryStatus >= 200
                && webhook.lastDeliveryStatus < 300;
              return (
                <li key={webhook.id} className="grid gap-2.5 px-4 py-3.5 transition-colors hover:bg-surface-subtle/40">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="grid min-w-0 gap-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <strong className="text-body font-medium text-ink wrap-anywhere">{webhook.name}</strong>
                        <Badge tone="info">{t(kindCopy[webhook.kind])}</Badge>
                        <Badge tone={webhook.enabled ? "success" : "neutral"}>
                          {t(webhook.enabled ? "bindingEnabled" : "bindingDisabled")}
                        </Badge>
                        {webhook.lastDeliveryStatus !== null ? (
                          <Badge tone={okStatus ? "success" : "danger"}>
                            {t("webhookDeliveryStatus", { status: webhook.lastDeliveryStatus })}
                          </Badge>
                        ) : (
                          <span className="text-caption text-muted">{t("webhookNeverTriggered")}</span>
                        )}
                        {testedId === webhook.id && (
                          <span role="status" className="text-caption text-success-ink">{t("webhookTestSent")}</span>
                        )}
                      </div>
                      <code className="text-caption text-muted wrap-anywhere">{webhook.targetUrl}</code>
                      <div className="flex flex-wrap items-center gap-1.5">
                        {webhook.events.map((event) => (
                          <Badge key={event} tone="neutral">
                            <code className="wrap-anywhere">{event}</code>
                          </Badge>
                        ))}
                      </div>
                      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-caption text-muted">
                        {webhook.inboundTokenPrefix && (
                          <span className="font-mono">
                            {t("webhookInboundPrefix", { prefix: webhook.inboundTokenPrefix })}
                          </span>
                        )}
                        {webhook.lastTriggeredAt && (
                          <span>{t("webhookLastTriggered", { time: formatDateTimeShort(webhook.lastTriggeredAt) })}</span>
                        )}
                        {webhook.lastDeliveryError && (
                          <span className="text-danger-ink wrap-anywhere">{webhook.lastDeliveryError}</span>
                        )}
                      </div>
                    </div>
                    {canManage && (
                      <div className="flex shrink-0 flex-wrap items-center gap-2">
                        <label className="flex cursor-pointer items-center gap-1.5 text-caption text-muted">
                          <Checkbox
                            aria-label={t("webhookToggleEnabled", { name: webhook.name })}
                            checked={webhook.enabled}
                            disabled={togglingId === webhook.id && updateMutation.isPending}
                            onChange={() => { void toggleEnabled(webhook); }}
                          />
                          <span>{t("webhookEnabledLabel")}</span>
                        </label>
                        <Button
                          variant="secondary"
                          size="sm"
                          loading={testingId === webhook.id && testMutation.isPending}
                          disabled={testMutation.isPending}
                          onClick={() => { void triggerTest(webhook); }}
                        >
                          {t("webhookTest")}
                        </Button>
                        <Button
                          variant="secondary"
                          size="sm"
                          aria-label={t("webhookEditNamed", { name: webhook.name })}
                          onClick={() => setDialog({ type: "edit", webhook })}
                        >
                          {t("projectEditShort")}
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="text-danger-ink! hover:bg-danger-surface!"
                          aria-label={t("webhookDeleteNamed", { name: webhook.name })}
                          onClick={() => setDialog({ type: "delete", webhook })}
                        >
                          {t("webhookDelete")}
                        </Button>
                      </div>
                    )}
                  </div>
                  {rowError?.id === webhook.id && (
                    <Callout tone="warning" role="alert">{rowError.message}</Callout>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
      {canManage && dialog && (
        dialog.type === "delete" ? (
          <DeleteWebhookDialog webhook={dialog.webhook} onClose={close} />
        ) : (
          <WebhookFormDialog
            webhook={dialog.type === "edit" ? dialog.webhook : undefined}
            workspaceId={workspace.id}
            onClose={close}
          />
        )
      )}
    </section>
  );
}

function WeixinChannelsSection({ canManage }: { canManage: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const queryClient = useQueryClient();
  const channelsQuery = useQuery(messagingChannelsQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const [selectedAgentId, setSelectedAgentId] = useState("");
  const [connectTarget, setConnectTarget] = useState<{ id: string; name: string }>();
  const [disconnecting, setDisconnecting] = useState<MessagingChannel>();

  const agents = agentsQuery.data?.agents;
  const activeAgents = useMemo(
    () => (agents ?? []).filter(agent => agent.archivedAt === null),
    [agents],
  );
  const resolvedAgentId = activeAgents.some(agent => agent.id === selectedAgentId)
    ? selectedAgentId
    : (activeAgents[0]?.id ?? "");
  const resolvedAgent = activeAgents.find(agent => agent.id === resolvedAgentId);

  const channelsNotFound = channelsQuery.isError
    && channelsQuery.error instanceof ApiError
    && channelsQuery.error.status === 404;
  const channels = channelsNotFound ? [] : channelsQuery.data?.channels;

  return (
    <section className="overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
      <div className="flex flex-wrap items-start justify-between gap-4 border-b border-divider px-5 py-4">
        <div className="flex min-w-0 items-start gap-3">
          <WeixinGlyph />
          <header className="grid min-w-0 gap-0.5">
            <h2 className="text-heading font-semibold tracking-tight">{t("weixinSectionTitle")}</h2>
            <p className="text-caption text-muted">{t("weixinSectionIntro")}</p>
          </header>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {activeAgents.length > 0 ? (
            <>
              <Select
                aria-label={t("weixinSelectAgentLabel")}
                className="w-44! text-control"
                value={resolvedAgentId}
                onChange={event => setSelectedAgentId(event.currentTarget.value)}
              >
                {activeAgents.map(agent => (
                  <option key={agent.id} value={agent.id}>{agent.name}</option>
                ))}
              </Select>
              <Button
                variant="secondary"
                size="sm"
                disabled={!resolvedAgent}
                onClick={() => {
                  if (resolvedAgent) {
                    setConnectTarget({ id: resolvedAgent.id, name: resolvedAgent.name });
                  }
                }}
              >
                {t("weixinConnectAction")}
              </Button>
            </>
          ) : (
            <span className="text-caption text-muted">{t("weixinNoActiveAgents")}</span>
          )}
        </div>
      </div>

      <div className="px-5 py-3">
        {channelsQuery.isError && !channelsNotFound && (
          <Callout tone="warning" role="alert">{errorMessage(channelsQuery.error)}</Callout>
        )}
        {channels?.length === 0 && (
          <p className="py-3 text-control text-muted">{t("weixinChannelsEmpty")}</p>
        )}
        {!!channels?.length && (
          <ul aria-label={t("weixinSectionTitle")} className="divide-y divide-divider">
            {channels.map(channel => {
              const agent = findById(agents, channel.agentId);
              const displayName = agentName(channel.agentId, agents);
              const isConnected = channel.status === "connected";
              const canDisconnect = canManage || channel.ownerUserId === me.user.id;
              return (
                <li key={channel.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                  <div className="flex min-w-0 items-center gap-3">
                    <Avatar
                      name={displayName}
                      kind="agent"
                      size="sm"
                      avatar={agent?.avatar}
                      seed={agent?.id ?? channel.agentId}
                      isChiefOfStaff={agent?.isChiefOfStaff}
                    />
                    <div className="grid min-w-0 gap-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <strong className="text-body font-medium text-ink wrap-anywhere">{displayName}</strong>
                        <Badge tone="neutral">{t("weixinChannelProvider")}</Badge>
                        <Badge tone={isConnected ? "success" : "warning"}>
                          {t(isConnected ? "weixinChannelConnected" : "weixinChannelReconnect")}
                        </Badge>
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-muted">
                        <span>
                          {channel.lastMessageAt
                            ? t("weixinChannelLastActive", { time: formatDateTimeShort(channel.lastMessageAt) })
                            : t("weixinChannelNeverActive")}
                        </span>
                        {channel.lastError && (
                          <span className="text-danger-ink wrap-anywhere">{channel.lastError}</span>
                        )}
                      </div>
                    </div>
                  </div>
                  {canDisconnect && (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="text-danger-ink! hover:bg-danger-surface!"
                      aria-label={t("weixinChannelDisconnectNamed", { name: displayName })}
                      onClick={() => setDisconnecting(channel)}
                    >
                      {t("weixinChannelDisconnect")}
                    </Button>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>

      {connectTarget && (
        <WeixinConnectDialog
          agentId={connectTarget.id}
          agentName={connectTarget.name}
          open
          onClose={() => setConnectTarget(undefined)}
          onConnected={() => {
            void refreshMessagingChannels(queryClient, workspace.id);
          }}
        />
      )}

      {disconnecting && (
        <DisconnectWeixinChannelDialog
          channel={disconnecting}
          agentDisplayName={agentName(disconnecting.agentId, agents)}
          onClose={() => setDisconnecting(undefined)}
        />
      )}
    </section>
  );
}

function DisconnectWeixinChannelDialog({
  channel,
  agentDisplayName,
  onClose,
}: {
  channel: MessagingChannel;
  agentDisplayName: string;
  onClose: () => void;
}) {
  const remove = useDeleteMessagingChannelMutation(useApi(), useWorkspace().id);
  return (
    <ConfirmDialog
      title={t("weixinChannelConfirmDisconnect")}
      cancelLabel={t("cancel")}
      pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onClose={onClose}
      onConfirm={() => remove.mutate(channel.id, { onSuccess: onClose })}
    >
      <p className="text-muted">{t("weixinChannelDisconnectWarning", { name: agentDisplayName })}</p>
    </ConfirmDialog>
  );
}

type FormErrors = {
  name?: string;
  targetUrl?: string;
  events?: string;
  submit?: string;
};

function WebhookFormDialog({ webhook, workspaceId, onClose }: {
  webhook?: Webhook;
  workspaceId: string;
  onClose: () => void;
}) {
  const api = useApi();
  const queryClient = useQueryClient();
  const update = useUpdateWebhookMutation(api, workspaceId);
  const [name, setName] = useState(webhook?.name ?? "");
  const [kind, setKind] = useState<WritableWebhookKind>(
    webhook && webhook.kind !== "unknown" ? webhook.kind : "slack",
  );
  const [targetUrl, setTargetUrl] = useState(webhook?.targetUrl ?? "");
  const [events, setEvents] = useState<string[]>(
    webhook?.events ?? ["issue:review_requested", "run:completed", "run:failed"],
  );
  const [enabled, setEnabled] = useState(webhook?.enabled ?? true);
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<CreatedWebhook>();
  const [errors, setErrors] = useState<FormErrors>({});
  const pending = creating || update.isPending;

  function toggleEvent(eventName: string) {
    setEvents((prev) => prev.includes(eventName)
      ? prev.filter((item) => item !== eventName)
      : [...prev, eventName]);
    setErrors((prev) => ({ ...prev, events: undefined, submit: undefined }));
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    const trimmedName = name.trim();
    const trimmedUrl = targetUrl.trim();
    const nextErrors: FormErrors = {};
    if (!trimmedName) nextErrors.name = t("webhookNameRequired");
    if (!isValidTargetUrl(trimmedUrl)) nextErrors.targetUrl = t("webhookTargetUrlInvalid");
    if (events.length === 0) nextErrors.events = t("webhookEventsRequired");
    if (nextErrors.name || nextErrors.targetUrl || nextErrors.events) {
      setErrors(nextErrors);
      return;
    }
    setErrors({});
    try {
      if (webhook) {
        await update.mutateAsync({
          id: webhook.id,
          input: { name: trimmedName, targetUrl: trimmedUrl, events, enabled },
        });
        onClose();
      } else {
        setCreating(true);
        // Keep write-only secrets out of the shared mutation cache.
        const result = await api.createWebhook({
          name: trimmedName,
          kind,
          targetUrl: trimmedUrl,
          events,
          enabled,
        });
        await refreshWebhooks(queryClient, workspaceId);
        setCreated(result);
      }
    } catch (cause) {
      const field = validationField(cause);
      const message = errorMessage(cause);
      if (field === "name") setErrors({ name: message });
      else if (field === "target_url") setErrors({ targetUrl: message });
      else if (field === "events") setErrors({ events: message });
      else setErrors({ submit: message });
    } finally {
      setCreating(false);
    }
  }

  if (created) {
    return (
      <Dialog title={t("webhookCreatedTitle")} onClose={onClose}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            <Callout tone="warning">{t("webhookSecretOnce")}</Callout>
            <div className="grid gap-1.5">
              <span className="font-medium text-ink">{t("webhookSecretLabel")}</span>
              <div className="flex flex-wrap items-center gap-2">
                <code className="min-w-0 flex-1 rounded-control border border-divider bg-canvas p-2.5 font-mono text-caption wrap-anywhere select-all">
                  {created.secret}
                </code>
                <CopyButton
                  variant="secondary"
                  size="sm"
                  value={created.secret}
                  copyLabel={t("webhookCopySecret")}
                  copiedLabel={t("tokenCopied")}
                  failedLabel={t("runCopyFailed")}
                />
              </div>
            </div>
            <div className="grid gap-1.5">
              <span className="font-medium text-ink">{t("webhookInboundUrlLabel")}</span>
              <div className="flex flex-wrap items-center gap-2">
                <code className="min-w-0 flex-1 rounded-control border border-divider bg-canvas p-2.5 font-mono text-caption wrap-anywhere select-all">
                  {created.inboundUrl}
                </code>
                <CopyButton
                  variant="secondary"
                  size="sm"
                  value={created.inboundUrl}
                  copyLabel={t("webhookCopyInboundUrl")}
                  copiedLabel={t("tokenCopied")}
                  failedLabel={t("runCopyFailed")}
                />
              </div>
            </div>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button autoFocus onClick={onClose}>{t("close")}</Button>
        </DialogFooter>
      </Dialog>
    );
  }

  const allEventOptions = [
    ...knownWebhookEvents,
    ...events.filter((item) => !isKnownWebhookEvent(item)),
  ];

  return (
    <Dialog title={t(webhook ? "webhookEdit" : "webhookNew")} busy={pending} onClose={onClose}>
      <DialogForm noValidate onSubmit={(event) => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {errors.submit && <Callout tone="warning" role="alert">{errors.submit}</Callout>}
            <Field label={t("webhookName")} error={errors.name}>
              {(props) => (
                <Input
                  {...props}
                  autoFocus
                  required
                  disabled={pending}
                  value={name}
                  onChange={(event) => {
                    setName(event.currentTarget.value);
                    setErrors((prev) => ({ ...prev, name: undefined, submit: undefined }));
                  }}
                />
              )}
            </Field>
            {!webhook && (
              <Field label={t("webhookKind")}>
                {(props) => (
                  <Select
                    {...props}
                    disabled={pending}
                    value={kind}
                    onChange={(event) => {
                      const next = event.currentTarget.value;
                      if (writableKinds.some((option) => option === next)) {
                        setKind(next as WritableWebhookKind);
                      }
                    }}
                  >
                    {writableKinds.map((option) => (
                      <option key={option} value={option}>{t(kindCopy[option])}</option>
                    ))}
                  </Select>
                )}
              </Field>
            )}
            <Field label={t("webhookTargetUrl")} error={errors.targetUrl}>
              {(props) => (
                <Input
                  {...props}
                  required
                  type="url"
                  placeholder="https://hooks.example.com/services/..."
                  spellCheck={false}
                  disabled={pending}
                  value={targetUrl}
                  onChange={(event) => {
                    setTargetUrl(event.currentTarget.value);
                    setErrors((prev) => ({ ...prev, targetUrl: undefined, submit: undefined }));
                  }}
                />
              )}
            </Field>
            <fieldset className="grid gap-2">
              <legend className="mb-1 font-medium text-ink">{t("webhookEvents")}</legend>
              <div className="grid gap-2">
                {allEventOptions.map((eventName) => (
                  <label
                    key={eventName}
                    className="flex cursor-pointer items-center gap-2.5 rounded-control border border-divider bg-canvas px-3 py-2 text-control"
                  >
                    <Checkbox
                      checked={events.includes(eventName)}
                      disabled={pending}
                      onChange={() => toggleEvent(eventName)}
                    />
                    <span>{isKnownWebhookEvent(eventName) ? t(eventCopy[eventName]) : eventName}</span>
                  </label>
                ))}
              </div>
              {errors.events && (
                <p role="alert" className="text-caption text-error">{errors.events}</p>
              )}
            </fieldset>
            <label className="flex cursor-pointer items-center gap-2.5 text-control">
              <Checkbox
                checked={enabled}
                disabled={pending}
                onChange={(event) => setEnabled(event.currentTarget.checked)}
              />
              <span>{t("webhookEnabledLabel")}</span>
            </label>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={pending}>{t(webhook ? "save" : "webhookNew")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function DeleteWebhookDialog({ webhook, onClose }: { webhook: Webhook; onClose: () => void }) {
  const remove = useDeleteWebhookMutation(useApi(), useWorkspace().id);
  return (
    <ConfirmDialog
      title={t("webhookConfirmDelete")}
      cancelLabel={t("cancel")}
      pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onClose={onClose}
      onConfirm={() => remove.mutate(webhook.id, { onSuccess: onClose })}
    >
      <p className="text-muted">{t("webhookDeleteWarning", { name: webhook.name })}</p>
    </ConfirmDialog>
  );
}
