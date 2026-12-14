"use client";

import {
  evaluateOnboardingProgress, paths, type AgentBuilderDraft, type OnboardingStepKey,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, CheckIcon, Field, Select, StatusDot, useCopy,
} from "@baton/ui";
import { useId, useState } from "react";
import { useAgentBuilderStorage } from "../agents/agent-builder-storage";
import { CreateAgentWizard } from "../agents/create-agent-wizard";
import { GenerateAgentDialog } from "../agents/generate-agent-dialog";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useOnboardingGuide, type WorkspaceSetupGuideProps } from "../platform/onboarding-guide";
import { useWorkspace } from "../platform/workspace-guard";
import {
  connectCommands, defaultAppUrl, defaultServerUrl, desktopReleasesUrl, detectConnectOS, onlineRuntimeIds, resolveAppUrl, resolveServerUrl,
  type ConnectOS, type ConnectStep, type ConnectTarget,
} from "../runtimes/connect-commands";
import { ConnectRuntimeDialog } from "../runtimes/connect-runtime-dialog";
import { useWorkspaceAgents } from "../shared/actor-options";
import { canManageAgents } from "../shared/agent-display";
import { runtimeOptionLabel, useRuntimes } from "../shared/runtime-display";

type AgentDialogState =
  | { type: "generate" }
  | { type: "create"; draft?: AgentBuilderDraft; runtimeId?: string; skillIds?: string[] };

const targets = [["this", "runtimeConnectThis"], ["other", "runtimeConnectOther"]] as const;
const osOptions = [["unix", "runtimeConnectOsUnix"], ["windows", "runtimeConnectOsWindows"]] as const;

export function WorkspaceSetupGuide({
  hasAgentTask,
  autoCollapsed = true,
  starterTodoIssue,
  assigningIssue,
  assignError,
  onAssignIssue,
  onOpenSampleTask,
}: WorkspaceSetupGuideProps) {
  const workspace = useWorkspace();
  const api = useApi();
  const desktopBridge = useDesktopBridge();
  const desktopState = useDesktopState(desktopBridge);
  const { id: wsId, slug } = workspace;
  const { push } = useNavigation();
  const { collapsed, setCollapsed, dismiss } = useOnboardingGuide();
  const isCollapsed = collapsed[wsId] ?? autoCollapsed;
  const titleId = useId();

  const runtimesQuery = useRuntimes({ refetchInterval: isCollapsed ? 30_000 : 5_000 });
  const agentsQuery = useWorkspaceAgents();
  const runtimes = runtimesQuery.data?.runtimes ?? [];
  const onlineRuntimes = runtimes.filter(runtime => runtime.online);
  const agents = agentsQuery.data?.agents ?? [];
  const activeAgents = agents.filter(agent => agent.archivedAt === null);

  const progress = evaluateOnboardingProgress({
    runtimes: runtimesQuery.data?.runtimes,
    agents: agentsQuery.data?.agents,
    hasAgentTask,
  });
  const { runtimeDone, agentDone, taskDone, completedCount, allDone, recommendedStep } = progress;

  const [selectedStep, setSelectedStep] = useState<OnboardingStepKey>(recommendedStep);
  const [lastRecommended, setLastRecommended] = useState<OnboardingStepKey>(recommendedStep);
  if (recommendedStep !== lastRecommended) {
    setLastRecommended(recommendedStep);
    setSelectedStep(recommendedStep);
  }

  const [target, setTarget] = useState<ConnectTarget>("this");
  const [osOverride, setOsOverride] = useState<ConnectOS>();
  const os = osOverride ?? detectConnectOS(desktopState?.platform);
  const copy = useCopy(null);
  const [copiedIndex, setCopiedIndex] = useState<number>();
  const [connectKnownOnline, setConnectKnownOnline] = useState<ReadonlySet<string>>();
  const [agentDialog, setAgentDialog] = useState<AgentDialogState>();
  const builderStorage = useAgentBuilderStorage();
  const [chosenAgentId, setChosenAgentId] = useState("");

  function openConnectDialog() {
    setConnectKnownOnline(onlineRuntimeIds(runtimes));
  }

  const canManage = canManageAgents(workspace.role);
  const inDesktop = desktopBridge !== null;
  const desktopDaemonStatus = desktopState?.daemon.status;
  const placeholder = t("runtimeServerUrlPlaceholder");
  const desktopServerUrl = desktopState?.serverUrl;
  const windowOrigin = typeof window === "undefined" ? defaultAppUrl : window.location.origin;
  const appUrl = resolveAppUrl({ windowOrigin, desktopServerUrl });
  const serverUrl = resolveServerUrl({ appUrl, apiBaseUrl: api.baseUrl, desktopServerUrl, target, fallback: placeholder });
  const commandSteps = inDesktop && !desktopState ? [] : connectCommands({ target, appUrl, slug, serverUrl, os });
  const selectedAgent = activeAgents.find(agent => agent.id === chosenAgentId) ?? activeAgents[0];

  const onlineSummary = onlineRuntimes.map(runtime => runtimeOptionLabel(runtime)).join(t("listSeparator"));
  const offlineSummary = runtimes.filter(runtime => !runtime.online)
    .map(runtime => runtimeOptionLabel(runtime)).join(t("listSeparator"));

  const stepPills: readonly { key: OnboardingStepKey; number: number; label: string; done: boolean }[] = [
    { key: "runtime", number: 1, label: t("guideStepRuntime"), done: runtimeDone },
    { key: "agent", number: 2, label: t("guideStepAgent"), done: agentDone },
    { key: "task", number: 3, label: t("guideStepTask"), done: taskDone },
  ];

  const compactHint = allDone
    ? t("guideCompactAllDone")
    : recommendedStep === "runtime"
      ? t("guideCompactNextRuntime")
      : recommendedStep === "agent"
        ? t("guideCompactNextAgent")
        : t("guideCompactNextTask");

  function copyCommand(index: number, command: string) {
    setCopiedIndex(index);
    void copy.copy(command);
  }

  return (
    <div
      role="group"
      aria-labelledby={titleId}
      className={`grid rounded-panel border border-divider bg-surface shadow-(--shadow-card) ${
        isCollapsed ? "min-h-12 items-center px-3.5 py-2" : "gap-3.5 p-4"
      }`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex min-w-0 flex-1 items-center gap-2.5 max-sm:basis-full">
          <h2 id={titleId} className={isCollapsed ? "sr-only" : "text-body font-semibold tracking-tight text-ink"}>
            {t("guideTitle")}
          </h2>
          <Badge tone={allDone ? "success" : "info"}>
            {t("guideProgress", { done: completedCount, total: 3 })}
          </Badge>
          {isCollapsed ? (
            <p className="min-w-0 truncate text-caption text-muted">{compactHint}</p>
          ) : (
            <div aria-hidden="true" className="h-1.5 w-24 overflow-hidden rounded-full bg-surface-subtle">
              <div
                className="h-full w-full origin-left rounded-full bg-action transition-transform duration-(--duration-sheet) ease-(--ease-out-quart) motion-reduce:transition-none"
                style={{ transform: `scaleX(${completedCount / 3})` }}
              />
            </div>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {isCollapsed && !allDone && recommendedStep === "runtime" && (
            <Button size="sm" onClick={openConnectDialog}>
              {t("guideCompactActionRuntime")}
            </Button>
          )}
          {isCollapsed && !allDone && recommendedStep === "agent" && canManage && (
            <Button
              size="sm"
              onClick={() => setAgentDialog({ type: "create", runtimeId: onlineRuntimes[0]?.id ?? runtimes[0]?.id })}
            >
              {t("agentCreate")}
            </Button>
          )}
          {isCollapsed && !allDone && recommendedStep === "task" && (
            <Button
              size="sm"
              onClick={() => {
                setSelectedStep("task");
                setCollapsed(wsId, false);
              }}
            >
              {t("guideCompactActionTask")}
            </Button>
          )}
          <Button variant="ghost" size="sm" aria-expanded={!isCollapsed} onClick={() => setCollapsed(wsId, !isCollapsed)}>
            {t(isCollapsed ? "guideExpand" : "guideCollapse")}
          </Button>
          {(!allDone || isCollapsed) && (
            <Button variant="ghost" size="sm" onClick={() => dismiss(wsId)}>
              {t(allDone ? "guideFinish" : "guideDismiss")}
            </Button>
          )}
        </div>
      </div>

      {!isCollapsed && (
        <div className="grid gap-3.5">
          {allDone && (
            <Callout tone="success">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="grid gap-0.5">
                  <p className="font-semibold text-ink">{t("guideAllDoneTitle")}</p>
                  <p className="text-caption text-muted">{t("guideAllDoneBody")}</p>
                </div>
                <Button size="sm" onClick={() => dismiss(wsId)}>{t("guideFinish")}</Button>
              </div>
            </Callout>
          )}

          <div role="group" aria-label={t("guideStepsLabel")} className="grid gap-2 sm:grid-cols-3">
            {stepPills.map((pill) => {
              const active = selectedStep === pill.key;
              return (
                <button
                  key={pill.key}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setSelectedStep(pill.key)}
                  className={`flex cursor-pointer items-center gap-2.5 rounded-control border px-3 py-2 text-left text-control font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                    active
                      ? "border-action bg-info-surface/60 text-ink"
                      : "border-divider bg-surface-subtle/40 text-muted hover:border-border-strong hover:text-ink"
                  }`}
                >
                  <span
                    aria-hidden="true"
                    className={`inline-flex size-5 shrink-0 items-center justify-center rounded-full text-dense font-semibold ${
                      pill.done
                        ? "bg-success-surface text-success-ink"
                        : active
                          ? "bg-action text-on-action"
                          : "bg-surface text-muted"
                    }`}
                  >
                    {pill.done ? <CheckIcon /> : pill.number}
                  </span>
                  <span className="truncate">{pill.label}</span>
                </button>
              );
            })}
          </div>

          {selectedStep === "runtime" && (
            <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/35 p-3.5">
              {inDesktop && (
                <Callout tone={desktopDaemonStatus === "error" ? "warning" : "info"}>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span>{t("runtimeDesktopBuiltInNotice")}</span>
                      {desktopDaemonStatus && (
                        <Badge tone={desktopDaemonStatus === "running" ? "success" : desktopDaemonStatus === "error" ? "danger" : "neutral"}>
                          {t(
                            desktopDaemonStatus === "running"
                              ? "desktopDaemonRunning"
                              : desktopDaemonStatus === "starting"
                                ? "desktopDaemonStarting"
                                : desktopDaemonStatus === "waiting_auth"
                                  ? "desktopDaemonWaitingAuth"
                                  : desktopDaemonStatus === "error"
                                    ? "desktopDaemonError"
                                    : "desktopDaemonStopped",
                          )}
                        </Badge>
                      )}
                    </div>
                    <NavigationLink href={paths.settingsDesktop(slug)}>
                      {t("runtimeDesktopOpenSettings")}
                    </NavigationLink>
                  </div>
                </Callout>
              )}
              {(() => {
                const cliSetupBlock = (
                  <div className="grid gap-3">
                    <p className="text-caption leading-relaxed text-muted">{t("guideRuntimeBody")}</p>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <div role="group" aria-label={t("runtimeConnectTarget")} className="flex flex-wrap gap-1.5">
                          {targets.map(([value, labelKey]) => (
                            <Button
                              key={value}
                              size="sm"
                              variant={target === value ? "primary" : "ghost"}
                              aria-pressed={target === value}
                              onClick={() => { setTarget(value); setCopiedIndex(undefined); copy.reset(); }}
                            >
                              {t(labelKey)}
                            </Button>
                          ))}
                        </div>
                        <div role="group" aria-label={t("runtimeConnectOs")} className="flex flex-wrap gap-1 rounded-control border border-divider bg-canvas p-0.5">
                          {osOptions.map(([value, labelKey]) => (
                            <Button
                              key={value}
                              size="sm"
                              variant={os === value ? "secondary" : "ghost"}
                              aria-pressed={os === value}
                              onClick={() => { setOsOverride(value); setCopiedIndex(undefined); copy.reset(); }}
                            >
                              {t(labelKey)}
                            </Button>
                          ))}
                        </div>
                      </div>
                      {!inDesktop && (
                        <a
                          href={desktopReleasesUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex min-h-7 items-center rounded-control border border-divider bg-surface px-2.5 py-1 text-caption font-medium text-muted transition-colors hover:border-border-strong hover:text-ink"
                        >
                          {t("runtimeDownloadDesktop")}
                        </a>
                      )}
                    </div>
                    <div className="grid gap-2">
                      {commandSteps.map((step, index) => (
                        <div key={step.kind} className="grid gap-1.5">
                          <p className="text-caption text-muted">
                            {index + 1}. <GuideCommandHint step={step} os={os} placeholder={placeholder} slug={slug} />
                          </p>
                          <div className="flex flex-wrap items-center gap-2">
                            <code className="min-w-0 flex-1 rounded-control border border-divider bg-canvas px-3 py-2 text-caption wrap-anywhere select-all">
                              {step.command}
                            </code>
                            <Button
                              variant="secondary"
                              size="sm"
                              aria-label={t("runtimeCopyCommand", { number: index + 1 })}
                              onClick={() => copyCommand(index, step.command)}
                            >
                              {copiedIndex === index && copy.status === "copied" ? t("runtimeCommandCopied") : t("copy")}
                            </Button>
                          </div>
                          {copiedIndex === index && copy.status === "failed" && (
                            <Callout tone="warning" role="alert">{t("runtimeCopyFailed")}</Callout>
                          )}
                        </div>
                      ))}
                    </div>
                  </div>
                );
                return inDesktop && desktopDaemonStatus === "running" ? (
                  <details className="rounded-control border border-divider bg-surface px-3 py-2">
                    <summary className="cursor-pointer text-caption font-medium text-muted hover:text-ink">
                      {t("runtimeConnectOther")}
                    </summary>
                    <div className="mt-2.5 border-t border-divider pt-2.5">
                      {cliSetupBlock}
                    </div>
                  </details>
                ) : cliSetupBlock;
              })()}
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider/80 pt-2.5">
                {onlineRuntimes.length > 0 ? (
                  <>
                    <Badge tone="success">
                      <StatusDot tone="online" />
                      {t("guideRuntimeConnected", { summary: onlineSummary })}
                    </Badge>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button variant="ghost" size="sm" onClick={openConnectDialog}>
                        {t("guideOpenConnectDialog")}
                      </Button>
                      <Button size="sm" onClick={() => setSelectedStep("agent")}>
                        {t("guideNextAgent")}
                      </Button>
                    </div>
                  </>
                ) : runtimes.length > 0 ? (
                  <>
                    <Badge tone="neutral">
                      <StatusDot tone="offline" />
                      {t("guideRuntimeOffline", { summary: offlineSummary })}
                    </Badge>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button variant="secondary" size="sm" onClick={openConnectDialog}>
                        {t("guideOpenConnectDialog")}
                      </Button>
                      <Button size="sm" onClick={() => setSelectedStep("agent")}>
                        {t("guideNextAgent")}
                      </Button>
                    </div>
                  </>
                ) : (
                  <>
                    <span className="inline-flex items-center gap-2 text-caption text-muted">
                      <StatusDot tone="offline" />
                      {t("guideRuntimeWaiting")}
                    </span>
                    <Button variant="secondary" size="sm" onClick={openConnectDialog}>
                      {t("guideOpenConnectDialog")}
                    </Button>
                  </>
                )}
              </div>
            </div>
          )}

          {selectedStep === "agent" && (
            <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/35 p-3.5">
              <p className="text-caption leading-relaxed text-muted">{t("guideAgentBody")}</p>
              <div className="flex flex-wrap items-center gap-2">
                {onlineRuntimes.length > 0 ? (
                  <Badge tone="success">
                    <StatusDot tone="online" />
                    {t("guideAgentRuntimeReady", { summary: onlineSummary })}
                  </Badge>
                ) : runtimes.length > 0 ? (
                  <Badge tone="neutral">
                    <StatusDot tone="offline" />
                    {t("guideRuntimeOffline", { summary: offlineSummary })}
                  </Badge>
                ) : (
                  <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
                    <span>{t("guideAgentNoRuntimeHint")}</span>
                    <Button variant="ghost" size="sm" onClick={() => setSelectedStep("runtime")}>
                      {t("guideBackToRuntime")}
                    </Button>
                  </div>
                )}
              </div>

              {canManage ? (
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    onClick={() => setAgentDialog({ type: "create", runtimeId: onlineRuntimes[0]?.id ?? runtimes[0]?.id })}
                  >
                    {t("agentCreate")}
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={onlineRuntimes.length === 0}
                    onClick={() => setAgentDialog({ type: "generate" })}
                  >
                    {t("agentGenerate")}
                  </Button>
                </div>
              ) : (
                <p className="text-caption text-muted">{t("guideAgentMemberHint")}</p>
              )}

              {activeAgents.length > 0 && (
                <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider/80 pt-2.5">
                  <div className="flex flex-wrap items-center gap-1.5 text-caption">
                    <span className="text-muted">{t("guideCreatedAgents")}</span>
                    {activeAgents.map((agent) => (
                      <span
                        key={agent.id}
                        className="inline-flex items-center gap-1.5 rounded-full border border-divider bg-surface px-2.5 py-0.5 font-medium text-ink"
                      >
                        <Avatar kind="agent" size="xs" name={agent.name} avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff} />
                        {agent.name}
                      </span>
                    ))}
                  </div>
                  <Button variant="ghost" size="sm" onClick={() => setSelectedStep("task")}>
                    {t("guideNextTask")}
                  </Button>
                </div>
              )}
            </div>
          )}

          {selectedStep === "task" && (
            <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/35 p-3.5">
              <p className="text-caption leading-relaxed text-muted">{t("guideTaskBody")}</p>
              {!selectedAgent ? (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="text-caption text-muted">{t("guideTaskNeedAgent")}</p>
                  <Button size="sm" onClick={() => setSelectedStep("agent")}>{t("guideBackToAgent")}</Button>
                </div>
              ) : (
                <>
                  {activeAgents.length > 1 ? (
                    <div className="max-w-xs">
                      <Field label={t("guideTaskAgentLabel")}>
                        {(props) => (
                          <Select {...props} value={selectedAgent.id} onChange={(event) => setChosenAgentId(event.currentTarget.value)}>
                            {activeAgents.map((agent) => (
                              <option key={agent.id} value={agent.id}>{agent.name}</option>
                            ))}
                          </Select>
                        )}
                      </Field>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-center gap-2 text-caption">
                      <span className="text-muted">{t("guideTaskTargetAgent")}</span>
                      <span className="inline-flex items-center gap-1.5 rounded-full border border-divider bg-surface px-2.5 py-0.5 font-medium text-ink">
                        <Avatar kind="agent" size="xs" name={selectedAgent.name} avatar={selectedAgent.avatar} seed={selectedAgent.id} isChiefOfStaff={selectedAgent.isChiefOfStaff} />
                        {selectedAgent.name}
                      </span>
                    </div>
                  )}

                  <div className="flex flex-wrap items-center gap-2">
                    {starterTodoIssue && (
                      <Button
                        size="sm"
                        loading={assigningIssue}
                        onClick={() => { void onAssignIssue(starterTodoIssue.id, selectedAgent.id); }}
                      >
                        {t("guideAssignStarter", { identifier: starterTodoIssue.identifier, agent: selectedAgent.name })}
                      </Button>
                    )}
                    <Button
                      variant={starterTodoIssue ? "secondary" : "primary"}
                      size="sm"
                      disabled={assigningIssue}
                      onClick={() => onOpenSampleTask(selectedAgent.id)}
                    >
                      {t("guideCreateSampleTask", { agent: selectedAgent.name })}
                    </Button>
                    {taskDone && (
                      <Badge tone="success">
                        <CheckIcon />
                        {t("guideTaskDispatched")}
                      </Badge>
                    )}
                  </div>

                  {starterTodoIssue && (
                    <p className="text-caption text-muted">{t("guideAssignStarterHint", { title: starterTodoIssue.title })}</p>
                  )}
                  {assignError && <Callout tone="warning" role="alert">{assignError}</Callout>}
                </>
              )}
            </div>
          )}
        </div>
      )}

      {connectKnownOnline && (
        <ConnectRuntimeDialog knownOnline={connectKnownOnline} onClose={() => setConnectKnownOnline(undefined)} />
      )}
      {canManage && agentDialog?.type === "generate" && (
        <GenerateAgentDialog
          runtimes={onlineRuntimes}
          onClose={() => setAgentDialog(undefined)}
          onCreated={(agent) => { setAgentDialog(undefined); push(paths.agent(slug, agent.id)); }}
          onMoreSettings={({ draft, runtimeId, skillIds }) => setAgentDialog({ type: "create", draft, runtimeId, skillIds })}
        />
      )}
      {canManage && agentDialog?.type === "create" && (
        <CreateAgentWizard
          runtimes={runtimes}
          draft={agentDialog.draft}
          draftRuntimeId={agentDialog.runtimeId}
          initialSkillIds={agentDialog.skillIds}
          onCreated={agentDialog.draft ? builderStorage.clear : undefined}
          onClose={() => setAgentDialog(undefined)}
          onOpen={(id) => push(paths.agent(slug, id))}
        />
      )}
    </div>
  );
}

function GuideCommandHint({ step, os, placeholder, slug }: {
  step: ConnectStep;
  os: ConnectOS;
  placeholder: string;
  slug: string;
}) {
  const hasPlaceholder = step.command.includes(placeholder);
  switch (step.kind) {
    case "install":
      if (os === "windows") {
        return hasPlaceholder ? t("runtimeStepInstallWindowsPlaceholder", { placeholder }) : t("runtimeStepInstallWindows");
      }
      return hasPlaceholder ? t("runtimeStepInstallPlaceholder", { placeholder }) : t("runtimeStepInstall");
    case "setup":
      return hasPlaceholder
        ? t("runtimeStepSetupServerUrl", { placeholder, default: defaultServerUrl })
        : t("runtimeStepSetup");
    case "setupToken":
      return (
        <>
          {hasPlaceholder ? t("runtimeStepSetupToken", { placeholder }) : t("runtimeStepSetupTokenReady")}{" "}
          <NavigationLink href={paths.settingsTokens(slug)}>{t("runtimeStepLoginTokenLink")}</NavigationLink>
        </>
      );
  }
}
