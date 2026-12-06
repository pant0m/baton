import { messagingBindingsQueryOptions, refreshMessagingBindings, type MessagingBindings } from "@baton/core";
import { Badge, Button, ConfirmDialog } from "@baton/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { imProviderLabel } from "../shared/im-provider-label";
import { LoadFeedback } from "../shared/load-feedback";
import { SettingsCard } from "./settings-controls";

type Binding = MessagingBindings["bindings"][number];

export function MessagingBindingsCard() {
  const api = useApi();
  const ws = useWorkspace();
  const { me } = useAuth();
  const client = useQueryClient();
  const options = messagingBindingsQueryOptions(api, ws.id, me.user.id);
  const bindings = useQuery(options);
  const [removing, setRemoving] = useState<Binding>();
  const remove = useMutation({
    mutationFn: (id: string) => api.removeMessagingBinding(id, { workspaceId: ws.id }),
    onSuccess: async () => {
      setRemoving(undefined);
      await refreshMessagingBindings(client, ws.id, me.user.id);
    },
  });
  return <SettingsCard title={t("imBindingsTitle")}>
    <p className="text-caption text-muted">{t("imUsageNoteSelf")}</p>
    <LoadFeedback queries={[bindings]} />
    {bindings.data?.bindings.length === 0 && <p className="text-control text-muted">{t("imBindingsNone")}</p>}
    {bindings.data && bindings.data.bindings.length > 0 && <ul className="divide-y divide-divider">
      {bindings.data.bindings.map(binding => <li key={binding.id} className="flex items-center justify-between gap-3 py-2">
        <div className="grid min-w-0 gap-0.5">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-control">
            <span className="font-medium">{imProviderLabel(binding.provider)}</span>
            <span aria-hidden="true" className="text-muted">·</span>
            <span className="wrap-anywhere">{binding.agentName}</span>
            {!binding.agentAvailable && <Badge tone="warning">{t("imBindingAgentUnavailable")}</Badge>}
          </div>
          <div className="flex min-w-0 flex-wrap gap-x-3 text-caption text-muted">
            <span className="font-mono wrap-anywhere">{binding.senderId}</span>
            {binding.createdAt && <span className="tabular-nums">{t("imBindingsBoundAt", { time: formatDateTimeShort(binding.createdAt) })}</span>}
          </div>
        </div>
        <Button variant="ghost" size="sm" onClick={() => { remove.reset(); setRemoving(binding); }}>{t("imUnbind")}</Button>
      </li>)}
    </ul>}
    {removing && <ConfirmDialog
      title={t("imUnbindConfirmTitle")}
      confirmLabel={t("imUnbind")}
      cancelLabel={t("cancel")}
      pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onClose={() => setRemoving(undefined)}
      onConfirm={() => remove.mutate(removing.id)}
    >
      <p className="text-muted">{t("imUnbindConfirmBody", { agent: removing.agentName })}</p>
    </ConfirmDialog>}
  </SettingsCard>;
}
