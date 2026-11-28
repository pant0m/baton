"use client";

import {
  mcpServersQueryOptions, useDeleteMCPServerMutation, workKeys, workPrefixes,
  type AgentPrivateMCPServer, type MCPServer,
} from "@baton/core";
import { Badge, Button, ConfirmDialog, ConnectorIcon, EmptyState, type BadgeTone } from "@baton/ui";
import { useQuery, useQueryClient, type QueryFilters } from "@tanstack/react-query";
import { useState } from "react";
import { canManageAgents } from "../agents/agent-display";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { MCPForm } from "./mcp-form";

// Network transports read as informational; local processes and unknown values stay neutral.
const transportTone = (transport: MCPServer["transport"]): BadgeTone => transport === "http" ? "info" : "neutral";

export function MCPMetadata({ server }: { server: Pick<MCPServer, "transport" | "envKeys" | "headerKeys" | "name" | "description"> }) {
  return (
    <div className="grid min-w-0 gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <strong className="text-[14px] font-medium text-ink wrap-anywhere">{server.name}</strong>
        <Badge tone={transportTone(server.transport)}>{server.transport === "unknown" ? t("mcpTransportUnknown") : server.transport}</Badge>
      </div>
      {server.description && <p className="max-w-prose text-[13px] whitespace-pre-wrap text-muted wrap-anywhere">{server.description}</p>}
      {server.envKeys.length > 0 && <MCPKeys label={t("agentEnvVars")} keys={server.envKeys} />}
      {server.headerKeys.length > 0 && <MCPKeys label={t("mcpHeaders")} keys={server.headerKeys} />}
    </div>
  );
}

function MCPKeys({ label, keys }: { label: string; keys: string[] }) {
  return <div className="flex flex-wrap items-center gap-2 text-caption">
    <span className="text-muted">{label}</span>
    {keys.map(key => <Badge key={key} tone="neutral"><code className="wrap-anywhere">{key}</code></Badge>)}
  </div>;
}

export function MCPList<T extends MCPServer | AgentPrivateMCPServer>({ servers, empty, edit, remove }: {
  servers: readonly T[];
  empty: string;
  edit?: (server: T) => void;
  remove?: (server: T) => void;
}) {
  if (!servers.length) return <p className="text-[13px] text-muted">{empty}</p>;
  return (
    <ul className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
      {servers.map(server => (
        <li key={server.id} className="flex flex-wrap items-start justify-between gap-3 px-4 py-3.5 transition-colors hover:bg-surface-subtle/40">
          <MCPMetadata server={server} />
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            <span className="mr-1 text-caption text-muted tabular-nums">
              {"assignedAgentCount" in server ? format(t("mcpAgentCount"), { count: server.assignedAgentCount }) :
                t(server.enabled ? "bindingEnabled" : "bindingDisabled")}
            </span>
            {edit && <Button variant="secondary" size="sm" aria-label={format(t("mcpEditNamed"), { name: server.name })}
              onClick={() => edit(server)}>{t("mcpEdit")}</Button>}
            {remove && <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" aria-label={format(t("mcpDeleteNamed"), { name: server.name })}
              onClick={() => remove(server)}>{t("mcpDelete")}</Button>}
          </div>
        </li>
      ))}
    </ul>
  );
}

export function MCPSettingsPage() {
  const api = useApi();
  const client = useQueryClient();
  const workspace = useWorkspace();
  const servers = useQuery(mcpServersQueryOptions(api, workspace.id));
  const remove = useDeleteMCPServerMutation(api, workspace.id);
  const [dialog, setDialog] = useState<{ kind: "create" } | { kind: "edit" | "delete"; server: MCPServer }>();
  const canManage = canManageAgents(workspace.role);
  const close = () => setDialog(undefined);

  return (
    <section className="grid gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("mcpSettings")}</h1>
        {canManage && <Button onClick={() => setDialog({ kind: "create" })}>{t("mcpCreate")}</Button>}
      </header>
      <LoadFeedback queries={[servers]} />
      {servers.data?.mcpServers.length === 0 && <EmptyState icon={<ConnectorIcon />} title={t("mcpEmpty")} />}
      {servers.data && servers.data.mcpServers.length > 0 && <MCPList servers={servers.data.mcpServers} empty={t("mcpEmpty")}
        edit={canManage ? server => setDialog({ kind: "edit", server }) : undefined}
        remove={canManage ? server => setDialog({ kind: "delete", server }) : undefined} />}
      {canManage && (dialog?.kind === "create" || dialog?.kind === "edit") && (
        <MCPForm server={dialog.kind === "edit" ? dialog.server : undefined} onClose={close} save={async submission => {
          // Write-only configuration must stay out of the mutation cache.
          if (submission.kind === "edit") await api.updateMCPServer(submission.id, submission.input);
          else await api.createMCPServer(submission.input);
          const filters: QueryFilters[] = [{ queryKey: workKeys.mcpServers(workspace.id), exact: true },
            ...(submission.kind === "edit" ? [{ queryKey: workPrefixes.agentMCPServers(workspace.id) }] : [])];
          await Promise.all(filters.map(filter => client.cancelQueries(filter)));
          await Promise.all(filters.map(filter => client.invalidateQueries(filter)));
        }} />
      )}
      {canManage && dialog?.kind === "delete" && (
        <ConfirmDialog title={t("mcpConfirmDelete")} cancelLabel={t("cancel")} pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error) : undefined}
          onClose={() => { remove.reset(); close(); }}
          onConfirm={() => remove.mutate(dialog.server.id, { onSuccess: close })}>
          <p className="text-muted">{format(t("mcpDeleteWarning"), { name: dialog.server.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
