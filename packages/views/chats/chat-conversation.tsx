"use client";

import {
  canAdministerWorkspace,
  ApiError,
  formatMarkdownQuote,
  generateClientOpId,
  paths,
  projectsQueryOptions,
  useAckChatDraftRecovery,
  useChat,
  parseBusyRunConflict,
  useChatWakeups,
  useMarkChatRead,
  useRestoreChat,
  useSendChatMessage,
  useSquads,
  useStopChatRun,
  useUpdateChat,
  workflowsQueryOptions,
  type Agent,
  type ChatMessage,
  type ChatQueuedAction,
  type ChatRunSummary,
  type ChatVisibility,
  type Member,
  type ProjectListItem,
  type Run,
  type SendChatMessageInput,
  type Squad,
  type Workflow,
} from "@baton/core";
import { ArrowDownIcon, Avatar, Badge, Button, Callout, CloseIcon, CopyButton, IconButton, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { agentName } from "../shared/actor-options";
import { formatDateTimeShort, formatTimeShort, t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useChatExecutorData } from "./chat-executor-data";
import { ChatComposer, chatErrorMessage, describeChatExecutor, type ChatComposerHandle } from "./chat-composer";
import { useChatDraftScopeStore, useChatDraftStore } from "./chat-draft-store";
import { ChatWakeupDivider, ChatWakeupPromise } from "./chat-wakeup-transcript";
import { chatWakeupReported } from "./chat-wakeup-status";
import { useChatReviewAnchors } from "./chat-review-anchors";
import { ChatFollowUpChips } from "./chat-followup-chips";
import { appendDraftBlock } from "./chat-draft-text";
import { ChatStreamTurn } from "./chat-stream-turn";
import { ChatMarkdown } from "./chat-markdown";
import { ChatToolSteps } from "./chat-tool-steps";
import { chatColumnClass } from "./chat-column";
import { transcriptMessages } from "./chat-transcript";
import { ChatMessageAttachments } from "./chat-attachments";
import { ChatIssueAction } from "./chat-issue-action";
import { findById, findMember } from "../shared/actor-directory";
import { detectBrowserTimezone } from "../shared/timezone";
import { formatCompactDuration, formatRunTimeWindow } from "../runs/run-display";
import { RunLogModal } from "../runs/run-log-modal";

const ChatWaitingBar = lazy(() => import("./chat-waiting-bar").then(module => ({ default: module.ChatWaitingBar })));

const ChatQueuedMessages = lazy(() => import("./chat-queued-messages").then(module => ({ default: module.ChatQueuedMessages })));
const ChatIssueReviewCard = lazy(() => import("./chat-issue-review-card"));

const CHAT_MESSAGES_PAGE_LIMIT = 100;
const MAX_AUTO_ACK_ATTEMPTS = 2;
// How close to the bottom (px) still counts as following the conversation.
const STICK_TO_BOTTOM_THRESHOLD = 80;
const openingSuggestions = () => [
  t("chatSuggestionOverview"),
  t("chatSuggestionReview"),
  t("chatSuggestionPlan"),
];

export { detectBrowserTimezone };

function chiefOfStaffStarters(profileTimezone: string | null) {
  return [
    {
      id: "setup-board",
      get title() { return t("chatChiefStarterBoardTitle"); },
      get description() { return t("chatChiefStarterBoardDesc"); },
      get prompt() { return t("chatChiefStarterBoardPrompt"); },
    },
    {
      id: "delegate-task",
      get title() { return t("chatChiefStarterTaskTitle"); },
      get description() { return t("chatChiefStarterTaskDesc"); },
      get prompt() { return t("chatChiefStarterTaskPrompt"); },
    },
    {
      id: "daily-digest",
      get title() { return t("chatChiefStarterDigestTitle"); },
      get description() { return t("chatChiefStarterDigestDesc"); },
      get prompt() {
        const timezone = profileTimezone?.trim() || detectBrowserTimezone();
        return timezone
          ? t("chatChiefStarterDigestPrompt", { timezone })
          : t("chatChiefStarterDigestPromptNoTimezone");
      },
    },
  ] as const;
}

function isTransientAckError(error: unknown): boolean {
  if (!(error instanceof ApiError)) return true;
  return error.status === 0 || error.status === 429 || error.status >= 500;
}

function sortMessages(messages: readonly ChatMessage[]): ChatMessage[] {
  return [...messages].sort((left, right) => {
    if (left.turnSeq !== right.turnSeq) return left.turnSeq - right.turnSeq;
    if (left.role !== right.role) {
      if (left.role === "assistant") return 1;
      if (right.role === "assistant") return -1;
    }
    const timeDiff = Date.parse(left.createdAt) - Date.parse(right.createdAt);
    if (timeDiff !== 0) return timeDiff;
    return left.id.localeCompare(right.id);
  });
}

export function ChatMessageCard({
  message,
  previous,
  agentId,
  canManageAgent = false,
  slug,
  members,
  agents,
  squads,
  projects,
  workflows,
  membersReady,
  membersTruncated,
  chatVisibility = "private",
  currentUserId,
  runSummary,
  onOpenRunLog,
  onQuote,
}: {
  message: ChatMessage;
  previous?: ChatMessage;
  agentId?: string;
  canManageAgent?: boolean;
  slug: string;
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  projects?: readonly ProjectListItem[];
  workflows?: readonly Workflow[];
  membersReady: boolean;
  membersTruncated: boolean;
  chatVisibility?: ChatVisibility;
  currentUserId?: string;
  runSummary?: ChatRunSummary;
  onOpenRunLog?: () => void;
  /** Receives text selected in an agent reply, to quote it in the next message. */
  onQuote?: (quote: string) => void;
}) {
  const isUser = message.role === "user";
  const bodyRef = useRef<HTMLDivElement>(null);
  const [selectedQuote, setSelectedQuote] = useState<string | null>(null);
  const isAutopilot = isUser && message.authorType === "autopilot";
  const hasBody = message.body.trim().length > 0;
  const hasAttachments = message.attachments.length > 0;
  const isSharedWorkspaceChat = chatVisibility === "workspace";
  const speakerMember = isUser && !isAutopilot && isSharedWorkspaceChat ? findMember(members, message.authorId) : undefined;
  const turnAgentId = message.authorId || agentId;
  const isSelfUser = !isAutopilot && message.authorId === currentUserId;
  const runDurationMs = !isUser && runSummary
    ? (runSummary.durationMs
      ?? (runSummary.startedAt && runSummary.finishedAt
        ? Math.max(0, Date.parse(runSummary.finishedAt) - Date.parse(runSummary.startedAt))
        : null))
    : null;
  const hasRunDuration = runDurationMs !== null && Number.isFinite(runDurationMs);
  const runMetaLabel = hasRunDuration
    ? t(message.status === "committed" ? "chatReplyElapsed" : "chatRunMetaDuration", { duration: formatCompactDuration(runDurationMs) })
    : undefined;
  const runTimeWindow = !isUser && runSummary
    ? formatRunTimeWindow(runSummary.startedAt, runSummary.finishedAt, runSummary.createdAt)
    : null;
  const actionClass = "opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100";
  const quotable = !isUser && hasBody && onQuote !== undefined;

  function checkSelection() {
    const container = bodyRef.current;
    const selection = typeof window.getSelection === "function" ? window.getSelection() : null;
    if (!container || !selection || selection.isCollapsed) {
      setSelectedQuote(null);
      return;
    }
    // Clip to the reply: a triple-click selection ends just past the paragraph it selects.
    const range = selection.getRangeAt(0).cloneRange();
    const bounds = document.createRange();
    bounds.selectNodeContents(container);
    let clipped = false;
    if (range.compareBoundaryPoints(Range.START_TO_START, bounds) < 0) {
      range.setStart(bounds.startContainer, bounds.startOffset);
      clipped = true;
    }
    if (range.compareBoundaryPoints(Range.END_TO_END, bounds) > 0) {
      range.setEnd(bounds.endContainer, bounds.endOffset);
      clipped = true;
    }
    // Showing the clipped selection also keeps the line breaks the selection's text carries between paragraphs.
    if (clipped) {
      selection.removeAllRanges();
      selection.addRange(range);
    }
    setSelectedQuote(selection.toString().trim() || null);
  }

  function clearSelection() {
    setSelectedQuote(null);
    window.getSelection?.()?.removeAllRanges();
  }
  const replyTime = runSummary?.finishedAt ?? message.createdAt;

  return (
    <article className={isUser && !isAutopilot ? "group ml-auto grid w-fit min-w-0 max-w-[82%] grid-cols-[minmax(0,1fr)] gap-1"
      : "group grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1.5 py-1 text-ink"}>
      {isAutopilot && (
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone="info">{t("chatMessageAutopilot")}</Badge>
          <time className="text-caption tabular-nums text-muted" dateTime={message.createdAt} title={formatDateTimeShort(message.createdAt)}>
            {formatTimeShort(message.createdAt)}
          </time>
        </div>
      )}
      {isUser && !isAutopilot && isSharedWorkspaceChat && !isSelfUser && <span className="text-caption font-medium text-muted">{speakerMember?.name ?? t("chatSpeakerUnknown")}</span>}
      {message.status === "cancelled" && <Badge tone="warning">{t(hasBody ? "chatMessageCancelled" : "chatMessageStopped")}</Badge>}
      {message.status === "failed" && <Badge tone="danger">{t("chatMessageFailed")}</Badge>}
      {message.steeredRunId && <Badge tone="info">{t("chatMessageSteered")}</Badge>}
      {!isUser && runSummary && runSummary.toolCount > 0 && message.runId && (
        <ChatToolSteps chatId={message.chatId} runId={message.runId} count={runSummary.toolCount} />
      )}
      <div className={isAutopilot ? "rounded-control border border-divider bg-surface-subtle/60 px-4 py-2.5 text-ink" : isUser ? "rounded-2xl bg-surface-subtle px-4 py-2.5 text-ink" : undefined}>
      {hasBody && (
        <div ref={bodyRef} onMouseUp={quotable ? checkSelection : undefined} onKeyUp={quotable ? checkSelection : undefined}>
          <ChatMarkdown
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
        </div>
      )}
      {hasAttachments && <div className={hasBody ? "mt-2" : undefined}><ChatMessageAttachments files={message.attachments} /></div>}
      </div>
      {quotable && selectedQuote && (
        <div className="flex w-fit items-center gap-1 rounded-full border border-divider bg-surface py-0.5 ps-1 pe-0.5 shadow-(--shadow-popover)">
          <Button size="sm" variant="ghost" className="min-h-6 px-2 text-caption"
            onMouseDown={event => event.preventDefault()}
            onClick={() => {
              onQuote(selectedQuote);
              clearSelection();
            }}>
            {t("chatQuoteSelection")}
          </Button>
          <IconButton aria-label={t("close")} size="sm" className="size-6!" onClick={clearSelection}><CloseIcon /></IconButton>
        </div>
      )}
      {!isUser && message.status === "committed" && !hasBody && !hasAttachments && (
        <p className="text-caption text-muted">{t("chatMessageNoResponse")}</p>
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
      <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
        {!isUser && <>
          {runMetaLabel && <span title={runTimeWindow?.title}>{runMetaLabel}</span>}
          {runMetaLabel && <span aria-hidden="true">·</span>}
          <time className="tabular-nums" dateTime={replyTime} title={formatDateTimeShort(replyTime)}>{formatTimeShort(replyTime)}</time>
        </>}
        {hasBody && <CopyButton iconOnly className={isUser ? actionClass : undefined} value={message.body}
          copyLabel={t("chatCopyMessage")} copiedLabel={t("chatCopied")} failedLabel={t("chatCopyFailed")} />}
        {onOpenRunLog && <Button variant="ghost" size="sm" className={actionClass} onClick={onOpenRunLog}>{t("runFullLog")}</Button>}
        {(hasBody || hasAttachments || message.publishedIssueId) && <div className={message.publishedIssueId ? undefined : actionClass}>
          <ChatIssueAction message={message} previous={previous} />
        </div>}
      </div>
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
  const [schedulingChatId, setSchedulingChatId] = useState<string>();
  const [earlier, setEarlier] = useState<EarlierMessagesState>({
    chatId: id,
    messages: [],
    runSummaries: [],
    hasEarlier: null,
    loading: false,
  });

  const ackMutateAsyncRef = useRef(ackRecovery.mutateAsync);
  ackMutateAsyncRef.current = ackRecovery.mutateAsync;
  const mountedRef = useRef(true);
  const ackStateRef = useRef(new Map<string, { status: "in_flight" | "acked" | "failed"; attempts: number }>());

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const chatQuery = useChat(api, workspace.id, id, { enabled });
  const { agentsQuery, runtimesQuery, membersQuery, agents, runtimes, executorContext } = useChatExecutorData();

  const detail = chatQuery.data;
  const chat = detail?.chat;
  const pendingRecovery = detail?.pendingDraftRecovery ?? null;
  const notFound = chatQuery.error instanceof ApiError && chatQuery.error.status === 404;

  const agent = findById(agents, chat?.agentId);
  const runtime = agent?.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
  const agentLabel = chat ? agentName(chat.agentId, agents) : "";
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
      void ackMutateAsyncRef.current({ chatId, runId }).then(
        () => {
          ackStateRef.current.set(key, { status: "acked", attempts: attempt });
          if (mountedRef.current) {
            setAckError(current => (current?.runId === runId ? null : current));
          }
        },
        error => {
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

  async function send(input: SendChatMessageInput): Promise<boolean> {
    try {
      await sendMessage.mutateAsync({ id, input });
      return true;
    } catch {
      return false;
    }
  }

  async function stop(runId: string, queuedAction?: ChatQueuedAction): Promise<boolean> {
    try {
      const result = await stopRun.mutateAsync({ chatId: id, runId, queuedAction });
      if (result.restoredDraft !== null) {
        recoverAndAck(id, runId, result.restoredDraft);
      }
      return true;
    } catch {
      return false;
    }
  }

  const activeRun = detail?.activeRun && (detail.activeRun.status === "claimed" || detail.activeRun.status === "running")
    ? detail.activeRun
    : null;

  return {
    id,
    workspace,
    currentUserId: me.user.id,
    currentUserTimezone: me.user.timezone,
    draftScope,
    draftStore,
    chatQuery,
    agentsQuery,
    runtimesQuery,
    membersQuery,
    detail,
    chat,
    notFound,
    schedulingWakeup: schedulingChatId === id,
    openWakeupSchedule: () => setSchedulingChatId(id),
    setSchedulingWakeup: (open: boolean) => setSchedulingChatId(open ? id : undefined),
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
    id, workspace, currentUserId, currentUserTimezone, draftScope, draftStore, detail, chat, agent, agentLabel, executor,
    agentsQuery, membersQuery,
    orderedMessages, runSummaryById, activeEarlier, canLoadEarlier, loadEarlier, activeRun, queuedRuns, sendMessage, stopRun,
    restoreChat, updateChat, send, stop,
  } = conversation;
  const [scrolledUp, setScrolledUp] = useState(false);
  const [inspectedRun, setInspectedRun] = useState<{ runId: string; runSummary?: ChatRunSummary; initialRun?: Run; agentId?: string } | null>(null);
  const composerRef = useRef<ChatComposerHandle>(null);
  const wakeupsQuery = useChatWakeups(api, workspace.id, id, { enabled: Boolean(chat && !chat.docThreadId) });
  const wakeups = wakeupsQuery.data?.wakeups;
  const reportedRunIds = useMemo(() => new Set(orderedMessages.flatMap(message =>
    message.role === "assistant" && message.status === "committed" && message.runId &&
    (message.body.trim() || message.attachments.length) ? [message.runId] : [])), [orderedMessages]);
  const reviewsByMessage = useChatReviewAnchors(workspace.id, currentUserId, agent?.isChiefOfStaff ? agent.id : undefined, orderedMessages);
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
  const conflict = parseBusyRunConflict(sendMessage.error);
  const steerEnded = sendMessage.variables?.input.busy_action === "steer" && !activeRun
    && conflict?.code === "busy_run_state_changed" && conflict.busy_recipients.length === 0;
  const sendError = steerEnded ? t("chatSteerTurnEnded") : sendMessage.isError ? chatErrorMessage(sendMessage.error) : undefined;
  const queuedStopError = stopRun.isError && stopRun.variables?.queuedAction ? chatErrorMessage(stopRun.error) : undefined;
  const hasTextDraft = useChatDraftStore(draftScope, state => Boolean(state.draft));
  const hasDraft = hasTextDraft || Boolean(detail?.draftAttachments.length);
  // An agent without a runtime never starts its queue, so its waiting messages stay in the conversation where
  // they can still be published as issues.
  const queueRuns = Boolean(agent?.runtimeId);
  const shownMessages = useMemo(() => transcriptMessages(orderedMessages, queueRuns ? queuedRuns : []), [orderedMessages, queuedRuns, queueRuns]);
  const transcriptEmpty = orderedMessages.length === 0 && !activeRun && queuedRuns.length === 0;
  const lastMessageId = shownMessages[shownMessages.length - 1]?.id;
  const latestTurnMessage = shownMessages.filter(message => !message.steeredRunId || message.runId).at(-1);
  const unreadMessageId = detail?.unreadMessageId;
  const showingUnreadReply = Boolean(unreadMessageId && orderedMessages.some(message => message.id === unreadMessageId));
  const { mutateAsync: markChatRead } = useMarkChatRead(api, workspace.id);
  const markedReply = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!unreadMessageId || !showingUnreadReply || scrolledUp) return;
    const markVisibleReply = () => {
      if (document.hidden || markedReply.current === unreadMessageId) return;
      markedReply.current = unreadMessageId;
      void markChatRead({ chatId: id, messageId: unreadMessageId }).catch(() => {
        if (markedReply.current === unreadMessageId) markedReply.current = undefined;
      });
    };
    markVisibleReply();
    document.addEventListener("visibilitychange", markVisibleReply);
    return () => document.removeEventListener("visibilitychange", markVisibleReply);
  }, [id, markChatRead, scrolledUp, showingUnreadReply, unreadMessageId]);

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

  const members = membersQuery.data?.members ?? [];
  const membersReady = !membersQuery.isPending;
  const membersTruncated = membersQuery.data?.truncated ?? false;
  const allAgents = agentsQuery.data?.agents;
  const dotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;

  const streamAgent = activeRun ? findById(allAgents, activeRun.agentId) : undefined;
  const streamAgentLabel = activeRun
    ? (streamAgent
      ? (streamAgent.archivedAt !== null ? t("agentArchivedName", { name: streamAgent.name }) : streamAgent.name)
      : (activeRun.agentId === chat?.agentId ? agentLabel : agentName(activeRun.agentId, allAgents)))
    : agentLabel;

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

  if (!chat) return null;
  const canQuote = !chat.docThreadId && !chat.archivedAt && (agent === undefined || agent.archivedAt === null);

  return (
    <>
      <div data-chat-transcript="" className="relative flex min-h-0 flex-1 flex-col">
        <div
          ref={scrollRef}
          className={`min-h-0 flex-1 overflow-y-auto ${transcriptEmpty ? "grid items-center" : ""}`}
          onScroll={event => {
            const target = event.currentTarget;
            const atBottom = target.scrollHeight - target.scrollTop - target.clientHeight <= STICK_TO_BOTTOM_THRESHOLD;
            followRef.current = atBottom;
            setScrolledUp(!atBottom);
          }}
        >
          <section
            ref={contentRef}
            // A single shrinkable track keeps wide code blocks and tables from stretching the column.
            className={`${chatColumnClass(compact)} grid grid-cols-[minmax(0,1fr)] ${compact ? "gap-3 py-4" : "gap-3.5 py-5"}`}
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
                  <h2 className="text-heading font-semibold text-ink">{t("chatWelcomeTitle", { agent: agentLabel })}</h2>
                  {agent?.isChiefOfStaff
                    ? <p className="max-w-md text-caption text-muted">{t("chatChiefOpening", { name: agent.name.trim() || t("chiefDefaultName") })}</p>
                    : agent?.description.trim() && <p className="max-w-md text-caption text-muted wrap-anywhere">{agent.description}</p>}
                </div>
                {!hasDraft && !chat.docThreadId && !chat.archivedAt && !agent?.archivedAt && executor.canProceed && (
                  <div role="group" aria-label={agent?.isChiefOfStaff
                    ? t("chatChiefStartersLabel", { name: agent.name.trim() || t("chiefDefaultName") })
                    : t("chatSuggestionsLabel")} className="grid w-full max-w-sm gap-2">
                    {((agent?.conversationStarters?.length ?? 0) > 0
                      ? agent!.conversationStarters.map(starter => ({ title: starter.label, prompt: starter.prompt }))
                      : agent?.isChiefOfStaff
                        ? chiefOfStaffStarters(currentUserTimezone)
                        : openingSuggestions().map(prompt => ({ title: prompt, prompt }))).map((item, idx) => (
                      <button key={"id" in item ? item.id : `${idx}:${item.title}`} type="button" className="rounded-control border border-divider bg-surface px-3 py-2 text-left text-control hover:bg-surface-subtle"
                        onClick={() => composerRef.current?.setPromptAndFocus(item.prompt)}>
                        <span>{item.title}</span>
                        {"description" in item && <span className="mt-1 block text-caption text-muted">{item.description}</span>}
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}

            {shownMessages.map((message, index) => {
              if (message.wakeupId) {
                return <ChatWakeupDivider key={message.id} body={message.body}
                  wakeup={wakeups?.find(wakeup => wakeup.id === message.wakeupId)} />;
              }
              const summary = message.runId ? runSummaryById.get(message.runId) : undefined;
              const runId = message.role === "assistant" ? message.runId : null;
              return (
                <div key={message.id} className="contents">
                  <ChatMessageCard
                    message={message}
                    previous={shownMessages[index - 1]?.wakeupId ? undefined : shownMessages[index - 1]}
                    agentId={chat.agentId}
                    canManageAgent={canAdministerWorkspace(workspace.role)}
                    slug={workspace.slug}
                    members={members}
                    agents={allAgents}
                    squads={squadsQuery.data?.squads}
                    projects={projectsQuery.data?.projects}
                    workflows={workflowsQuery.data?.workflows}
                    membersReady={membersReady}
                    membersTruncated={membersTruncated}
                    chatVisibility={chat.visibility}
                    currentUserId={currentUserId}
                    runSummary={summary}
                    onQuote={canQuote ? quote => composerRef.current?.appendToDraftAndFocus(`${formatMarkdownQuote(quote)}\n\n`) : undefined}
                    onOpenRunLog={runId ? () => setInspectedRun({
                      runId,
                      runSummary: summary,
                      agentId: message.authorId || chat.agentId,
                    }) : undefined}
                  />
                  {reviewsByMessage.get(message.id)?.map(review => (
                    <Suspense key={review.issueId} fallback={null}>
                      <ChatIssueReviewCard review={review} viewerId={currentUserId} members={members} />
                    </Suspense>
                  ))}
                  {runId && wakeups?.filter(wakeup => wakeup.createdRunId === runId).map(wakeup => (
                    <ChatWakeupPromise key={wakeup.id} wakeup={wakeup} reported={chatWakeupReported(wakeup, reportedRunIds)} />
                  ))}
                </div>
              );
            })}

            {!chat.docThreadId && !chat.archivedAt && (agent === undefined || agent.archivedAt === null) && executor.canProceed && (
              <ChatFollowUpChips
                key={latestTurnMessage?.id ?? chat.id}
                workspaceId={workspace.id}
                chatId={chat.id}
                latestMessage={latestTurnMessage}
                activeRun={activeRun}
                queuedRunsCount={queuedRuns.length}
                isSending={sendMessage.isPending}
                onSendPrompt={prompt => send({
                  body: prompt,
                  client_op_id: generateClientOpId(),
                })}
                onInsertPrompt={prompt => {
                  if (composerRef.current) {
                    composerRef.current.appendToDraftAndFocus(prompt);
                  } else {
                    const state = draftStore.getState();
                    state.setDraft(appendDraftBlock(state.draft, prompt));
                  }
                }}
              />
            )}

            {activeRun && (
              <>
                <ChatStreamTurn
                  key={activeRun.id}
                  chatId={chat.id}
                  activeRun={activeRun}
                  agentLabel={streamAgentLabel}
                  agent={streamAgent ?? agent}
                  members={members}
                  membersReady={membersReady}
                  membersTruncated={membersTruncated}
                  stopError={stopRun.isError && stopRun.variables?.runId === activeRun.id ? chatErrorMessage(stopRun.error) : undefined}
                  onOpenRunLog={() => setInspectedRun({ runId: activeRun.id, initialRun: activeRun, agentId: activeRun.agentId })}
                />
              </>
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

      {!chat.docThreadId && <div className="shrink-0 border-t border-divider bg-surface">
        {(Boolean(wakeups?.length) || Boolean(wakeupsQuery.error) || conversation.schedulingWakeup) && <Suspense fallback={null}>
          <ChatWaitingBar key={chat.id} compact={compact} agents={allAgents} members={members} chatId={chat.id} archived={chat.archivedAt !== null}
            scheduling={conversation.schedulingWakeup} setScheduling={conversation.setSchedulingWakeup}
            wakeups={wakeups} reportedRunIds={reportedRunIds} queryError={wakeupsQuery.error} />
        </Suspense>}
        {(queuedRuns.length > 0 || queuedStopError) && <Suspense fallback={null}>
          <ChatQueuedMessages
            key={`queued:${chat.id}`}
            runs={queuedRuns}
            wakeups={wakeups}
            messages={orderedMessages}
            activeRunId={activeRun?.id}
            compact={compact}
            stoppingRunId={stoppingRunId}
            queueError={queuedStopError}
            activeStopError={stopRun.isError && stopRun.variables?.runId === activeRun?.id ? chatErrorMessage(stopRun.error) : undefined}
            onStop={stop}
            onEdit={() => composerRef.current?.focusInput()}
          />
        </Suspense>}
        <ChatComposer
          key={`composer:${chat.id}`}
          draftScope={draftScope}
          restoredAttachments={detail?.draftAttachments}
          composerRef={composerRef}
          knownVoiceTerms={conversationVoiceTerms}
          compact={compact}
          chatArchived={chat.archivedAt !== null}
          agentArchived={agent !== undefined && agent.archivedAt !== null}
          executorBlocked={!executor.canProceed}
          executorBlockedTone={executor.status === "error" ? "warning" : "info"}
          executorBlockedMessage={executor.gateHint}
          executorNotice={executor.status === "unbound" ? t("chatComposerUnboundHint") : undefined}
          agentLabel={agentLabel}
          activeRun={activeRun}
          onStop={activeRun ? () => void stop(activeRun.id) : undefined}
          stopping={stopRun.isPending}
          sending={sendMessage.isPending}
          restoringChat={restoreChat.isPending}
          autoMode={chat.autoMode}
          autoModePending={updateChat.isPending}
          onToggleAutoMode={() => updateChat.mutate({ id: chat.id, input: { auto_mode: !chat.autoMode } })}
          error={sendError ?? (updateChat.isError ? chatErrorMessage(updateChat.error) : undefined)}
          onSend={send}
          onRestoreChat={() => restoreChat.mutate(chat.id)}
        />
      </div>}
      {inspectedRun && (
        <RunLogModal
          runId={inspectedRun.runId}
          chatId={chat.id}
          runSummary={runSummaryById.get(inspectedRun.runId) ?? inspectedRun.runSummary}
          initialRun={inspectedRun.initialRun}
          agentId={inspectedRun.agentId ?? chat.agentId}
          onClose={() => setInspectedRun(null)}
        />
      )}
    </>
  );
}
