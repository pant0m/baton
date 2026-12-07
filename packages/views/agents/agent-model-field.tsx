import {
  ApiError, runtimeModelsQueryOptions, useRefreshRuntimeModelsMutation, type Runtime, type RuntimeModel, type RuntimeUnavailableModel,
} from "@baton/core";
import { Button, Combobox, Field, Select, type ComboboxGroup } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { modelThinkingLevels, thinkingLabels, thinkingOptions } from "../shared/agent-display";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";

function modelGroups(models: readonly RuntimeModel[]): ComboboxGroup[] {
  const groups = new Map<string, ComboboxGroup & { options: ComboboxGroup["options"][number][] }>();
  for (const model of models) {
    const label = model.name || model.modelId || model.id;
    const group = groups.get(model.provider) ?? { label: model.provider || undefined, options: [] };
    // An alias such as "opus" also names the full model ID it resolves to.
    const resolved = model.modelId && model.modelId !== label && !model.id.includes(model.modelId) ? model.modelId : "";
    const description = [label === model.id ? "" : model.id, resolved].filter(Boolean).join(" · ");
    group.options.push({ value: model.id, label, description: description || undefined });
    groups.set(model.provider, group);
  }
  return [...groups.values()];
}

/** Models the CLI names but cannot run, listed after the usable ones and never selectable. */
function unavailableGroup(models: readonly RuntimeUnavailableModel[]): ComboboxGroup[] {
  if (models.length === 0) return [];
  return [{
    label: t("agentModelUnavailableGroup"),
    options: models.map(model => ({
      value: model.id,
      label: model.name || model.id,
      description: [model.name && model.name !== model.id ? model.id : "", model.reason].filter(Boolean).join(" · ") || undefined,
      disabled: true,
    })),
  }];
}

const sameModel = (a: string, b: string) => a.toLocaleLowerCase() === b.toLocaleLowerCase();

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
  const typed = value.trim();
  // An alias such as "opus" and the model ID it resolves to both count as listed.
  const listed = data?.models.some(model => sameModel(model.id, typed) || (model.modelId !== "" && sameModel(model.modelId, typed))) ?? false;
  const unavailable = listed ? undefined : data?.unavailable.find(model => sameModel(model.id, typed));

  const hint = !online ? t("agentModelOfflineHint")
    : loadError ? loadErrorHint(loadError)
      : unavailable ? (unavailable.reason ? t("agentModelUnavailable", { reason: unavailable.reason }) : t("agentModelUnavailableNoReason"))
        : data && typed && !listed ? t("agentModelUnlisted")
          : t("agentModelHint");

  return <Field label={t("agentModel")} hint={hint}>
    {control => <Combobox {...control} value={value} onChange={onChange} allowCustom
      placeholder={t("agentModelPlaceholder")}
      loading={online && models.isPending}
      pinned={[{
        value: "",
        label: data?.defaultModel ? t("agentModelDefaultNamed", { model: data.defaultModel }) : t("agentModelDefaultOption"),
      }]}
      groups={data ? [...modelGroups(data.models), ...unavailableGroup(data.unavailable)] : []}
      labels={{
        list: t("agentModelList"),
        loading: t("agentModelLoading"),
        empty: data ? t("agentModelEmpty") : undefined,
        noMatches: t("agentModelNoMatches"),
        custom: query => t("agentModelCustom", { model: query }),
      }}
      trailing={online && runtime && <Button variant="ghost" aria-label={t("agentModelRefresh")} title={t("agentModelRefresh")}
        loading={refresh.isPending || models.isFetching} className="shrink-0 px-3"
        onClick={() => refresh.mutate(runtime.id)}>
        {!(refresh.isPending || models.isFetching) && <span aria-hidden="true">↻</span>}
      </Button>} />}
  </Field>;
}

/** Thinking level picker limited to the levels the chosen model accepts, when the runtime lists them. */
export function AgentThinkingField({ workspaceId, runtime, model, value, onChange }: {
  workspaceId: string;
  runtime: Runtime | undefined;
  model: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const api = useApi();
  const online = runtime?.online === true;
  const models = useQuery({ ...runtimeModelsQueryOptions(api, workspaceId, runtime?.id ?? ""), enabled: online });
  const levels = thinkingOptions(modelThinkingLevels(online ? models.data : undefined, model), value);
  return <Field label={t("agentThinking")}>
    {control => <Select {...control} value={value} onChange={event => onChange(event.target.value)}>
      {value === "unknown" && <option value="unknown">{t("agentThinkingUnknown")}</option>}
      {levels.map(level => <option key={level} value={level}>{t(thinkingLabels[level])}</option>)}
    </Select>}
  </Field>;
}
