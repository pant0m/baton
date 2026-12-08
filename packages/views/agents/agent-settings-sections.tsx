import { cliKindLabel, type Agent, type Runtime } from "@baton/core";
import { Button, Checkbox, Field, Input, Select, Textarea } from "@baton/ui";
import { t } from "../i18n";
import { findById } from "../shared/actor-directory";
import { AvatarPicker } from "../shared/avatar-picker";
import { CLILogo } from "../shared/cli-logo";
import { RuntimeStatus, runtimeStatusLabel } from "../shared/runtime-display";
import {
  AgentConcurrencyField,
  AgentToolDetailsVisibilityField,
  AgentVisibilityField,
  type AgentFieldValues,
  type ChangeAgentFields,
} from "./agent-fields";
import { AgentModelField, AgentThinkingField } from "./agent-model-field";

const MAX_ARGS = 32;

export function PillSwitch({
  checked,
  disabled,
  label,
  onToggle,
}: {
  checked: boolean;
  disabled?: boolean;
  label: string;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={onToggle}
      className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-transparent transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${
        checked ? "bg-action" : "bg-divider"
      }`}
    >
      <span
        aria-hidden="true"
        className={`pointer-events-none inline-block size-4 rounded-full bg-white shadow-xs transition-transform ${
          checked ? "translate-x-4" : "translate-x-0.5"
        }`}
      />
    </button>
  );
}

export function GeneralSettingsSection({
  agent,
  values,
  change,
  runtimes,
  workspaceId,
  onOpenPromptHistory,
}: {
  agent: Agent;
  values: AgentFieldValues;
  change: ChangeAgentFields;
  runtimes: readonly Runtime[];
  workspaceId: string;
  onOpenPromptHistory: () => void;
}) {
  const selectedRuntime = findById(runtimes, values.runtimeId);

  return (
    <>
      <AvatarPicker
        kind="agent"
        value={values.avatar}
        name={values.name}
        seed={agent.id}
        isChiefOfStaff={agent.isChiefOfStaff}
        onChange={avatar => change({ avatar })}
      />
      <Field label={t("agentName")}>
        {control => (
          <Input
            {...control}
            required
            value={values.name}
            onChange={event => change({ name: event.target.value })}
          />
        )}
      </Field>
      <AgentVisibilityField value={values.visibility} selected={values.sharedUserIds} creatorId={agent.createdBy} change={change} disabled={agent.isChiefOfStaff} />
      <AgentToolDetailsVisibilityField value={values.toolDetailsVisibility} change={change} />
      <Field label={t("agentDescription")}>
        {control => (
          <Textarea
            {...control}
            value={values.description}
            onChange={event => change({ description: event.target.value })}
          />
        )}
      </Field>
      <div className="grid gap-2">
        <Field label={t("agentRuntime")}>
          {control => (
            <Select
              {...control}
              value={values.runtimeId}
              onChange={event => change({ runtimeId: event.target.value })}
            >
              <option value="">{t("agentNoRuntime")}</option>
              {values.runtimeId && !runtimes.some(runtime => runtime.id === values.runtimeId) && (
                <option value={values.runtimeId}>{t("agentRuntimeUnavailable")}</option>
              )}
              {runtimes.map(runtime => (
                <option key={runtime.id} value={runtime.id}>
                  {t("agentRuntimeOptionCli", {
                    name: runtime.machineName,
                    cli: cliKindLabel(runtime.cliKind),
                    version: runtime.cliVersion,
                    status: runtimeStatusLabel(runtime.online),
                  })}
                </option>
              ))}
            </Select>
          )}
        </Field>
        {selectedRuntime && (
          <div className="flex flex-wrap items-center gap-2 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2 text-caption">
            <span className="inline-flex size-6 items-center justify-center rounded-md border border-divider bg-surface shadow-2xs">
              <CLILogo cli={selectedRuntime.cliKind} size="sm" />
            </span>
            <span className="font-medium text-ink">{cliKindLabel(selectedRuntime.cliKind)}</span>
            {selectedRuntime.cliVersion && (
              <span className="font-mono text-muted">{selectedRuntime.cliVersion}</span>
            )}
            <span className="text-muted">· {selectedRuntime.machineName}</span>
            <span className="ml-auto">
              <RuntimeStatus online={selectedRuntime.online} />
            </span>
          </div>
        )}
      </div>
      <AgentModelField
        workspaceId={workspaceId}
        runtime={selectedRuntime}
        value={values.model}
        onChange={model => change({ model })}
      />
      <AgentThinkingField
        workspaceId={workspaceId}
        runtime={selectedRuntime}
        model={values.model}
        value={values.thinking}
        onChange={thinking => change({ thinking })}
      />
      <div className="grid gap-1.5">
        <Field label={t(agent.isChiefOfStaff ? "agentWorkspaceNotesTitle" : "agentInstructions")}>
          {control => (
            <Textarea
              {...control}
              rows={6}
              value={values.instructions}
              onChange={event => change({ instructions: event.target.value })}
            />
          )}
        </Field>
        <Button variant="ghost" size="sm" className="justify-self-start" onClick={onOpenPromptHistory}>
          {t("agentPromptHistoryTitle")}
        </Button>
      </div>
    </>
  );
}

export function GuardrailsSettingsSection({
  values,
  change,
  runtime,
}: {
  values: AgentFieldValues;
  change: ChangeAgentFields;
  runtime: Runtime | undefined;
}) {
  return (
    <>
      <AgentConcurrencyField values={values} change={change} runtime={runtime} />
      <div className="grid gap-3 border-t border-divider pt-4">
        <div className="grid gap-1">
          <h3 className="text-control font-semibold text-ink">{t("agentGuardrails")}</h3>
          <p className="text-caption text-muted">{t("agentGuardrailsHint")}</p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("agentMaxRunTokens")}>
            {control => (
              <Input
                {...control}
                inputMode="numeric"
                autoComplete="off"
                placeholder={t("agentGuardrailUnlimitedPlaceholder")}
                value={values.maxRunTokens}
                onChange={event => change({ maxRunTokens: event.target.value })}
              />
            )}
          </Field>
          <Field label={t("agentMaxRunCostUsd")}>
            {control => (
              <Input
                {...control}
                inputMode="decimal"
                autoComplete="off"
                placeholder={t("agentGuardrailUnlimitedPlaceholder")}
                value={values.maxRunCostUsd}
                onChange={event => change({ maxRunCostUsd: event.target.value })}
              />
            )}
          </Field>
        </div>
        <label className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-3">
          <span className="mt-0.5 flex">
            <Checkbox
              checked={values.doomLoopProtection}
              onChange={event => change({ doomLoopProtection: event.target.checked })}
            />
          </span>
          <span className="grid gap-0.5">
            <span className="font-medium text-ink">{t("agentDoomLoopProtection")}</span>
            <span className="text-caption text-muted">{t("agentDoomLoopProtectionHint")}</span>
          </span>
        </label>
      </div>
    </>
  );
}

export function CustomArgsSettingsSection({
  values,
  change,
  nextId,
}: {
  values: AgentFieldValues;
  change: ChangeAgentFields;
  nextId: () => number;
}) {
  const { args } = values;
  return (
    <div className="grid gap-3">
      <div className="grid gap-1">
        <h3 className="text-control font-semibold text-ink">{t("agentCustomArgs")}</h3>
        <p className="text-caption text-muted">{t("agentArgsHint")}</p>
      </div>
      {args.map((arg, index) => (
        <div key={arg.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
          <Field label={t("agentArgNumber", { number: index + 1 })}>
            {control => (
              <Input
                {...control}
                value={arg.value}
                required
                spellCheck={false}
                onChange={event => change({
                  args: args.map(item => item.id === arg.id ? { ...item, value: event.target.value } : item),
                })}
              />
            )}
          </Field>
          <Button
            variant="ghost"
            aria-label={t("agentArgRemoveNumber", { number: index + 1 })}
            onClick={() => change({ args: args.filter(item => item.id !== arg.id) })}
          >
            {t("remove")}
          </Button>
        </div>
      ))}
      <Button
        variant="secondary"
        size="sm"
        className="justify-self-start"
        disabled={args.length >= MAX_ARGS}
        onClick={() => change({ args: [...args, { id: nextId(), value: "" }] })}
      >
        {t("agentArgAdd")}
      </Button>
    </div>
  );
}
