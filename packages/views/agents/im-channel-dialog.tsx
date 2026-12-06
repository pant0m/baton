"use client";

import {
  refreshMessagingChannels,
  useDeleteMessagingChannelMutation,
  type MessagingChannel,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  ConfirmDialog,
  CopyButton,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  Field,
  Input,
  Menu,
  PlusIcon,
  StatusDot,
} from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { imProviderLabel } from "../shared/im-provider-label";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export const IM_BOT_PROVIDERS = ["feishu", "wecom", "dingtalk", "telegram", "slack"] as const;
export type IMBotProvider = (typeof IM_BOT_PROVIDERS)[number];

export function isIMBotProvider(provider: string): provider is IMBotProvider {
  return (IM_BOT_PROVIDERS as readonly string[]).includes(provider);
}

function providerMonogram(provider: IMBotProvider): { short: string; className: string } {
  switch (provider) {
    case "feishu":
      return { short: "FS", className: "bg-info-surface text-info-ink" };
    case "wecom":
      return { short: "WC", className: "bg-success-surface text-success-ink" };
    case "dingtalk":
      return { short: "DT", className: "bg-chart/15 text-chart" };
    case "telegram":
      return { short: "TG", className: "bg-surface-subtle text-ink ring-1 ring-divider ring-inset" };
    case "slack":
      return { short: "SL", className: "bg-accent-surface text-accent-ink" };
  }
}

// Group messages are only recognised by these providers when the bot's mention identifier is known.
function needsMentionId(provider: string) {
  return provider === "feishu" || provider === "wecom" || provider === "telegram";
}

const mentionHints = { feishu: "imMentionFeishu", wecom: "imMentionWecom", telegram: "imMentionTelegram", slack: "imMentionSlack" } as const;

function channelStatusBadge(channel?: MessagingChannel) {
  if (!channel) return <Badge tone="neutral">{t("imChannelStatusNotConfigured")}</Badge>;
  if (channel.status === "disconnected") {
    return <Badge tone="neutral">{t("agentSettingsChannelStatusDisconnected")}</Badge>;
  }
  if (channel.status === "connected") {
    return (
      <Badge tone="success">
        <StatusDot tone="online" />
        {t("agentSettingsChannelStatusConnected")}
      </Badge>
    );
  }
  return <Badge tone="danger">{t("agentSettingsChannelStatusError")}</Badge>;
}

export function IMChannelConnectDialog({
  agentId,
  agentName,
  provider,
  channel,
  open,
  onClose,
  onSaved,
}: {
  agentId: string;
  agentName: string;
  provider: IMBotProvider;
  channel?: MessagingChannel;
  open: boolean;
  onClose: () => void;
  onSaved?: (channel: MessagingChannel) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();

  const [externalBotId, setExternalBotId] = useState(channel?.externalBotId ?? "");
  const [appId, setAppId] = useState(channel?.appId ?? "");
  const [botToken, setBotToken] = useState("");
  const [signingSecret, setSigningSecret] = useState("");
  const [baseUrl, setBaseUrl] = useState(channel?.baseUrl ?? "");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();

  if (!open) return null;

  const providerName = imProviderLabel(provider);
  const hasStoredBotToken = Boolean(channel?.hasBotToken);
  const hasStoredSigningSecret = Boolean(channel?.hasSigningSecret);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;

    const trimmedAppId = appId.trim();
    const trimmedBotToken = botToken.trim();
    const trimmedSigningSecret = signingSecret.trim();
    const trimmedBaseUrl = baseUrl.trim();

    if (!hasStoredBotToken && !trimmedBotToken) {
      setError(t("imChannelCredentialsRequired"));
      return;
    }

    setError(undefined);
    setPending(true);
    try {
      // Send secret tokens directly so write-only values never enter TanStack's mutation cache.
      const saved = await api.upsertAgentMessagingChannel(
        agentId,
        provider,
        {
          app_id: trimmedAppId,
          ...(externalBotId.trim() !== (channel?.externalBotId ?? "") ? { externalBotId: externalBotId.trim() } : {}),
          ...(trimmedBotToken ? { bot_token: trimmedBotToken } : {}),
          ...(trimmedSigningSecret ? { signing_secret: trimmedSigningSecret } : {}),
          base_url: trimmedBaseUrl,
        },
        { workspaceId: workspace.id },
      );
      await refreshMessagingChannels(queryClient, workspace.id);
      onSaved?.(saved);
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog
      title={t("imChannelDialogTitle", { provider: providerName })}
      busy={pending}
      onClose={onClose}
    >
      <DialogForm noValidate onSubmit={event => { void handleSubmit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            <p className="text-caption text-muted">
              {t("imChannelDialogSubtitle", { agentName })}
            </p>
            {error && <Callout tone="warning" role="alert">{error}</Callout>}

            <Field label={t("imChannelAppIdLabel")}>
              {control => (
                <Input
                  {...control}
                  autoFocus
                  spellCheck={false}
                  autoComplete="off"
                  disabled={pending}
                  value={appId}
                  onChange={event => setAppId(event.currentTarget.value)}
                />
              )}
            </Field>

            {provider in mentionHints &&
              <Field label={t("imBotMentionId")} hint={t(mentionHints[provider as keyof typeof mentionHints])}>
                {control => <Input {...control} value={externalBotId} disabled={pending} autoComplete="off" spellCheck={false}
                  onChange={event => setExternalBotId(event.currentTarget.value)} />}
              </Field>}

            <Field
              label={t("imChannelBotTokenLabel")}
              hint={hasStoredBotToken ? t("imChannelSecretStoredHint") : undefined}
            >
              {control => (
                <Input
                  {...control}
                  type="password"
                  autoComplete="new-password"
                  spellCheck={false}
                  required={!hasStoredBotToken}
                  disabled={pending}
                  value={botToken}
                  onChange={event => {
                    setBotToken(event.currentTarget.value);
                    setError(undefined);
                  }}
                />
              )}
            </Field>

            <Field
              label={t("imChannelSigningSecretLabel")}
              hint={hasStoredSigningSecret ? t("imChannelSecretStoredHint") : undefined}
            >
              {control => (
                <Input
                  {...control}
                  type="password"
                  autoComplete="new-password"
                  spellCheck={false}
                  disabled={pending}
                  value={signingSecret}
                  onChange={event => setSigningSecret(event.currentTarget.value)}
                />
              )}
            </Field>

            <Field label={t("imChannelBaseUrlLabel")}>
              {control => (
                <Input
                  {...control}
                  spellCheck={false}
                  autoComplete="off"
                  disabled={pending}
                  value={baseUrl}
                  onChange={event => setBaseUrl(event.currentTarget.value)}
                />
              )}
            </Field>

            {channel?.webhookUrl && (
              <div className="grid gap-1.5 rounded-control border border-divider bg-surface-subtle/40 p-3">
                <span className="text-caption font-medium text-muted">{t("imChannelWebhookUrlLabel")}</span>
                <div className="flex flex-wrap items-center gap-2">
                  <code className="min-w-0 flex-1 rounded-control border border-divider bg-canvas px-2 py-1 font-mono text-dense text-ink wrap-anywhere">
                    {channel.webhookUrl}
                  </code>
                  <CopyButton
                    variant="secondary"
                    size="sm"
                    value={channel.webhookUrl}
                    copyLabel={t("imChannelCopyWebhook")}
                    copiedLabel={t("imChannelWebhookCopied")}
                    failedLabel={t("imChannelWebhookCopyFailed")}
                  />
                </div>
              </div>
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={pending}>{t("imChannelSaveSubmit")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

export function AgentIMChannelsSection({
  agentId,
  agentName,
  canManage,
  channels,
  embedded = false,
  compact = false,
}: {
  agentId: string;
  agentName: string;
  canManage: boolean;
  channels: readonly MessagingChannel[];
  embedded?: boolean;
  compact?: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();
  const deleteChannel = useDeleteMessagingChannelMutation(api, workspace.id);

  const [editingProvider, setEditingProvider] = useState<IMBotProvider>();
  const [disconnecting, setDisconnecting] = useState<MessagingChannel>();
  const [rotatingProvider, setRotatingProvider] = useState<IMBotProvider>();
  const [actionError, setActionError] = useState<string>();

  const byProvider = new Map<IMBotProvider, MessagingChannel>();
  for (const ch of channels) {
    if (isIMBotProvider(ch.provider)) {
      byProvider.set(ch.provider, ch);
    }
  }

  async function handleRotateWebhook(provider: IMBotProvider) {
    if (!canManage || rotatingProvider) return;
    setActionError(undefined);
    setRotatingProvider(provider);
    try {
      await api.upsertAgentMessagingChannel(
        agentId,
        provider,
        { rotate_webhook_token: true },
        { workspaceId: workspace.id },
      );
      await refreshMessagingChannels(queryClient, workspace.id);
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setRotatingProvider(undefined);
    }
  }

  const editingChannel = editingProvider ? byProvider.get(editingProvider) : undefined;
  const configuredProviders = IM_BOT_PROVIDERS.filter(provider => {
    const ch = byProvider.get(provider);
    return Boolean(ch && ch.status !== "disconnected");
  });
  const unconfiguredProviders = IM_BOT_PROVIDERS.filter(provider => !configuredProviders.includes(provider));
  const visibleProviders = compact ? configuredProviders : IM_BOT_PROVIDERS;
  const addMenuItems = unconfiguredProviders.map(provider => ({
    id: provider,
    label: imProviderLabel(provider),
    onSelect: () => setEditingProvider(provider),
  }));
  const wrapperClass = compact
    ? "grid gap-2.5"
    : embedded
      ? "grid gap-3 border-t border-divider pt-5"
      : "grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)";

  return (
    <section className={wrapperClass}>
      {compact ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <h2 className="text-heading font-semibold">{t("imChannelsCompactTitle")}</h2>
            <span className="text-caption text-muted tabular-nums">{configuredProviders.length}</span>
          </div>
          {canManage && addMenuItems.length > 0 && configuredProviders.length > 0 && (
            <Menu
              label={t("imChannelAddButton")}
              icon={<span className="inline-flex items-center gap-1.5 whitespace-nowrap"><PlusIcon /><span>{t("imChannelAddButton")}</span></span>}
              items={addMenuItems}
              align="end"
              triggerClassName="px-2.5 py-1 text-caption"
            />
          )}
        </div>
      ) : (
        <div className="grid gap-1">
          <h2 className={embedded ? "text-body font-semibold text-ink" : "text-heading font-semibold"}>
            {t("imChannelsSectionTitle")}
          </h2>
          <p className="text-caption text-muted">{t("imChannelsSectionIntro")}</p>
          <p className="text-caption text-muted">{t("imUsageNote")}</p>
        </div>
      )}
      {compact && configuredProviders.length > 0 && <p className="text-caption text-muted">{t("imUsageNote")}</p>}

      {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}

      {compact && configuredProviders.length === 0 ? (
        canManage && addMenuItems.length > 0 ? (
          <div className="justify-self-start">
            <Menu
              label={t("imChannelAddButton")}
              icon={<span className="inline-flex items-center gap-1.5 whitespace-nowrap"><PlusIcon /><span>{t("imChannelAddButton")}</span></span>}
              items={addMenuItems}
              align="start"
              triggerClassName="border border-divider bg-surface px-3 py-1.5 text-control shadow-2xs"
            />
          </div>
        ) : (
          <p className="text-control text-muted">{t("imChannelsCompactEmpty")}</p>
        )
      ) : (
        <div className="grid gap-2.5">
          {visibleProviders.map(provider => {
          const channel = byProvider.get(provider);
          const label = imProviderLabel(provider);
          const monogram = providerMonogram(provider);
          const isConfigured = Boolean(channel && channel.status !== "disconnected");

          return (
            <div
              key={provider}
              data-im-provider={provider}
              className="grid gap-2.5 rounded-panel border border-divider bg-surface p-3.5 shadow-2xs"
            >
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="flex min-w-0 items-start gap-3">
                  <span
                    aria-hidden="true"
                    className={`mt-0.5 inline-flex size-8 shrink-0 items-center justify-center rounded-lg font-mono text-dense font-semibold ${monogram.className}`}
                  >
                    {monogram.short}
                  </span>
                  <div className="grid min-w-0 gap-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-control font-semibold text-ink">{label}</span>
                      {channelStatusBadge(channel)}
                      {channel?.hasBotToken && (
                        <Badge tone="neutral">{t("imChannelBotTokenConfigured")}</Badge>
                      )}
                      {channel?.hasSigningSecret && (
                        <Badge tone="neutral">{t("imChannelSigningSecretConfigured")}</Badge>
                      )}
                    </div>
                    {channel && (
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-muted tabular-nums">
                        {channel.appId && <span>App ID: {channel.appId}</span>}
                        {channel.lastMessageAt && (
                          <span>{t("agentSettingsChannelLastMessage", { time: formatDateTimeShort(channel.lastMessageAt) })}</span>
                        )}
                      </div>
                    )}
                    {channel?.lastError && (
                      <p className="text-caption text-danger-ink wrap-anywhere">{channel.lastError}</p>
                    )}
                    {isConfigured && needsMentionId(provider) && !channel?.externalBotId && (
                      <p className="text-caption text-warning-ink">{t("imBotMentionMissing")}</p>
                    )}
                  </div>
                </div>

                {canManage && (
                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    <Button
                      variant={isConfigured ? "secondary" : "primary"}
                      size="sm"
                      aria-label={t("imChannelConnectNamed", { provider: label })}
                      onClick={() => setEditingProvider(provider)}
                    >
                      {t(isConfigured ? "imChannelConfigure" : "imChannelConnect")}
                    </Button>
                    {channel && (
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-label={t("imChannelDisconnectNamed", { provider: label })}
                        className="text-danger-ink! hover:bg-danger-surface!"
                        onClick={() => {
                          deleteChannel.reset();
                          setDisconnecting(channel);
                        }}
                      >
                        {t("agentSettingsChannelDisconnect")}
                      </Button>
                    )}
                  </div>
                )}
              </div>

              {channel?.webhookUrl && (
                <div className="grid min-w-0 gap-1.5 border-t border-divider/70 pt-2.5">
                  <span className="text-caption text-muted">{t("imChannelWebhookUrlLabel")}</span>
                  <code className="block min-w-0 rounded-control border border-divider bg-canvas px-2 py-1 font-mono text-dense text-ink break-all">
                    {channel.webhookUrl}
                  </code>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <CopyButton
                      variant="secondary"
                      size="sm"
                      value={channel.webhookUrl}
                      copyLabel={t("imChannelCopyWebhook")}
                      copiedLabel={t("imChannelWebhookCopied")}
                      failedLabel={t("imChannelWebhookCopyFailed")}
                    />
                    {canManage && (
                      <Button
                        variant="secondary"
                        size="sm"
                        aria-label={t("imChannelRotateTokenNamed", { provider: label })}
                        loading={rotatingProvider === provider}
                        disabled={Boolean(rotatingProvider)}
                        onClick={() => { void handleRotateWebhook(provider); }}
                      >
                        {t("imChannelRotateToken")}
                      </Button>
                    )}
                  </div>
                </div>
              )}
            </div>
          );
        })}
      </div>
      )}

      {canManage && editingProvider && (
        <IMChannelConnectDialog
          key={`${editingProvider}:${editingChannel?.updatedAt ?? "new"}`}
          agentId={agentId}
          agentName={agentName}
          provider={editingProvider}
          channel={editingChannel}
          open
          onClose={() => setEditingProvider(undefined)}
        />
      )}

      {canManage && disconnecting && (
        <ConfirmDialog
          title={t("agentSettingsChannelDisconnectConfirm")}
          cancelLabel={t("cancel")}
          pending={deleteChannel.isPending}
          error={deleteChannel.isError ? errorMessage(deleteChannel.error) : undefined}
          onClose={() => {
            deleteChannel.reset();
            setDisconnecting(undefined);
          }}
          onConfirm={() => {
            deleteChannel.mutate(disconnecting.id, {
              onSuccess: () => setDisconnecting(undefined),
            });
          }}
        >
          <p className="text-muted">
            {t("agentSettingsChannelDisconnectWarning", {
              provider: imProviderLabel(disconnecting.provider),
            })}
          </p>
        </ConfirmDialog>
      )}
    </section>
  );
}
