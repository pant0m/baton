"use client";

import {
  cacheSavedAgent,
  useUpdateAgentMutation,
  type Agent,
  type Runtime,
} from "@baton/core";
import {
  Badge,
  BadgeRibbonIcon,
  Button,
  Callout,
  ChecklistIcon,
  CloseIcon,
  ConnectorIcon,
  FlowchartIcon,
  Icon,
  IconButton,
  KeyIcon,
  PanelDialog,
  SlidersIcon,
  SpeechIcon,
  TerminalIcon,
} from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { AgentMCPPanel } from "../mcp/agent-mcp-panel";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { AgentEnvFields } from "../shared/agent-env-fields";
import { errorMessage } from "../shared/error-message";
import { useRuntimes } from "../shared/runtime-display";
import { agentInput, useAgentFields, type AgentFieldValues } from "./agent-fields";
import { AgentPromptHistoryDialog } from "./agent-prompt-history";
import { useSaveScope } from "./agent-save";
import { ChannelsSettingsSection, PluginsSettingsSection } from "./agent-settings-capabilities";
import {
  FailoverSettingsSection,
  isKnownFallbackError,
  normalizeFailoverComparable,
  toFailoverDrafts,
  validateFailoverDrafts,
  type FailoverRouteDraft,
} from "./agent-settings-failover";
import {
  CustomArgsSettingsSection,
  GeneralSettingsSection,
  GuardrailsSettingsSection,
} from "./agent-settings-sections";
import { SkillsSettingsSection } from "./agent-settings-skills";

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
                  <GuardrailsSettingsSection values={values} change={updateFields} runtime={findById(liveRuntimes, values.runtimeId)} />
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
