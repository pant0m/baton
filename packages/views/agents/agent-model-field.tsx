import { ApiError, runtimeModelsQueryOptions, useRefreshRuntimeModelsMutation, type Runtime, type RuntimeModel } from "@baton/core";
import { Button, Combobox, Field, type ComboboxGroup } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useApi } from "../platform/api-context";

function modelGroups(models: readonly RuntimeModel[]): ComboboxGroup[] {
  const groups = new Map<string, ComboboxGroup & { options: ComboboxGroup["options"][number][] }>();
  for (const model of models) {
    const label = model.name || model.modelId || model.id;
    const group = groups.get(model.provider) ?? { label: model.provider || undefined, options: [] };
    group.options.push({ value: model.id, label, description: label === model.id ? undefined : model.id });
    groups.set(model.provider, group);
  }
  return [...groups.values()];
}

function loadErrorHint(error: unknown) {
  if (error instanceof ApiError && error.status === 504) return t("agentModelTimeout");
  // Daemon and probe failures map to the generic message, which loses the "type an ID instead" guidance.
  if (error instanceof ApiError && (error.code === "runtime_offline" || error.code === "network")) return errorMessage(error);
  return t("agentModelLoadFailed");
}

/** Model picker: one combobox in every runtime state, so focus and typed text survive list loads. */
export function AgentModelField({ workspaceId, runtime, value, onChange }: {
  workspaceId: string;
  runtime: Runtime | undefined;
  value: string;
  onChange: (value: string) => void;
}) {
  const api = useApi();
  const online = runtime?.online === true;
  const models = useQuery({ ...runtimeModelsQueryOptions(api, workspaceId, runtime?.id ?? ""), enabled: online });
  const refresh = useRefreshRuntimeModelsMutation(api, workspaceId);
  const data = online ? models.data : undefined;
  const refreshError = refresh.isError && refresh.variables === runtime?.id ? refresh.error : undefined;
  const loadError = online && models.isError && data === undefined ? models.error : refreshError;
  const listed = data?.models.some(model => model.id === value.trim()) ?? false;

  const hint = !online ? t("agentModelOfflineHint")
    : loadError ? loadErrorHint(loadError)
      : data && value.trim() && !listed ? t("agentModelUnlisted")
        : t("agentModelHint");

  return <Field label={t("agentModel")} hint={hint}>
    {control => <Combobox {...control} value={value} onChange={onChange} allowCustom
      placeholder={t("agentModelPlaceholder")}
      loading={online && models.isPending}
      pinned={[{
        value: "",
        label: data?.defaultModel ? format(t("agentModelDefaultNamed"), { model: data.defaultModel }) : t("agentModelDefaultOption"),
      }]}
      groups={data ? modelGroups(data.models) : []}
      labels={{
        list: t("agentModelList"),
        loading: t("agentModelLoading"),
        empty: data ? t("agentModelEmpty") : undefined,
        noMatches: t("agentModelNoMatches"),
        custom: query => format(t("agentModelCustom"), { model: query }),
      }}
      trailing={online && runtime && <Button variant="ghost" aria-label={t("agentModelRefresh")} title={t("agentModelRefresh")}
        loading={refresh.isPending || models.isFetching} className="shrink-0 px-3"
        onClick={() => refresh.mutate(runtime.id)}>
        {!(refresh.isPending || models.isFetching) && <span aria-hidden="true">↻</span>}
      </Button>} />}
  </Field>;
}
