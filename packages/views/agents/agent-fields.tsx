import type { Agent, AgentBuilderDraft, AgentConversationStarter, CreateAgentInput, Runtime } from "@baton/core";
import { Badge, Button, Checkbox, Field, Input, Select, Textarea } from "@baton/ui";
import { useRef, useState } from "react";
import { formatCount, formatUsd, t } from "../i18n";
import { thinkingLevels } from "../shared/agent-display";
import { AgentEnvFields, type EnvRow } from "../shared/agent-env-fields";
import { AvatarPicker } from "../shared/avatar-picker";
import { AgentModelField, AgentThinkingField } from "./agent-model-field";
import { splitConversationStarters } from "./agent-draft-fields";
import { SharedMemberPicker } from "../shared/shared-member-picker";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";

const encoder = new TextEncoder();
const maxArgs = 32;

export type AgentFieldValues = {
  name: string;
  visibility?: Agent["visibility"];
  sharedUserIds: string[];
  toolDetailsVisibility: Agent["toolDetailsVisibility"];
  avatar: string;
  description: string;
  instructions: string;
  runtimeId: string;
  model: string;
  thinking: string;
  concurrency: string;
  maxRunTokens: string;
  maxRunCostUsd: string;
  doomLoopProtection: boolean;
  args: { id: number; value: string }[];
  envRows: EnvRow[];
  /** Only the creation wizard edits starters; the edit form saves them on the detail page. */
  conversationStarters: AgentConversationStarter[];
};

export type ChangeAgentFields = (patch: Partial<AgentFieldValues>) => void;

function parseOptionalNumericLimit(raw: string, integer: boolean): { value: number | null; invalid: boolean } {
  const text = raw.replace(/[\s,_]/gu, "");
  if (!text) return { value: null, invalid: false };
  const pattern = integer ? /^\d+$/u : /^(?:\d+(?:\.\d*)?|\.\d+)$/u;
  const value = Number(text);
  if (!pattern.test(text) || !Number.isFinite(value) || value <= 0 || (integer && !Number.isSafeInteger(value))) {
    return { value: null, invalid: true };
  }
  return { value, invalid: false };
}

/** Form state shared by the edit form and the creation wizard; `nextId` keys new argument and env rows. */
export function useAgentFields({ agent, draft, draftRuntimeId, runtimes }: {
  agent?: Agent;
  draft?: AgentBuilderDraft;
  draftRuntimeId?: string;
  runtimes: readonly Runtime[];
}) {
  // Initial state only: a new agent starts on the first online runtime, while editing keeps the saved binding,
  // including "unbound", and a later choice by the user is never overwritten.
  const [values, setValues] = useState<AgentFieldValues>(() => ({
    name: agent?.name ?? draft?.name ?? "",
    visibility: agent?.visibility ?? draft?.visibility,
    sharedUserIds: agent?.sharedUserIds ?? draft?.sharedUserIds ?? [],
    toolDetailsVisibility: agent?.toolDetailsVisibility ?? "everyone",
    avatar: agent?.avatar ?? "",
    description: agent?.description ?? draft?.description ?? "",
    instructions: agent?.instructions ?? draft?.instructions ?? "",
    runtimeId: agent
      ? agent.runtimeId ?? ""
      : draftRuntimeId ?? runtimes.find(runtime => runtime.online)?.id ?? "",
    model: agent?.model ?? draft?.model ?? "",
    thinking: agent?.thinkingLevel ?? "",
    concurrency: String(agent?.maxConcurrency ?? 6),
    maxRunTokens: agent?.maxRunTokens != null ? String(agent.maxRunTokens) : "",
    maxRunCostUsd: agent?.maxRunCostUsd != null ? String(agent.maxRunCostUsd) : "",
    doomLoopProtection: agent?.doomLoopProtection ?? true,
    args: (agent?.customArgs ?? []).map((value, id) => ({ id, value })),
    envRows: (agent?.envVarKeys ?? []).map(key => ({ id: `existing:${key}`, key, existing: true })),
    conversationStarters: [...(agent?.conversationStarters ?? draft?.conversationStarters ?? [])],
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
  const maxRunTokens = parseOptionalNumericLimit(values.maxRunTokens, true);
  const maxRunCostUsd = parseOptionalNumericLimit(values.maxRunCostUsd, false);
  const customArgs = values.args.map(arg => arg.value);
  const keys = envRows.map(row => row.key.trim());
  const newKeys = envRows.filter(row => !row.existing).map(row => row.key.trim());
  const reservedKey = newKeys.find(key => /^(BATON_|PI_|LD_|DYLD_)/u.test(key));
  const starters = splitConversationStarters(values.conversationStarters);
  if (!name) return { error: t("agentNameRequired") };
  if (starters.invalid) return { error: t("agentConversationStarterInvalid") };
  if (!Number.isInteger(maxConcurrency) || maxConcurrency < 1 || maxConcurrency > 50) return { error: t("agentConcurrencyInvalid") };
  if (maxRunTokens.invalid) return { error: t("agentMaxRunTokensInvalid") };
  if (maxRunCostUsd.invalid) return { error: t("agentMaxRunCostUsdInvalid") };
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
    ...(values.visibility && values.visibility !== "unknown" && { visibility: values.visibility }),
    ...(values.visibility === "members" && { sharedUserIds: values.sharedUserIds }),
    ...(values.toolDetailsVisibility === "restricted" && { toolDetailsVisibility: values.toolDetailsVisibility }),
    ...(values.avatar !== "" && { avatar: values.avatar }),
    description: values.description,
    instructions: values.instructions,
    model: values.model.trim(),
    runtimeId: values.runtimeId || null,
    maxConcurrency,
    ...(maxRunTokens.value !== null && { maxRunTokens: maxRunTokens.value }),
    ...(maxRunCostUsd.value !== null && { maxRunCostUsd: maxRunCostUsd.value }),
    ...(!values.doomLoopProtection && { doomLoopProtection: false }),
    ...(thinkingLevel !== undefined && { thinkingLevel }),
    customArgs,
    ...(Object.keys(envVars).length > 0 && { envVars }),
    ...(starters.complete.length > 0 && { conversationStarters: starters.complete }),
  } };
}

export function AgentGuardrailBadges({ agent, showDefaultDoomLoop = false }: {
  agent: Pick<Agent, "maxRunTokens" | "maxRunCostUsd" | "doomLoopProtection">;
  showDefaultDoomLoop?: boolean;
}) {
  const hasTokens = agent.maxRunTokens !== null;
  const hasCost = agent.maxRunCostUsd !== null;
  const showDoomLoop = !agent.doomLoopProtection || showDefaultDoomLoop;
  if (!hasTokens && !hasCost && !showDoomLoop) return null;
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      {hasTokens && (
        <Badge tone="info">
          {t("agentGuardrailTokensBadge", { tokens: formatCount(agent.maxRunTokens!) })}
        </Badge>
      )}
      {hasCost && (
        <Badge tone="info">
          {t("agentGuardrailCostBadge", { cost: formatUsd(agent.maxRunCostUsd!) })}
        </Badge>
      )}
      {showDoomLoop && (
        <Badge tone={agent.doomLoopProtection ? "success" : "warning"}>
          {t(agent.doomLoopProtection ? "agentDoomLoopEnabledBadge" : "agentDoomLoopDisabledBadge")}
        </Badge>
      )}
    </span>
  );
}

export function AgentIdentityFields({
  values,
  change,
  agentId,
  isChiefOfStaff = false,
  creatorId,
}: {
  values: AgentFieldValues;
  change: ChangeAgentFields;
  agentId?: string;
  isChiefOfStaff?: boolean;
  creatorId?: string;
}) {
  return <>
    <AvatarPicker
      kind="agent"
      value={values.avatar}
      name={values.name}
      seed={agentId}
      isChiefOfStaff={isChiefOfStaff}
      onChange={avatar => change({ avatar })}
    />
    <Field label={t("agentName")}>
      {control => <Input {...control} autoFocus required value={values.name} onChange={event => change({ name: event.target.value })} />}
    </Field>
    <AgentVisibilityField value={values.visibility} selected={values.sharedUserIds} creatorId={creatorId} change={change} disabled={isChiefOfStaff} />
    <AgentToolDetailsVisibilityField value={values.toolDetailsVisibility} change={change} />
    <Field label={t("agentDescription")}>
      {control => <Textarea {...control} value={values.description} onChange={event => change({ description: event.target.value })} />}
    </Field>
    <Field label={t(isChiefOfStaff ? "agentWorkspaceNotesTitle" : "agentInstructions")}>
      {control => <Textarea {...control} rows={5} value={values.instructions}
        onChange={event => change({ instructions: event.target.value })} />}
    </Field>
  </>;
}

export function AgentVisibilityField({ value, selected, change, creatorId, disabled }: {
  value: AgentFieldValues["visibility"];
  selected: readonly string[];
  change: ChangeAgentFields;
  creatorId?: string;
  disabled?: boolean;
}) {
  const workspace = useWorkspace();
  const { me } = useAuth();
  return <>
    <Field label={t("agentVisibility")}>
      {control => <Select {...control} disabled={disabled} value={value ?? "workspace"}
        onChange={event => {
          const visibility = event.currentTarget.value;
          if (visibility === "members" || visibility === "workspace" || visibility === "private") change({ visibility });
        }}>
        {value === "unknown" && <option value="unknown" disabled>{t("agentVisibilityUnknown")}</option>}
        <option value="workspace">{t("agentVisibilityWorkspace")}</option>
        <option value="members">{t("agentVisibilityMembers")}</option>
        <option value="private" disabled={Boolean(creatorId && creatorId !== me.user.id)}>{t("agentVisibilityPrivate")}</option>
      </Select>}
    </Field>
    {value === "members" && <SharedMemberPicker workspaceId={workspace.id} ownerId={creatorId ?? me.user.id}
      disabled={disabled} selected={selected} onChange={sharedUserIds => change({ sharedUserIds })} />}
  </>;
}

export function AgentToolDetailsVisibilityField({ value, change }: {
  value: AgentFieldValues["toolDetailsVisibility"];
  change: ChangeAgentFields;
}) {
  return <Field label={t("agentToolDetailsVisibility")} hint={t("agentToolDetailsHint")}>
    {control => <Select {...control} value={value}
      onChange={event => change({ toolDetailsVisibility: event.target.value === "restricted" ? "restricted" : "everyone" })}>
      {value === "unknown" && <option value="unknown" disabled>{t("agentVisibilityUnknown")}</option>}
      <option value="everyone">{t("agentToolDetailsEveryone")}</option>
      <option value="restricted">{t("agentToolDetailsRestricted")}</option>
    </Select>}
  </Field>;
}

/** Names the machine's per-CLI limit when it is lower than the agent's, since that is the number that applies. */
export function runtimeConcurrencyNote(value: string, runtime: Runtime | undefined): string | undefined {
  const agentLimit = Number(value);
  if (!runtime || !value.trim() || !Number.isInteger(agentLimit) || runtime.maxConcurrency >= agentLimit) return undefined;
  return t("agentConcurrencyRuntimeLimit", { limit: runtime.maxConcurrency });
}

export function AgentConcurrencyField({ values, change, runtime }: {
  values: AgentFieldValues;
  change: ChangeAgentFields;
  runtime: Runtime | undefined;
}) {
  return <Field label={t("agentConcurrency")} hint={runtimeConcurrencyNote(values.concurrency, runtime)}>
    {control => <Input {...control} type="number" min={1} max={50} required value={values.concurrency}
      onChange={event => change({ concurrency: event.target.value })} />}
  </Field>;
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
    <AgentThinkingField workspaceId={workspaceId} runtime={findById(runtimes, values.runtimeId)}
      model={values.model} value={values.thinking} onChange={thinking => change({ thinking })} />
    <AgentConcurrencyField values={values} change={change} runtime={findById(runtimes, values.runtimeId)} />
    <fieldset className="grid gap-3 border-t border-divider pt-3">
      <legend className="pr-2 font-medium">{t("agentGuardrails")}</legend>
      <p className="text-caption text-muted">{t("agentGuardrailsHint")}</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t("agentMaxRunTokens")}>
          {control => <Input {...control} inputMode="numeric" autoComplete="off"
            placeholder={t("agentGuardrailUnlimitedPlaceholder")}
            value={values.maxRunTokens}
            onChange={event => change({ maxRunTokens: event.target.value })} />}
        </Field>
        <Field label={t("agentMaxRunCostUsd")}>
          {control => <Input {...control} inputMode="decimal" autoComplete="off"
            placeholder={t("agentGuardrailUnlimitedPlaceholder")}
            value={values.maxRunCostUsd}
            onChange={event => change({ maxRunCostUsd: event.target.value })} />}
        </Field>
      </div>
      <label className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-3">
        <span className="mt-0.5 flex">
          <Checkbox checked={values.doomLoopProtection}
            onChange={event => change({ doomLoopProtection: event.target.checked })} />
        </span>
        <span className="grid gap-0.5">
          <span className="font-medium text-ink">{t("agentDoomLoopProtection")}</span>
          <span className="text-caption text-muted">{t("agentDoomLoopProtectionHint")}</span>
        </span>
      </label>
    </fieldset>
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
