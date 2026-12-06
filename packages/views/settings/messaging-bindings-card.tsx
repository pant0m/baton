import { messagingBindingsQueryOptions, refreshMessagingBindings } from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { imProviderLabel } from "../shared/im-provider-label";
import { LoadFeedback } from "../shared/load-feedback";
import { SettingsCard } from "./settings-controls";

export function MessagingBindingsCard() {
  const api = useApi();
  const ws = useWorkspace();
  const { me } = useAuth();
  const client = useQueryClient();
  const options = messagingBindingsQueryOptions(api, ws.id, me.user.id);
  const bindings = useQuery(options);
  const remove = useMutation({
    mutationFn: (id: string) => api.removeMessagingBinding(id, { workspaceId: ws.id }),
    onSuccess: () => refreshMessagingBindings(client, ws.id, me.user.id),
  });
  return <SettingsCard title={t("imBindingsTitle")}>
    <LoadFeedback queries={[bindings]} />
    {bindings.data?.bindings.length === 0 && <p className="text-control text-muted">{t("imBindingsNone")}</p>}
    {bindings.data && bindings.data.bindings.length > 0 && <ul className="divide-y divide-divider">
      {bindings.data.bindings.map(binding => <li key={binding.id} className="flex items-center justify-between gap-3 py-2">
        <span className="min-w-0 wrap-anywhere">{imProviderLabel(binding.provider)} · {binding.agentName}<br />
          <span className="font-mono text-caption text-muted">{binding.senderId}</span>
        </span>
        <Button variant="ghost" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(binding.id)}>{t("imUnbind")}</Button>
      </li>)}
    </ul>}
    {remove.isError && <Callout role="alert" tone="warning">{errorMessage(remove.error)}</Callout>}
  </SettingsCard>;
}
