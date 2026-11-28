import type { Agent, CreateAgentInput, GenerateAgentDraft, Runtime } from "@baton/core";
import { Button, Field, Input, Select, Textarea } from "@baton/ui";
import { useRef, useState } from "react";
import { t } from "../i18n";
import { thinkingLabels, thinkingLevels } from "../shared/agent-display";
import { AgentEnvFields, type EnvRow } from "../shared/agent-env-fields";
import { AgentModelField } from "./agent-model-field";
import { findById } from "../shared/actor-directory";

const encoder = new TextEncoder();
const maxArgs = 32;

export type AgentFieldValues = {
  name: string;
  description: string;
  instructions: string;
  runtimeId: string;
  model: string;
  thinking: string;
  concurrency: string;
  args: { id: number; value: string }[];
  envRows: EnvRow[];
};

export type ChangeAgentFields = (patch: Partial<AgentFieldValues>) => void;

/** Form state shared by the edit form and the creation wizard; `nextId` keys new argument and env rows. */
export function useAgentFields({ agent, draft, draftRuntimeId, runtimes }: {
  agent?: Agent;
  draft?: GenerateAgentDraft;
  draftRuntimeId?: string;
  runtimes: readonly Runtime[];
}) {
  // Initial state only: a new agent starts on the first online runtime, while editing keeps the saved binding,
  // including "unbound", and a later choice by the user is never overwritten.
  const [values, setValues] = useState<AgentFieldValues>(() => ({
    name: agent?.name ?? draft?.name ?? "",
    description: agent?.description ?? draft?.description ?? "",
    instructions: agent?.instructions ?? draft?.instructions ?? "",
    runtimeId: agent
      ? agent.runtimeId ?? ""
      : draftRuntimeId ?? runtimes.find(runtime => runtime.online)?.id ?? "",
    model: agent?.model ?? "",
    thinking: agent?.thinkingLevel ?? "",
    concurrency: String(agent?.maxConcurrency ?? 6),
    args: (agent?.customArgs ?? []).map((value, id) => ({ id, value })),
    envRows: (agent?.envVarKeys ?? []).map(key => ({ id: `existing:${key}`, key, existing: true })),
  }));
  const counter = useRef(values.args.length);
  const change: ChangeAgentFields = patch => setValues(current => ({ ...current, ...patch }));
  return { values, change, nextId: () => counter.current++ };
}

/** Validates the form and returns either the request input or the first error message. */
export function agentInput(values: AgentFieldValues): { input: CreateAgentInput } | { error: string } {
  const { envRows } = values;
  const name = values.name.trim();
  const maxConcurrency = Number(values.concurrency);
  const customArgs = values.args.map(arg => arg.value);
  const keys = envRows.map(row => row.key.trim());
  const newKeys = envRows.filter(row => !row.existing).map(row => row.key.trim());
  const reservedKey = newKeys.find(key => /^(BATON_|PI_|LD_|DYLD_)/u.test(key));
  if (!name) return { error: t("agentNameRequired") };
  if (!Number.isInteger(maxConcurrency) || maxConcurrency < 1 || maxConcurrency > 50) return { error: t("agentConcurrencyInvalid") };
  if (customArgs.some(arg => !arg || arg.includes("\0") || /[\r\n]/u.test(arg) || encoder.encode(arg).length > 256)) {
    return { error: t("agentArgsInvalid") };
  }
  if (newKeys.some(key => key.length > 128)) return { error: t("agentEnvKeyTooLong") };
  if (reservedKey) return { error: t("agentEnvKeyReserved", { key: reservedKey }) };
  if (newKeys.some(key => !/^[A-Za-z_][A-Za-z0-9_]*$/u.test(key))) return { error: t("agentEnvKeyInvalid") };
  if (new Set(keys).size !== keys.length) return { error: t("agentEnvKeyDuplicate") };
  const envVars = Object.fromEntries(envRows.flatMap(row =>
    row.value === undefined ? [] : [[row.key.trim(), row.value] as const]));
  const thinkingLevel = thinkingLevels.find(level => level === values.thinking);
  return { input: {
    name,
    description: values.description,
    instructions: values.instructions,
    model: values.model.trim(),
    runtimeId: values.runtimeId || null,
    maxConcurrency,
    ...(thinkingLevel !== undefined && { thinkingLevel }),
    customArgs,
    ...(Object.keys(envVars).length > 0 && { envVars }),
  } };
}

export function AgentIdentityFields({ values, change }: { values: AgentFieldValues; change: ChangeAgentFields }) {
  return <>
    <Field label={t("agentName")}>
      {control => <Input {...control} autoFocus required value={values.name} onChange={event => change({ name: event.target.value })} />}
    </Field>
    <Field label={t("agentDescription")}>
      {control => <Textarea {...control} value={values.description} onChange={event => change({ description: event.target.value })} />}
    </Field>
    <Field label={t("agentInstructions")}>
      {control => <Textarea {...control} rows={5} value={values.instructions}
        onChange={event => change({ instructions: event.target.value })} />}
    </Field>
  </>;
}

export function AgentExecutionFields({ values, change, nextId, workspaceId, runtimes }: {
  values: AgentFieldValues;
  change: ChangeAgentFields;
  nextId: () => number;
  workspaceId: string;
  runtimes: readonly Runtime[];
}) {
  const { args, envRows } = values;
  return <>
    <AgentModelField workspaceId={workspaceId} runtime={findById(runtimes, values.runtimeId)}
      value={values.model} onChange={model => change({ model })} />
    <Field label={t("agentThinking")}>
      {control => <Select {...control} value={values.thinking} onChange={event => change({ thinking: event.target.value })}>
        {values.thinking === "unknown" && <option value="unknown">{t("agentThinkingUnknown")}</option>}
        {thinkingLevels.map(level => <option key={level} value={level}>{t(thinkingLabels[level])}</option>)}
      </Select>}
    </Field>
    <Field label={t("agentConcurrency")}>
      {control => <Input {...control} type="number" min={1} max={50} required value={values.concurrency}
        onChange={event => change({ concurrency: event.target.value })} />}
    </Field>
    <fieldset className="grid gap-3 border-t border-divider pt-3">
      <legend className="pr-2 font-medium">{t("agentCustomArgs")}</legend>
      <p className="text-caption text-muted">{t("agentArgsHint")}</p>
      {args.map((arg, index) => (
        <div key={arg.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
          <Field label={t("agentArgNumber", { number: index + 1 })}>
            {control => <Input {...control} value={arg.value} required spellCheck={false}
              onChange={event => change({ args: args.map(item => item.id === arg.id ? { ...item, value: event.target.value } : item) })} />}
          </Field>
          <Button variant="ghost" aria-label={t("agentArgRemoveNumber", { number: index + 1 })}
            onClick={() => change({ args: args.filter(item => item.id !== arg.id) })}>{t("agentArgRemove")}</Button>
        </div>
      ))}
      <Button variant="ghost" className="justify-self-start" disabled={args.length >= maxArgs}
        onClick={() => change({ args: [...args, { id: nextId(), value: "" }] })}>{t("agentArgAdd")}</Button>
    </fieldset>
    <AgentEnvFields rows={envRows} change={rows => change({ envRows: rows })}
      add={() => change({ envRows: [...envRows, { id: `new:${nextId()}`, key: "", existing: false, value: "" }] })} />
  </>;
}
