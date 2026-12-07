"use client";

import {
  agentPluginsQueryOptions,
  agentSkillsQueryOptions,
  cacheSavedAgent,
  cliKindLabel,
  fallbackRouteErrors,
  localSkillsQueryOptions,
  messagingChannelsQueryOptions,
  paths,
  pluginCatalogQueryOptions,
  pluginsQueryOptions,
  skillsQueryOptions,
  useBindAgentSkillMutation,
  useDeleteMessagingChannelMutation,
  useImportSkillRuntimeMutation,
  useRemoveAgentPluginMutation,
  useSetAgentPluginMutation,
  useUnbindAgentSkillMutation,
  useUpdateAgentMutation,
  type Agent,
  type AgentFallbackRoute,
  type AgentFallbackRouteInput,
  type KnownFallbackRouteError,
  type LocalSkillCandidate,
  type MessagingChannel,
  type Runtime,
  type ThinkingLevel,
} from "@baton/core";
import {
  Badge,
  BadgeRibbonIcon,
  Button,
  Callout,
  Checkbox,
  ChecklistIcon,
  CloseIcon,
  ConfirmDialog,
  ConnectorIcon,
  Field,
  FlowchartIcon,
  Icon,
  IconButton,
  Input,
  KeyIcon,
  PanelDialog,
  Select,
  SlidersIcon,
  SpeechIcon,
  StatusDot,
  TerminalIcon,
  Textarea,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { formatDateTimeShort, t, useLanguage, type MessageKey } from "../i18n";
import { localizedPluginText, PluginHookSummary } from "../shared/plugin-hook-summary";
import { AgentMCPPanel } from "../mcp/agent-mcp-panel";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { thinkingLabels, thinkingLevels } from "../shared/agent-display";
import { AgentEnvFields } from "../shared/agent-env-fields";
import { AvatarPicker } from "../shared/avatar-picker";
import { BindingPicker } from "../shared/binding-controls";
import { CLILogo } from "../shared/cli-logo";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { RuntimeStatus, runtimeStatusLabel, useRuntimes } from "../shared/runtime-display";
import { WeixinConnectDialog } from "../shared/weixin-connect-dialog";
import { isLocalSkillMatchingCli, LocalSkillSourceBadge } from "../skills/local-skill-source";
import {
  AgentToolDetailsVisibilityField, AgentVisibilityField, agentInput, useAgentFields, type AgentFieldValues, type ChangeAgentFields,
} from "./agent-fields";
import { AgentModelField } from "./agent-model-field";
import { AgentPromptHistoryDialog } from "./agent-prompt-history";
import { useSaveScope } from "./agent-save";
import { imProviderLabel } from "../shared/im-provider-label";
import { AgentIMChannelsSection, isIMBotProvider } from "./im-channel-dialog";

export type AgentSettingsTab =
  | "general"
  | "guardrails"
  | "failover"
  | "env"
  | "args"
  | "skills"
  | "mcp"
  | "plugins"
  | "channels";

type TabGroup = "settings" | "capabilities";

interface TabDef {
  key: AgentSettingsTab;
  group: TabGroup;
  labelKey: MessageKey;
  icon: () => ReactNode;
}

function PluginTabIcon() {
  return (
    <Icon>
      <path d="m12 3 8 4.5v9L12 21l-8-4.5v-9L12 3Z" />
      <path d="m12 12 8-4.5M12 12v9M12 12 4 7.5" />
    </Icon>
  );
}

const SETTINGS_TABS: readonly TabDef[] = [
  { key: "general", group: "settings", labelKey: "agentSettingsTabGeneral", icon: SlidersIcon },
  { key: "guardrails", group: "settings", labelKey: "agentSettingsTabGuardrails", icon: ChecklistIcon },
  { key: "failover", group: "settings", labelKey: "agentSettingsTabFailover", icon: FlowchartIcon },
  { key: "env", group: "settings", labelKey: "agentSettingsTabEnv", icon: KeyIcon },
  { key: "args", group: "settings", labelKey: "agentSettingsTabArgs", icon: TerminalIcon },
  { key: "skills", group: "capabilities", labelKey: "agentSettingsTabSkills", icon: BadgeRibbonIcon },
  { key: "mcp", group: "capabilities", labelKey: "agentSettingsTabMcp", icon: ConnectorIcon },
  { key: "plugins", group: "capabilities", labelKey: "agentSettingsTabPlugins", icon: PluginTabIcon },
  { key: "channels", group: "capabilities", labelKey: "agentSettingsTabChannels", icon: SpeechIcon },
];

const TAB_GROUPS: readonly { key: TabGroup; titleKey: MessageKey }[] = [
  { key: "settings", titleKey: "agentSettingsGroupSettings" },
  { key: "capabilities", titleKey: "agentSettingsGroupCapabilities" },
];

const MAX_ARGS = 32;
const MAX_FALLBACK_ROUTES = 3;

const FALLBACK_ERROR_LABELS: Record<KnownFallbackRouteError, MessageKey> = {
  quota_exceeded: "agentFailoverErrorQuotaExceeded",
  auth_failed: "agentFailoverErrorAuthFailed",
  transient: "agentFailoverErrorTransient",
  runtime_offline: "agentFailoverErrorRuntimeOffline",
  heartbeat_expired: "agentFailoverErrorHeartbeatExpired",
};

const DEFAULT_FALLBACK_ERRORS: readonly KnownFallbackRouteError[] = [
  "quota_exceeded",
  "runtime_offline",
  "transient",
];

interface FailoverRouteDraft {
  id: number;
  runtimeId: string;
  model: string;
  thinkingLevel: string;
  onErrors: KnownFallbackRouteError[];
}

function isKnownFallbackError(code: string): code is KnownFallbackRouteError {
  return (fallbackRouteErrors as readonly string[]).includes(code);
}

function toFailoverDrafts(routes: readonly AgentFallbackRoute[], nextRowId: () => number): FailoverRouteDraft[] {
  return routes.slice(0, MAX_FALLBACK_ROUTES).map(route => ({
    id: nextRowId(),
    runtimeId: route.runtimeId,
    model: route.model,
    thinkingLevel: route.thinkingLevel,
    onErrors: route.onErrors.filter(isKnownFallbackError),
  }));
}

function normalizeFailoverComparable(
  routes: readonly Pick<FailoverRouteDraft, "runtimeId" | "model" | "thinkingLevel" | "onErrors">[],
) {
  return JSON.stringify(routes.map(route => ({
    runtimeId: route.runtimeId,
    model: route.model,
    thinkingLevel: route.thinkingLevel,
    onErrors: [...route.onErrors],
  })));
}

function hasControlChar(value: string): boolean {
  for (const ch of value) {
    const code = ch.codePointAt(0) ?? 0;
    if (code <= 0x1f || (code >= 0x7f && code <= 0x9f)) return true;
  }
  return false;
}

function validateFailoverDrafts(
  rows: readonly FailoverRouteDraft[],
  primaryRuntimeId: string,
  primaryModel: string,
): { routes: AgentFallbackRouteInput[] } | { error: string } {
  const seen = new Set<string>();
  const trimmedPrimaryModel = primaryModel.trim();
  const routes: AgentFallbackRouteInput[] = [];
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i]!;
    const hopIndex = i + 1;
    if (!row.runtimeId) {
      return { error: t("agentFailoverValidationRuntimeRequired", { index: hopIndex }) };
    }
    const model = row.model.trim();
    if ([...model].length > 128 || hasControlChar(model)) {
      return { error: t("agentFailoverValidationModelTooLong", { index: hopIndex }) };
    }
    if (row.onErrors.length === 0) {
      return { error: t("agentFailoverValidationErrorsRequired", { index: hopIndex }) };
    }
    const effectiveModel = model || trimmedPrimaryModel;
    if (primaryRuntimeId && row.runtimeId === primaryRuntimeId && effectiveModel === trimmedPrimaryModel) {
      return { error: t("agentFailoverValidationDupPrimary", { index: hopIndex }) };
    }
    const key = `${row.runtimeId}\0${effectiveModel}`;
    if (seen.has(key)) {
      return { error: t("agentFailoverValidationDupHop", { index: hopIndex }) };
    }
    seen.add(key);
    const thinkingLevel: ThinkingLevel = thinkingLevels.find(level => level === row.thinkingLevel) ?? "";
    routes.push({
      runtimeId: row.runtimeId,
      model,
      thinkingLevel,
      onErrors: [...row.onErrors],
    });
  }
  return { routes };
}

function normalizeSkillName(name: string): string {
  return name.trim().toLocaleLowerCase();
}

function PillSwitch({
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

function WeixinGlyph() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" className="size-4 shrink-0">
      <path
        d="M9.6 4.5C5.6 4.5 2.5 7.2 2.5 10.6c0 1.9 1 3.6 2.6 4.7l-.6 2.2 2.4-1.2c.9.2 1.8.4 2.7.4.3 0 .6 0 .9-.1-.2-.5-.3-1.1-.3-1.7 0-3 2.8-5.4 6.2-5.4.3 0 .6 0 .9.1-.6-2.9-3.8-5.1-7.7-5.1Z"
        fill="#07C160"
      />
      <path
        d="M16.4 10.6c-2.9 0-5.2 1.9-5.2 4.3 0 2.4 2.3 4.3 5.2 4.3.7 0 1.4-.1 2-.3l1.8.9-.5-1.7c1.2-.8 1.9-2 1.9-3.2 0-2.4-2.3-4.3-5.2-4.3Z"
        fill="#07C160"
        opacity="0.88"
      />
      <circle cx="7.4" cy="9.6" r="0.9" fill="#FFFFFF" />
      <circle cx="11.4" cy="9.6" r="0.9" fill="#FFFFFF" />
      <circle cx="14.7" cy="14.4" r="0.8" fill="#FFFFFF" />
      <circle cx="18.1" cy="14.4" r="0.8" fill="#FFFFFF" />
    </svg>
  );
}

export function AgentSettingsDialog({
  agent,
  runtimes,
  initialTab = "general",
  canManage,
  canEditGeneral = canManage,
  onClose,
}: {
  agent: Agent;
  runtimes: readonly Runtime[];
  initialTab?: AgentSettingsTab;
  canManage: boolean;
  canEditGeneral?: boolean;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();
  const runtimesQuery = useRuntimes();
  const liveRuntimes = runtimesQuery.data?.runtimes ?? runtimes;
  const updateAgent = useUpdateAgentMutation(api, workspace.id);
  const [activeTab, setActiveTab] = useState<AgentSettingsTab>(initialTab);
  const canEditTab = activeTab === "general" ? canEditGeneral : canManage;
  const { values, change, nextId } = useAgentFields({ agent, runtimes: liveRuntimes });
  const [savedBaseline, setSavedBaseline] = useState(agent);
  const failoverCounter = useRef(0);
  const nextFailoverId = () => failoverCounter.current++;
  const [failoverRows, setFailoverRows] = useState<FailoverRouteDraft[]>(() =>
    toFailoverDrafts(agent.fallbackRoutes, nextFailoverId),
  );
  const [pending, setPending] = useState(false);
  const [saveError, setSaveError] = useState<string>();
  const [savedNotice, setSavedNotice] = useState(false);
  const [failoverError, setFailoverError] = useState<string>();
  const [failoverSavedNotice, setFailoverSavedNotice] = useState(false);
  const [promptHistoryOpen, setPromptHistoryOpen] = useState(false);
  const { current, isCurrent } = useSaveScope(workspace.id);

  const activeDef = SETTINGS_TABS.find(item => item.key === activeTab) ?? SETTINGS_TABS[0]!;
  const activeGroup = TAB_GROUPS.find(item => item.key === activeDef.group) ?? TAB_GROUPS[0]!;
  const boundRuntime = findById(liveRuntimes, agent.runtimeId);

  const dirtyGeneral = values.name !== savedBaseline.name
    || values.visibility !== savedBaseline.visibility
    || (values.visibility === "members" && JSON.stringify(values.sharedUserIds) !== JSON.stringify(savedBaseline.sharedUserIds ?? []))
    || values.toolDetailsVisibility !== savedBaseline.toolDetailsVisibility
    || values.avatar !== savedBaseline.avatar
    || values.description !== savedBaseline.description
    || values.instructions !== savedBaseline.instructions
    || values.runtimeId !== (savedBaseline.runtimeId ?? "")
    || values.model !== savedBaseline.model
    || values.thinking !== savedBaseline.thinkingLevel;
  const dirtyGuardrails = values.concurrency !== String(savedBaseline.maxConcurrency)
    || values.maxRunTokens !== (savedBaseline.maxRunTokens != null ? String(savedBaseline.maxRunTokens) : "")
    || values.maxRunCostUsd !== (savedBaseline.maxRunCostUsd != null ? String(savedBaseline.maxRunCostUsd) : "")
    || values.doomLoopProtection !== savedBaseline.doomLoopProtection;
  const dirtyFailover = normalizeFailoverComparable(failoverRows) !== normalizeFailoverComparable(
    savedBaseline.fallbackRoutes.map(route => ({
      runtimeId: route.runtimeId,
      model: route.model,
      thinkingLevel: route.thinkingLevel,
      onErrors: route.onErrors.filter(isKnownFallbackError),
    })),
  );
  const dirtyEnv = values.envRows.some(row => !row.existing || row.value !== undefined)
    || values.envRows.filter(row => row.existing).length !== savedBaseline.envVarKeys.length;
  const dirtyArgs = JSON.stringify(values.args.map(arg => arg.value)) !== JSON.stringify(savedBaseline.customArgs);
  const dirtyTabSet = new Set<AgentSettingsTab>([
    ...(dirtyGeneral ? (["general"] as const) : []),
    ...(dirtyGuardrails ? (["guardrails"] as const) : []),
    ...(dirtyFailover ? (["failover"] as const) : []),
    ...(dirtyEnv ? (["env"] as const) : []),
    ...(dirtyArgs ? (["args"] as const) : []),
  ]);
  const hasUnsavedChanges = canEditGeneral && dirtyTabSet.size > 0;
  const firstDirtyTab: AgentSettingsTab = dirtyGeneral
    ? "general"
    : dirtyGuardrails
      ? "guardrails"
      : dirtyFailover
        ? "failover"
        : dirtyEnv
          ? "env"
          : "args";
  const isFormTab = activeTab === "general" || activeTab === "guardrails" || activeTab === "env" || activeTab === "args";
  const activeTabSavesDirty = (isFormTab && (dirtyGeneral || dirtyGuardrails || dirtyEnv || dirtyArgs))
    || (activeTab === "failover" && dirtyFailover);

  function updateFields(patch: Partial<AgentFieldValues>) {
    setSavedNotice(false);
    change(patch);
  }

  function applyRestoredPrompt(restored: Agent) {
    setSavedBaseline(baseline => ({
      ...baseline,
      description: restored.description,
      instructions: restored.instructions,
      conversationStarters: restored.conversationStarters,
      updatedAt: restored.updatedAt,
    }));
    change({ description: restored.description, instructions: restored.instructions });
  }

  function updateFailoverRows(next: FailoverRouteDraft[]) {
    setFailoverSavedNotice(false);
    setFailoverError(undefined);
    setFailoverRows(next);
  }

  async function saveAgentConfig(event: FormEvent) {
    event.preventDefault();
    const scope = current();
    if (!canEditTab || pending || !isCurrent(scope)) return;
    const result = agentInput(values);
    if ("error" in result) {
      setSaveError(result.error);
      setSavedNotice(false);
      return;
    }
    const { input } = result;
    setSaveError(undefined);
    setSavedNotice(false);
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
      await cacheSavedAgent(queryClient, workspace.id, saved, () => isCurrent(scope));
      if (!isCurrent(scope)) return;
      setSavedBaseline(saved);
      change({
        name: saved.name,
        visibility: saved.visibility,
        sharedUserIds: saved.sharedUserIds ?? [],
        toolDetailsVisibility: saved.toolDetailsVisibility,
        avatar: saved.avatar,
        description: saved.description,
        instructions: saved.instructions,
        runtimeId: saved.runtimeId ?? "",
        model: saved.model,
        thinking: saved.thinkingLevel,
        concurrency: String(saved.maxConcurrency),
        maxRunTokens: saved.maxRunTokens != null ? String(saved.maxRunTokens) : "",
        maxRunCostUsd: saved.maxRunCostUsd != null ? String(saved.maxRunCostUsd) : "",
        doomLoopProtection: saved.doomLoopProtection,
        args: saved.customArgs.map((value, id) => ({ id, value })),
        envRows: saved.envVarKeys.map(key => ({ id: `existing:${key}`, key, existing: true })),
      });
      setSavedNotice(true);
    } catch (cause) {
      if (isCurrent(scope)) setSaveError(errorMessage(cause));
    } finally {
      if (isCurrent(scope)) setPending(false);
    }
  }

  async function saveFailoverConfig(event: FormEvent) {
    event.preventDefault();
    const scope = current();
    if (!canManage || updateAgent.isPending || !isCurrent(scope)) return;
    const validation = validateFailoverDrafts(failoverRows, savedBaseline.runtimeId ?? "", savedBaseline.model);
    if ("error" in validation) {
      setFailoverError(validation.error);
      setFailoverSavedNotice(false);
      return;
    }
    setFailoverError(undefined);
    setFailoverSavedNotice(false);
    try {
      const saved = await updateAgent.mutateAsync({
        id: agent.id,
        input: { fallbackRoutes: validation.routes },
      });
      if (!isCurrent(scope)) return;
      setSavedBaseline(currentBaseline => ({
        ...currentBaseline,
        fallbackRoutes: saved.fallbackRoutes,
        updatedAt: saved.updatedAt,
      }));
      setFailoverRows(toFailoverDrafts(saved.fallbackRoutes, nextFailoverId));
      setFailoverSavedNotice(true);
    } catch (cause) {
      if (isCurrent(scope)) setFailoverError(errorMessage(cause));
    }
  }

  return (
    <PanelDialog label={t("agentSettingsDialogLabel")} onClose={onClose}>
      <aside className="hidden w-52 shrink-0 flex-col gap-4 overflow-y-auto border-r border-divider bg-chrome p-3 md:flex">
        <div className="grid gap-0.5 px-2.5 pt-1.5">
          <h2 className="text-heading font-semibold tracking-tight text-ink">
            {t("agentSettingsGroupSettings")}
          </h2>
          <p className="truncate text-caption text-muted" title={agent.name}>
            {agent.name}
          </p>
        </div>
        <nav aria-label={t("agentSettingsNav")} className="grid gap-4">
          {TAB_GROUPS.map(group => (
            <div key={group.key} className="grid gap-1">
              <p className="px-2.5 pb-1 text-dense font-medium tracking-wider text-muted uppercase">
                {t(group.titleKey)}
              </p>
              <ul className="grid gap-0.5">
                {SETTINGS_TABS.filter(tab => tab.group === group.key).map(tab => {
                  const TabIcon = tab.icon;
                  const active = tab.key === activeTab;
                  const dirty = (tab.key === "general" ? canEditGeneral : canManage) && dirtyTabSet.has(tab.key);
                  return (
                    <li key={tab.key}>
                      <button
                        type="button"
                        aria-current={active ? "page" : undefined}
                        onClick={() => setActiveTab(tab.key)}
                        className={`flex w-full cursor-pointer items-center gap-2.5 rounded-control px-2.5 py-1.5 text-left text-control transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                          active
                            ? "bg-surface font-medium text-ink shadow-2xs ring-1 ring-divider"
                            : "text-muted hover:bg-surface-subtle/70 hover:text-ink"
                        }`}
                      >
                        <TabIcon />
                        <span className="truncate">{t(tab.labelKey)}</span>
                        {dirty && (
                          <span
                            aria-hidden="true"
                            className="ml-auto size-1.5 shrink-0 rounded-full bg-warning-ink"
                          />
                        )}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          ))}
        </nav>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-divider pr-2 pl-5 md:pl-7">
          <div className="flex min-w-0 items-center gap-2.5">
            <p className="min-w-0 truncate text-control text-muted">
              {t(activeGroup.titleKey)}
              <span aria-hidden="true" className="px-1.5">/</span>
              <span className="font-medium text-ink">{t(activeDef.labelKey)}</span>
            </p>
            {hasUnsavedChanges && (
              <Badge tone="warning">{t("agentSettingsUnsavedBadge")}</Badge>
            )}
          </div>
          <IconButton aria-label={t("close")} title={t("close")} onClick={onClose}>
            <CloseIcon />
          </IconButton>
        </header>

        <nav
          aria-label={t("agentSettingsNav")}
          className="flex shrink-0 gap-1 overflow-x-auto border-b border-divider px-3 py-2 md:hidden"
        >
          {SETTINGS_TABS.map(tab => {
            const active = tab.key === activeTab;
            return (
              <button
                key={tab.key}
                type="button"
                aria-current={active ? "page" : undefined}
                onClick={() => setActiveTab(tab.key)}
                className={`shrink-0 cursor-pointer rounded-control px-2.5 py-1 text-caption transition-colors ${
                  active
                    ? "bg-surface-subtle font-medium text-ink ring-1 ring-divider"
                    : "text-muted hover:text-ink"
                }`}
              >
                {t(tab.labelKey)}
              </button>
            );
          })}
        </nav>

        <div
          role="region"
          aria-label={t(activeDef.labelKey)}
          className="min-h-0 flex-1 overflow-y-auto px-5 py-5 md:px-7 md:py-6"
        >
          {hasUnsavedChanges && (
            <div className="mb-4 max-w-3xl">
              <Callout tone="warning" role="status">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span>{t("agentSettingsUnsavedBanner")}</span>
                  {!activeTabSavesDirty && (
                    <Button variant="secondary" size="sm" onClick={() => setActiveTab(firstDirtyTab)}>
                      {t("agentSettingsUnsavedJump")}
                    </Button>
                  )}
                </div>
              </Callout>
            </div>
          )}

          {isFormTab && (
            <form className="grid max-w-2xl gap-5" onSubmit={event => { void saveAgentConfig(event); }}>
              <fieldset disabled={pending || !canEditTab} className="grid min-w-0 gap-4">
                {activeTab === "general" && (
                  <GeneralSettingsSection
                    agent={agent}
                    values={values}
                    change={updateFields}
                    runtimes={liveRuntimes}
                    workspaceId={workspace.id}
                    onOpenPromptHistory={() => setPromptHistoryOpen(true)}
                  />
                )}
                {activeTab === "guardrails" && (
                  <GuardrailsSettingsSection values={values} change={updateFields} />
                )}
                {activeTab === "env" && (
                  <AgentEnvFields
                    rows={values.envRows}
                    change={rows => updateFields({ envRows: rows })}
                    add={() => updateFields({
                      envRows: [...values.envRows, { id: `new:${nextId()}`, key: "", existing: false, value: "" }],
                    })}
                  />
                )}
                {activeTab === "args" && (
                  <CustomArgsSettingsSection values={values} change={updateFields} nextId={nextId} />
                )}
              </fieldset>
              {saveError && <Callout tone="warning" role="alert">{saveError}</Callout>}
              {canEditTab && (
                <div className="flex flex-wrap items-center gap-3 border-t border-divider pt-4">
                  <Button type="submit" loading={pending}>{t("save")}</Button>
                  {savedNotice && (
                    <span role="status" className="text-caption font-medium text-success-ink">
                      {t("agentSettingsSaved")}
                    </span>
                  )}
                </div>
              )}
            </form>
          )}

          {activeTab === "failover" && (
            <FailoverSettingsSection
              primaryRuntimeId={savedBaseline.runtimeId ?? ""}
              primaryModel={savedBaseline.model}
              rows={failoverRows}
              runtimes={liveRuntimes}
              canManage={canManage}
              pending={updateAgent.isPending}
              error={failoverError}
              savedNotice={failoverSavedNotice}
              nextRowId={nextFailoverId}
              onChange={updateFailoverRows}
              onSubmit={event => { void saveFailoverConfig(event); }}
            />
          )}

          {activeTab === "skills" && (
            <SkillsSettingsSection agentId={agent.id} canManage={canManage} runtime={boundRuntime} />
          )}

          {activeTab === "mcp" && (
            <div className="max-w-3xl">
              <AgentMCPPanel agentId={agent.id} canManage={canManage} />
            </div>
          )}

          {activeTab === "plugins" && (
            <PluginsSettingsSection agentId={agent.id} canManage={canManage} />
          )}

          {activeTab === "channels" && (
            <ChannelsSettingsSection agent={agent} canManage={canManage} />
          )}
        </div>
      </div>
      {promptHistoryOpen && (
        <AgentPromptHistoryDialog
          agent={agent}
          canManage={canManage}
          unsavedEdits={values.description !== savedBaseline.description || values.instructions !== savedBaseline.instructions}
          onRestored={applyRestoredPrompt}
          onClose={() => setPromptHistoryOpen(false)}
        />
      )}
    </PanelDialog>
  );
}

function GeneralSettingsSection({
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
      <Field label={t("agentThinking")}>
        {control => (
          <Select
            {...control}
            value={values.thinking}
            onChange={event => change({ thinking: event.target.value })}
          >
            {values.thinking === "unknown" && <option value="unknown">{t("agentThinkingUnknown")}</option>}
            {thinkingLevels.map(level => (
              <option key={level} value={level}>{t(thinkingLabels[level])}</option>
            ))}
          </Select>
        )}
      </Field>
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

function GuardrailsSettingsSection({
  values,
  change,
}: {
  values: AgentFieldValues;
  change: ChangeAgentFields;
}) {
  return (
    <>
      <Field label={t("agentConcurrency")}>
        {control => (
          <Input
            {...control}
            type="number"
            min={1}
            max={50}
            required
            value={values.concurrency}
            onChange={event => change({ concurrency: event.target.value })}
          />
        )}
      </Field>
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

function FailoverSettingsSection({
  primaryRuntimeId,
  primaryModel,
  rows,
  runtimes,
  canManage,
  pending,
  error,
  savedNotice,
  nextRowId,
  onChange,
  onSubmit,
}: {
  primaryRuntimeId: string;
  primaryModel: string;
  rows: readonly FailoverRouteDraft[];
  runtimes: readonly Runtime[];
  canManage: boolean;
  pending: boolean;
  error?: string;
  savedNotice: boolean;
  nextRowId: () => number;
  onChange: (next: FailoverRouteDraft[]) => void;
  onSubmit: (event: FormEvent) => void;
}) {
  const primaryRuntime = findById(runtimes, primaryRuntimeId);

  function addHop() {
    if (rows.length >= MAX_FALLBACK_ROUTES) return;
    const usedIds = new Set([primaryRuntimeId, ...rows.map(row => row.runtimeId)].filter(Boolean));
    const suggestedRuntime = runtimes.find(runtime => runtime.online && !usedIds.has(runtime.id))
      ?? runtimes.find(runtime => !usedIds.has(runtime.id))
      ?? runtimes.find(runtime => runtime.online);
    onChange([
      ...rows,
      {
        id: nextRowId(),
        runtimeId: suggestedRuntime?.id ?? "",
        model: "",
        thinkingLevel: "",
        onErrors: [...DEFAULT_FALLBACK_ERRORS],
      },
    ]);
  }

  function updateHop(id: number, patch: Partial<Omit<FailoverRouteDraft, "id">>) {
    onChange(rows.map(row => (row.id === id ? { ...row, ...patch } : row)));
  }

  function toggleError(id: number, code: KnownFallbackRouteError, checked: boolean) {
    onChange(rows.map(row => {
      if (row.id !== id) return row;
      const nextErrors = checked
        ? (row.onErrors.includes(code) ? row.onErrors : [...row.onErrors, code])
        : row.onErrors.filter(item => item !== code);
      return { ...row, onErrors: nextErrors };
    }));
  }

  function moveHop(index: number, delta: -1 | 1) {
    const target = index + delta;
    if (target < 0 || target >= rows.length) return;
    const next = [...rows];
    const [moved] = next.splice(index, 1);
    next.splice(target, 0, moved!);
    onChange(next);
  }

  function removeHop(id: number) {
    onChange(rows.filter(row => row.id !== id));
  }

  return (
    <form className="grid max-w-3xl gap-5" onSubmit={onSubmit}>
      <div className="grid gap-1">
        <h3 className="text-body font-semibold text-ink">{t("agentFailoverHeading")}</h3>
        <p className="text-caption text-muted">{t("agentFailoverIntro")}</p>
      </div>

      {/* Visual failover chain preview */}
      <div
        aria-label={t("agentFailoverChainLabel")}
        className="flex flex-wrap items-center gap-2 rounded-panel border border-divider bg-surface-subtle/40 p-3"
      >
        <div className="flex min-w-0 items-center gap-2 rounded-control border border-action/40 bg-surface px-2.5 py-1.5 shadow-2xs">
          <Badge tone="info">{t("agentFailoverPrimaryRoute")}</Badge>
          <span className="inline-flex min-w-0 items-center gap-1.5 text-caption">
            {primaryRuntime && <StatusDot tone={primaryRuntime.online ? "online" : "offline"} />}
            <span className="truncate font-medium text-ink">
              {primaryRuntime
                ? `${primaryRuntime.machineName} · ${cliKindLabel(primaryRuntime.cliKind)}`
                : t("agentNoRuntime")}
            </span>
          </span>
          <span className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
            {primaryModel || t("agentFailoverModelDefaultChip")}
          </span>
        </div>

        {rows.map((row, index) => {
          const hopRuntime = findById(runtimes, row.runtimeId);
          return (
            <div key={row.id} className="flex items-center gap-2">
              <span aria-hidden="true" className="text-caption font-semibold text-muted">→</span>
              <div className="flex min-w-0 items-center gap-2 rounded-control border border-divider bg-surface px-2.5 py-1.5">
                <Badge tone="neutral">{t("agentFailoverHopLabel", { index: index + 1 })}</Badge>
                <span className="inline-flex min-w-0 items-center gap-1.5 text-caption">
                  {hopRuntime && <StatusDot tone={hopRuntime.online ? "online" : "offline"} />}
                  <span className="truncate font-medium text-ink">
                    {hopRuntime
                      ? `${hopRuntime.machineName} · ${cliKindLabel(hopRuntime.cliKind)}`
                      : t("agentFailoverRuntimePlaceholder")}
                  </span>
                </span>
                <span className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
                  {row.model.trim() || t("agentFailoverModelDefaultChip")}
                </span>
              </div>
            </div>
          );
        })}
      </div>

      <fieldset disabled={pending || !canManage} className="grid min-w-0 gap-3.5">
        {rows.length === 0 ? (
          <p className="rounded-control border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
            {t("agentFailoverEmpty")}
          </p>
        ) : (
          rows.map((row, index) => {
            const hopNumber = index + 1;
            const selectedRuntime = findById(runtimes, row.runtimeId);
            return (
              <div
                key={row.id}
                data-failover-hop={hopNumber}
                className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-2xs"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider/80 pb-2.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone="info">{t("agentFailoverHopLabel", { index: hopNumber })}</Badge>
                    {selectedRuntime && (
                      <span className="inline-flex items-center gap-1.5 text-caption text-ink">
                        <CLILogo cli={selectedRuntime.cliKind} size="xs" />
                        <span className="font-medium">{selectedRuntime.machineName}</span>
                        <span className="text-muted">· {cliKindLabel(selectedRuntime.cliKind)}</span>
                        <RuntimeStatus online={selectedRuntime.online} />
                      </span>
                    )}
                  </div>
                  {canManage && (
                    <div className="flex items-center gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={index === 0}
                        aria-label={t("agentFailoverMoveUp", { index: hopNumber })}
                        onClick={() => moveHop(index, -1)}
                      >
                        {t("agentFailoverMoveUpShort")}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={index === rows.length - 1}
                        aria-label={t("agentFailoverMoveDown", { index: hopNumber })}
                        onClick={() => moveHop(index, 1)}
                      >
                        {t("agentFailoverMoveDownShort")}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        className="text-danger-ink! hover:bg-danger-surface!"
                        aria-label={t("agentFailoverRemoveHop", { index: hopNumber })}
                        onClick={() => removeHop(row.id)}
                      >
                        {t("agentFailoverRemoveShort")}
                      </Button>
                    </div>
                  )}
                </div>

                <Field label={t("agentFailoverRuntime")}>
                  {control => (
                    <Select
                      {...control}
                      value={row.runtimeId}
                      onChange={event => updateHop(row.id, { runtimeId: event.target.value })}
                    >
                      <option value="">{t("agentFailoverRuntimePlaceholder")}</option>
                      {row.runtimeId && !runtimes.some(runtime => runtime.id === row.runtimeId) && (
                        <option value={row.runtimeId}>{t("agentRuntimeUnavailable")}</option>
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

                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t("agentFailoverModel")}>
                    {control => (
                      <Input
                        {...control}
                        value={row.model}
                        spellCheck={false}
                        placeholder={t("agentFailoverModelPlaceholder")}
                        onChange={event => updateHop(row.id, { model: event.target.value })}
                      />
                    )}
                  </Field>
                  <Field label={t("agentFailoverThinking")}>
                    {control => (
                      <Select
                        {...control}
                        value={row.thinkingLevel}
                        onChange={event => updateHop(row.id, { thinkingLevel: event.target.value })}
                      >
                        {row.thinkingLevel === "unknown" && (
                          <option value="unknown">{t("agentThinkingUnknown")}</option>
                        )}
                        {thinkingLevels.map(level => (
                          <option key={level} value={level}>{t(thinkingLabels[level])}</option>
                        ))}
                      </Select>
                    )}
                  </Field>
                </div>

                <div className="grid gap-1.5">
                  <span className="text-caption font-medium text-ink">{t("agentFailoverTriggers")}</span>
                  <div className="flex flex-wrap gap-2">
                    {fallbackRouteErrors.map(code => {
                      const checked = row.onErrors.includes(code);
                      return (
                        <label
                          key={code}
                          className={`inline-flex cursor-pointer items-center gap-1.5 rounded-control border px-2.5 py-1 text-caption transition-colors ${
                            checked
                              ? "border-action/50 bg-info-surface/60 text-ink"
                              : "border-divider bg-canvas text-muted hover:text-ink"
                          }`}
                        >
                          <Checkbox
                            checked={checked}
                            onChange={event => toggleError(row.id, code, event.target.checked)}
                          />
                          <span>{t(FALLBACK_ERROR_LABELS[code])}</span>
                        </label>
                      );
                    })}
                  </div>
                  <p className="text-dense text-muted">{t("agentFailoverTriggersHint")}</p>
                </div>
              </div>
            );
          })
        )}

        {canManage && (
          <div className="flex flex-wrap items-center gap-3">
            <Button
              variant="secondary"
              size="sm"
              disabled={rows.length >= MAX_FALLBACK_ROUTES}
              onClick={addHop}
            >
              {t("agentFailoverAddHop")}
            </Button>
            {rows.length >= MAX_FALLBACK_ROUTES && (
              <span className="text-caption text-muted">{t("agentFailoverMaxReached")}</span>
            )}
          </div>
        )}
      </fieldset>

      {error && <Callout tone="warning" role="alert">{error}</Callout>}

      {canManage && (
        <div className="flex flex-wrap items-center gap-3 border-t border-divider pt-4">
          <Button type="submit" loading={pending}>{t("save")}</Button>
          {savedNotice && (
            <span role="status" className="text-caption font-medium text-success-ink">
              {t("agentSettingsSaved")}
            </span>
          )}
        </div>
      )}
    </form>
  );
}

function CustomArgsSettingsSection({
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
            {t("agentArgRemove")}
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

function SkillsSettingsSection({
  agentId,
  canManage,
  runtime,
}: {
  agentId: string;
  canManage: boolean;
  runtime?: Runtime;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const bindings = useQuery(agentSkillsQueryOptions(api, workspace.id, agentId));
  const catalogue = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: canManage });
  const runtimeOnline = Boolean(runtime?.online);
  const localSkills = useQuery({
    ...localSkillsQueryOptions(api, workspace.id, runtime?.id ?? ""),
    enabled: canManage && runtimeOnline && Boolean(runtime?.id),
    retry: false,
  });

  const bind = useBindAgentSkillMutation(api, workspace.id);
  const unbind = useUnbindAgentSkillMutation(api, workspace.id);
  const importRuntime = useImportSkillRuntimeMutation(api, workspace.id);

  const [adding, setAdding] = useState(false);
  const [showAllLocal, setShowAllLocal] = useState(false);
  const [busyCandidateId, setBusyCandidateId] = useState<string>();
  const [localError, setLocalError] = useState<string>();

  const pending = bind.isPending || unbind.isPending || importRuntime.isPending || Boolean(busyCandidateId);
  const rows = bindings.data?.skills;
  const available = catalogue.data?.skills.filter(skill => !rows?.some(binding => binding.skillId === skill.id));
  const mutationError = bind.error ?? unbind.error;

  const allLocalCandidates = localSkills.data?.skills ?? [];
  const matchingLocalCandidates = runtime
    ? allLocalCandidates.filter(candidate => isLocalSkillMatchingCli(candidate.source, runtime.cliKind))
    : allLocalCandidates;
  const otherLocalCount = allLocalCandidates.length - matchingLocalCandidates.length;
  const visibleLocalCandidates = showAllLocal ? allLocalCandidates : matchingLocalCandidates;

  const boundByName = new Map((rows ?? []).map(row => [normalizeSkillName(row.name), row]));
  const catalogueByName = new Map((catalogue.data?.skills ?? []).map(skill => [normalizeSkillName(skill.name), skill]));

  async function toggleInheritedSkill(candidate: LocalSkillCandidate) {
    if (!canManage || !runtime || pending) return;
    setLocalError(undefined);
    bind.reset();
    unbind.reset();
    const nameKey = normalizeSkillName(candidate.name);
    const existingBinding = boundByName.get(nameKey);
    if (existingBinding) {
      bind.mutate({ agentId, skillId: existingBinding.skillId, enabled: !existingBinding.enabled });
      return;
    }
    const existingSkill = catalogueByName.get(nameKey);
    if (existingSkill) {
      bind.mutate({ agentId, skillId: existingSkill.id, enabled: true });
      return;
    }
    setBusyCandidateId(candidate.candidateId);
    try {
      const imported = await importRuntime.mutateAsync({
        runtimeId: runtime.id,
        candidateId: candidate.candidateId,
        onConflict: "skip",
      });
      const skillId = imported.action === "skipped" ? imported.existingId : imported.skill?.id;
      if (skillId) {
        await bind.mutateAsync({ agentId, skillId, enabled: true });
      }
    } catch (cause) {
      setLocalError(errorMessage(cause));
    } finally {
      setBusyCandidateId(undefined);
    }
  }

  return (
    <div className="grid max-w-3xl gap-6">
      <section className="grid gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="flex items-center gap-2 text-body font-semibold text-ink">
            <span>{t("agentSettingsSkillsAssigned")}</span>
            {rows !== undefined && (
              <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-caption font-medium text-muted tabular-nums">
                {rows.length}
              </span>
            )}
          </h3>
          {canManage && (
            <Button
              variant="secondary"
              size="sm"
              aria-expanded={adding}
              onClick={() => setAdding(open => !open)}
            >
              {t("agentSettingsSkillsAdd")}
            </Button>
          )}
        </div>

        <LoadFeedback queries={canManage ? [bindings, catalogue] : [bindings]} />
        {mutationError && <Callout tone="warning" role="alert">{errorMessage(mutationError)}</Callout>}

        {canManage && adding && available && (
          <div className="rounded-control border border-divider bg-surface-subtle/40 p-3">
            <BindingPicker
              options={available}
              label={t("agentBindSkill")}
              emptyLabel={t("agentSkillsUnavailable")}
              pending={pending}
              onBind={(skillId, onSuccess) => {
                unbind.reset();
                void bind.mutateAsync({ agentId, skillId, enabled: true }).then(() => {
                  onSuccess();
                  setAdding(false);
                }).catch(() => undefined);
              }}
            />
          </div>
        )}

        {rows && (rows.length ? (
          <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
            {rows.map(skill => (
              <li key={skill.skillId} className="flex items-center justify-between gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="shrink-0 text-muted [&_svg]:size-3.5" aria-hidden="true">
                      <BadgeRibbonIcon />
                    </span>
                    <NavigationLink
                      variant="title"
                      href={paths.skill(workspace.slug, skill.skillId)}
                      className="text-control font-medium wrap-anywhere"
                    >
                      {skill.name}
                    </NavigationLink>
                    {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
                    {!skill.enabled && <Badge tone="neutral">{t("bindingDisabled")}</Badge>}
                  </div>
                  {skill.description && (
                    <p className="mt-0.5 text-caption text-muted wrap-anywhere">{skill.description}</p>
                  )}
                </div>
                {canManage && (
                  <div className="flex shrink-0 items-center gap-2.5">
                    <PillSwitch
                      checked={skill.enabled}
                      disabled={pending}
                      label={t("bindingToggleNamed", { name: skill.name })}
                      onToggle={() => {
                        unbind.reset();
                        bind.mutate({ agentId, skillId: skill.skillId, enabled: !skill.enabled });
                      }}
                    />
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={pending}
                      className="text-danger-ink! hover:bg-danger-surface!"
                      aria-label={t("bindingRemoveNamed", { name: skill.name })}
                      onClick={() => {
                        bind.reset();
                        unbind.mutate({ agentId, skillId: skill.skillId });
                      }}
                    >
                      {t("bindingRemove")}
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        ) : (
          <p className="rounded-panel border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
            {t("agentSkillsEmpty")}
          </p>
        ))}
      </section>

      {canManage && (
        <section className="grid gap-3 border-t border-divider pt-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="flex items-center gap-2 text-body font-semibold text-ink">
              <span>{t("agentSettingsSkillsInherited")}</span>
              {runtimeOnline && localSkills.data !== undefined && (
                <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-caption font-medium text-muted tabular-nums">
                  {visibleLocalCandidates.length}
                </span>
              )}
            </h3>
            {runtimeOnline && (
              <div className="flex flex-wrap items-center gap-1.5">
                {otherLocalCount > 0 && (
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-pressed={showAllLocal}
                    onClick={() => setShowAllLocal(value => !value)}
                  >
                    {t("agentLocalSkillsShowAll")}
                  </Button>
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  loading={localSkills.isFetching}
                  onClick={() => { void localSkills.refetch(); }}
                >
                  {t("agentSettingsSkillsInheritedRefresh")}
                </Button>
              </div>
            )}
          </div>

          {runtimeOnline && runtime ? (
            <>
              <p className="flex flex-wrap items-center gap-1.5 text-caption text-muted">
                <CLILogo cli={runtime.cliKind} size="xs" />
                <span>
                  {t("agentSettingsSkillsInheritedHint", {
                    cli: cliKindLabel(runtime.cliKind),
                    host: runtime.machineName,
                  })}
                </span>
              </p>
              {localError && <Callout tone="warning" role="alert">{localError}</Callout>}
              {localSkills.isPending && <p className="text-caption text-muted">{t("agentLocalSkillsLoading")}</p>}
              {localSkills.isError && <p className="text-caption text-muted">{t("agentLocalSkillsUnavailable")}</p>}
              {localSkills.data && (visibleLocalCandidates.length ? (
                <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
                  {visibleLocalCandidates.map(candidate => {
                    const nameKey = normalizeSkillName(candidate.name);
                    const boundRow = boundByName.get(nameKey);
                    const isChecked = Boolean(boundRow?.enabled);
                    const isBusy = busyCandidateId === candidate.candidateId;
                    return (
                      <li
                        key={candidate.candidateId}
                        className="flex items-center justify-between gap-3 px-4 py-3"
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-control font-medium text-ink wrap-anywhere">{candidate.name}</span>
                            <LocalSkillSourceBadge source={candidate.source} />
                            {boundRow && <Badge tone="success">{t("agentLocalSkillBound")}</Badge>}
                          </div>
                          {candidate.description && (
                            <p className="mt-0.5 text-caption text-muted wrap-anywhere">{candidate.description}</p>
                          )}
                        </div>
                        <PillSwitch
                          checked={isChecked}
                          disabled={pending || isBusy}
                          label={t("agentSettingsSkillsInheritedToggleNamed", { name: candidate.name })}
                          onToggle={() => { void toggleInheritedSkill(candidate); }}
                        />
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p className="rounded-panel border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
                  {t("agentLocalSkillsEmpty")}
                </p>
              ))}
            </>
          ) : (
            <p className="rounded-panel border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
              {t("agentSettingsSkillsInheritedOffline")}
            </p>
          )}
        </section>
      )}
    </div>
  );
}

function PluginsSettingsSection({
  agentId,
  canManage,
}: {
  agentId: string;
  canManage: boolean;
}) {
  const language = useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const pluginsQuery = useQuery(pluginsQueryOptions(api, workspace.id));
  const bindingsQuery = useQuery(agentPluginsQueryOptions(api, workspace.id, agentId));
  const setPlugin = useSetAgentPluginMutation(api, workspace.id);
  const removePlugin = useRemoveAgentPluginMutation(api, workspace.id);

  const pending = setPlugin.isPending || removePlugin.isPending;
  const mutationError = setPlugin.error ?? removePlugin.error;
  const workspacePlugins = pluginsQuery.data?.plugins ?? [];
  const catalogQuery = useQuery({
    ...pluginCatalogQueryOptions(api, workspace.id),
    enabled: workspacePlugins.some(item => Boolean(item.templateKey)),
  });
  const templates = catalogQuery.data?.templates ?? [];
  const bindingByPluginId = new Map((bindingsQuery.data?.plugins ?? []).map(item => [item.pluginId, item]));

  return (
    <div className="grid max-w-3xl gap-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h3 className="text-body font-semibold text-ink">{t("agentSettingsPluginsTitle")}</h3>
          <p className="text-caption text-muted">{t("agentSettingsPluginsIntro")}</p>
        </div>
        <NavigationLink href={paths.settingsPlugins(workspace.slug)}>
          {t("agentSettingsPluginsManageLink")}
        </NavigationLink>
      </div>

      <LoadFeedback queries={[pluginsQuery, bindingsQuery]} />
      {mutationError && <Callout tone="warning" role="alert">{errorMessage(mutationError)}</Callout>}

      {pluginsQuery.data && (workspacePlugins.length > 0 ? (
        <ul aria-label={t("agentSettingsPluginsTitle")} className="divide-y divide-divider rounded-panel border border-divider bg-surface">
          {workspacePlugins.map(plugin => {
            const binding = bindingByPluginId.get(plugin.id);
            const isBound = Boolean(binding);
            const isEnabled = Boolean(binding?.enabled);
            const { name: pluginLabel, description } = localizedPluginText(plugin, templates, language);
            return (
              <li key={plugin.id} className="flex items-center justify-between gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-control font-medium text-ink wrap-anywhere">{pluginLabel}</span>
                    {plugin.version && <Badge tone="neutral">v{plugin.version}</Badge>}
                    {plugin.autoBind && <Badge tone="info">{t("agentPluginAutoBindBadge")}</Badge>}
                    {!plugin.enabled && <Badge tone="warning">{t("agentPluginWorkspaceDisabledBadge")}</Badge>}
                    {isBound && !isEnabled && <Badge tone="neutral">{t("bindingDisabled")}</Badge>}
                  </div>
                  {description && (
                    <p className="mt-0.5 text-caption text-muted wrap-anywhere">{description}</p>
                  )}
                  <div className="mt-1.5"><PluginHookSummary hooksJson={plugin.hooksJson} /></div>
                </div>
                {canManage && (
                  <div className="flex shrink-0 items-center gap-2.5">
                    <PillSwitch
                      checked={isEnabled}
                      disabled={pending}
                      label={t("agentPluginToggleNamed", { name: pluginLabel })}
                      onToggle={() => {
                        removePlugin.reset();
                        setPlugin.mutate({ agentId, pluginId: plugin.id, enabled: !isEnabled });
                      }}
                    />
                    {isBound && (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={pending}
                        className="text-danger-ink! hover:bg-danger-surface!"
                        aria-label={t("agentPluginUnbindNamed", { name: pluginLabel })}
                        onClick={() => {
                          setPlugin.reset();
                          removePlugin.mutate({ agentId, pluginId: plugin.id });
                        }}
                      >
                        {t("agentPluginUnbind")}
                      </Button>
                    )}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      ) : (
        <div className="grid justify-items-center gap-2 rounded-panel border border-dashed border-divider px-4 py-8 text-center">
          <p className="text-caption text-muted">{t("agentSettingsPluginsEmpty")}</p>
          <NavigationLink href={paths.settingsPlugins(workspace.slug)}>
            {t("agentSettingsPluginsManageLink")}
          </NavigationLink>
        </div>
      ))}
    </div>
  );
}

function channelProviderLabel(provider: string): string {
  return imProviderLabel(provider);
}

function channelStatusBadge(status: MessagingChannel["status"]) {
  if (status === "connected") {
    return <Badge tone="success">{t("agentSettingsChannelStatusConnected")}</Badge>;
  }
  if (status === "error") {
    return <Badge tone="danger">{t("agentSettingsChannelStatusError")}</Badge>;
  }
  return <Badge tone="neutral">{t("agentSettingsChannelStatusDisconnected")}</Badge>;
}

function ChannelsSettingsSection({ agent, canManage }: { agent: Agent; canManage: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const channelsQuery = useQuery({
    ...messagingChannelsQueryOptions(api, workspace.id, agent.id),
    retry: false,
  });
  const deleteChannel = useDeleteMessagingChannelMutation(api, workspace.id);
  const [weixinOpen, setWeixinOpen] = useState(false);
  const [disconnecting, setDisconnecting] = useState<MessagingChannel>();

  const allChannels = channelsQuery.data?.channels ?? [];
  const channels = allChannels.filter(channel => !isIMBotProvider(channel.provider));

  return (
    <div className="grid max-w-3xl gap-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h3 className="text-body font-semibold text-ink">{t("agentSettingsChannelsTitle")}</h3>
          <p className="text-caption text-muted">{t("agentSettingsChannelsIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setWeixinOpen(true)}>
            <WeixinGlyph />
            <span>{t("agentSettingsConnectWeixin")}</span>
          </Button>
        )}
      </div>

      <LoadFeedback queries={[channelsQuery]} />

      {channelsQuery.data && (channels.length ? (
        <ul className="grid gap-3">
          {channels.map(channel => {
            const providerName = channelProviderLabel(channel.provider);
            return (
              <li
                key={channel.id}
                className="flex flex-wrap items-start justify-between gap-3 rounded-panel border border-divider bg-surface p-4 shadow-2xs"
              >
                <div className="flex min-w-0 items-start gap-3">
                  <span className="mt-0.5 inline-flex size-9 shrink-0 items-center justify-center rounded-lg border border-divider bg-surface-subtle/60">
                    <WeixinGlyph />
                  </span>
                  <div className="grid min-w-0 gap-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-control font-semibold text-ink">{providerName}</span>
                      {channelStatusBadge(channel.status)}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-muted tabular-nums">
                      {channel.externalBotId && (
                        <span>{t("agentSettingsChannelBotId", { id: channel.externalBotId })}</span>
                      )}
                      <span>{t("agentSettingsChannelConnectedAt", { time: formatDateTimeShort(channel.createdAt) })}</span>
                      {channel.lastMessageAt && (
                        <span>{t("agentSettingsChannelLastMessage", { time: formatDateTimeShort(channel.lastMessageAt) })}</span>
                      )}
                    </div>
                    {channel.lastError && (
                      <p className="mt-1 text-caption text-danger-ink wrap-anywhere">{channel.lastError}</p>
                    )}
                  </div>
                </div>
                {canManage && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => {
                      deleteChannel.reset();
                      setDisconnecting(channel);
                    }}
                  >
                    {t("agentSettingsChannelDisconnect")}
                  </Button>
                )}
              </li>
            );
          })}
        </ul>
      ) : (
        <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-caption text-muted">
          {t("agentSettingsChannelsEmpty")}
        </p>
      ))}

      <WeixinConnectDialog
        agentId={agent.id}
        agentName={agent.name}
        open={weixinOpen}
        onClose={() => setWeixinOpen(false)}
      />

      <AgentIMChannelsSection
        agentId={agent.id}
        agentName={agent.name}
        canManage={canManage}
        channels={allChannels}
        embedded
      />

      {disconnecting && (
        <ConfirmDialog
          title={t("agentSettingsChannelDisconnectConfirm")}
          cancelLabel={t("cancel")}
          pending={deleteChannel.isPending}
          error={deleteChannel.isError ? errorMessage(deleteChannel.error) : undefined}
          onClose={() => {
            deleteChannel.reset();
            setDisconnecting(undefined);
          }}
          onConfirm={() => {
            deleteChannel.mutate(disconnecting.id, {
              onSuccess: () => setDisconnecting(undefined),
            });
          }}
        >
          <p className="text-muted">
            {t("agentSettingsChannelDisconnectWarning", {
              provider: channelProviderLabel(disconnecting.provider),
            })}
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}
