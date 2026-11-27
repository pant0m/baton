import {
  getCurrentWorkspaceId, skillsQueryOptions, workKeys, workPrefixes,
  type Agent, type CreateAgentInput, type GenerateAgentDraft, type Runtime,
} from "@baton/core";
import { Button, Callout, Checkbox, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea } from "@baton/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { runtimeStatusLabel } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { thinkingLabels, thinkingLevels } from "./agent-display";
import { AgentEnvFields, type EnvRow } from "./agent-env-fields";
import { AgentModelField } from "./agent-model-field";

const encoder = new TextEncoder();
const maxArgs = 32;

type SaveScope = { workspaceId: string };
type BindingFailure = { skillId: string; message: string };

export function AgentForm({ agent: initialAgent, runtimes, draft, draftRuntimeId, onSaved, onClose }: {
  agent?: Agent;
  runtimes: readonly Runtime[];
  draft?: GenerateAgentDraft;
  draftRuntimeId?: string;
  onSaved?: (id: string) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const client = useQueryClient();
  const [agent] = useState(initialAgent);
  const [name, setName] = useState(agent?.name ?? draft?.name ?? "");
  const [description, setDescription] = useState(agent?.description ?? draft?.description ?? "");
  const [instructions, setInstructions] = useState(agent?.instructions ?? draft?.instructions ?? "");
  // Initial state only: a new agent starts on the first online runtime, while editing keeps the saved binding,
  // including "unbound", and a later choice by the user is never overwritten.
  const [runtimeId, setRuntimeId] = useState(() => agent
    ? agent.runtimeId ?? ""
    : draftRuntimeId ?? runtimes.find(runtime => runtime.online)?.id ?? "");
  const [model, setModel] = useState(agent?.model ?? "");
  const [thinking, setThinking] = useState(agent?.thinkingLevel ?? "");
  const [concurrency, setConcurrency] = useState(String(agent?.maxConcurrency ?? 6));
  const [args, setArgs] = useState(() => (agent?.customArgs ?? []).map((value, id) => ({ id, value })));
  const [envRows, setEnvRows] = useState<EnvRow[]>(() => (agent?.envVarKeys ?? []).map(key =>
    ({ id: `existing:${key}`, key, existing: true })));
  const nextRowId = useRef(args.length);
  const [suggestions] = useState(() => [...new Set(draft?.suggestedSkillIds)]);
  const [selected, setSelected] = useState<string[]>([]);
  const skills = useQuery({ ...skillsQueryOptions(api, workspaceId), enabled: suggestions.length > 0 });
  const skillName = (id: string) => skills.data?.skills.find(skill => skill.id === id)?.name ?? id;
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const [createdId, setCreatedId] = useState<string>();
  const [bindingFailures, setBindingFailures] = useState<BindingFailure[]>([]);

  const activeScope = useRef<SaveScope | null>(null);
  useLayoutEffect(() => {
    activeScope.current = { workspaceId };
    return () => { activeScope.current = null; };
  }, [workspaceId]);

  function isCurrent(scope: SaveScope | null): scope is SaveScope {
    return scope !== null && scope === activeScope.current && scope.workspaceId === getCurrentWorkspaceId();
  }

  const bindSkill = useMutation({
    networkMode: "always",
    mutationFn: ({ scope, id, skillId }: { scope: SaveScope; id: string; skillId: string }) =>
      isCurrent(scope) ? api.bindAgentSkill(id, skillId, true) : Promise.resolve(undefined),
    onSuccess: async (saved, { scope, id }) => {
      if (!saved) return;
      const filter = { queryKey: workKeys.agentSkills(scope.workspaceId, id), exact: true };
      await client.cancelQueries(filter);
      await client.invalidateQueries(filter);
    },
  });

  function finish(id: string) {
    if (!isCurrent(activeScope.current)) return;
    onClose();
    onSaved?.(id);
  }

  async function bindSelected(scope: SaveScope, id: string, skillIds: readonly string[]) {
    const failures: BindingFailure[] = [];
    for (const skillId of skillIds) {
      if (!isCurrent(scope)) return;
      try {
        await bindSkill.mutateAsync({ scope, id, skillId });
      } catch (cause) {
        failures.push({ skillId, message: errorMessage(cause) });
      }
    }
    if (!isCurrent(scope)) return;
    setBindingFailures(failures);
    if (failures.length === 0) finish(id);
  }

  async function retryBindings(id: string) {
    const scope = activeScope.current;
    if (pending || !isCurrent(scope)) return;
    setPending(true);
    try {
      await bindSelected(scope, id, bindingFailures.map(failure => failure.skillId));
    } finally {
      if (isCurrent(scope)) setPending(false);
    }
  }

  function buildInput(): CreateAgentInput | undefined {
    const trimmedName = name.trim();
    const maxConcurrency = Number(concurrency);
    const customArgs = args.map(arg => arg.value);
    const keys = envRows.map(row => row.key.trim());
    const newKeys = envRows.filter(row => !row.existing).map(row => row.key.trim());
    const reservedKey = newKeys.find(key => /^(BATON_|PI_|LD_|DYLD_)/u.test(key));
    if (!trimmedName) setError(t("agentNameRequired"));
    else if (!Number.isInteger(maxConcurrency) || maxConcurrency < 1 || maxConcurrency > 50) {
      setError(t("agentConcurrencyInvalid"));
    } else if (customArgs.some(arg => !arg || arg.includes("\0") || /[\r\n]/u.test(arg) || encoder.encode(arg).length > 256)) {
      setError(t("agentArgsInvalid"));
    } else if (newKeys.some(key => key.length > 128)) {
      setError(t("agentEnvKeyTooLong"));
    } else if (reservedKey) {
      setError(format(t("agentEnvKeyReserved"), { key: reservedKey }));
    } else if (newKeys.some(key => !/^[A-Za-z_][A-Za-z0-9_]*$/u.test(key))) {
      setError(t("agentEnvKeyInvalid"));
    } else if (new Set(keys).size !== keys.length) {
      setError(t("agentEnvKeyDuplicate"));
    } else {
      const envVars = Object.fromEntries(envRows.flatMap(row =>
        row.value === undefined ? [] : [[row.key.trim(), row.value] as const]));
      const thinkingLevel = thinkingLevels.find(level => level === thinking);
      return {
        name: trimmedName,
        description,
        instructions,
        model: model.trim(),
        runtimeId: runtimeId || null,
        maxConcurrency,
        ...(thinkingLevel !== undefined && { thinkingLevel }),
        customArgs,
        ...(Object.keys(envVars).length > 0 && { envVars }),
      };
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    const scope = activeScope.current;
    if (pending || createdId || !isCurrent(scope)) return;
    setError(undefined);
    const input = buildInput();
    if (!input) return;
    setPending(true);
    try {
      // Send secret values directly so they never enter TanStack's mutation cache.
      const saved = agent
        ? await api.updateAgent(agent.id, {
          name: input.name === agent.name ? undefined : input.name,
          description: input.description === agent.description ? undefined : input.description,
          instructions: input.instructions === agent.instructions ? undefined : input.instructions,
          model: input.model === agent.model ? undefined : input.model,
          runtimeId: input.runtimeId === agent.runtimeId ? undefined : input.runtimeId,
          maxConcurrency: input.maxConcurrency === agent.maxConcurrency ? undefined : input.maxConcurrency,
          thinkingLevel: input.thinkingLevel === agent.thinkingLevel ? undefined : input.thinkingLevel,
          customArgs: JSON.stringify(input.customArgs) === JSON.stringify(agent.customArgs) ? undefined : input.customArgs,
          envVars: input.envVars,
        })
        : await api.createAgent(input);
      const list = { queryKey: workPrefixes.agents(workspaceId) };
      const detail = { queryKey: workKeys.agent(workspaceId, saved.id), exact: true };
      await Promise.all([client.cancelQueries(list), client.cancelQueries(detail)]);
      client.setQueryData(detail.queryKey, saved);
      const refetchType = isCurrent(scope) ? "active" : "none";
      void client.invalidateQueries({ ...list, refetchType });
      void client.invalidateQueries({ ...detail, refetchType });
      if (!isCurrent(scope)) return;
      setEnvRows([]);

      if (!agent && selected.length > 0) {
        setCreatedId(saved.id);
        await bindSelected(scope, saved.id, selected);
      } else {
        finish(saved.id);
      }
    } catch (cause) {
      if (isCurrent(scope)) setError(errorMessage(cause));
    } finally {
      if (isCurrent(scope)) setPending(false);
    }
  }

  if (createdId) {
    return (
      <Dialog title={t("agentCreated")} busy={pending} onClose={() => finish(createdId)}>
        <div className="grid gap-4">
          {pending && <p role="status" className="text-muted">{t("agentBindingSkills")}</p>}
          {bindingFailures.length > 0 && (
            <Callout tone="warning" role="alert">
              <p>{t("agentBindingsFailed")}</p>
              <ul className="mt-2 grid gap-1">
                {bindingFailures.map(({ skillId, message }) => (
                  <li key={skillId} className="wrap-anywhere">{format(t("agentBindingFailure"), { name: skillName(skillId), message })}</li>
                ))}
              </ul>
            </Callout>
          )}
          <div className="flex flex-wrap gap-2">
            {bindingFailures.length > 0 && <Button loading={pending} onClick={() => { void retryBindings(createdId); }}>
              {t("agentRetryBindings")}
            </Button>}
            <Button variant="ghost" disabled={pending} onClick={() => finish(createdId)}>{t("agentOpenCreated")}</Button>
          </div>
        </div>
      </Dialog>
    );
  }

  return (
    <Dialog title={t(agent ? "agentEdit" : draft ? "agentReviewDraft" : "agentCreate")} size="lg" busy={pending} onClose={onClose}>
      <DialogForm onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={pending} className="grid min-w-0 gap-4">
            <Field label={t("agentName")}>
              {control => <Input {...control} autoFocus required value={name} onChange={event => setName(event.target.value)} />}
            </Field>
            <Field label={t("agentDescription")}>
              {control => <Textarea {...control} value={description} onChange={event => setDescription(event.target.value)} />}
            </Field>
            <Field label={t("agentInstructions")}>
              {control => <Textarea {...control} rows={5} value={instructions} onChange={event => setInstructions(event.target.value)} />}
            </Field>
            <Field label={t("agentRuntime")}>
              {control => <Select {...control} value={runtimeId} onChange={event => setRuntimeId(event.target.value)}>
                <option value="">{t("agentNoRuntime")}</option>
                {runtimeId && !runtimes.some(runtime => runtime.id === runtimeId) && (
                  <option value={runtimeId}>{t("agentRuntimeUnavailable")}</option>
                )}
                {runtimes.map(runtime => <option key={runtime.id} value={runtime.id}>
                  {format(t("agentRuntimeOption"), { name: runtime.machineName, status: runtimeStatusLabel(runtime.online) })}
                </option>)}
              </Select>}
            </Field>
            <AgentModelField workspaceId={workspaceId} runtime={runtimes.find(runtime => runtime.id === runtimeId)}
              value={model} onChange={setModel} />
            <Field label={t("agentThinking")}>
              {control => <Select {...control} value={thinking} onChange={event => setThinking(event.target.value)}>
                {thinking === "unknown" && <option value="unknown">{t("agentThinkingUnknown")}</option>}
                {thinkingLevels.map(level => <option key={level} value={level}>{t(thinkingLabels[level])}</option>)}
              </Select>}
            </Field>
            <Field label={t("agentConcurrency")}>
              {control => <Input {...control} type="number" min={1} max={50} required value={concurrency}
                onChange={event => setConcurrency(event.target.value)} />}
            </Field>
            <fieldset className="grid gap-3 border-t border-divider pt-3">
              <legend className="pr-2 font-medium">{t("agentCustomArgs")}</legend>
              <p className="text-caption text-muted">{t("agentArgsHint")}</p>
              {args.map((arg, index) => (
                <div key={arg.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
                  <Field label={format(t("agentArgNumber"), { number: index + 1 })}>
                    {control => <Input {...control} value={arg.value} required spellCheck={false}
                      onChange={event => setArgs(args.map(item => item.id === arg.id ? { ...item, value: event.target.value } : item))} />}
                  </Field>
                  <Button variant="ghost" aria-label={format(t("agentArgRemoveNumber"), { number: index + 1 })}
                    onClick={() => setArgs(args.filter(item => item.id !== arg.id))}>{t("agentArgRemove")}</Button>
                </div>
              ))}
              <Button variant="ghost" className="justify-self-start" disabled={args.length >= maxArgs}
                onClick={() => setArgs([...args, { id: nextRowId.current++, value: "" }])}>{t("agentArgAdd")}</Button>
            </fieldset>
            <AgentEnvFields rows={envRows} change={setEnvRows}
              add={() => setEnvRows([...envRows, { id: `new:${nextRowId.current++}`, key: "", existing: false, value: "" }])} />
            {suggestions.length > 0 && (
              <fieldset className="grid gap-2 border-t border-divider pt-3">
                <legend className="pr-2 font-medium">{t("agentSuggestedSkills")}</legend>
                <LoadFeedback queries={[skills]} />
                {suggestions.map(id => (
                  <label key={id} className="flex items-center gap-2 wrap-anywhere">
                    <Checkbox checked={selected.includes(id)} onChange={event => setSelected(
                      event.target.checked ? [...selected, id] : selected.filter(item => item !== id))} />
                    {skillName(id)}
                  </label>
                ))}
              </fieldset>
            )}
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
