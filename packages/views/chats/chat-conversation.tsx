"use client";

import {
  ApiError,
  generateClientOpId,
  membersQueryOptions,
  paths,
  projectsQueryOptions,
  useAckChatDraftRecovery,
  useChat,
  useChatWakeups,
  useCreateChatWakeupMutation,
  useDeleteWakeupMutation,
  useRestoreChat,
  useSendChatMessage,
  useSquads,
  useStopChatRun,
  useUpdateChat,
  useUpdateWakeupMutation,
  workflowsQueryOptions,
  type Agent,
  type ChatMessage,
  type ChatRunSummary,
  type ChatVisibility,
  type Member,
  type ProjectListItem,
  type Run,
  type Runtime,
  type SendChatMessageInput,
  type Squad,
  type Workflow,
} from "@baton/core";
import { ArrowDownIcon, Avatar, Badge, Button, Callout, CopyButton, Field, Input, PlusIcon, StatusDot, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { agentName, useWorkspaceAgents } from "../shared/actor-options";
import { t } from "../i18n";
import { IssueTime } from "../issues/issue-display";
import { plusThirtyMinutesIso, WAKEUP_PRESETS, WakeupItemCard, type WakeupPreset } from "../issues/issue-wakeups-section";
import { Markdown } from "../shared/markdown";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeCLIBadge, useRuntimes } from "../shared/runtime-display";
import { ChatComposer, chatErrorMessage, describeChatExecutor, type ChatComposerHandle, type ChatExecutorContext } from "./chat-composer";
import { useChatDraftScopeStore } from "./chat-draft-store";
import { ChatFollowUpChips } from "./chat-followup-chips";
import { ChatStreamTurn } from "./chat-stream-turn";
import { ChatIssueAction, ChatIssueAttachment } from "./chat-issue-action";
import { findById, findMember } from "../shared/actor-directory";
import { formatCompactDuration, formatRunTimeWindow } from "../runs/run-display";
import { RunLogModal } from "../runs/run-log-modal";

const CHAT_MESSAGES_PAGE_LIMIT = 100;
const MAX_AUTO_ACK_ATTEMPTS = 2;
// How close to the bottom (px) still counts as following the conversation.
const STICK_TO_BOTTOM_THRESHOLD = 80;
const OPENING_SUGGESTIONS = [
  t("chatSuggestionOverview"),
  t("chatSuggestionReview"),
  t("chatSuggestionPlan"),
];

export const CHIEF_OF_STAFF_STARTERS = [
  {
    id: "import-team",
    adminOnly: true,
    title: t("chatChiefStarterImportTitle"),
    description: t("chatChiefStarterImportDesc"),
    prompt: t("chatChiefStarterImportPrompt"),
  },
  {
    id: "split-requirement",
    adminOnly: false,
    title: t("chatChiefStarterSplitTitle"),
    description: t("chatChiefStarterSplitDesc"),
    prompt: t("chatChiefStarterSplitPrompt"),
  },
  {
    id: "parallel-review",
    adminOnly: true,
    title: t("chatChiefStarterReviewTitle"),
    description: t("chatChiefStarterReviewDesc"),
    prompt: t("chatChiefStarterReviewPrompt"),
  },
] as const;

function isTransientAckError(error: unknown): boolean {
  if (!(error instanceof ApiError)) return true;
  return error.status === 0 || error.status === 429 || error.status >= 500;
}

function sortMessages(messages: readonly ChatMessage[]): ChatMessage[] {
  return [...messages].sort((left, right) => {
    if (left.turnSeq !== right.turnSeq) return left.turnSeq - right.turnSeq;
    const timeDiff = Date.parse(left.createdAt) - Date.parse(right.createdAt);
    if (timeDiff !== 0) return timeDiff;
    return left.id.localeCompare(right.id);
  });
}

export function ChatAgentHandoffDivider({
  agentId,
  agents,
  runtimes,
}: {
  agentId: string;
  agents?: readonly Agent[];
  runtimes?: readonly Runtime[];
}) {
  const targetAgent = findById(agents, agentId);
  const label = targetAgent
    ? (targetAgent.archivedAt !== null ? t("agentArchivedName", { name: targetAgent.name }) : targetAgent.name)
    : agentName(agentId, agents);
  const targetRuntime = targetAgent?.runtimeId ? findById(runtimes, targetAgent.runtimeId) : undefined;
  return (
    <div
      data-testid="chat-agent-handoff-divider"
      role="separator"
      className="my-1 flex items-center gap-3 text-caption text-muted"
    >
      <span aria-hidden="true" className="h-px flex-1 bg-divider" />
      <span className="inline-flex min-w-0 max-w-full flex-wrap items-center justify-center gap-1.5 rounded-full border border-divider bg-surface-subtle/80 px-3 py-1 text-dense font-medium text-muted">
        <Avatar
          name={label}
          kind="agent"
          size="xs"
          avatar={targetAgent?.avatar}
          seed={targetAgent?.id ?? agentId}
          isChiefOfStaff={targetAgent?.isChiefOfStaff}
        />
        <span className="wrap-anywhere">{t("chatAgentHandoffDivider", { agent: label })}</span>
        {targetRuntime?.cliKind && <RuntimeCLIBadge cliKind={targetRuntime.cliKind} />}
      </span>
      <span aria-hidden="true" className="h-px flex-1 bg-divider" />
    </div>
  );
}

export function ChatMessageCard({
  message,
  previous,
  agentLabel,
  agentId,
  canManageAgent = false,
  slug,
  members,
  agents,
  runtimes,
  squads,
  projects,
  workflows,
  membersReady,
  membersTruncated,
  chatVisibility = "private",
  currentUserId,
  compact = false,
  runSummary,
  onOpenRunLog,
}: {
  message: ChatMessage;
  previous?: ChatMessage;
  agentLabel: string;
  agentId?: string;
  canManageAgent?: boolean;
  slug: string;
  members: readonly Member[];
  agents?: readonly Agent[];
  runtimes?: readonly Runtime[];
  squads?: readonly Squad[];
  projects?: readonly ProjectListItem[];
  workflows?: readonly Workflow[];
  membersReady: boolean;
  membersTruncated: boolean;
  chatVisibility?: ChatVisibility;
  currentUserId?: string;
  compact?: boolean;
  runSummary?: ChatRunSummary;
  onOpenRunLog?: () => void;
}) {
  const isUser = message.role === "user";
  const hasBody = message.body.trim().length > 0;
  const isSharedWorkspaceChat = chatVisibility === "workspace";
  const speakerMember = isUser && isSharedWorkspaceChat ? findMember(members, message.authorId) : undefined;
  const turnAgent = !isUser
    ? (findById(agents, message.authorId) ?? (agentId ? findById(agents, agentId) : undefined))
    : undefined;
  const turnAgentId = !isUser ? (turnAgent?.id ?? (message.authorId || agentId)) : undefined;
  const turnAgentLabel = !isUser
    ? (turnAgent
      ? (turnAgent.archivedAt !== null ? t("agentArchivedName", { name: turnAgent.name }) : turnAgent.name)
      : (message.authorId && message.authorId !== agentId ? agentName(message.authorId, agents) : agentLabel))
    : "";
  const turnRuntime = turnAgent?.runtimeId ? findById(runtimes, turnAgent.runtimeId) : undefined;
  const isSelfUser = !isUser ? false : !isSharedWorkspaceChat || !currentUserId || message.authorId === currentUserId;
  const userAvatarName = speakerMember?.name ?? (isSelfUser ? t("chatRoleUser") : t("chatSpeakerUnknown"));
  const userSpeakerLabel = isSharedWorkspaceChat
    ? (speakerMember
      ? (isSelfUser ? t("chatSpeakerSelf", { name: speakerMember.name }) : speakerMember.name)
      : (isSelfUser ? t("chatRoleUser") : t("chatSpeakerUnknown")))
    : t("chatRoleUser");

  const runDurationMs = !isUser && runSummary
    ? (runSummary.durationMs
      ?? (runSummary.startedAt && runSummary.finishedAt
        ? Math.max(0, Date.parse(runSummary.finishedAt) - Date.parse(runSummary.startedAt))
        : null))
    : null;
  const hasRunDuration = runDurationMs !== null && Number.isFinite(runDurationMs);
  const hasRunTools = Boolean(!isUser && runSummary && runSummary.toolCount > 0);
  const runMetaLabel = hasRunDuration && hasRunTools && runSummary
    ? t("chatRunMetaDurationTools", { duration: formatCompactDuration(runDurationMs), count: runSummary.toolCount })
    : hasRunDuration
      ? t("chatRunMetaDuration", { duration: formatCompactDuration(runDurationMs) })
      : hasRunTools && runSummary
        ? t("chatRunMetaTools", { count: runSummary.toolCount })
        : undefined;
  const runTimeWindow = !isUser && runSummary
    ? formatRunTimeWindow(runSummary.startedAt, runSummary.finishedAt, runSummary.createdAt)
    : null;
  const showRunFooter = !isUser && message.runId !== null && Boolean(runMetaLabel || onOpenRunLog);

  return (
    <article
      className={`group grid min-w-0 gap-2 rounded-2xl ${compact ? "px-3 py-2.5" : "px-4 py-3.5"} ${
        isUser
          ? isSelfUser
            ? "ml-auto w-full max-w-[88%] rounded-br-sm border border-action/25 bg-info-surface text-ink"
            : "w-full max-w-[88%] rounded-bl-sm border border-divider bg-surface-subtle/60 text-ink"
          : "w-full max-w-[96%] rounded-bl-sm border border-divider bg-surface text-ink shadow-(--shadow-card)"
      }`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-caption text-muted">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {!isUser && <Avatar name={turnAgentLabel} kind="agent" size="xs" avatar={turnAgent?.avatar} seed={turnAgent?.id ?? turnAgentId} isChiefOfStaff={turnAgent?.isChiefOfStaff} />}
          {isUser && isSharedWorkspaceChat && <Avatar name={userAvatarName} kind="member" size="xs" avatar={speakerMember?.avatar} seed={speakerMember?.userId ?? message.authorId} />}
          <span className="font-medium text-ink">{isUser ? userSpeakerLabel : turnAgentLabel}</span>
          {!isUser && turnRuntime?.cliKind && <RuntimeCLIBadge cliKind={turnRuntime.cliKind} />}
          {message.status === "cancelled" && (
            <Badge tone="warning">{t(hasBody ? "chatMessageCancelled" : "chatMessageStopped")}</Badge>
          )}
          {message.status === "failed" && <Badge tone="danger">{t("chatMessageFailed")}</Badge>}
          {isUser && message.steeredRunId && <Badge tone="info">{t("chatMessageSteered")}</Badge>}
        </div>
        <div className="flex items-center gap-1.5">
          <IssueTime value={message.createdAt} />
          {hasBody && (
            <CopyButton
              variant="ghost"
              size="md"
              className="min-h-7 gap-1 px-2 py-0.5 text-caption opacity-70 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
              value={message.body}
              copyLabel={t("chatCopyMessage")}
              copiedLabel={t("chatCopied")}
              failedLabel={t("chatCopyFailed")}
            />
          )}
        </div>
      </div>
      {hasBody && (
        <Markdown
          source={message.body}
          slug={slug}
          members={members}
          agents={agents}
          squads={squads}
          projects={projects}
          workflows={workflows}
          membersReady={membersReady}
          membersTruncated={membersTruncated}
        />
      )}
      {message.status === "cancelled" && !hasBody && (
        <p className="text-caption text-muted">{t("chatMessageStoppedBeforeReply")}</p>
      )}
      {message.status === "failed" && (!hasBody || message.runId !== null) && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-caption text-muted">
          {!hasBody && <span>{t("chatMessageFailedHint")}</span>}
          {message.runId !== null && (
            <NavigationLink href={paths.run(slug, message.runId)}>
              {t("chatViewRunLog")}
            </NavigationLink>
          )}
          {turnAgentId && canManageAgent && (
            <NavigationLink href={paths.agent(slug, turnAgentId)}>
              {t("chatSwitchRuntime")}
            </NavigationLink>
          )}
        </div>
      )}
      {hasBody && <ChatIssueAction message={message} previous={previous} />}
      {showRunFooter && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider/60 pt-2 text-caption text-muted">
          <div className="flex flex-wrap items-center gap-2">
            {runMetaLabel && (
              <span
                title={runTimeWindow?.title}
                className="inline-flex items-center gap-1 rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted tabular-nums"
              >
                {runMetaLabel}
              </span>
            )}
          </div>
          {onOpenRunLog && (
            <Button
              variant="ghost"
              size="sm"
              className="min-h-7 gap-1 px-2 py-0.5 text-caption"
              onClick={onOpenRunLog}
            >
              <span aria-hidden="true" className="font-mono text-dense">&gt;_</span>
              <span>{t("runFullLog")}</span>
            </Button>
          )}
        </div>
      )}
    </article>
  );
}

interface EarlierMessagesState {
  chatId: string;
  messages: ChatMessage[];
  runSummaries: ChatRunSummary[];
  hasEarlier: boolean | null;
  nextBeforeTurnSeq?: number | null;
  loading: boolean;
  error?: unknown;
}

/**
 * Everything a live chat needs regardless of where it is shown: transcript paging, sending, stopping, and
 * draft recovery with its server acknowledgement. The full chat page and the quick-chat drawer share it so
 * streaming and recovery behave identically in both places.
 */
export function useChatConversation(id: string, { enabled = true }: { enabled?: boolean } = {}) {
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();

  const draftScope = useMemo(
    () => ({ userId: me.user.id, workspaceId: workspace.id, chatId: id }),
    [me.user.id, workspace.id, id],
  );
  const draftStore = useChatDraftScopeStore(draftScope);

  const sendMessage = useSendChatMessage(api, workspace.id);
  const stopRun = useStopChatRun(api, workspace.id);
  const ackRecovery = useAckChatDraftRecovery(api, workspace.id);
  const restoreChat = useRestoreChat(api, workspace.id);
  const updateChat = useUpdateChat(api, workspace.id);

  const [ackError, setAckError] = useState<{ runId: string; message: string } | null>(null);
  const [persistenceError, setPersistenceError] = useState<string | null>(null);
  const [optimisticAgent, setOptimisticAgent] = useState<{ chatId: string; agentId: string } | null>(null);
  const [earlier, setEarlier] = useState<EarlierMessagesState>({
    chatId: id,
    messages: [],
    runSummaries: [],
    hasEarlier: null,
    loading: false,
  });

  const ackMutateRef = useRef(ackRecovery.mutate);
  ackMutateRef.current = ackRecovery.mutate;
  const mountedRef = useRef(true);
  const ackStateRef = useRef(new Map<string, { status: "in_flight" | "acked" | "failed"; attempts: number }>());

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const chatQuery = useChat(api, workspace.id, id, { enabled });
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));

  const detail = chatQuery.data;
  const chat = detail?.chat;
  const pendingRecovery = detail?.pendingDraftRecovery ?? null;
  const notFound = chatQuery.error instanceof ApiError && chatQuery.error.status === 404;

  const agents = agentsQuery.data?.agents;
  const runtimes = runtimesQuery.data?.runtimes;
  const selectedAgentId = optimisticAgent?.chatId === id ? optimisticAgent.agentId : chat?.agentId;
  const agent = findById(agents, selectedAgentId);
  const runtime = agent?.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
  const agentLabel = selectedAgentId ? agentName(selectedAgentId, agents) : "";
  const executorContext: ChatExecutorContext = {
    agentsPending: agentsQuery.isPending,
    agentsError: agentsQuery.isError,
    runtimesPending: runtimesQuery.isPending,
    runtimesError: runtimesQuery.isError,
    membersPending: membersQuery.isPending,
    membersError: membersQuery.isError,
    membersTruncated: membersQuery.data?.truncated ?? false,
    currentUser: me.user,
  };
  const executor = describeChatExecutor(agent, runtimes, membersQuery.data?.members, executorContext, chat?.visibility);

  const activeEarlier = useMemo<EarlierMessagesState>(
    () => (earlier.chatId === id ? earlier : { chatId: id, messages: [], runSummaries: [], hasEarlier: null, loading: false }),
    [earlier, id],
  );

  const orderedMessages = useMemo(() => {
    const byId = new Map<string, ChatMessage>();
    for (const msg of activeEarlier.messages) byId.set(msg.id, msg);
    if (detail) {
      for (const msg of detail.messages) byId.set(msg.id, msg);
    }
    return sortMessages([...byId.values()]);
  }, [activeEarlier.messages, detail]);

  const runSummaryById = useMemo(() => {
    const map = new Map<string, ChatRunSummary>();
    for (const summary of activeEarlier.runSummaries) map.set(summary.id, summary);
    if (detail) {
      for (const summary of detail.runSummaries) map.set(summary.id, summary);
    }
    return map;
  }, [activeEarlier.runSummaries, detail]);

  const earliestTurnSeq = orderedMessages[0]?.turnSeq;
  const canLoadEarlier = (() => {
    if (!detail || earliestTurnSeq === undefined) return false;
    if (activeEarlier.hasEarlier !== null) {
      return activeEarlier.hasEarlier && earliestTurnSeq > 1;
    }
    if (detail.nextBeforeTurnSeq !== undefined) {
      return detail.nextBeforeTurnSeq !== null;
    }
    return detail.messages.length >= CHAT_MESSAGES_PAGE_LIMIT && earliestTurnSeq > 1;
  })();

  const triggerAck = useCallback((chatId: string, runId: string, manual: boolean) => {
    const key = `${workspace.id}:${me.user.id}:${chatId}:${runId}`;
    const existing = ackStateRef.current.get(key);
    if (!manual && existing) return;
    if (manual && existing?.status === "in_flight") return;

    const runAttempt = (attempt: number) => {
      ackStateRef.current.set(key, { status: "in_flight", attempts: attempt });
      if (mountedRef.current) {
        setAckError(current => (current?.runId === runId ? null : current));
      }
      ackMutateRef.current(
        { chatId, runId },
        {
          onSuccess: () => {
            ackStateRef.current.set(key, { status: "acked", attempts: attempt });
            if (mountedRef.current) {
              setAckError(current => (current?.runId === runId ? null : current));
            }
          },
          onError: error => {
            if (!manual && attempt < MAX_AUTO_ACK_ATTEMPTS && isTransientAckError(error) && mountedRef.current) {
              ackStateRef.current.set(key, { status: "in_flight", attempts: attempt + 1 });
              queueMicrotask(() => {
                if (mountedRef.current) runAttempt(attempt + 1);
              });
              return;
            }
            ackStateRef.current.set(key, { status: "failed", attempts: attempt });
            if (mountedRef.current) {
              setAckError({ runId, message: chatErrorMessage(error) });
            }
          },
        },
      );
    };

    runAttempt(1);
  }, [me.user.id, workspace.id]);

  const recoverAndAck = useCallback((chatId: string, runId: string, body: string) => {
    const result = draftStore.getState().applyRecoveredDraftOnce(runId, body);
    if (!result.persisted) {
      setPersistenceError(t("chatDraftPersistFailed"));
      return;
    }
    setPersistenceError(null);
    triggerAck(chatId, runId, false);
  }, [draftStore, triggerAck]);

  useEffect(() => {
    if (!pendingRecovery || notFound) return;
    recoverAndAck(id, pendingRecovery.runId, pendingRecovery.body);
  }, [id, notFound, pendingRecovery?.runId, pendingRecovery?.body, recoverAndAck]);

  async function loadEarlier() {
    if (!detail || activeEarlier.loading || !canLoadEarlier) return;
    const beforeTurnSeq = activeEarlier.hasEarlier !== null
      ? (activeEarlier.nextBeforeTurnSeq ?? earliestTurnSeq)
      : (detail.nextBeforeTurnSeq ?? earliestTurnSeq);
    if (beforeTurnSeq === undefined || beforeTurnSeq <= 0) return;

    const targetChatId = id;
    setEarlier(prev => {
      const base = prev.chatId === targetChatId
        ? prev
        : { chatId: targetChatId, messages: [], runSummaries: [], hasEarlier: null, loading: false };
      return { ...base, loading: true, error: undefined };
    });

    try {
      const older = await api.getChat(
        targetChatId,
        { limit: CHAT_MESSAGES_PAGE_LIMIT, beforeTurnSeq },
        { workspaceId: workspace.id },
      );
      if (!mountedRef.current) return;
      setEarlier(prev => {
        if (prev.chatId !== targetChatId) return prev;
        const byId = new Map<string, ChatMessage>();
        for (const msg of older.messages) byId.set(msg.id, msg);
        for (const msg of prev.messages) byId.set(msg.id, msg);
        const summaryMap = new Map<string, ChatRunSummary>();
        for (const summary of older.runSummaries) summaryMap.set(summary.id, summary);
        for (const summary of prev.runSummaries) summaryMap.set(summary.id, summary);
        const hasMore = older.nextBeforeTurnSeq !== undefined
          ? older.nextBeforeTurnSeq !== null
          : older.messages.length >= CHAT_MESSAGES_PAGE_LIMIT;
        return {
          chatId: targetChatId,
          messages: [...byId.values()],
          runSummaries: [...summaryMap.values()],
          hasEarlier: hasMore,
          nextBeforeTurnSeq: older.nextBeforeTurnSeq,
          loading: false,
          error: undefined,
        };
      });
    } catch (error) {
      if (!mountedRef.current) return;
      setEarlier(prev => {
        if (prev.chatId !== targetChatId) return prev;
        return { ...prev, loading: false, error };
      });
    }
  }

  function selectAgent(nextAgentId: string) {
    if (!chat || !nextAgentId || nextAgentId === selectedAgentId) return;
    setOptimisticAgent({ chatId: chat.id, agentId: nextAgentId });
    updateChat.mutate(
      { id: chat.id, input: { agentId: nextAgentId } },
      {
        onSuccess: updated => {
          setOptimisticAgent(current =>
            current?.chatId === updated.id && current.agentId === updated.agentId ? null : current,
          );
        },
        onError: () => {
          setOptimisticAgent(current =>
            current?.chatId === chat.id && current.agentId === nextAgentId ? null : current,
          );
        },
      },
    );
  }

  async function send(input: SendChatMessageInput): Promise<boolean> {
    try {
      await sendMessage.mutateAsync({ id, input });
      return true;
    } catch {
      return false;
    }
  }

  async function stop(runId: string) {
    try {
      const result = await stopRun.mutateAsync({ chatId: id, runId });
      if (result.restoredDraft !== null) {
        recoverAndAck(id, runId, result.restoredDraft);
      }
    } catch {
      // Error surfaced via stopRun.error in ChatStreamTurn or queued runs panel.
    }
  }

  const activeRun = detail?.activeRun && (detail.activeRun.status === "claimed" || detail.activeRun.status === "running")
    ? detail.activeRun
    : null;

  return {
    id,
    workspace,
    currentUserId: me.user.id,
    draftScope,
    draftStore,
    chatQuery,
    agentsQuery,
    runtimesQuery,
    membersQuery,
    detail,
    chat,
    notFound,
    selectedAgentId,
    selectAgent,
    agent,
    runtime,
    agentLabel,
    executor,
    orderedMessages,
    runSummaryById,
    activeEarlier,
    canLoadEarlier,
    loadEarlier,
    activeRun,
    queuedRuns: detail?.queuedRuns ?? [],
    sendMessage,
    stopRun,
    restoreChat,
    updateChat,
    ackRecovery,
    ackError,
    persistenceError,
    triggerAck,
    send,
    stop,
  };
}

export type ChatConversation = ReturnType<typeof useChatConversation>;

/** Draft persistence and recovery acknowledgement problems, with a manual retry for the latter. */
export function ChatWakeupsBanner({ chatId, archived = false }: { chatId: string; archived?: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const wakeupsQuery = useChatWakeups(api, workspace.id, chatId);
  const createWakeup = useCreateChatWakeupMutation(api, workspace.id);
  const updateWakeup = useUpdateWakeupMutation(api, workspace.id);
  const deleteWakeup = useDeleteWakeupMutation(api, workspace.id);

  const [open, setOpen] = useState(false);
  const [scheduling, setScheduling] = useState(false);
  const [preset, setPreset] = useState<WakeupPreset>("30m");
  const [customTime, setCustomTime] = useState("");
  const [prompt, setPrompt] = useState("");
  const [formError, setFormError] = useState<string>();

  const supported = typeof (api as { createChatWakeup?: unknown }).createChatWakeup === "function";
  const wakeups = wakeupsQuery.data?.wakeups ?? [];
  const pendingWakeups = wakeups.filter(w => w.status === "pending");
  const nextPending = pendingWakeups[0];
  const mutationBusy = createWakeup.isPending || updateWakeup.isPending || deleteWakeup.isPending;

  if (archived && wakeups.length === 0) return null;
  if (!supported && wakeups.length === 0) return null;

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    const trimmed = prompt.trim();
    if (!trimmed) {
      setFormError(t("wakeupPromptRequired"));
      return;
    }
    const chosen = WAKEUP_PRESETS.find(item => item.value === preset);
    let fireAt: string | undefined;
    let delayMinutes: number | undefined = chosen?.minutes;
    if (preset === "custom") {
      const parsedMs = Date.parse(customTime);
      if (!Number.isFinite(parsedMs)) {
        setFormError(t("wakeupTimeRequired"));
        return;
      }
      fireAt = new Date(parsedMs).toISOString();
      delayMinutes = undefined;
    }
    setFormError(undefined);
    try {
      await createWakeup.mutateAsync({
        chatId,
        input: {
          prompt: trimmed,
          ...(fireAt !== undefined ? { fireAt } : {}),
          ...(delayMinutes !== undefined ? { delayMinutes } : {}),
        },
      });
      setPrompt("");
      setCustomTime("");
      setScheduling(false);
      setOpen(true);
    } catch (cause) {
      setFormError(chatErrorMessage(cause));
    }
  }

  return (
    <div
      role="region"
      aria-label={t("chatWakeupsBannerLabel")}
      data-chat-wakeups={chatId}
      className="shrink-0 border-b border-divider/80 bg-surface-subtle/40 px-4 py-1.5 text-caption"
    >
      <div className="mx-auto flex max-w-3xl flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {pendingWakeups.length > 0 ? (
            <button
              type="button"
              onClick={() => setOpen(v => !v)}
              className="inline-flex cursor-pointer items-center gap-1.5"
            >
              <Badge tone="info">{t("wakeupPendingSummary", { count: pendingWakeups.length })}</Badge>
              {nextPending && (
                <span className="text-muted">
                  <IssueTime value={nextPending.fireAt} />
                </span>
              )}
            </button>
          ) : (
            <span className="text-muted">{t("chatWakeupsBannerLabel")}</span>
          )}
        </div>
        <div className="flex items-center gap-1.5">
          {wakeups.length > 0 && (
            <Button variant="ghost" size="sm" className="min-h-6 px-2 text-dense" onClick={() => setOpen(v => !v)}>
              {open ? "▴" : "▾"}
            </Button>
          )}
          {!archived && (
            <Button
              variant="ghost"
              size="sm"
              className="min-h-6 gap-1 px-2 text-dense"
              onClick={() => {
                setFormError(undefined);
                setOpen(true);
                setScheduling(s => !s);
              }}
            >
              <span aria-hidden="true" className="[&_svg]:size-3"><PlusIcon /></span>
              <span>{t("wakeupScheduleButton")}</span>
            </Button>
          )}
        </div>
      </div>

      {open && (
        <div className="mx-auto mt-2 grid max-w-3xl gap-2.5 pb-1.5">
          {scheduling && !archived && (
            <form onSubmit={event => void handleSubmit(event)} className="grid gap-2 rounded-control border border-divider bg-surface p-2.5">
              <div className="flex flex-wrap gap-1">
                {WAKEUP_PRESETS.map(option => (
                  <button
                    key={option.value}
                    type="button"
                    aria-pressed={preset === option.value}
                    onClick={() => {
                      setPreset(option.value);
                      setFormError(undefined);
                    }}
                    className={`cursor-pointer rounded-full border px-2 py-0.5 text-dense transition-colors ${
                      preset === option.value
                        ? "border-action/50 bg-info-surface font-medium text-info-ink"
                        : "border-divider bg-surface-subtle text-muted hover:text-ink"
                    }`}
                  >
                    {t(option.label)}
                  </button>
                ))}
              </div>
              {preset === "custom" && (
                <Field label={t("wakeupCustomTimeLabel")}>
                  {props => (
                    <Input
                      {...props}
                      type="datetime-local"
                      value={customTime}
                      disabled={createWakeup.isPending}
                      onChange={event => {
                        setCustomTime(event.currentTarget.value);
                        setFormError(undefined);
                      }}
                    />
                  )}
                </Field>
              )}
              <Field label={t("wakeupPromptLabel")} error={formError}>
                {props => (
                  <Textarea
                    {...props}
                    rows={2}
                    placeholder={t("wakeupPromptPlaceholder")}
                    disabled={createWakeup.isPending}
                    value={prompt}
                    onChange={event => {
                      setPrompt(event.currentTarget.value);
                      setFormError(undefined);
                    }}
                  />
                )}
              </Field>
              <div className="flex flex-wrap gap-1.5">
                <Button type="submit" size="sm" loading={createWakeup.isPending}>
                  {t("wakeupSubmit")}
                </Button>
                <Button variant="ghost" size="sm" disabled={createWakeup.isPending} onClick={() => setScheduling(false)}>
                  {t("cancel")}
                </Button>
              </div>
            </form>
          )}

          {wakeups.length > 0 ? (
            <ul className="grid gap-2">
              {wakeups.map(wakeup => (
                <WakeupItemCard
                  key={wakeup.id}
                  wakeup={wakeup}
                  slug={workspace.slug}
                  busy={mutationBusy}
                  onReschedule30m={() => {
                    updateWakeup.mutate({
                      id: wakeup.id,
                      chatId,
                      input: { fireAt: plusThirtyMinutesIso(wakeup.fireAt) },
                    });
                  }}
                  onRescheduleCustom={fireAt => {
                    updateWakeup.mutate({
                      id: wakeup.id,
                      chatId,
                      input: { fireAt },
                    });
                  }}
                  onCancel={() => {
                    updateWakeup.mutate({
                      id: wakeup.id,
                      chatId,
                      input: { status: "cancelled" },
                    });
                  }}
                  onDelete={() => {
                    deleteWakeup.mutate({ id: wakeup.id, chatId });
                  }}
                />
              ))}
            </ul>
          ) : (
            !scheduling && <p className="text-caption text-muted">{t("wakeupEmpty")}</p>
          )}

          {(updateWakeup.isError || deleteWakeup.isError) && (
            <Callout tone="warning" role="alert">
              {chatErrorMessage(updateWakeup.error ?? deleteWakeup.error)}
            </Callout>
          )}
        </div>
      )}
    </div>
  );
}

export function ChatConversationAlerts({ conversation }: { conversation: ChatConversation }) {
  const { persistenceError, ackError, ackRecovery, triggerAck, id } = conversation;
  return (
    <>
      {persistenceError && <Callout tone="warning" role="alert">{persistenceError}</Callout>}
      {ackError && (
        <Callout tone="warning" role="alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{t("chatDraftAckFailed", { error: ackError.message })}</span>
            <Button
              variant="ghost"
              loading={ackRecovery.isPending}
              onClick={() => triggerAck(id, ackError.runId, true)}
            >
              {t("chatDraftAckRetry")}
            </Button>
          </div>
        </Callout>
      )}
    </>
  );
}

/**
 * The scrolling transcript (messages, live turn, queued turns) above the composer. `compact` tightens the
 * spacing for narrow surfaces such as the quick-chat drawer. Callers render it only once the chat loaded.
 */
export function ChatConversationPane({ conversation, compact = false }: {
  conversation: ChatConversation;
  compact?: boolean;
}) {
  const api = useApi();
  const navigation = useNavigation();
  const {
    id, workspace, currentUserId, draftScope, draftStore, detail, chat, selectedAgentId, selectAgent, agent, agentLabel, executor,
    agentsQuery, runtimesQuery, membersQuery,
    orderedMessages, runSummaryById, activeEarlier, canLoadEarlier, loadEarlier, activeRun, queuedRuns, sendMessage, stopRun,
    restoreChat, updateChat, send, stop,
  } = conversation;
  const [scrolledUp, setScrolledUp] = useState(false);
  const [inspectedRun, setInspectedRun] = useState<{ runId: string; runSummary?: ChatRunSummary; initialRun?: Run; agentId?: string } | null>(null);
  const composerRef = useRef<ChatComposerHandle>(null);
  const linkedRunId = compact ? null : (new URLSearchParams(navigation.search).get("run")?.trim() || null);
  const openedLinkedRunRef = useRef<string | null>(null);

  useEffect(() => {
    setInspectedRun(null);
  }, [id]);

  useEffect(() => {
    if (!linkedRunId) {
      openedLinkedRunRef.current = null;
      return;
    }
    if (!chat) return;
    const key = `${chat.id}:${linkedRunId}`;
    if (openedLinkedRunRef.current === key) return;
    openedLinkedRunRef.current = key;
    const initialRun = activeRun?.id === linkedRunId
      ? activeRun
      : queuedRuns.find(run => run.id === linkedRunId);
    const runSummary = runSummaryById.get(linkedRunId);
    setInspectedRun({ runId: linkedRunId, runSummary, initialRun });
  }, [activeRun, chat, linkedRunId, queuedRuns, runSummaryById]);

  const hasSquadMention = orderedMessages.some(message => message.body.includes("mention://squad/"));
  const hasProjectMention = orderedMessages.some(message => message.body.includes("mention://project/"));
  const hasWorkflowMention = orderedMessages.some(message => message.body.includes("mention://workflow/"));
  const squadsQuery = useSquads(api, workspace.id, { enabled: hasSquadMention });
  const projectsQuery = useQuery({ ...projectsQueryOptions(api, workspace.id), enabled: hasProjectMention });
  const workflowsQuery = useQuery({ ...workflowsQueryOptions(api, workspace.id), enabled: hasWorkflowMention });

  const stoppingRunId = stopRun.isPending ? stopRun.variables?.runId : undefined;
  const queuedStopError = stopRun.isError && (!activeRun || stopRun.variables?.runId !== activeRun.id)
    ? chatErrorMessage(stopRun.error)
    : undefined;
  const transcriptEmpty = orderedMessages.length === 0 && !activeRun && queuedRuns.length === 0;
  const lastMessageId = orderedMessages[orderedMessages.length - 1]?.id;

  // Keep following the newest turn while the reader is at the bottom; leave them alone once they scroll up.
  const scrollRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const followRef = useRef(true);
  useLayoutEffect(() => {
    followRef.current = true;
    setScrolledUp(false);
  }, [id]);
  useLayoutEffect(() => {
    const scroller = scrollRef.current;
    if (scroller && followRef.current) scroller.scrollTop = scroller.scrollHeight;
  }, [id, lastMessageId, activeRun?.id, queuedRuns.length]);
  const hasTranscript = detail !== undefined;
  useEffect(() => {
    const scroller = scrollRef.current;
    const content = contentRef.current;
    if (!scroller || !content || typeof ResizeObserver === "undefined") return;
    // Streaming replies grow without new messages, so follow size changes too.
    const observer = new ResizeObserver(() => {
      if (followRef.current) scroller.scrollTop = scroller.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, [hasTranscript]);

  function jumpToBottom() {
    const scroller = scrollRef.current;
    if (!scroller) return;
    followRef.current = true;
    setScrolledUp(false);
    scroller.scrollTo({ top: scroller.scrollHeight, behavior: "smooth" });
  }

  if (!chat) return null;

  const members = membersQuery.data?.members ?? [];
  const membersReady = !membersQuery.isPending;
  const membersTruncated = membersQuery.data?.truncated ?? false;
  const allAgents = agentsQuery.data?.agents;
  const allRuntimes = runtimesQuery.data?.runtimes;
  const dotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;

  const streamAgent = activeRun ? findById(allAgents, activeRun.agentId) : undefined;
  const streamAgentLabel = activeRun
    ? (streamAgent
      ? (streamAgent.archivedAt !== null ? t("agentArchivedName", { name: streamAgent.name }) : streamAgent.name)
      : (activeRun.agentId === selectedAgentId ? agentLabel : agentName(activeRun.agentId, allAgents)))
    : agentLabel;

  const transcriptEntries = useMemo(() => {
    const runAgentById = new Map<string, string>();
    for (const msg of orderedMessages) {
      if (msg.role === "assistant" && msg.runId && msg.authorId) {
        runAgentById.set(msg.runId, msg.authorId);
      }
    }
    if (activeRun) runAgentById.set(activeRun.id, activeRun.agentId);
    for (const queuedRun of queuedRuns) runAgentById.set(queuedRun.id, queuedRun.agentId);

    const items: Array<{ message: ChatMessage; previous?: ChatMessage; handoffToAgentId?: string }> = [];
    let lastResponderId: string | undefined;

    for (let index = 0; index < orderedMessages.length; index += 1) {
      const message = orderedMessages[index]!;
      let responderId: string | undefined;
      if (message.role === "assistant") {
        responderId = message.authorId || undefined;
      } else {
        responderId = message.runId ? runAgentById.get(message.runId) : undefined;
        if (!responderId) {
          const next = orderedMessages[index + 1];
          if (next?.role === "assistant") responderId = next.authorId || undefined;
        }
      }

      let handoffToAgentId: string | undefined;
      if (responderId) {
        if (lastResponderId !== undefined && responderId !== lastResponderId) {
          handoffToAgentId = responderId;
        }
        lastResponderId = responderId;
      }

      items.push({
        message,
        previous: orderedMessages[index - 1],
        handoffToAgentId,
      });
    }

    const activeRunHandoffAgentId = activeRun && lastResponderId !== undefined && activeRun.agentId !== lastResponderId
      ? activeRun.agentId
      : undefined;

    return { items, activeRunHandoffAgentId };
  }, [orderedMessages, activeRun, queuedRuns]);
  const conversationVoiceTerms = useMemo(() => {
    const terms: string[] = [];
    if (agentLabel) terms.push(agentLabel);
    for (const item of agentsQuery.data?.agents ?? []) {
      if (!item.archivedAt) terms.push(item.name);
    }
    for (const member of members) terms.push(member.name);
    for (const squad of squadsQuery.data?.squads ?? []) {
      if (!squad.archivedAt) terms.push(squad.name);
    }
    for (const project of projectsQuery.data?.projects ?? []) terms.push(project.name);
    for (const workflow of workflowsQuery.data?.workflows ?? []) terms.push(workflow.name);
    return terms;
  }, [
    agentLabel,
    agentsQuery.data?.agents,
    members,
    squadsQuery.data?.squads,
    projectsQuery.data?.projects,
    workflowsQuery.data?.workflows,
  ]);

  return (
    <>
      <ChatWakeupsBanner chatId={chat.id} archived={chat.archivedAt !== null} />
      <div className="relative flex min-h-0 flex-1 flex-col">
        <div
          ref={scrollRef}
          className="min-h-0 flex-1 overflow-y-auto"
          onScroll={event => {
            const target = event.currentTarget;
            const atBottom = target.scrollHeight - target.scrollTop - target.clientHeight <= STICK_TO_BOTTOM_THRESHOLD;
            followRef.current = atBottom;
            setScrolledUp(!atBottom);
          }}
        >
          <section
            ref={contentRef}
            className={compact
              ? "grid w-full min-w-0 gap-3 px-3 py-4"
              : "mx-auto grid w-full max-w-3xl min-w-0 gap-3.5 px-4 py-5 md:px-6"}
            aria-label={t("chatMessagesLabel")}
          >
            {canLoadEarlier && (
              <div className="justify-self-center">
                <Button
                  variant="ghost"
                  loading={activeEarlier.loading}
                  onClick={() => void loadEarlier()}
                >
                  {t("chatLoadEarlier")}
                </Button>
              </div>
            )}

            {activeEarlier.error !== undefined && (
              <Callout tone="warning" role="alert">{chatErrorMessage(activeEarlier.error)}</Callout>
            )}

            {transcriptEmpty && (
              <div className={`grid justify-items-center gap-4 text-center ${compact ? "py-6" : "py-10"}`}>
                <Avatar name={agentLabel} kind="agent" size={compact ? "md" : "lg"}
                  avatar={agent?.avatar} seed={agent?.id ?? chat.agentId} isChiefOfStaff={agent?.isChiefOfStaff}
                  badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
                <div className="grid max-w-md justify-items-center gap-1">
                  <div className="flex flex-wrap items-center justify-center gap-1.5">
                    <p className="font-semibold text-ink">{agentLabel}</p>
                    {agent?.isChiefOfStaff && <Badge tone="info">{t("chatChiefOfStaffBadge")}</Badge>}
                  </div>
                  <p className="text-caption text-muted">{t("chatMessagesEmpty")}</p>
                </div>
                {agent?.isChiefOfStaff && !chat.archivedAt && agent.archivedAt === null && (() => {
                  const visibleStarters = CHIEF_OF_STAFF_STARTERS.filter(
                    starter => !starter.adminOnly || workspace.role !== "member",
                  );
                  if (!visibleStarters.length) return null;
                  const gridClass = compact || visibleStarters.length === 1
                    ? "max-w-md grid-cols-1"
                    : visibleStarters.length === 2
                      ? "sm:grid-cols-2"
                      : "sm:grid-cols-3";
                  return (
                    <div
                      role="group"
                      aria-label={t("chatChiefStartersLabel")}
                      className={`grid w-full gap-2.5 text-left ${gridClass}`}
                    >
                      {visibleStarters.map(starter => (
                        <button
                          key={starter.id}
                          type="button"
                          onClick={() => draftStore.getState().setDraft(starter.prompt)}
                          className="grid cursor-pointer content-start gap-1.5 rounded-panel border border-divider bg-surface p-3.5 text-left transition-colors hover:border-action/50 hover:bg-info-surface/50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
                        >
                          <span className="text-control font-semibold text-ink">{starter.title}</span>
                          <span className="text-caption leading-relaxed text-muted">{starter.description}</span>
                        </button>
                      ))}
                    </div>
                  );
                })()}
              </div>
            )}

            {transcriptEntries.items.map(({ message, previous, handoffToAgentId }) => {
              const summary = message.runId ? runSummaryById.get(message.runId) : undefined;
              const runId = message.role === "assistant" ? message.runId : null;
              return (
                <div key={message.id} className="contents">
                  {handoffToAgentId && (
                    <ChatAgentHandoffDivider
                      agentId={handoffToAgentId}
                      agents={allAgents}
                      runtimes={allRuntimes}
                    />
                  )}
                  <ChatMessageCard
                    message={message}
                    previous={previous}
                    agentLabel={agentLabel}
                    agentId={selectedAgentId ?? chat.agentId}
                    canManageAgent={workspace.role !== "member"}
                    slug={workspace.slug}
                    members={members}
                    agents={allAgents}
                    runtimes={allRuntimes}
                    squads={squadsQuery.data?.squads}
                    projects={projectsQuery.data?.projects}
                    workflows={workflowsQuery.data?.workflows}
                    membersReady={membersReady}
                    membersTruncated={membersTruncated}
                    chatVisibility={chat.visibility}
                    currentUserId={currentUserId}
                    compact={compact}
                    runSummary={summary}
                    onOpenRunLog={runId ? () => setInspectedRun({
                      runId,
                      runSummary: summary,
                      agentId: message.authorId || chat.agentId,
                    }) : undefined}
                  />
                </div>
              );
            })}

            {!chat.archivedAt && (agent === undefined || agent.archivedAt === null) && executor.canProceed && (
              <ChatFollowUpChips
                workspaceId={workspace.id}
                chatId={chat.id}
                latestMessage={orderedMessages[orderedMessages.length - 1]}
                activeRun={activeRun}
                queuedRunsCount={queuedRuns.length}
                isSending={sendMessage.isPending}
                onSendPrompt={prompt => send({
                  body: prompt,
                  client_op_id: generateClientOpId(),
                  ...(selectedAgentId ? { agentId: selectedAgentId } : {}),
                })}
                onInsertPrompt={prompt => {
                  if (composerRef.current) {
                    composerRef.current.setPromptAndFocus(prompt);
                  } else {
                    draftStore.getState().setDraft(prompt);
                  }
                }}
              />
            )}

            {activeRun && (
              <>
                {transcriptEntries.activeRunHandoffAgentId && (
                  <ChatAgentHandoffDivider
                    agentId={transcriptEntries.activeRunHandoffAgentId}
                    agents={allAgents}
                    runtimes={allRuntimes}
                  />
                )}
                <ChatStreamTurn
                  chatId={chat.id}
                  activeRun={activeRun}
                  agentLabel={streamAgentLabel}
                  agent={streamAgent ?? (activeRun.agentId === selectedAgentId ? agent : undefined)}
                  members={members}
                  membersReady={membersReady}
                  membersTruncated={membersTruncated}
                  stopping={stoppingRunId === activeRun.id}
                  stopError={stopRun.isError && stopRun.variables?.runId === activeRun.id ? chatErrorMessage(stopRun.error) : undefined}
                  onStop={() => void stop(activeRun.id)}
                  onOpenRunLog={() => setInspectedRun({ runId: activeRun.id, initialRun: activeRun, agentId: activeRun.agentId })}
                />
              </>
            )}

            {queuedRuns.length > 0 && (
              <Callout tone="info" role="status">
                <div className="grid gap-3 text-caption">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-medium">
                      {t("chatQueuedCount", { count: queuedRuns.length })}
                    </span>
                    <span className="text-muted">{t("chatQueuedHint")}</span>
                  </div>
                  <ol className="grid gap-2">
                    {queuedRuns.map((queuedRun, index) => {
                      const linkedMessage = orderedMessages.find(
                        message => message.runId === queuedRun.id && message.role === "user",
                      );
                      return (
                        <li
                          key={queuedRun.id}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface px-3 py-2"
                        >
                          <div className="grid min-w-0 gap-0.5">
                            <span className="font-medium text-ink">
                              {t("chatQueuedItemLabel", { index: index + 1 })}
                            </span>
                            {linkedMessage && (
                              <span className="truncate text-muted">{linkedMessage.body}</span>
                            )}
                          </div>
                          <div className="flex shrink-0 items-center gap-2">
                            <IssueTime value={queuedRun.createdAt} />
                            <Button
                              variant="ghost"
                              loading={stoppingRunId === queuedRun.id}
                              disabled={stopRun.isPending}
                              onClick={() => void stop(queuedRun.id)}
                            >
                              {t("chatStop")}
                            </Button>
                          </div>
                        </li>
                      );
                    })}
                  </ol>
                  {queuedStopError && (
                    <Callout tone="warning" role="alert">{queuedStopError}</Callout>
                  )}
                </div>
              </Callout>
            )}
          </section>
        </div>

        {scrolledUp && (
          <div className="pointer-events-none absolute inset-x-0 bottom-3 flex justify-center">
            <Button
              variant="ghost"
              className="pointer-events-auto min-h-8 gap-1.5 rounded-full border border-divider bg-surface px-3 py-1 text-caption shadow-(--shadow-popover)"
              onClick={jumpToBottom}
            >
              <ArrowDownIcon />
              <span>{t("chatJumpToBottom")}</span>
            </Button>
          </div>
        )}
      </div>

      <div className="shrink-0 border-t border-divider bg-surface">
        {!chat.archivedAt && <ChatIssueAttachment scope={draftScope} />}
        <ChatComposer
          draftScope={draftScope}
          composerRef={composerRef}
          knownVoiceTerms={conversationVoiceTerms}
          compact={compact}
          chatArchived={chat.archivedAt !== null}
          agentArchived={agent !== undefined && agent.archivedAt !== null}
          executorBlocked={!executor.canProceed}
          executorBlockedTone={executor.status === "error" ? "warning" : "info"}
          executorBlockedMessage={executor.gateHint}
          executorNotice={executor.status === "unbound" ? t("chatComposerUnboundHint") : undefined}
          suggestions={transcriptEmpty && !agent?.isChiefOfStaff ? OPENING_SUGGESTIONS : undefined}
          activeRun={activeRun}
          agents={allAgents}
          runtimes={allRuntimes}
          selectedAgentId={selectedAgentId ?? chat.agentId}
          switchingAgent={updateChat.isPending}
          onSelectAgent={selectAgent}
          sending={sendMessage.isPending}
          restoringChat={restoreChat.isPending}
          autoMode={chat.autoMode}
          autoModePending={updateChat.isPending}
          onToggleAutoMode={() => updateChat.mutate({ id: chat.id, input: { auto_mode: !chat.autoMode } })}
          error={sendMessage.isError ? chatErrorMessage(sendMessage.error) : updateChat.isError ? chatErrorMessage(updateChat.error) : undefined}
          onSend={send}
          onRestoreChat={() => restoreChat.mutate(chat.id)}
        />
      </div>
      {inspectedRun && (
        <RunLogModal
          runId={inspectedRun.runId}
          chatId={chat.id}
          runSummary={inspectedRun.runSummary ?? runSummaryById.get(inspectedRun.runId)}
          initialRun={inspectedRun.initialRun}
          agentId={inspectedRun.agentId ?? chat.agentId}
          onClose={() => setInspectedRun(null)}
        />
      )}
    </>
  );
}
