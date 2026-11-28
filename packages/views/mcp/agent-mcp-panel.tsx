import {
  agentMCPServersQueryOptions, agentPrivateMCPServersQueryOptions, mcpServersQueryOptions, useBindAgentMCPMutation,
  useDeleteAgentPrivateMCPMutation, useUnbindAgentMCPMutation, workKeys, type AgentPrivateMCPServer,
} from "@baton/core";
import { Button, Callout, ConfirmDialog } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { BindingControls, BindingPicker } from "../agents/binding-controls";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { MCPForm } from "./mcp-form";
import { MCPList, MCPMetadata } from "./mcp-settings-page";

export function AgentMCPPanel({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  return (
    <div className="grid gap-6">
      <SharedMCPAssignments agentId={agentId} canManage={canManage} />
      <PrivateMCPServers agentId={agentId} canManage={canManage} />
    </div>
  );
}

function SharedMCPAssignments({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  const api = useApi();
  const { id } = useWorkspace();
  const assignments = useQuery(agentMCPServersQueryOptions(api, id, agentId));
  const shared = useQuery({ ...mcpServersQueryOptions(api, id), enabled: canManage });
  const bind = useBindAgentMCPMutation(api, id);
  const unbind = useUnbindAgentMCPMutation(api, id);
  const pending = bind.isPending || unbind.isPending;
  const rows = assignments.data?.mcpServers;
  const options = shared.data?.mcpServers.filter(server => !rows?.some(row => row.mcpServerId === server.id));
  const error = bind.error ?? unbind.error;

  return (
    <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <h2 className="text-heading font-semibold">{t("agentSharedMCP")}</h2>
      <LoadFeedback queries={canManage ? [assignments, shared] : [assignments]} />
      {error && <Callout tone="warning" role="alert">{errorMessage(error)}</Callout>}
      {rows && (rows.length ? <ul className="divide-y divide-divider">
        {rows.map(server => (
          <li key={server.mcpServerId} className="flex flex-wrap items-start justify-between gap-2 py-2">
            <MCPMetadata server={server} />
            <BindingControls name={server.name} enabled={server.enabled} pending={pending}
              onToggle={canManage ? enabled => {
                unbind.reset();
                bind.mutate({ agentId, mcpServerId: server.mcpServerId, enabled });
              } : undefined} onRemove={canManage ? () => {
                bind.reset();
                unbind.mutate({ agentId, mcpServerId: server.mcpServerId });
              } : undefined} />
          </li>
        ))}
      </ul> : <p className="text-muted">{t("agentSharedMCPEmpty")}</p>)}
      {canManage && rows && options && <BindingPicker options={options} label={t("agentAssignMCP")}
        emptyLabel={t("agentSharedMCPUnavailable")} pending={pending} onBind={(mcpServerId, onSuccess) => {
          unbind.reset();
          bind.mutate({ agentId, mcpServerId, enabled: true }, { onSuccess });
        }} />}
    </section>
  );
}

function PrivateMCPServers({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  const api = useApi();
  const client = useQueryClient();
  const { id } = useWorkspace();
  const servers = useQuery(agentPrivateMCPServersQueryOptions(api, id, agentId));
  const remove = useDeleteAgentPrivateMCPMutation(api, id);
  const [dialog, setDialog] = useState<{ kind: "create" } | { kind: "edit" | "delete"; server: AgentPrivateMCPServer }>();
  const close = () => setDialog(undefined);

  return (
    <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-heading font-semibold">{t("agentPrivateMCP")}</h2>
        {canManage && <Button variant="secondary" size="sm" onClick={() => setDialog({ kind: "create" })}>{t("agentPrivateMCPCreate")}</Button>}
      </div>
      <p className="text-caption text-muted">{t("agentMCPPrecedence")}</p>
      <LoadFeedback queries={[servers]} />
      {servers.data && <MCPList servers={servers.data.privateMCPServers} empty={t("agentPrivateMCPEmpty")}
        edit={canManage ? server => setDialog({ kind: "edit", server }) : undefined}
        remove={canManage ? server => setDialog({ kind: "delete", server }) : undefined} />}
      {canManage && (dialog?.kind === "create" || dialog?.kind === "edit") && (
        <MCPForm isPrivate server={dialog.kind === "edit" ? dialog.server : undefined} onClose={close} save={async submission => {
          // Write-only configuration must stay out of the mutation cache.
          if (submission.kind === "edit") await api.updateAgentPrivateMCP(agentId, submission.id, submission.input);
          else await api.createAgentPrivateMCP(agentId, submission.input);
          const filter = { queryKey: workKeys.agentPrivateMCPServers(id, agentId), exact: true };
          await client.cancelQueries(filter);
          await client.invalidateQueries(filter);
        }} />
      )}
      {canManage && dialog?.kind === "delete" && (
        <ConfirmDialog title={t("mcpConfirmDelete")} cancelLabel={t("cancel")} pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error) : undefined}
          onClose={() => { remove.reset(); close(); }}
          onConfirm={() => remove.mutate({ agentId, id: dialog.server.id }, { onSuccess: close })}>
          <p className="text-muted">{format(t("mcpDeleteWarning"), { name: dialog.server.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
