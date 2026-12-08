import {
  agentPluginsQueryOptions,
  messagingChannelsQueryOptions,
  paths,
  pluginCatalogQueryOptions,
  pluginsQueryOptions,
  useDeleteMessagingChannelMutation,
  useRemoveAgentPluginMutation,
  useSetAgentPluginMutation,
  type Agent,
  type MessagingChannel,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { imProviderLabel } from "../shared/im-provider-label";
import { LoadFeedback } from "../shared/load-feedback";
import { localizedPluginText, PluginHookSummary } from "../shared/plugin-hook-summary";
import { WeixinConnectDialog } from "../shared/weixin-connect-dialog";
import { PillSwitch } from "./agent-settings-sections";
import { AgentIMChannelsSection, isIMBotProvider } from "./im-channel-dialog";

function WeixinGlyph() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" className="size-4 shrink-0">
      <path
        d="M9.6 4.5C5.6 4.5 2.5 7.2 2.5 10.6c0 1.9 1 3.6 2.6 4.7l-.6 2.2 2.4-1.2c.9.2 1.8.4 2.7.4.3 0 .6 0 .9-.1-.2-.5-.3-1.1-.3-1.7 0-3 2.8-5.4 6.2-5.4.3 0 .6 0 .9.1-.6-2.9-3.8-5.1-7.7-5.1Z"
        fill="#07C160"
      />
      <path
        d="M16.4 10.6c-2.9 0-5.2 1.9-5.2 4.3 0 2.4 2.3 4.3 5.2 4.3.7 0 1.4-.1 2-.3l1.8.9-.5-1.7c1.2-.8 1.9-2 1.9-3.2 0-2.4-2.3-4.3-5.2-4.3Z"
        fill="#07C160"
        opacity="0.88"
      />
      <circle cx="7.4" cy="9.6" r="0.9" fill="#FFFFFF" />
      <circle cx="11.4" cy="9.6" r="0.9" fill="#FFFFFF" />
      <circle cx="14.7" cy="14.4" r="0.8" fill="#FFFFFF" />
      <circle cx="18.1" cy="14.4" r="0.8" fill="#FFFFFF" />
    </svg>
  );
}

export function PluginsSettingsSection({
  agentId,
  canManage,
}: {
  agentId: string;
  canManage: boolean;
}) {
  const language = useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const pluginsQuery = useQuery(pluginsQueryOptions(api, workspace.id));
  const bindingsQuery = useQuery(agentPluginsQueryOptions(api, workspace.id, agentId));
  const setPlugin = useSetAgentPluginMutation(api, workspace.id);
  const removePlugin = useRemoveAgentPluginMutation(api, workspace.id);

  const pending = setPlugin.isPending || removePlugin.isPending;
  const mutationError = setPlugin.error ?? removePlugin.error;
  const workspacePlugins = pluginsQuery.data?.plugins ?? [];
  const catalogQuery = useQuery({
    ...pluginCatalogQueryOptions(api, workspace.id),
    enabled: workspacePlugins.some(item => Boolean(item.templateKey)),
  });
  const templates = catalogQuery.data?.templates ?? [];
  const bindingByPluginId = new Map((bindingsQuery.data?.plugins ?? []).map(item => [item.pluginId, item]));

  return (
    <div className="grid max-w-3xl gap-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h3 className="text-body font-semibold text-ink">{t("agentSettingsPluginsTitle")}</h3>
          <p className="text-caption text-muted">{t("agentSettingsPluginsIntro")}</p>
        </div>
        <NavigationLink href={paths.settingsPlugins(workspace.slug)}>
          {t("agentSettingsPluginsManageLink")}
        </NavigationLink>
      </div>

      <LoadFeedback queries={[pluginsQuery, bindingsQuery]} />
      {mutationError && <Callout tone="warning" role="alert">{errorMessage(mutationError)}</Callout>}

      {pluginsQuery.data && (workspacePlugins.length > 0 ? (
        <ul aria-label={t("agentSettingsPluginsTitle")} className="divide-y divide-divider rounded-panel border border-divider bg-surface">
          {workspacePlugins.map(plugin => {
            const binding = bindingByPluginId.get(plugin.id);
            const isBound = Boolean(binding);
            const isEnabled = Boolean(binding?.enabled);
            const { name: pluginLabel, description } = localizedPluginText(plugin, templates, language);
            return (
              <li key={plugin.id} className="flex items-center justify-between gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-control font-medium text-ink wrap-anywhere">{pluginLabel}</span>
                    {plugin.version && <Badge tone="neutral">v{plugin.version}</Badge>}
                    {plugin.autoBind && <Badge tone="info">{t("agentPluginAutoBindBadge")}</Badge>}
                    {!plugin.enabled && <Badge tone="warning">{t("agentPluginWorkspaceDisabledBadge")}</Badge>}
                    {isBound && !isEnabled && <Badge tone="neutral">{t("bindingDisabled")}</Badge>}
                  </div>
                  {description && (
                    <p className="mt-0.5 text-caption text-muted wrap-anywhere">{description}</p>
                  )}
                  <div className="mt-1.5"><PluginHookSummary hooksJson={plugin.hooksJson} /></div>
                </div>
                {canManage && (
                  <div className="flex shrink-0 items-center gap-2.5">
                    <PillSwitch
                      checked={isEnabled}
                      disabled={pending}
                      label={t("agentPluginToggleNamed", { name: pluginLabel })}
                      onToggle={() => {
                        removePlugin.reset();
                        setPlugin.mutate({ agentId, pluginId: plugin.id, enabled: !isEnabled });
                      }}
                    />
                    {isBound && (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={pending}
                        className="text-danger-ink! hover:bg-danger-surface!"
                        aria-label={t("agentPluginUnbindNamed", { name: pluginLabel })}
                        onClick={() => {
                          setPlugin.reset();
                          removePlugin.mutate({ agentId, pluginId: plugin.id });
                        }}
                      >
                        {t("agentPluginUnbind")}
                      </Button>
                    )}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      ) : (
        <div className="grid justify-items-center gap-2 rounded-panel border border-dashed border-divider px-4 py-8 text-center">
          <p className="text-caption text-muted">{t("agentSettingsPluginsEmpty")}</p>
          <NavigationLink href={paths.settingsPlugins(workspace.slug)}>
            {t("agentSettingsPluginsManageLink")}
          </NavigationLink>
        </div>
      ))}
    </div>
  );
}

function channelProviderLabel(provider: string): string {
  return imProviderLabel(provider);
}

function channelStatusBadge(status: MessagingChannel["status"]) {
  if (status === "connected") {
    return <Badge tone="success">{t("agentSettingsChannelStatusConnected")}</Badge>;
  }
  if (status === "error") {
    return <Badge tone="danger">{t("agentSettingsChannelStatusError")}</Badge>;
  }
  return <Badge tone="neutral">{t("agentSettingsChannelStatusDisconnected")}</Badge>;
}

export function ChannelsSettingsSection({ agent, canManage }: { agent: Agent; canManage: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const channelsQuery = useQuery({
    ...messagingChannelsQueryOptions(api, workspace.id, agent.id),
    retry: false,
  });
  const deleteChannel = useDeleteMessagingChannelMutation(api, workspace.id);
  const [weixinOpen, setWeixinOpen] = useState(false);
  const [disconnecting, setDisconnecting] = useState<MessagingChannel>();

  const allChannels = channelsQuery.data?.channels ?? [];
  const channels = allChannels.filter(channel => !isIMBotProvider(channel.provider));

  return (
    <div className="grid max-w-3xl gap-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h3 className="text-body font-semibold text-ink">{t("agentSettingsChannelsTitle")}</h3>
          <p className="text-caption text-muted">{t("agentSettingsChannelsIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setWeixinOpen(true)}>
            <WeixinGlyph />
            <span>{t("agentSettingsConnectWeixin")}</span>
          </Button>
        )}
      </div>

      <LoadFeedback queries={[channelsQuery]} />

      {channelsQuery.data && (channels.length ? (
        <ul className="grid gap-3">
          {channels.map(channel => {
            const providerName = channelProviderLabel(channel.provider);
            return (
              <li
                key={channel.id}
                className="flex flex-wrap items-start justify-between gap-3 rounded-panel border border-divider bg-surface p-4 shadow-2xs"
              >
                <div className="flex min-w-0 items-start gap-3">
                  <span className="mt-0.5 inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-divider bg-surface-subtle/60">
                    <WeixinGlyph />
                  </span>
                  <div className="grid min-w-0 gap-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-control font-semibold text-ink">{providerName}</span>
                      {channelStatusBadge(channel.status)}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-muted tabular-nums">
                      {channel.externalBotId && (
                        <span>{t("agentSettingsChannelBotId", { id: channel.externalBotId })}</span>
                      )}
                      <span>{t("agentSettingsChannelConnectedAt", { time: formatDateTimeShort(channel.createdAt) })}</span>
                      {channel.lastMessageAt && (
                        <span>{t("agentSettingsChannelLastMessage", { time: formatDateTimeShort(channel.lastMessageAt) })}</span>
                      )}
                    </div>
                    {channel.lastError && (
                      <p className="mt-1 text-caption text-danger-ink wrap-anywhere">{channel.lastError}</p>
                    )}
                  </div>
                </div>
                {canManage && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => {
                      deleteChannel.reset();
                      setDisconnecting(channel);
                    }}
                  >
                    {t("agentSettingsChannelDisconnect")}
                  </Button>
                )}
              </li>
            );
          })}
        </ul>
      ) : (
        <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-caption text-muted">
          {t("agentSettingsChannelsEmpty")}
        </p>
      ))}

      <WeixinConnectDialog
        agentId={agent.id}
        agentName={agent.name}
        open={weixinOpen}
        onClose={() => setWeixinOpen(false)}
      />

      <AgentIMChannelsSection
        agentId={agent.id}
        agentName={agent.name}
        canManage={canManage}
        channels={allChannels}
        embedded
      />

      {disconnecting && (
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
              provider: channelProviderLabel(disconnecting.provider),
            })}
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}
