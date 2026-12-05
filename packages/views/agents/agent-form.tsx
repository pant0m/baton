import { cacheSavedAgent, cliKindLabel, type Agent, type Runtime } from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Select } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { runtimeStatusLabel } from "../shared/runtime-display";
import { AgentExecutionFields, AgentIdentityFields, agentInput, useAgentFields } from "./agent-fields";
import { useSaveScope } from "./agent-save";

/** Single-page edit form; new agents go through `CreateAgentWizard`. */
export function AgentForm({ agent, runtimes, onClose }: {
  agent: Agent;
  runtimes: readonly Runtime[];
  onClose: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const client = useQueryClient();
  const { values, change, nextId } = useAgentFields({ agent, runtimes });
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();

  const { current, isCurrent } = useSaveScope(workspaceId);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const scope = current();
    if (pending || !isCurrent(scope)) return;
    const result = agentInput(values);
    if ("error" in result) {
      setError(result.error);
      return;
    }
    const { input } = result;
    setError(undefined);
    setPending(true);
    try {
      const nextMaxRunTokens = input.maxRunTokens ?? null;
      const nextMaxRunCostUsd = input.maxRunCostUsd ?? null;
      const nextDoomLoopProtection = input.doomLoopProtection ?? true;
      // Send secret values directly so they never enter TanStack's mutation cache.
      const saved = await api.updateAgent(agent.id, {
        name: input.name === agent.name ? undefined : input.name,
        visibility: input.visibility === agent.visibility ? undefined : input.visibility,
        sharedUserIds: JSON.stringify(input.sharedUserIds) === JSON.stringify(agent.sharedUserIds) ? undefined : input.sharedUserIds,
        toolDetailsVisibility: values.toolDetailsVisibility === agent.toolDetailsVisibility || values.toolDetailsVisibility === "unknown"
          ? undefined : values.toolDetailsVisibility,
        avatar: values.avatar === agent.avatar ? undefined : values.avatar,
        description: input.description === agent.description ? undefined : input.description,
        instructions: input.instructions === agent.instructions ? undefined : input.instructions,
        model: input.model === agent.model ? undefined : input.model,
        runtimeId: input.runtimeId === agent.runtimeId ? undefined : input.runtimeId,
        maxConcurrency: input.maxConcurrency === agent.maxConcurrency ? undefined : input.maxConcurrency,
        maxRunTokens: nextMaxRunTokens === agent.maxRunTokens ? undefined : nextMaxRunTokens,
        maxRunCostUsd: nextMaxRunCostUsd === agent.maxRunCostUsd ? undefined : nextMaxRunCostUsd,
        doomLoopProtection: nextDoomLoopProtection === agent.doomLoopProtection ? undefined : nextDoomLoopProtection,
        thinkingLevel: input.thinkingLevel === agent.thinkingLevel ? undefined : input.thinkingLevel,
        customArgs: JSON.stringify(input.customArgs) === JSON.stringify(agent.customArgs) ? undefined : input.customArgs,
        envVars: input.envVars,
      });
      await cacheSavedAgent(client, workspaceId, saved, () => isCurrent(scope));
      if (!isCurrent(scope)) return;
      change({ envRows: [] });
      onClose();
    } catch (cause) {
      if (isCurrent(scope)) setError(errorMessage(cause));
    } finally {
      if (isCurrent(scope)) setPending(false);
    }
  }

  return (
    <Dialog title={t("agentEdit")} size="lg" busy={pending} onClose={onClose}>
      <DialogForm onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={pending} className="grid min-w-0 gap-4">
            <AgentIdentityFields values={values} change={change} agentId={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
              creatorId={agent.createdBy} />
            <Field label={t("agentRuntime")}>
              {control => <Select {...control} value={values.runtimeId} onChange={event => change({ runtimeId: event.target.value })}>
                <option value="">{t("agentNoRuntime")}</option>
                {values.runtimeId && !runtimes.some(runtime => runtime.id === values.runtimeId) && (
                  <option value={values.runtimeId}>{t("agentRuntimeUnavailable")}</option>
                )}
                {runtimes.map(runtime => <option key={runtime.id} value={runtime.id}>
                  {t("agentRuntimeOptionCli", {
                    name: runtime.machineName, cli: cliKindLabel(runtime.cliKind), version: runtime.cliVersion,
                    status: runtimeStatusLabel(runtime.online),
                  })}
                </option>)}
              </Select>}
            </Field>
            <AgentExecutionFields values={values} change={change} nextId={nextId} workspaceId={workspaceId} runtimes={runtimes} />
          </fieldset>
        </DialogBody>
        {error && <Callout tone="warning" role="alert">{error}</Callout>}
        <DialogFooter>
          <Button type="submit" loading={pending}>{t("save")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
