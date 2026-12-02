"use client";

import {
  agentsQueryOptions,
  cliKindLabel,
  generateClientOpId,
  issueSearchQueryOptions,
  membersQueryOptions,
  projectsQueryOptions,
  skillsQueryOptions,
  useSquads,
  workflowsQueryOptions,
  type Agent,
  type ChatBusyAction,
  type ChatDraftScope,
  type ChatVisibility,
  type Member,
  type Run,
  type Runtime,
  type SendChatMessageInput,
} from "@baton/core";
import { Badge, Button, Callout, CloseIcon, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, type Ref } from "react";
import { agentName } from "../shared/actor-options";
import { errorDescriber } from "../shared/error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useChatDraftStore } from "./chat-draft-store";
import { findById, findMember } from "../shared/actor-directory";
import { useAgentWorkload } from "../shared/agent-workload";
import {
  DEFAULT_MENTION_GROUP_ORDER,
  detectComposerTrigger,
  formatMentionMarkdown,
  groupMentionOptions,
  UnifiedComposerPopover,
  type ComposerTrigger,
  type SkillSlashOption,
  type UnifiedMentionOption,
} from "../shared/unified-composer-popover";
import { VoiceDictationButton } from "../shared/voice-dictation-button";

export type ChatExecutorStatus = "loading" | "error" | "unbound" | "ready";

export interface ChatExecutorContext {
  agentsPending?: boolean;
  agentsError?: boolean;
  runtimesPending?: boolean;
  runtimesError?: boolean;
  membersPending?: boolean;
  membersError?: boolean;
  membersTruncated?: boolean;
  currentUser?: { id: string; name: string };
}

export interface ChatExecutorInfo {
  status: ChatExecutorStatus;
  canProceed: boolean;
  hasRuntime: boolean;
  runtimeOnline: boolean | null;
  machineName: string | null;
  ownerName: string | null;
  badgeText: string;
  disclosureText: string;
  gateHint?: string;
}

export function describeChatExecutor(
  agent: Agent | undefined,
  runtimes: readonly Runtime[] | undefined,
  members: readonly Member[] | undefined,
  context: ChatExecutorContext = {},
  visibility: ChatVisibility = "private",
): ChatExecutorInfo {
  const isWorkspace = visibility === "workspace";
  if (!agent) {
    if (context.agentsPending) {
      return {
        status: "loading",
        canProceed: false,
        hasRuntime: false,
        runtimeOnline: null,
        machineName: null,
        ownerName: null,
        badgeText: t("chatExecutorLoading"),
        disclosureText: t("chatPrivacyNoticeLoading"),
        gateHint: t("chatExecutorGateLoading"),
      };
    }
    if (context.agentsError) {
      return {
        status: "error",
        canProceed: false,
        hasRuntime: false,
        runtimeOnline: null,
        machineName: null,
        ownerName: null,
        badgeText: t("chatExecutorLoadFailed"),
        disclosureText: t("chatPrivacyNoticeLoadFailed"),
        gateHint: t("chatExecutorGateFailed"),
      };
    }
    return {
      status: "unbound",
      canProceed: true,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorNoRuntime"),
      disclosureText: t(isWorkspace ? "chatWorkspaceNoticeNoRuntime" : "chatPrivacyNoticeNoRuntime"),
    };
  }

  if (!agent.runtimeId) {
    return {
      status: "unbound",
      canProceed: true,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorNoRuntime"),
      disclosureText: t(isWorkspace ? "chatWorkspaceNoticeNoRuntime" : "chatPrivacyNoticeNoRuntime"),
    };
  }

  if (context.runtimesPending || (!context.runtimesError && runtimes === undefined)) {
    return {
      status: "loading",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorLoading"),
      disclosureText: t("chatPrivacyNoticeLoading"),
      gateHint: t("chatExecutorGateLoading"),
    };
  }

  if (context.runtimesError) {
    return {
      status: "error",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorLoadFailed"),
      disclosureText: t("chatPrivacyNoticeLoadFailed"),
      gateHint: t("chatExecutorGateFailed"),
    };
  }

  const runtime = findById(runtimes, agent.runtimeId);
  if (!runtime) {
    return {
      status: "error",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorUnavailable"),
      disclosureText: t("chatPrivacyNoticeUnavailableRuntime"),
      gateHint: t("chatExecutorGateFailed"),
    };
  }

  const owner = findMember(members, runtime.ownerUserId);
  const currentUserOwner = context.currentUser?.id === runtime.ownerUserId ? context.currentUser : undefined;

  if (!owner && !currentUserOwner) {
    if (context.membersPending || (!context.membersError && members === undefined)) {
      return {
        status: "loading",
        canProceed: false,
        hasRuntime: true,
        runtimeOnline: runtime.online,
        machineName: runtime.machineName,
        ownerName: null,
        badgeText: t("chatExecutorLoading"),
        disclosureText: t("chatPrivacyNoticeLoading"),
        gateHint: t("chatExecutorGateLoading"),
      };
    }
    if (context.membersError) {
      return {
        status: "error",
        canProceed: false,
        hasRuntime: true,
        runtimeOnline: runtime.online,
        machineName: runtime.machineName,
        ownerName: null,
        badgeText: t("chatExecutorLoadFailed"),
        disclosureText: t("chatPrivacyNoticeLoadFailed"),
        gateHint: t("chatExecutorGateFailed"),
      };
    }
  }

  const ownerName = owner?.name
    ?? currentUserOwner?.name
    ?? (context.membersTruncated ? t("chatExecutorOtherMember") : t("chatExecutorUnknownOwner"));

  return {
    status: "ready",
    canProceed: true,
    hasRuntime: true,
    runtimeOnline: runtime.online,
    machineName: runtime.machineName,
    ownerName,
    badgeText: t("chatExecutorBadge", { machine: runtime.machineName, owner: ownerName }),
    disclosureText: t(isWorkspace ? "chatWorkspaceNotice" : "chatPrivacyNotice", {
      machine: runtime.machineName,
      owner: ownerName,
    }),
  };
}

export const chatErrorMessage = errorDescriber({
  chat_archived: "chatErrorArchived",
  busy_runs_require_action: "chatErrorBusyRequiresAction",
  run_not_steerable: "chatErrorNotSteerable",
  busy_run_state_changed: "chatErrorStateChanged",
  client_op_conflict: "chatErrorClientOpConflict",
  agent_already_archived: "errorAgentAlreadyArchived",
});

export interface ChatComposerHandle {
  focusInput: () => void;
  setPromptAndFocus: (prompt: string) => void;
}

export function ChatComposer({
  draftScope,
  composerRef,
  knownVoiceTerms: externalVoiceTerms,
  compact = false,
  chatArchived,
  agentArchived,
  executorBlocked = false,
  executorBlockedTone = "info",
  executorBlockedMessage,
  executorNotice,
  suggestions = [],
  activeRun,
  agents: externalAgents,
  runtimes: externalRuntimes,
  selectedAgentId,
  switchingAgent = false,
  onSelectAgent,
  sending,
  restoringChat,
  autoMode = false,
  autoModePending = false,
  onToggleAutoMode,
  error,
  onSend,
  onRestoreChat,
}: {
  draftScope: ChatDraftScope;
  composerRef?: Ref<ChatComposerHandle>;
  knownVoiceTerms?: readonly string[];
  /** Tighter spacing for narrow surfaces such as the quick-chat drawer. */
  compact?: boolean;
  chatArchived: boolean;
  agentArchived: boolean;
  executorBlocked?: boolean;
  executorBlockedTone?: "info" | "warning";
  executorBlockedMessage?: string;
  /** Non-blocking executor hint shown beside the send button, e.g. the agent has no runtime yet. */
  executorNotice?: string;
  /** Opening prompts that only fill an empty composer; they never send on their own. */
  suggestions?: readonly string[];
  activeRun: Run | null;
  agents?: readonly Agent[];
  runtimes?: readonly Runtime[];
  selectedAgentId?: string;
  switchingAgent?: boolean;
  onSelectAgent?: (agentId: string) => void;
  sending: boolean;
  restoringChat: boolean;
  autoMode?: boolean;
  autoModePending?: boolean;
  onToggleAutoMode?: () => void;
  error?: string;
  onSend: (input: SendChatMessageInput) => Promise<boolean>;
  onRestoreChat: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const draft = useChatDraftStore(draftScope, state => state.draft);
  const recoveryNotice = useChatDraftStore(draftScope, state => state.recoveryNotice);
  const setDraft = useChatDraftStore(draftScope, state => state.setDraft);
  const clearDraft = useChatDraftStore(draftScope, state => state.clearDraft);
  const dismissRecoveryNotice = useChatDraftStore(draftScope, state => state.dismissRecoveryNotice);

  const [validationError, setValidationError] = useState<string>();
  const [busyPreference, setBusyPreference] = useState<{ runId: string; mode: ChatBusyAction }>();
  const [trigger, setTrigger] = useState<ComposerTrigger>();
  const [activeIndexRaw, setActiveIndexRaw] = useState(0);
  const [selectedSkill, setSelectedSkill] = useState<SkillSlashOption>();
  const [selectedProjectId, setSelectedProjectId] = useState<string>();
  const [selectedProjectName, setSelectedProjectName] = useState<string>();
  const [projectMenuOpen, setProjectMenuOpen] = useState(false);

  const pendingOpIdRef = useRef<string | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const composingRef = useRef(false);
  const pendingDictationRef = useRef<string[]>([]);
  const selectionRef = useRef({ start: draft.length, end: draft.length });
  const restoreCaretRef = useRef(false);
  const composerId = useId();
  const listId = useId();
  const errorId = useId();
  const displayError = validationError ?? error;

  useImperativeHandle(composerRef, () => ({
    focusInput: () => {
      textareaRef.current?.focus();
    },
    setPromptAndFocus: (prompt: string) => {
      draftRef.current = prompt;
      selectionRef.current = { start: prompt.length, end: prompt.length };
      restoreCaretRef.current = true;
      pendingOpIdRef.current = null;
      setTrigger(undefined);
      setProjectMenuOpen(false);
      setDraft(prompt);
      setValidationError(undefined);
      textareaRef.current?.focus();
    },
  }));

  useEffect(() => {
    pendingOpIdRef.current = null;
  }, [draftScope.userId, draftScope.workspaceId, draftScope.chatId, draft, selectedSkill?.name, selectedProjectId, selectedAgentId]);

  useEffect(() => {
    setSelectedSkill(undefined);
    setSelectedProjectId(undefined);
    setSelectedProjectName(undefined);
    setProjectMenuOpen(false);
    setTrigger(undefined);
  }, [draftScope.workspaceId, draftScope.chatId]);

  useEffect(() => {
    const element = textareaRef.current;
    if (!element) return;
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, 220)}px`;
  }, [draft]);

  useLayoutEffect(() => {
    if (!restoreCaretRef.current) return;
    restoreCaretRef.current = false;
    textareaRef.current?.setSelectionRange(selectionRef.current.start, selectionRef.current.end);
  });

  const readOnly = chatArchived || agentArchived;
  const canSend = !readOnly && !executorBlocked;
  const isBusy = activeRun !== null && (activeRun.status === "claimed" || activeRun.status === "running");
  const isSameAgentActiveRun = !selectedAgentId || activeRun?.agentId === selectedAgentId;
  const isSteerable = activeRun !== null && activeRun.status === "running" && activeRun.steerable && isSameAgentActiveRun;
  const selectedMode: ChatBusyAction = isSteerable
    ? (busyPreference?.runId === activeRun.id ? busyPreference.mode : "steer")
    : "queue";

  const startableAgents = useMemo(
    () => (externalAgents ?? [])
      .filter(item => item.archivedAt === null)
      .sort((a, b) => Number(b.isChiefOfStaff) - Number(a.isChiefOfStaff)),
    [externalAgents],
  );
  const currentSelectedAgent = selectedAgentId ? findById(externalAgents, selectedAgentId) : undefined;
  const currentInStartable = Boolean(selectedAgentId && startableAgents.some(item => item.id === selectedAgentId));
  const showAgentSwitcher = Boolean(selectedAgentId && (startableAgents.length > 0 || currentSelectedAgent));
  const canSwitchAgent = Boolean(
    !chatArchived
      && onSelectAgent
      && (currentInStartable ? startableAgents.length > 1 : startableAgents.length > 0),
  );
  const agentSwitcherDisabled = !canSwitchAgent || sending || switchingAgent;

  const mentionActive = !readOnly && !sending && trigger?.kind === "mention";
  const skillActive = !readOnly && !sending && trigger?.kind === "skill";
  const mentionTerm = trigger?.kind === "mention" ? trigger.term : "";
  const skillTerm = trigger?.kind === "skill" ? trigger.term : "";

  const agentsQuery = useQuery({ ...agentsQueryOptions(api, workspace.id), enabled: mentionActive });
  const workloadMap = useAgentWorkload(mentionActive);
  const squadsQuery = useSquads(api, workspace.id, { enabled: mentionActive });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: mentionActive });
  const issuesQuery = useQuery({ ...issueSearchQueryOptions(api, workspace.id, mentionTerm, 8), enabled: mentionActive });
  const projectsQuery = useQuery({ ...projectsQueryOptions(api, workspace.id), enabled: mentionActive || projectMenuOpen });
  const workflowsQuery = useQuery({ ...workflowsQueryOptions(api, workspace.id), enabled: mentionActive });
  const skillsQuery = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: skillActive });

  const knownVoiceTerms = useMemo(() => {
    const names: string[] = [...(externalVoiceTerms ?? [])];
    for (const agent of agentsQuery.data?.agents ?? []) {
      if (!agent.archivedAt) names.push(agent.name);
    }
    for (const squad of squadsQuery.data?.squads ?? []) {
      if (!squad.archivedAt) names.push(squad.name);
    }
    for (const member of membersQuery.data?.members ?? []) names.push(member.name);
    for (const project of projectsQuery.data?.projects ?? []) names.push(project.name);
    for (const workflow of workflowsQuery.data?.workflows ?? []) names.push(workflow.name);
    return names;
  }, [
    externalVoiceTerms,
    agentsQuery.data?.agents,
    squadsQuery.data?.squads,
    membersQuery.data?.members,
    projectsQuery.data?.projects,
    workflowsQuery.data?.workflows,
  ]);

  const rawMentionOptions: UnifiedMentionOption[] = [];
  if (mentionActive) {
    const term = mentionTerm.toLowerCase();
    const activeAgents = (agentsQuery.data?.agents ?? [])
      .filter(agent => !agent.archivedAt)
      .sort((a, b) => Number(b.isChiefOfStaff) - Number(a.isChiefOfStaff));
    for (const agent of activeAgents) {
      if (agent.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({
          type: "agent",
          id: agent.id,
          name: agent.name,
          workload: workloadMap.get(agent.id),
          isChiefOfStaff: agent.isChiefOfStaff,
        });
      }
    }
    const activeAgentIds = new Set(activeAgents.map(agent => agent.id));
    for (const squad of squadsQuery.data?.squads ?? []) {
      if (!squad.archivedAt && activeAgentIds.has(squad.leaderAgentId) && squad.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({ type: "squad", id: squad.id, name: squad.name });
      }
    }
    for (const member of membersQuery.data?.members ?? []) {
      if (member.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({ type: "member", id: member.userId, name: member.name });
      }
    }
    for (const issue of issuesQuery.data?.issues ?? []) {
      if (issue.identifier.toLowerCase().includes(term) || issue.title.toLowerCase().includes(term)) {
        rawMentionOptions.push({
          type: "issue",
          id: issue.id,
          name: issue.title,
          secondary: issue.identifier,
          insertLabel: `${issue.identifier} ${issue.title}`,
        });
      }
    }
    for (const project of projectsQuery.data?.projects ?? []) {
      if (project.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({ type: "project", id: project.id, name: project.name });
      }
    }
    for (const workflow of workflowsQuery.data?.workflows ?? []) {
      if (workflow.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({ type: "workflow", id: workflow.id, name: workflow.name });
      }
    }
  }
  const { flat: mentionOptions } = groupMentionOptions(rawMentionOptions, DEFAULT_MENTION_GROUP_ORDER);

  const skillOptions: SkillSlashOption[] = skillActive
    ? (skillsQuery.data?.skills ?? [])
      .filter(skill => {
        const term = skillTerm.toLowerCase();
        return skill.name.toLowerCase().includes(term) || skill.description.toLowerCase().includes(term);
      })
      .map(skill => ({ id: skill.id, name: skill.name, description: skill.description }))
    : [];

  const popoverCount = mentionActive ? mentionOptions.length : skillActive ? skillOptions.length : 0;
  const popoverOpen = (mentionActive && mentionOptions.length > 0) || skillActive;
  const activeIndex = popoverCount > 0 ? Math.min(activeIndexRaw, popoverCount - 1) : 0;

  function captureTrigger(control: HTMLTextAreaElement, detect: boolean) {
    const start = control.selectionStart ?? control.value.length;
    const end = control.selectionEnd ?? control.value.length;
    selectionRef.current = { start, end };
    if (!detect) {
      setTrigger(previous => (start === end && end === previous?.end ? previous : undefined));
      return;
    }
    const nextTrigger = detectComposerTrigger(control.value, start, end, { allowSkill: true });
    setTrigger(nextTrigger);
    setActiveIndexRaw(0);
  }

  function replaceRange(replacement: string, range: { start: number; end: number }) {
    const next = draft.slice(0, range.start) + replacement + draft.slice(range.end);
    const caret = range.start + replacement.length;
    selectionRef.current = { start: caret, end: caret };
    restoreCaretRef.current = true;
    pendingOpIdRef.current = null;
    setDraft(next);
    if (validationError) setValidationError(undefined);
  }

  function selectMention(option: UnifiedMentionOption) {
    if (trigger?.kind !== "mention") return;
    replaceRange(formatMentionMarkdown(option), trigger);
    setTrigger(undefined);
    textareaRef.current?.focus();
  }

  function selectSkill(skill: SkillSlashOption) {
    if (trigger?.kind !== "skill") return;
    replaceRange("", trigger);
    setSelectedSkill(skill);
    setTrigger(undefined);
    textareaRef.current?.focus();
  }

  function insertTriggerChar(char: "@" | "/") {
    if (readOnly || sending) return;
    const element = textareaRef.current;
    const start = element?.selectionStart ?? draft.length;
    const end = element?.selectionEnd ?? draft.length;
    const before = draft.slice(0, start);
    const needsSpace = before.length > 0 && !/\s$/u.test(before);
    const insertion = needsSpace ? ` ${char}` : char;
    const next = before + insertion + draft.slice(end);
    const caret = start + insertion.length;
    selectionRef.current = { start: caret, end: caret };
    restoreCaretRef.current = true;
    pendingOpIdRef.current = null;
    setDraft(next);
    setProjectMenuOpen(false);
    setTrigger({ kind: char === "@" ? "mention" : "skill", start: caret - 1, end: caret, term: "" });
    setActiveIndexRaw(0);
    element?.focus();
  }

  function applyVoiceChunk(chunk: string) {
    if (readOnly || sending) return;
    const trimmed = chunk.trim();
    if (!trimmed) return;
    const current = draftRef.current;
    const element = textareaRef.current;
    const start = element?.selectionStart ?? current.length;
    const end = element?.selectionEnd ?? current.length;
    const before = current.slice(0, start);
    const needsSpace = before.length > 0 && !/\s$/u.test(before);
    const insertion = needsSpace ? ` ${trimmed}` : trimmed;
    const next = before + insertion + current.slice(end);
    const caret = start + insertion.length;
    draftRef.current = next;
    selectionRef.current = { start: caret, end: caret };
    restoreCaretRef.current = true;
    pendingOpIdRef.current = null;
    setTrigger(undefined);
    setProjectMenuOpen(false);
    setDraft(next);
    if (validationError) setValidationError(undefined);
    element?.focus();
  }

  function handleVoiceTranscript(dictated: string) {
    const trimmed = dictated.trim();
    if (!trimmed) return;
    if (composingRef.current) {
      pendingDictationRef.current.push(trimmed);
      return;
    }
    applyVoiceChunk(trimmed);
  }

  async function submit() {
    if (!canSend || sending) return;
    if (!draft.trim()) {
      setValidationError(t("chatBodyRequired"));
      return;
    }
    setValidationError(undefined);
    setTrigger(undefined);
    setProjectMenuOpen(false);
    const body = draft;
    const opId = pendingOpIdRef.current ?? generateClientOpId();
    pendingOpIdRef.current = opId;

    const extras: Pick<SendChatMessageInput, "skill_slug" | "context_project_id" | "agentId"> = {
      ...(selectedSkill ? { skill_slug: selectedSkill.name } : {}),
      ...(selectedProjectId ? { context_project_id: selectedProjectId } : {}),
      ...(selectedAgentId ? { agentId: selectedAgentId } : {}),
    };

    const input: SendChatMessageInput = isBusy
      ? (selectedMode === "steer" && isSteerable
        ? { body, client_op_id: opId, busy_action: "steer", target_run_id: activeRun.id, ...extras }
        : { body, client_op_id: opId, busy_action: "queue", ...extras })
      : { body, client_op_id: opId, ...extras };

    const succeeded = await onSend(input);
    if (succeeded) {
      pendingOpIdRef.current = null;
      setSelectedSkill(undefined);
      clearDraft();
    }
  }

  return (
    <section className={compact
      ? "grid w-full min-w-0 gap-2.5 px-3 py-2.5"
      : "mx-auto grid w-full max-w-3xl min-w-0 gap-3 px-4 py-3 md:px-6"}>
      {chatArchived && (
        <Callout tone="warning" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>{t("chatArchivedBanner")}</span>
            <Button variant="ghost" loading={restoringChat} onClick={onRestoreChat}>
              {t("chatRestore")}
            </Button>
          </div>
        </Callout>
      )}
      {agentArchived && (
        <Callout tone="warning" role="status">
          {t("chatAgentArchivedBanner")}
        </Callout>
      )}
      {!readOnly && executorBlocked && executorBlockedMessage && (
        <Callout tone={executorBlockedTone} role={executorBlockedTone === "warning" ? "alert" : "status"}>
          {executorBlockedMessage}
        </Callout>
      )}
      {recoveryNotice && (
        <Callout tone="info" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>
              {t(recoveryNotice === "merged" ? "chatDraftRecoveredMergedNotice" : "chatDraftRecoveredNotice")}
            </span>
            <Button variant="ghost" onClick={dismissRecoveryNotice}>
              {t("chatDraftDismissNotice")}
            </Button>
          </div>
        </Callout>
      )}

      <form
        className="grid min-w-0 gap-2.5"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        {canSend && !draft && suggestions.length > 0 && (
          <div role="group" aria-label={t("chatSuggestionsLabel")} className="flex flex-wrap gap-2">
            {suggestions.map(suggestion => (
              <Button
                key={suggestion}
                variant="ghost"
                className="min-h-8 rounded-full border border-divider bg-canvas/60 px-3 py-1 text-caption hover:border-action/40 hover:bg-info-surface/60"
                onClick={() => {
                  setDraft(suggestion);
                  textareaRef.current?.focus();
                }}
              >
                {suggestion}
              </Button>
            ))}
          </div>
        )}

        <div className={`relative grid min-w-0 gap-2 rounded-panel border p-2.5 transition-colors ${
          readOnly
            ? "border-divider bg-surface-subtle/60 opacity-80"
            : displayError
              ? "border-error bg-surface ring-1 ring-error/20"
              : "border-divider bg-canvas/50 focus-within:border-action focus-within:bg-surface focus-within:ring-2 focus-within:ring-action/15"
        }`}>
          {mentionActive && (
            <UnifiedComposerPopover
              mode="mention"
              id={listId}
              options={mentionOptions}
              activeIndex={activeIndex}
              onSelect={selectMention}
              placement="above"
            />
          )}
          {skillActive && (
            <UnifiedComposerPopover
              mode="skill"
              id={listId}
              skills={skillOptions}
              activeIndex={activeIndex}
              onSelect={selectSkill}
              open
              placement="above"
            />
          )}

          {(selectedSkill || selectedProjectId) && (
            <div className="flex flex-wrap items-center gap-1.5 px-1">
              {selectedSkill && (
                <Badge tone="info" className="gap-1">
                  <span className="font-mono" aria-label={t("composerSkillSelected", { name: selectedSkill.name })}>
                    /{selectedSkill.name}
                  </span>
                  <button
                    type="button"
                    aria-label={t("composerSkillRemove", { name: selectedSkill.name })}
                    className="inline-flex size-4 cursor-pointer items-center justify-center rounded-full hover:bg-surface/60"
                    onClick={() => setSelectedSkill(undefined)}
                  >
                    <CloseIcon />
                  </button>
                </Badge>
              )}
              {selectedProjectId && selectedProjectName && (
                <Badge tone="neutral" className="gap-1">
                  <span>{selectedProjectName}</span>
                  <button
                    type="button"
                    aria-label={t("composerProjectContextClear")}
                    className="inline-flex size-4 cursor-pointer items-center justify-center rounded-full hover:bg-surface/60"
                    onClick={() => {
                      setSelectedProjectId(undefined);
                      setSelectedProjectName(undefined);
                    }}
                  >
                    <CloseIcon />
                  </button>
                </Badge>
              )}
            </div>
          )}

          <label htmlFor={composerId} className="sr-only">{t("chatComposerLabel")}</label>
          <textarea
            id={composerId}
            ref={textareaRef}
            rows={2}
            value={draft}
            disabled={readOnly || sending}
            aria-invalid={displayError ? true : undefined}
            aria-describedby={displayError ? errorId : undefined}
            aria-autocomplete="list"
            aria-haspopup="listbox"
            aria-controls={popoverOpen ? listId : undefined}
            aria-activedescendant={popoverOpen && popoverCount > 0 ? `${listId}-${activeIndex}` : undefined}
            placeholder={t("chatComposerPlaceholder")}
            className="max-h-56 min-h-[3.25rem] w-full resize-none bg-transparent px-1.5 py-1 text-body text-ink placeholder:text-muted focus:outline-none disabled:cursor-not-allowed"
            onCompositionStart={() => {
              composingRef.current = true;
            }}
            onCompositionEnd={event => {
              composingRef.current = false;
              draftRef.current = event.currentTarget.value;
              if (pendingDictationRef.current.length > 0) {
                const combined = pendingDictationRef.current.splice(0).join(" ");
                const before = draftRef.current;
                const needsSpace = before.length > 0 && !/\s$/u.test(before);
                const next = before + (needsSpace ? ` ${combined}` : combined);
                draftRef.current = next;
                selectionRef.current = { start: next.length, end: next.length };
                restoreCaretRef.current = true;
                pendingOpIdRef.current = null;
                setDraft(next);
                if (validationError) setValidationError(undefined);
              }
            }}
            onChange={event => {
              pendingOpIdRef.current = null;
              draftRef.current = event.target.value;
              setDraft(event.target.value);
              if (validationError) setValidationError(undefined);
              captureTrigger(event.target, true);
            }}
            onSelect={event => captureTrigger(event.currentTarget, false)}
            onBlur={() => setTrigger(undefined)}
            onKeyDown={event => {
              if (event.nativeEvent.isComposing) return;
              if (trigger) {
                if (event.key === "Escape") {
                  event.preventDefault();
                  event.stopPropagation();
                  setTrigger(undefined);
                  return;
                }
                if (popoverCount > 0 && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
                  event.preventDefault();
                  const direction = event.key === "ArrowDown" ? 1 : -1;
                  setActiveIndexRaw((activeIndex + direction + popoverCount) % popoverCount);
                  return;
                }
                if (popoverCount > 0 && event.key === "Enter" && !event.metaKey && !event.ctrlKey && !event.shiftKey) {
                  event.preventDefault();
                  if (mentionActive) {
                    const option = mentionOptions[activeIndex];
                    if (option) selectMention(option);
                  } else if (skillActive) {
                    const skill = skillOptions[activeIndex];
                    if (skill) selectSkill(skill);
                  }
                  return;
                }
              }
              if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
                event.preventDefault();
                void submit();
              }
            }}
          />

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider/70 pt-2">
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              {showAgentSwitcher && selectedAgentId && (
                <div className="w-auto max-w-52 shrink-0">
                  <Select
                    data-testid="chat-agent-switcher"
                    aria-label={t("chatSwitchAgentLabel")}
                    className="h-7 w-auto! max-w-full truncate px-2 py-0.5 text-caption font-medium"
                    value={selectedAgentId}
                    disabled={agentSwitcherDisabled}
                    onChange={event => {
                      const next = event.target.value;
                      if (next && next !== selectedAgentId) {
                        onSelectAgent?.(next);
                      }
                    }}
                  >
                    {!currentInStartable && currentSelectedAgent && (
                      <option value={currentSelectedAgent.id} disabled>
                        {agentName(currentSelectedAgent.id, externalAgents)}
                      </option>
                    )}
                    {startableAgents.map(item => {
                      const rt = item.runtimeId ? findById(externalRuntimes, item.runtimeId) : undefined;
                      const optionLabel = rt?.cliKind ? `${item.name} · ${cliKindLabel(rt.cliKind)}` : item.name;
                      return (
                        <option key={item.id} value={item.id}>
                          {optionLabel}
                        </option>
                      );
                    })}
                  </Select>
                </div>
              )}
              {canSend && (
                <div className="relative flex items-center gap-1">
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={sending}
                    aria-label={t("composerTriggerMention")}
                    className="min-h-7 px-2 font-mono text-caption text-muted hover:text-ink"
                    onMouseDown={event => event.preventDefault()}
                    onClick={() => insertTriggerChar("@")}
                  >
                    @
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={sending}
                    aria-label={t("composerTriggerSkill")}
                    className="min-h-7 px-2 font-mono text-caption text-muted hover:text-ink"
                    onMouseDown={event => event.preventDefault()}
                    onClick={() => insertTriggerChar("/")}
                  >
                    /
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={sending}
                    aria-label={t("composerProjectContextLabel")}
                    aria-expanded={projectMenuOpen}
                    className="min-h-7 px-2 text-caption text-muted hover:text-ink"
                    onClick={() => {
                      setTrigger(undefined);
                      setProjectMenuOpen(prev => !prev);
                    }}
                  >
                    {selectedProjectName ?? t("composerProjectContextNone")}
                  </Button>
                  {onToggleAutoMode && (
                    <button
                      type="button"
                      aria-pressed={autoMode}
                      disabled={sending || autoModePending}
                      title={t(autoMode ? "chatAutoModeOnHint" : "chatAutoModeOffHint")}
                      onClick={onToggleAutoMode}
                      className={`inline-flex min-h-7 cursor-pointer items-center gap-1.5 rounded-full border px-2.5 text-caption font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-60 ${
                        autoMode
                          ? "border-action/50 bg-info-surface text-info-ink"
                          : "border-divider bg-surface text-muted hover:border-border-strong hover:text-ink"
                      }`}
                    >
                      <span
                        aria-hidden="true"
                        className={`size-1.5 rounded-full ${autoMode ? "bg-action" : "bg-muted/60"}`}
                      />
                      <span>{t(autoMode ? "chatAutoModeOn" : "chatAutoModeOff")}</span>
                    </button>
                  )}
                  <VoiceDictationButton
                    workspaceId={workspace.id}
                    knownTerms={knownVoiceTerms}
                    disabled={sending}
                    onTranscript={handleVoiceTranscript}
                  />
                  {projectMenuOpen && (
                    <ul
                      role="listbox"
                      aria-label={t("composerProjectContextLabel")}
                      className="absolute bottom-full left-0 z-20 mb-1.5 max-h-52 min-w-44 overflow-auto rounded-control border border-divider bg-surface p-1 shadow-(--shadow-popover)"
                    >
                      {selectedProjectId && (
                        <li
                          role="option"
                          aria-selected={false}
                          className="cursor-pointer rounded-control px-2.5 py-1.5 text-caption text-muted hover:bg-surface-subtle hover:text-ink"
                          onMouseDown={event => event.preventDefault()}
                          onClick={() => {
                            setSelectedProjectId(undefined);
                            setSelectedProjectName(undefined);
                            setProjectMenuOpen(false);
                          }}
                        >
                          {t("composerProjectContextClear")}
                        </li>
                      )}
                      {(projectsQuery.data?.projects ?? []).length === 0 ? (
                        <li role="presentation" className="px-2.5 py-1.5 text-caption text-muted">
                          {t("composerProjectContextEmpty")}
                        </li>
                      ) : (
                        (projectsQuery.data?.projects ?? []).map(project => (
                          <li
                            key={project.id}
                            role="option"
                            aria-selected={selectedProjectId === project.id}
                            className="cursor-pointer rounded-control px-2.5 py-1.5 text-caption text-ink hover:bg-surface-subtle aria-selected:bg-info-surface"
                            onMouseDown={event => event.preventDefault()}
                            onClick={() => {
                              setSelectedProjectId(project.id);
                              setSelectedProjectName(project.name);
                              setProjectMenuOpen(false);
                            }}
                          >
                            {project.name}
                          </li>
                        ))
                      )}
                    </ul>
                  )}
                </div>
              )}
              {!readOnly && isBusy ? (
                isSteerable ? (
                  <div
                    role="radiogroup"
                    aria-label={t("chatBusyModeLabel")}
                    className="inline-flex flex-wrap items-center gap-0.5 rounded-control border border-divider bg-surface-subtle p-0.5"
                  >
                    {(["steer", "queue"] as const).map(option => {
                      const checked = selectedMode === option;
                      return (
                        <label
                          key={option}
                          className={`inline-flex cursor-pointer items-center rounded-[0.275rem] px-2.5 py-1 text-caption font-medium transition-colors ${
                            checked ? "bg-surface text-ink shadow-(--shadow-card)" : "text-muted hover:text-ink"
                          }`}
                        >
                          <input
                            type="radio"
                            className="sr-only"
                            name={`chat-busy-mode-${draftScope.chatId}`}
                            value={option}
                            checked={checked}
                            disabled={sending}
                            onChange={() => setBusyPreference({ runId: activeRun.id, mode: option })}
                          />
                          <span>{t(option === "steer" ? "chatBusySteer" : "chatBusyQueue")}</span>
                        </label>
                      );
                    })}
                  </div>
                ) : (
                  <p role="status" className="text-caption text-muted">
                    {!isSameAgentActiveRun && activeRun && selectedAgentId
                      ? t("chatBusyOtherAgentQueueHint", {
                        activeAgent: agentName(activeRun.agentId, externalAgents),
                        nextAgent: agentName(selectedAgentId, externalAgents),
                      })
                      : t(activeRun?.status === "running" ? "chatBusyRunningQueueHint" : "chatBusyStartingHint")}
                  </p>
                )
              ) : canSend && executorNotice ? (
                <p role="status" className="text-caption text-muted">{executorNotice}</p>
              ) : canSend ? (
                <span className="hidden px-1 text-caption text-muted 2xl:inline">{t("chatSendShortcutHint")}</span>
              ) : null}
            </div>

            <Button type="submit" loading={sending} disabled={!canSend} className="ml-auto min-h-8 shrink-0 px-4 py-1.5 text-caption">
              {t("chatSend")}
            </Button>
          </div>
        </div>

        {displayError && (
          <p id={errorId} role="alert" className="text-caption text-error">{displayError}</p>
        )}
      </form>
    </section>
  );
}
