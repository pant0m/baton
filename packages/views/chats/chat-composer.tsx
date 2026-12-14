"use client";

import {
  agentsQueryOptions,
  generateClientOpId,
  issueSearchQueryOptions,
  membersQueryOptions,
  projectsQueryOptions,
  skillsQueryOptions,
  useSquads,
  docsQueryOptions, workflowsQueryOptions,
  type Agent,
  type AgentWorkload,
  type Attachment,
  type ChatBusyAction,
  type ChatDraftScope,
  type ChatVisibility,
  type Member,
  type Run,
  type Runtime,
  type SendChatMessageInput,
} from "@baton/core";
import { ArrowUpIcon, Badge, Button, Callout, CloseIcon, PlusIcon, StopIcon, Tooltip } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useId, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, type Ref } from "react";
import { errorDescriber } from "../shared/error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { chatComposerPreferences, useChatComposerPreferences } from "../platform/chat-composer-preferences";
import { useCurrentWorkPage, useRecentWorkPages } from "../platform/current-work-page";
import { DraftUploadList, DraftUploadPicker } from "../shared/draft-uploads";
import { useChatDraftUploads } from "./chat-attachments";
import { ChatPageContextChip, pageMentionOption } from "./chat-page-context";
import { appendDraftBlock } from "./chat-draft-text";
import { useChatDraftStore } from "./chat-draft-store";
import { chatColumnClass } from "./chat-column";
import { composerInputLimit } from "./chat-composer-height";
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
import { MentionHighlight } from "../shared/mention-highlight";
import { parseMentionText, useMentionText } from "../shared/mention-text";
import { VoiceDictationButton } from "../shared/voice-dictation-button";

const CHAT_MENTION_GROUP_ORDER = ["current-page", "recent-pages", ...DEFAULT_MENTION_GROUP_ORDER] as const;

export type ChatExecutorStatus = "loading" | "error" | "unbound" | "ready";

export interface ChatExecutorContext {
  workload?: ReadonlyMap<string, AgentWorkload>;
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

function blockedExecutor(status: "loading" | "error", runtime?: Runtime): ChatExecutorInfo {
  const loading = status === "loading";
  return {
    status, canProceed: false, hasRuntime: Boolean(runtime), runtimeOnline: runtime?.online ?? null,
    machineName: runtime?.machineName ?? null, ownerName: null,
    badgeText: t(loading ? "chatExecutorLoading" : "chatExecutorLoadFailed"),
    disclosureText: t(loading ? "chatPrivacyNoticeLoading" : "chatPrivacyNoticeLoadFailed"),
    gateHint: t(loading ? "chatExecutorGateLoading" : "chatExecutorGateFailed"),
  };
}

export function describeChatExecutor(
  agent: Agent | undefined,
  runtimes: readonly Runtime[] | undefined,
  members: readonly Member[] | undefined,
  context: ChatExecutorContext = {},
  visibility: ChatVisibility = "private",
): ChatExecutorInfo {
  const isWorkspace = visibility === "workspace";
  if (context.agentsPending) return blockedExecutor("loading");
  if (context.agentsError) return blockedExecutor("error");
  if (!agent?.runtimeId) {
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
    return blockedExecutor("loading");
  }
  if (context.runtimesError) {
    return {
      ...blockedExecutor("error"),
      badgeText: t("chatExecutorUnavailable"),
      disclosureText: t(isWorkspace ? "chatExecutorUnavailable" : "chatPrivacyNoticeUnavailableRuntime"),
    };
  }

  const runtime = findById(runtimes, agent.runtimeId);
  if (!runtime) {
    const online = context.workload?.get(agent.id)?.online;
    return {
      status: "ready",
      canProceed: true,
      hasRuntime: true,
      runtimeOnline: online ?? (agent.runtimeStatus === "online" ? true : agent.runtimeStatus === "offline" ? false : null),
      machineName: null,
      ownerName: null,
      badgeText: t("agentRuntimeNotShared"),
      disclosureText: t(isWorkspace ? "chatWorkspaceNoticeUnshared" : "chatPrivacyNoticeUnshared"),
    };
  }

  if (context.membersPending || (!context.membersError && members === undefined)) return blockedExecutor("loading", runtime);
  if (context.membersError) return blockedExecutor("error", runtime);
  const owner = findMember(members, runtime.ownerUserId);
  const currentUserOwner = context.currentUser?.id === runtime.ownerUserId ? context.currentUser : undefined;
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
  run_already_finished: "chatRunAlreadyFinished",
  busy_runs_require_action: "chatErrorBusyRequiresAction",
  run_not_steerable: "chatErrorNotSteerable",
  busy_run_state_changed: "chatErrorStateChanged",
  client_op_conflict: "chatErrorClientOpConflict",
  agent_already_archived: "errorAgentAlreadyArchived",
});

export interface ChatComposerHandle {
  focusInput: () => void;
  setPromptAndFocus: (prompt: string) => void;
  /** Adds a block after the current draft as a new paragraph; uploads stay and nothing is sent. */
  appendToDraftAndFocus: (block: string) => void;
}

export function ChatComposer({
  draftScope,
  restoredAttachments = [],
  composerRef,
  knownVoiceTerms: externalVoiceTerms,
  compact = false,
  chatArchived,
  agentArchived,
  executorBlocked = false,
  executorBlockedTone = "info",
  executorBlockedMessage,
  executorNotice,
  activeRun,
  agentLabel,
  onStop,
  stopping = false,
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
  restoredAttachments?: readonly Attachment[];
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
  activeRun: Run | null;
  agentLabel?: string;
  onStop?: () => void;
  stopping?: boolean;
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
  const uploads = useChatDraftUploads(workspace.id, draftScope.chatId, restoredAttachments);
  const attachmentKey = uploads.ids.join(",");
  // The store keeps markdown; the input shows mention links by name.
  const storedDraft = useChatDraftStore(draftScope, state => state.draft);
  const recoveryNotice = useChatDraftStore(draftScope, state => state.recoveryNotice);
  const setStoredDraft = useChatDraftStore(draftScope, state => state.setDraft);
  // A document link stores no title, so the titles come from the document list while the draft holds one.
  const draftDocs = useQuery({ ...docsQueryOptions(api, workspace.id), enabled: storedDraft.includes("](mention://doc/") });
  const docTitles = useMemo(() => new Map((draftDocs.data?.docs ?? []).map(doc => [doc.id, doc.title])), [draftDocs.data]);
  const mentionText = useMentionText(storedDraft, setStoredDraft, docTitles);
  const draft = mentionText.text;
  const setDraft = mentionText.setText;
  const clearDraft = useChatDraftStore(draftScope, state => state.clearDraft);
  const dismissRecoveryNotice = useChatDraftStore(draftScope, state => state.dismissRecoveryNotice);

  const [validationError, setValidationError] = useState<string>();
  const busyPreference = useChatComposerPreferences(state => state.busyModes[draftScope.userId]) ?? "steer";
  const { pathname, page: currentPage } = useCurrentWorkPage();
  const pageSelectionKey = `${draftScope.userId}:${workspace.id}:${draftScope.chatId}:${pathname}`;
  const [attachedPageKey, setAttachedPageKey] = useState<string>();
  const currentPageOption = currentPage ? pageMentionOption(currentPage) : undefined;
  const attachedPage = currentPageOption !== undefined && attachedPageKey === pageSelectionKey;
  const pageMention = attachedPage ? formatMentionMarkdown(currentPageOption).trimEnd() : undefined;
  const [trigger, setTrigger] = useState<ComposerTrigger>();
  const [activeIndexRaw, setActiveIndexRaw] = useState(0);
  const [selectedSkill, setSelectedSkill] = useState<SkillSlashOption>();
  const [selectedProjectId, setSelectedProjectId] = useState<string>();
  const [selectedProjectName, setSelectedProjectName] = useState<string>();
  const [addOpen, setAddOpen] = useState(false);
  const addRef = useRef<HTMLDivElement>(null);
  const attachRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!addOpen) return;
    addRef.current?.querySelector<HTMLButtonElement>('[role="menuitem"]')?.focus();
    function close() { setAddOpen(false); setProjectMenuOpen(false); }
    function outside(event: PointerEvent) {
      if (event.target instanceof Node && !addRef.current?.contains(event.target)) close();
    }
    function escape(event: KeyboardEvent) {
      if (event.key === "Escape") {
        close();
        addRef.current?.querySelector("button")?.focus();
      }
    }
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("keydown", escape);
    };
  }, [addOpen]);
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

  function replaceDraftAndFocus(prompt: string) {
    const shown = parseMentionText(prompt).text;
    draftRef.current = shown;
    selectionRef.current = { start: shown.length, end: shown.length };
    restoreCaretRef.current = true;
    pendingOpIdRef.current = null;
    setTrigger(undefined);
    setProjectMenuOpen(false);
    setStoredDraft(prompt);
    setValidationError(undefined);
    textareaRef.current?.focus();
  }

  useImperativeHandle(composerRef, () => ({
    focusInput: () => {
      textareaRef.current?.focus();
    },
    setPromptAndFocus: replaceDraftAndFocus,
    appendToDraftAndFocus: (block: string) => replaceDraftAndFocus(appendDraftBlock(storedDraft, block)),
  }));

  useEffect(() => {
    pendingOpIdRef.current = null;
  }, [draftScope.userId, draftScope.workspaceId, draftScope.chatId, storedDraft, selectedSkill?.name, selectedProjectId, pageMention, attachmentKey]);

  useEffect(() => {
    setAttachedPageKey(undefined);
  }, [pageSelectionKey]);

  useEffect(() => {
    setSelectedSkill(undefined);
    setSelectedProjectId(undefined);
    setSelectedProjectName(undefined);
    setProjectMenuOpen(false);
    setTrigger(undefined);
  }, [draftScope.workspaceId, draftScope.chatId]);

  // The chat surfaces mark their whole area and their messages, which the input's limit depends on.
  const fitInput = useCallback(() => {
    const element = textareaRef.current;
    if (!element) return;
    const surface = element.closest<HTMLElement>("[data-chat-surface]");
    const transcript = surface?.querySelector<HTMLElement>("[data-chat-transcript]");
    const limit = composerInputLimit({
      surface: surface?.offsetHeight ?? 0, transcript: transcript?.offsetHeight ?? 0, input: element.offsetHeight, compact,
    });
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, limit)}px`;
  }, [compact]);
  useLayoutEffect(() => fitInput(), [draft, fitInput]);
  useEffect(() => {
    window.addEventListener("resize", fitInput);
    return () => window.removeEventListener("resize", fitInput);
  }, [fitInput]);

  useLayoutEffect(() => {
    if (!restoreCaretRef.current) return;
    restoreCaretRef.current = false;
    textareaRef.current?.setSelectionRange(selectionRef.current.start, selectionRef.current.end);
  });

  const readOnly = chatArchived || agentArchived;
  const canSend = !readOnly && !executorBlocked;
  const isBusy = activeRun !== null && (activeRun.status === "claimed" || activeRun.status === "running");
  const isSteerable = !selectedSkill && activeRun?.status === "running" && activeRun.steerable;
  const selectedMode: ChatBusyAction = isSteerable ? busyPreference : "queue";
  const placeholder = isBusy
    ? t(selectedMode === "steer" ? "chatSteerPlaceholder" : "chatQueuePlaceholder")
    : agentLabel ? t("chatAgentPlaceholder", { agent: agentLabel }) : t("chatComposerPlaceholder");
  const busyDescriptionId = isBusy ? `${composerId}-busy` : undefined;
  const stopsReply = activeRun !== null && onStop !== undefined && !draft.trim() && uploads.files.length === 0;

  const mentionActive = !readOnly && !sending && trigger?.kind === "mention";
  const skillActive = !readOnly && !sending && trigger?.kind === "skill";
  const mentionTerm = trigger?.kind === "mention" ? trigger.term : "";
  const skillTerm = trigger?.kind === "skill" ? trigger.term : "";
  const recentPages = useRecentWorkPages(draftScope.userId, mentionActive, currentPage);

  const agentsQuery = useQuery({ ...agentsQueryOptions(api, workspace.id), enabled: mentionActive });
  const workloadMap = useAgentWorkload(mentionActive);
  const squadsQuery = useSquads(api, workspace.id, { enabled: mentionActive });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: mentionActive });
  const issuesQuery = useQuery({ ...issueSearchQueryOptions(api, workspace.id, mentionTerm, 8), enabled: mentionActive });
  const projectsQuery = useQuery({ ...projectsQueryOptions(api, workspace.id), enabled: mentionActive || projectMenuOpen });
  const docsQuery = useQuery({ ...docsQueryOptions(api, workspace.id), enabled: mentionActive });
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
    for (const doc of docsQuery.data?.docs ?? []) {
      if (!doc.archivedAt && doc.title.toLowerCase().includes(term)) rawMentionOptions.push({ type: "doc", id: doc.id, name: doc.title });
    }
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
          avatar: agent.avatar,
        });
      }
    }
    const activeAgentIds = new Set(activeAgents.map(agent => agent.id));
    for (const squad of squadsQuery.data?.squads ?? []) {
      if (!squad.archivedAt && activeAgentIds.has(squad.leaderAgentId) && squad.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({ type: "squad", id: squad.id, name: squad.name });
      }
    }
    const allMembers = t("chatMentionAll");
    if ("all".startsWith(term) || allMembers.toLowerCase().includes(term)) {
      rawMentionOptions.push({ type: "all", group: "member", id: "all", name: allMembers });
    }
    for (const member of membersQuery.data?.members ?? []) {
      if (member.name.toLowerCase().includes(term)) {
        rawMentionOptions.push({ type: "member", id: member.userId, name: member.name, avatar: member.avatar });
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
  const pageOptions: UnifiedMentionOption[] = [];
  if (mentionActive) {
    if (currentPageOption) pageOptions.push({ ...currentPageOption, group: "current-page" });
    for (const page of recentPages) pageOptions.push({ ...pageMentionOption(page), group: "recent-pages" });
  }
  const matchingPages = pageOptions.filter(option => option.insertLabel?.toLowerCase().includes(mentionTerm.toLowerCase()));
  const prioritizedPages = new Set(matchingPages.map(option => `${option.type}:${option.id}`));
  const { flat: mentionOptions } = groupMentionOptions(
    [...matchingPages, ...rawMentionOptions.filter(option => !prioritizedPages.has(`${option.type}:${option.id}`))],
    CHAT_MENTION_GROUP_ORDER,
  );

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
    const afterLink = nextTrigger?.kind === "mention" && mentionText.ranges.some(range => range.start === nextTrigger.start && range.end < end);
    setTrigger(afterLink ? undefined : nextTrigger);
    setActiveIndexRaw(0);
  }

  function replaceRange(replacement: string, range: { start: number; end: number }, option?: UnifiedMentionOption) {
    const next = draft.slice(0, range.start) + replacement + draft.slice(range.end);
    const caret = range.start + replacement.length;
    selectionRef.current = { start: caret, end: caret };
    restoreCaretRef.current = true;
    pendingOpIdRef.current = null;
    setDraft(next, caret, option ? { ...range, option } : undefined);
    if (validationError) setValidationError(undefined);
  }

  function selectMention(option: UnifiedMentionOption) {
    if (trigger?.kind !== "mention") return;
    replaceRange(mentionText.insertionFor(option), trigger, option);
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
    setDraft(next, caret);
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

  // The input is disabled while a message goes out, which drops focus to the page; hand it back when sending ends.
  const refocusAfterSend = useRef(false);
  const wasSending = useRef(false);
  useEffect(() => {
    if (sending) {
      wasSending.current = true;
      return;
    }
    if (!wasSending.current) return;
    wasSending.current = false;
    if (!refocusAfterSend.current) return;
    refocusAfterSend.current = false;
    textareaRef.current?.focus({ preventScroll: true });
  }, [sending]);

  async function submit() {
    if (!canSend || sending || uploads.blocked) return;
    if (!draft.trim() && !uploads.ids.length) {
      setValidationError(t("chatBodyRequired"));
      return;
    }
    refocusAfterSend.current = Boolean(textareaRef.current?.closest("form")?.contains(document.activeElement));
    setValidationError(undefined);
    setTrigger(undefined);
    setProjectMenuOpen(false);
    const body = pageMention ? `${pageMention}\n\n${storedDraft}` : storedDraft;
    const opId = pendingOpIdRef.current ?? generateClientOpId();
    pendingOpIdRef.current = opId;

    const extras: Pick<SendChatMessageInput, "skill_slug" | "context_project_id" | "attachment_ids"> = {
      ...(uploads.ids.length ? { attachment_ids: uploads.ids } : {}),
      ...(selectedSkill ? { skill_slug: selectedSkill.name } : {}),
      ...(selectedProjectId ? { context_project_id: selectedProjectId } : {}),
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
      setAttachedPageKey(undefined);
      uploads.clear();
      clearDraft();
    }
  }

  return (
    <section className={`${chatColumnClass(compact)} grid ${compact ? "gap-2.5 py-2.5" : "gap-3 py-3"}`}>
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
      {canSend && executorNotice && <p role="status" className="text-caption text-muted">{executorNotice}</p>}
      {!readOnly && currentPageOption?.insertLabel && (
        <ChatPageContextChip
          label={currentPageOption.insertLabel}
          attached={attachedPage}
          disabled={sending}
          onToggle={() => setAttachedPageKey(attachedPage ? undefined : pageSelectionKey)}
        />
      )}

      <form
        className="grid min-w-0 gap-2.5"
        onPaste={event => {
          if (!canSend || sending || !event.clipboardData.files.length) return;
          event.preventDefault();
          uploads.add(Array.from(event.clipboardData.files));
        }}
        onDragOver={event => {
          if (event.dataTransfer.types.includes("Files")) event.preventDefault();
        }}
        onDrop={event => {
          if (!event.dataTransfer.files.length) return;
          event.preventDefault();
          if (canSend && !sending) uploads.add(Array.from(event.dataTransfer.files));
        }}
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        <div className={`relative grid min-w-0 gap-2 rounded-panel border px-3.5 py-2.5 shadow-xs transition-[border-color,box-shadow] motion-reduce:transition-none ${
          readOnly
            ? "border-divider bg-surface-subtle/60 opacity-80"
            : displayError
              ? "border-error bg-surface ring-3 ring-error/15"
              : "border-divider bg-surface focus-within:border-action focus-within:ring-3 focus-within:ring-action/12"
        }`}>
          {mentionActive && (
            <UnifiedComposerPopover
              mode="mention"
              id={listId}
              options={mentionOptions}
              groupOrder={CHAT_MENTION_GROUP_ORDER}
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

          {(selectedSkill || selectedProjectId || autoMode) && (
            <div className="flex flex-wrap items-center gap-1.5 px-1">
              {autoMode && <Button size="sm" variant="ghost" disabled={!onToggleAutoMode || autoModePending} onClick={onToggleAutoMode}>{t("chatAutoModeOn")} ×</Button>}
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
          {busyDescriptionId && <span id={busyDescriptionId} className="sr-only">{placeholder}</span>}
          <MentionHighlight text={draft} ranges={mentionText.ranges} input={textareaRef}>
            <textarea
              id={composerId}
              ref={textareaRef}
              rows={2}
              value={draft}
              disabled={readOnly || sending}
              aria-invalid={displayError ? true : undefined}
              aria-describedby={[displayError ? errorId : undefined, busyDescriptionId].filter(Boolean).join(" ") || undefined}
              aria-autocomplete="list"
              aria-haspopup="listbox"
              aria-controls={popoverOpen ? listId : undefined}
              aria-activedescendant={popoverOpen && popoverCount > 0 ? `${listId}-${activeIndex}` : undefined}
              placeholder={placeholder}
              enterKeyHint="send"
              className="max-h-96 min-h-[3.25rem] w-full resize-none bg-transparent px-1.5 py-1 text-body text-ink placeholder:text-muted focus:outline-none disabled:cursor-not-allowed"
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
                setDraft(event.target.value, event.target.selectionStart);
                if (validationError) setValidationError(undefined);
                captureTrigger(event.target, true);
              }}
              onSelect={event => {
                // React can report the caret from before an insertion in the same event that made it.
                // The caret waiting to be restored is the newer one.
                if (!restoreCaretRef.current) captureTrigger(event.currentTarget, false);
              }}
              onBlur={() => setTrigger(undefined)}
              onKeyDown={event => {
                if (event.defaultPrevented || composingRef.current || event.nativeEvent.isComposing || event.keyCode === 229) return;
                if (trigger) {
                  if (popoverOpen && event.key === "Escape") {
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
                  if (popoverCount > 0 && event.key === "Enter" && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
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
                if (event.key === "Enter" && !event.shiftKey && !event.altKey) {
                  event.preventDefault();
                  void submit();
                }
              }}
            />
          </MentionHighlight>
          <DraftUploadList files={uploads.files} compact disabled={!canSend || sending || uploads.removing}
            apiBase={api.baseUrl ?? ""} remove={uploads.remove} retry={uploads.retry} />
          {uploads.removeError && <p role="alert" className="text-caption text-error">{uploads.removeError}</p>}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div ref={addRef} className="relative">
              <Button type="button" variant="ghost" disabled={!canSend || sending} aria-haspopup="menu" aria-expanded={addOpen}
                aria-label={t("chatComposerAdd")} className="size-7 min-h-0! rounded-full p-0!" onClick={() => { setAddOpen(!addOpen); setProjectMenuOpen(false); }}>
                <PlusIcon />
              </Button>
              {canSend && (
                <div role="menu" aria-label={t("chatComposerAdd")} hidden={!addOpen}
                  className="absolute bottom-full left-0 z-30 mb-2 grid w-48 gap-1 rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) [&[hidden]]:hidden">
                  <Button role="menuitem" variant="ghost" onClick={() => { setAddOpen(false); attachRef.current?.click(); }}>
                    {t("chatComposerAttach")}
                  </Button>
                  <Button role="menuitem" aria-expanded={projectMenuOpen} aria-haspopup="listbox" title={selectedProjectName ?? t("composerProjectContextNone")} variant="ghost" onClick={() => setProjectMenuOpen(open => !open)}>{t("composerProjectContextLabel")}</Button>
                  <Button role="menuitem" title={t("composerTriggerSkill")} variant="ghost" onClick={() => { setAddOpen(false); insertTriggerChar("/"); }}>{t("chatSkillMenu")}</Button>
                  <Button role="menuitem" title={t("composerTriggerMention")} variant="ghost" onClick={() => { setAddOpen(false); insertTriggerChar("@"); }}>{t("chatMentionMenu")}</Button>
                  {onToggleAutoMode && <Button role="menuitemcheckbox" title={t(autoMode ? "chatAutoModeOnHint" : "chatAutoModeOffHint")} aria-checked={autoMode} variant="ghost" disabled={autoModePending}
                    onClick={() => { setAddOpen(false); onToggleAutoMode(); }}>{t("chatAutoMenu")}</Button>}
                  {typeof window !== "undefined" && ("SpeechRecognition" in window || "webkitSpeechRecognition" in window) && (
                    <VoiceDictationButton workspaceId={workspace.id} knownTerms={knownVoiceTerms} disabled={sending} onTranscript={handleVoiceTranscript} />
                  )}
                  {projectMenuOpen && (
                    <div
                      role="listbox"
                      aria-label={t("composerProjectContextLabel")}
                      className="grid max-h-52 w-full text-left overflow-auto rounded-control border border-divider bg-surface p-1 shadow-(--shadow-popover)"
                    >
                      {selectedProjectId && (
                        <button type="button"
                          role="option"
                          aria-selected={false}
                          className="cursor-pointer rounded-control px-2.5 py-1.5 text-caption text-muted hover:bg-surface-subtle hover:text-ink"
                          onMouseDown={event => event.preventDefault()}
                          onClick={() => {
                            setSelectedProjectId(undefined);
                            setSelectedProjectName(undefined);
                            setProjectMenuOpen(false);
                            setAddOpen(false);
                          }}
                        >
                          {t("composerProjectContextClear")}
                        </button>
                      )}
                      {(projectsQuery.data?.projects ?? []).length === 0 ? (
                        <p role="presentation" className="px-2.5 py-1.5 text-caption text-muted">
                          {t("composerProjectContextEmpty")}
                        </p>
                      ) : (
                        (projectsQuery.data?.projects ?? []).map(project => (
                          <button type="button"
                            key={project.id}
                            role="option"
                            aria-selected={selectedProjectId === project.id}
                            className="cursor-pointer rounded-control px-2.5 py-1.5 text-caption text-ink hover:bg-surface-subtle aria-selected:bg-info-surface"
                            onMouseDown={event => event.preventDefault()}
                            onClick={() => {
                              setSelectedProjectId(project.id);
                              setSelectedProjectName(project.name);
                              setProjectMenuOpen(false);
                              setAddOpen(false);
                            }}
                          >
                            {project.name}
                          </button>
                        ))
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
            {!readOnly && <DraftUploadPicker compact visuallyHidden disabled={!canSend || sending} addFiles={uploads.add} inputRef={attachRef} />}
            <div className="ml-auto flex items-center gap-2">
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
                            onChange={() => chatComposerPreferences.getState().setBusyMode(draftScope.userId, option)}
                          />
                          <span>{t(option === "steer" ? "chatBusySteer" : "chatBusyQueue")}</span>
                        </label>
                      );
                    })}
                  </div>
                ) : (
                  <p role="status" className="text-caption text-muted">
                    {t(selectedSkill ? "chatBusySkillQueueHint" : activeRun?.status === "running" ? "chatBusyRunningQueueHint" : "chatBusyStartingHint")}
                  </p>
                )
              ) : null}
              {/* One button, so its place never moves under the pointer: it sends what the composer holds and stops a reply otherwise. */}
              <Tooltip align="end" content={stopsReply ? t("chatStop") : t("chatSendShortcutHint")}>
                {stopsReply
                  ? <Button key="action" type="button" loading={stopping} aria-label={t("chatStop")}
                    className="size-8 min-h-0! rounded-full p-0!" onClick={onStop}>{!stopping && <StopIcon />}</Button>
                  : <Button key="action" type="submit" loading={sending}
                    disabled={!canSend || uploads.blocked || (!draft.trim() && !uploads.ids.length)} aria-label={t("chatSend")}
                    aria-keyshortcuts="Enter Meta+Enter Control+Enter"
                    className="size-8 min-h-0! rounded-full p-0!">{!sending && <ArrowUpIcon />}</Button>}
              </Tooltip>
            </div>
          </div>
        </div>

        {displayError && (
          <p id={errorId} role="alert" className="text-caption text-error">{displayError}</p>
        )}
      </form>
    </section>
  );
}
