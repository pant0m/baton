"use client";

import {
  mcpServersQueryOptions,
  refreshMCPServers,
  useDeleteMCPServerMutation,
  useDisconnectMCPOAuthMutation,
  useStartMCPOAuthMutation,
  type AgentPrivateMCPServer,
  type MCPOAuthStatus,
  type MCPServer,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, ConnectorIcon, EmptyState, type BadgeTone } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { canManageAgents } from "../shared/agent-display";
import { errorMessage } from "../shared/error-message";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { MCPForm } from "./mcp-form";
import { OAuthReturnNotice } from "./oauth-return-notice";

// Network transports read as informational; local processes and unknown values stay neutral.
const transportTone = (transport: MCPServer["transport"]): BadgeTone => transport === "http" ? "info" : "neutral";

function oauthStatusMeta(status: MCPOAuthStatus): { labelKey: MessageKey; tone: BadgeTone } {
  switch (status) {
    case "connected":
      return { labelKey: "mcpOAuthStatusConnected", tone: "success" };
    case "expired":
      return { labelKey: "mcpOAuthStatusExpired", tone: "warning" };
    case "pending":
      return { labelKey: "mcpOAuthStatusPending", tone: "info" };
    case "error":
      return { labelKey: "mcpOAuthStatusError", tone: "danger" };
    case "none":
    default:
      return { labelKey: "mcpOAuthStatusNotConnected", tone: "neutral" };
  }
}

type MCPMetadataInput = Pick<MCPServer, "transport" | "envKeys" | "headerKeys" | "name" | "description">
  & Partial<Pick<MCPServer, "oauthEnabled" | "oauthStatus" | "oauthExpiresAt" | "oauthLastError" | "oauthScopes">>;

export function MCPMetadata({ server }: { server: MCPMetadataInput }) {
  const isRemote = server.transport === "http" || server.transport === "sse";
  const showOAuth = isRemote && (server.oauthEnabled || (server.oauthStatus !== undefined && server.oauthStatus !== "none"));
  const oauthMeta = showOAuth ? oauthStatusMeta(server.oauthStatus ?? "none") : undefined;

  return (
    <div className="grid min-w-0 gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <strong className="text-body font-medium text-ink wrap-anywhere">{server.name}</strong>
        <Badge tone={transportTone(server.transport)}>{server.transport === "unknown" ? t("mcpTransportUnknown") : server.transport}</Badge>
        {oauthMeta && <Badge tone={oauthMeta.tone}>{t(oauthMeta.labelKey)}</Badge>}
      </div>
      {server.description && <p className="max-w-prose text-control whitespace-pre-wrap text-muted wrap-anywhere">{server.description}</p>}
      {server.envKeys.length > 0 && <MCPKeys label={t("agentEnvVars")} keys={server.envKeys} />}
      {server.headerKeys.length > 0 && <MCPKeys label={t("mcpHeaders")} keys={server.headerKeys} />}
      {showOAuth && server.oauthExpiresAt && (
        <p className="text-caption text-muted tabular-nums">
          {t("mcpOAuthExpiresAt", { time: formatDateTimeShort(server.oauthExpiresAt) })}
        </p>
      )}
      {showOAuth && server.oauthLastError && (
        <p className="text-caption text-danger-ink wrap-anywhere">{server.oauthLastError}</p>
      )}
    </div>
  );
}

function MCPKeys({ label, keys }: { label: string; keys: string[] }) {
  return <div className="flex flex-wrap items-center gap-2 text-caption">
    <span className="text-muted">{label}</span>
    {keys.map(key => <Badge key={key} tone="neutral"><code className="wrap-anywhere">{key}</code></Badge>)}
  </div>;
}

function isWorkspaceServer(server: MCPServer | AgentPrivateMCPServer): server is MCPServer {
  return "assignedAgentCount" in server;
}

export function MCPList<T extends MCPServer | AgentPrivateMCPServer>({
  servers,
  empty,
  edit,
  remove,
  authorizeOAuth,
  disconnectOAuth,
  oauthBusyId,
}: {
  servers: readonly T[];
  empty: string;
  edit?: (server: T) => void;
  remove?: (server: T) => void;
  authorizeOAuth?: (server: MCPServer) => void;
  disconnectOAuth?: (server: MCPServer) => void;
  oauthBusyId?: string;
}) {
  if (!servers.length) return <p className="text-control text-muted">{empty}</p>;
  return (
    <ul className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
      {servers.map(server => {
        const wsServer = isWorkspaceServer(server) ? server : undefined;
        const isRemoteOAuth = Boolean(wsServer && (wsServer.transport === "http" || wsServer.transport === "sse") && wsServer.oauthEnabled);
        const canAuthorize = Boolean(isRemoteOAuth && authorizeOAuth && wsServer && wsServer.oauthStatus !== "connected");
        const canDisconnect = Boolean(isRemoteOAuth && disconnectOAuth && wsServer && wsServer.oauthStatus !== "none");
        const isBusy = oauthBusyId === server.id;

        return (
          <li key={server.id} className="flex flex-wrap items-start justify-between gap-3 px-4 py-3.5 transition-colors hover:bg-surface-subtle/40">
            <MCPMetadata server={server} />
            <div className="flex shrink-0 flex-wrap items-center gap-1.5">
              <span className="mr-1 text-caption text-muted tabular-nums">
                {"assignedAgentCount" in server ? t("mcpAgentCount", { count: server.assignedAgentCount }) :
                  t(server.enabled ? "bindingEnabled" : "bindingDisabled")}
              </span>
              {canAuthorize && wsServer && authorizeOAuth && (
                <Button
                  variant="primary"
                  size="sm"
                  loading={isBusy}
                  disabled={Boolean(oauthBusyId)}
                  aria-label={t("mcpOAuthAuthorizeNamed", { name: wsServer.name })}
                  onClick={() => authorizeOAuth(wsServer)}
                >
                  {t("mcpOAuthAuthorize")}
                </Button>
              )}
              {canDisconnect && wsServer && disconnectOAuth && (
                <Button
                  variant="secondary"
                  size="sm"
                  loading={isBusy}
                  disabled={Boolean(oauthBusyId)}
                  aria-label={t("mcpOAuthDisconnectNamed", { name: wsServer.name })}
                  onClick={() => disconnectOAuth(wsServer)}
                >
                  {t("mcpOAuthDisconnect")}
                </Button>
              )}
              {edit && <Button variant="secondary" size="sm" aria-label={t("mcpEditNamed", { name: server.name })}
                onClick={() => edit(server)}>{t("mcpEdit")}</Button>}
              {remove && <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" aria-label={t("mcpDeleteNamed", { name: server.name })}
                onClick={() => remove(server)}>{t("mcpDelete")}</Button>}
            </div>
          </li>
        );
      })}
    </ul>
  );
}

export function MCPSettingsPage() {
  const api = useApi();
  const client = useQueryClient();
  const workspace = useWorkspace();
  const servers = useQuery(mcpServersQueryOptions(api, workspace.id));
  const remove = useDeleteMCPServerMutation(api, workspace.id);
  const startOAuth = useStartMCPOAuthMutation(api, workspace.id);
  const disconnectOAuth = useDisconnectMCPOAuthMutation(api, workspace.id);
  const [dialog, setDialog] = useState<{ kind: "create" } | { kind: "edit" | "delete"; server: MCPServer }>();
  const [oauthBusyId, setOauthBusyId] = useState<string>();
  const [oauthError, setOauthError] = useState<string>();
  const canManage = canManageAgents(workspace.role);
  const close = () => setDialog(undefined);

  async function handleAuthorizeOAuth(server: MCPServer) {
    if (!canManage || oauthBusyId) return;
    setOauthError(undefined);
    setOauthBusyId(server.id);
    try {
      const started = await startOAuth.mutateAsync(server.id);
      if (started.authorizeUrl && typeof window !== "undefined") {
        window.open(started.authorizeUrl, "_blank", "noopener,noreferrer");
      }
    } catch (cause) {
      setOauthError(errorMessage(cause));
    } finally {
      setOauthBusyId(undefined);
    }
  }

  async function handleDisconnectOAuth(server: MCPServer) {
    if (!canManage || oauthBusyId) return;
    setOauthError(undefined);
    setOauthBusyId(server.id);
    try {
      await disconnectOAuth.mutateAsync(server.id);
    } catch (cause) {
      setOauthError(errorMessage(cause));
    } finally {
      setOauthBusyId(undefined);
    }
  }

  return (
    <section className="grid gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("mcpSettings")}</h1>
        {canManage && <Button onClick={() => setDialog({ kind: "create" })}>{t("mcpCreate")}</Button>}
      </header>
      <LoadFeedback queries={[servers]} />
      <OAuthReturnNotice />
      {oauthError && <Callout tone="warning" role="alert">{oauthError}</Callout>}
      {servers.data?.mcpServers.length === 0 && <EmptyState icon={<ConnectorIcon />} title={t("mcpEmpty")} />}
      {servers.data && servers.data.mcpServers.length > 0 && (
        <MCPList
          servers={servers.data.mcpServers}
          empty={t("mcpEmpty")}
          edit={canManage ? server => setDialog({ kind: "edit", server }) : undefined}
          remove={canManage ? server => setDialog({ kind: "delete", server }) : undefined}
          authorizeOAuth={canManage ? server => { void handleAuthorizeOAuth(server); } : undefined}
          disconnectOAuth={canManage ? server => { void handleDisconnectOAuth(server); } : undefined}
          oauthBusyId={oauthBusyId}
        />
      )}
      {canManage && (dialog?.kind === "create" || dialog?.kind === "edit") && (
        <MCPForm server={dialog.kind === "edit" ? dialog.server : undefined} onClose={close} save={async submission => {
          // Write-only configuration must stay out of the mutation cache.
          if (submission.kind === "edit") await api.updateMCPServer(submission.id, submission.input);
          else await api.createMCPServer(submission.input);
          await refreshMCPServers(client, workspace.id, { edited: submission.kind === "edit" });
        }} />
      )}
      {canManage && dialog?.kind === "delete" && (
        <ConfirmDialog title={t("mcpConfirmDelete")} cancelLabel={t("cancel")} pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error) : undefined}
          onClose={() => { remove.reset(); close(); }}
          onConfirm={() => remove.mutate(dialog.server.id, { onSuccess: close })}>
          <p className="text-muted">{t("mcpDeleteWarning", { name: dialog.server.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
