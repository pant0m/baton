"use client";

import {
  ApiError,
  membersQueryOptions,
  paths,
  useAckChatDraftRecovery,
  useArchiveChat,
  useChat,
  useDeleteChat,
  useRestoreChat,
  useSendChatMessage,
  useStopChatRun,
  useUpdateChat,
  type ChatMessage,
  type Member,
  type SendChatMessageInput,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { format, t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { IssueTime } from "../issues/issue-display";
import { Markdown } from "../issues/markdown";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeStatus, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { ChatComposer, chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";
import { useChatDraftScopeStore } from "./chat-draft-store";
import { ChatStreamTurn } from "./chat-stream-turn";

const CHAT_MESSAGES_PAGE_LIMIT = 100;
const MAX_AUTO_ACK_ATTEMPTS = 2;
// How close to the bottom (px) still counts as following the conversation.
const STICK_TO_BOTTOM_THRESHOLD = 80;
const OPENING_SUGGESTIONS = [
  tChats("chatSuggestionOverview"),
  tChats("chatSuggestionReview"),
  tChats("chatSuggestionPlan"),
];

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

function ChatMessageCard({
  message,
  agentLabel,
  slug,
  members,
  membersReady,
  membersTruncated,
}: {
  message: ChatMessage;
  agentLabel: string;
  slug: string;
  members: readonly Member[];
  membersReady: boolean;
  membersTruncated: boolean;
}) {
  const isUser = message.role === "user";
  const [copyStatus, setCopyStatus] = useState<"idle" | "copied" | "failed">("idle");

  useEffect(() => {
    if (copyStatus === "idle") return;
    const timer = setTimeout(() => setCopyStatus("idle"), 2_000);
    return () => clearTimeout(timer);
  }, [copyStatus]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(message.body);
      setCopyStatus("copied");
    } catch {
      setCopyStatus("failed");
    }
  }

  return (
    <article
      className={`grid min-w-0 gap-2 rounded-panel p-4 ${isUser ? "bg-info-surface" : "border border-divider bg-surface"}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-caption text-muted">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium text-ink">{isUser ? tChats("chatRoleUser") : agentLabel}</span>
          {message.status === "cancelled" && <Badge>{tChats("chatMessageCancelled")}</Badge>}
          {message.status === "failed" && <Badge>{tChats("chatMessageFailed")}</Badge>}
          {isUser && message.steeredRunId && <Badge>{tChats("chatMessageSteered")}</Badge>}
        </div>
        <div className="flex items-center gap-1">
          <IssueTime value={message.createdAt} />
          <Button variant="ghost" className="min-h-8 px-2 py-1 text-caption" onClick={() => void copy()}>
            {copyStatus === "copied"
              ? tChats("chatCopied")
              : copyStatus === "failed" ? tChats("chatCopyFailed") : tChats("chatCopyMessage")}
          </Button>
        </div>
      </div>
      <Markdown
        source={message.body}
        slug={slug}
        members={members}
        membersReady={membersReady}
        membersTruncated={membersTruncated}
      />
    </article>
  );
}

interface EarlierMessagesState {
  chatId: string;
  messages: ChatMessage[];
  hasEarlier: boolean | null;
  nextBeforeTurnSeq?: number | null;
  loading: boolean;
  error?: unknown;
}

export function ChatDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const { push } = useNavigation();

  const draftScope = useMemo(
    () => ({ userId: me.user.id, workspaceId: workspace.id, chatId: id }),
    [me.user.id, workspace.id, id],
  );
  const draftStore = useChatDraftScopeStore(draftScope);

  const updateChat = useUpdateChat(api, workspace.id);
  const sendMessage = useSendChatMessage(api, workspace.id);
  const stopRun = useStopChatRun(api, workspace.id);
  const ackRecovery = useAckChatDraftRecovery(api, workspace.id);
  const archiveChat = useArchiveChat(api, workspace.id);
  const restoreChat = useRestoreChat(api, workspace.id);
  const deleteChat = useDeleteChat(api, workspace.id);

  const [deletingId, setDeletingId] = useState<string>();
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const [titleError, setTitleError] = useState<string>();
  const [ackError, setAckError] = useState<{ runId: string; message: string } | null>(null);
  const [persistenceError, setPersistenceError] = useState<string | null>(null);
  const [earlier, setEarlier] = useState<EarlierMessagesState>({
    chatId: id,
    messages: [],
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

  const deleting = deletingId === id;
  const deleted = deleteChat.variables === id && deleteChat.isSuccess;

  const chatQuery = useChat(api, workspace.id, id, { enabled: !deleting && !deleted });
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));

  const detail = chatQuery.data;
  const chat = detail?.chat;
  const pendingRecovery = detail?.pendingDraftRecovery ?? null;
  const notFound = chatQuery.error instanceof ApiError && chatQuery.error.status === 404;

  const agents = agentsQuery.data?.agents;
  const runtimes = runtimesQuery.data?.runtimes;
  const members = membersQuery.data?.members ?? [];
  const agent = agents?.find(item => item.id === chat?.agentId);
  const agentLabel = chat ? agentName(chat.agentId, agents) : "";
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
  const executor = describeChatExecutor(agent, runtimes, membersQuery.data?.members, executorContext);

  const activeEarlier = useMemo<EarlierMessagesState>(
    () => (earlier.chatId === id ? earlier : { chatId: id, messages: [], hasEarlier: null, loading: false }),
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
      setPersistenceError(tChats("chatDraftPersistFailed"));
      return;
    }
    setPersistenceError(null);
    triggerAck(chatId, runId, false);
  }, [draftStore, triggerAck]);

  useEffect(() => {
    if (!pendingRecovery || notFound) return;
    recoverAndAck(id, pendingRecovery.runId, pendingRecovery.body);
  }, [id, notFound, pendingRecovery?.runId, pendingRecovery?.body, recoverAndAck]);

  async function handleLoadEarlier() {
    if (!detail || activeEarlier.loading || !canLoadEarlier) return;
    const beforeTurnSeq = activeEarlier.hasEarlier !== null
      ? (activeEarlier.nextBeforeTurnSeq ?? earliestTurnSeq)
      : (detail.nextBeforeTurnSeq ?? earliestTurnSeq);
    if (beforeTurnSeq === undefined || beforeTurnSeq <= 0) return;

    const targetChatId = id;
    setEarlier(prev => {
      const base = prev.chatId === targetChatId ? prev : { chatId: targetChatId, messages: [], hasEarlier: null, loading: false };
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
        const hasMore = older.nextBeforeTurnSeq !== undefined
          ? older.nextBeforeTurnSeq !== null
          : older.messages.length >= CHAT_MESSAGES_PAGE_LIMIT;
        return {
          chatId: targetChatId,
          messages: [...byId.values()],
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

  function openTitleEdit() {
    if (!chat) return;
    setTitleDraft(chat.title);
    setTitleError(undefined);
    updateChat.reset();
    setEditingTitle(true);
  }

  function submitTitle() {
    const trimmed = titleDraft.trim();
    if (!trimmed) {
      setTitleError(tChats("chatTitleRequired"));
      return;
    }
    setTitleError(undefined);
    updateChat.mutate(
      { id, input: { title: trimmed } },
      {
        onSuccess: () => {
          setEditingTitle(false);
        },
      },
    );
  }

  async function handleSend(input: SendChatMessageInput): Promise<boolean> {
    try {
      await sendMessage.mutateAsync({ id, input });
      return true;
    } catch {
      return false;
    }
  }

  async function handleStop(runId: string) {
    try {
      const result = await stopRun.mutateAsync({ chatId: id, runId });
      if (result.restoredDraft !== null) {
        recoverAndAck(id, runId, result.restoredDraft);
      }
    } catch {
      // Error surfaced via stopRun.error in ChatStreamTurn or queued runs panel.
    }
  }

  function handleConfirmDelete() {
    setDeletingId(id);
    deleteChat.mutate(id, {
      onError: () => {
        setDeletingId(current => (current === id ? undefined : current));
      },
      onSuccess: () => {
        setConfirmingDelete(false);
        draftStore.getState().clearDraft({ purge: true });
        push(paths.chats(workspace.slug));
      },
    });
  }

  const activeRun = detail?.activeRun && (detail.activeRun.status === "claimed" || detail.activeRun.status === "running")
    ? detail.activeRun
    : null;
  const queuedRuns = detail?.queuedRuns ?? [];
  const stoppingRunId = stopRun.isPending ? stopRun.variables?.runId : undefined;
  const queuedStopError = stopRun.isError && (!activeRun || stopRun.variables?.runId !== activeRun.id)
    ? chatErrorMessage(stopRun.error)
    : undefined;
  const headerError = archiveChat.isError
    ? chatErrorMessage(archiveChat.error)
    : restoreChat.isError
      ? chatErrorMessage(restoreChat.error)
      : updateChat.isError && !editingTitle
        ? chatErrorMessage(updateChat.error)
        : undefined;

  const transcriptEmpty = orderedMessages.length === 0 && !activeRun && queuedRuns.length === 0;
  const lastMessageId = orderedMessages[orderedMessages.length - 1]?.id;

  // Keep following the newest turn while the reader is at the bottom; leave them alone once they scroll up.
  const scrollRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const followRef = useRef(true);
  useLayoutEffect(() => {
    followRef.current = true;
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

  const backLink = (
    <div className="md:hidden">
      <NavigationLink href={paths.chats(workspace.slug)}>{tChats("chatBackToList")}</NavigationLink>
    </div>
  );

  if (notFound || !detail || !chat) {
    return (
      <section className="grid min-w-0 content-start gap-4 overflow-y-auto p-4 md:p-6">
        {backLink}
        {notFound ? (
          <Callout tone="warning" role="alert">{tChats("chatNotFound")}</Callout>
        ) : (
          <LoadFeedback
            queries={[
              chatQuery,
              ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError),
            ]}
          />
        )}
      </section>
    );
  }

  const membersReady = !membersQuery.isPending;
  const membersTruncated = membersQuery.data?.truncated ?? false;

  return (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="grid shrink-0 gap-2 border-b border-divider bg-surface px-4 py-3 md:px-6">
        {backLink}
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="grid min-w-0 flex-1 gap-2">
            {editingTitle ? (
              <form
                className="flex flex-wrap items-start gap-2"
                onSubmit={event => {
                  event.preventDefault();
                  submitTitle();
                }}
              >
                <div className="min-w-48 flex-1">
                  <Input
                    aria-label={tChats("chatTitleLabel")}
                    value={titleDraft}
                    disabled={updateChat.isPending}
                    aria-invalid={titleError ? true : undefined}
                    onChange={event => {
                      setTitleDraft(event.target.value);
                      if (titleError) setTitleError(undefined);
                    }}
                  />
                  {(titleError || updateChat.isError) && (
                    <p role="alert" className="mt-1 text-caption text-error">
                      {titleError ?? chatErrorMessage(updateChat.error)}
                    </p>
                  )}
                </div>
                <Button type="submit" loading={updateChat.isPending}>{t("save")}</Button>
                <Button
                  variant="ghost"
                  disabled={updateChat.isPending}
                  onClick={() => {
                    setEditingTitle(false);
                    setTitleError(undefined);
                    updateChat.reset();
                  }}
                >
                  {t("cancel")}
                </Button>
              </form>
            ) : (
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <h2 className="text-heading font-semibold tracking-tight wrap-anywhere">
                  {chat.title.trim() || agentLabel}
                </h2>
                {chat.archivedAt && <Badge>{tChats("chatArchivedBadge")}</Badge>}
                <Button variant="ghost" onClick={openTitleEdit}>{tChats("chatRename")}</Button>
              </div>
            )}

            <div className="flex flex-wrap items-center gap-2 text-caption">
              <Badge>{agentLabel}</Badge>
              {agent && (
                <Badge>{agent.model ? format(tChats("chatModelBadge"), { model: agent.model }) : tChats("chatModelDefault")}</Badge>
              )}
              {/* Trust boundary: always name the machine and owner that will see the plaintext. */}
              {executor.status === "ready" && <Badge>{executor.badgeText}</Badge>}
              {executor.status === "ready" && executor.runtimeOnline !== null && (
                <RuntimeStatus online={executor.runtimeOnline} />
              )}
            </div>
          </div>

          <div className="flex flex-wrap gap-2">
            {chat.archivedAt ? (
              <Button
                variant="ghost"
                loading={restoreChat.isPending}
                onClick={() => restoreChat.mutate(chat.id)}
              >
                {tChats("chatRestore")}
              </Button>
            ) : (
              <Button
                variant="ghost"
                loading={archiveChat.isPending}
                onClick={() => archiveChat.mutate(chat.id)}
              >
                {tChats("chatArchive")}
              </Button>
            )}
            <Button
              variant="ghost"
              onClick={() => {
                deleteChat.reset();
                setConfirmingDelete(true);
              }}
            >
              {tChats("chatDelete")}
            </Button>
          </div>
        </div>
        {headerError && <Callout tone="warning" role="alert">{headerError}</Callout>}
        {persistenceError && <Callout tone="warning" role="alert">{persistenceError}</Callout>}
        {ackError && (
          <Callout tone="warning" role="alert">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span>{format(tChats("chatDraftAckFailed"), { error: ackError.message })}</span>
              <Button
                variant="ghost"
                loading={ackRecovery.isPending}
                onClick={() => triggerAck(id, ackError.runId, true)}
              >
                {tChats("chatDraftAckRetry")}
              </Button>
            </div>
          </Callout>
        )}
        <LoadFeedback queries={[chatQuery, ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError)]} />
      </header>

      <div
        ref={scrollRef}
        className="min-h-0 flex-1 overflow-y-auto"
        onScroll={event => {
          const target = event.currentTarget;
          followRef.current = target.scrollHeight - target.scrollTop - target.clientHeight <= STICK_TO_BOTTOM_THRESHOLD;
        }}
      >
        <section
          ref={contentRef}
          className="mx-auto grid w-full max-w-3xl min-w-0 gap-3 px-4 py-4 md:px-6"
          aria-label={tChats("chatMessagesLabel")}
        >
          {canLoadEarlier && (
            <div className="justify-self-center">
              <Button
                variant="ghost"
                loading={activeEarlier.loading}
                onClick={() => void handleLoadEarlier()}
              >
                {tChats("chatLoadEarlier")}
              </Button>
            </div>
          )}

          {activeEarlier.error !== undefined && (
            <Callout tone="warning" role="alert">{chatErrorMessage(activeEarlier.error)}</Callout>
          )}

          {transcriptEmpty && (
            <p className="py-6 text-center text-muted">{tChats("chatMessagesEmpty")}</p>
          )}

          {orderedMessages.map(message => (
            <ChatMessageCard
              key={message.id}
              message={message}
              agentLabel={agentLabel}
              slug={workspace.slug}
              members={members}
              membersReady={membersReady}
              membersTruncated={membersTruncated}
            />
          ))}

          {activeRun && (
            <ChatStreamTurn
              chatId={chat.id}
              activeRun={activeRun}
              agentLabel={agentLabel}
              members={members}
              membersReady={membersReady}
              membersTruncated={membersTruncated}
              stopping={stoppingRunId === activeRun.id}
              stopError={stopRun.isError && stopRun.variables?.runId === activeRun.id ? chatErrorMessage(stopRun.error) : undefined}
              onStop={() => void handleStop(activeRun.id)}
            />
          )}

          {queuedRuns.length > 0 && (
            <Callout tone="info" role="status">
              <div className="grid gap-3 text-caption">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium">
                    {format(tChats("chatQueuedCount"), { count: queuedRuns.length })}
                  </span>
                  <span className="text-muted">{tChats("chatQueuedHint")}</span>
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
                            {format(tChats("chatQueuedItemLabel"), { index: index + 1 })}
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
                            onClick={() => void handleStop(queuedRun.id)}
                          >
                            {tChats("chatStop")}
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

      <div className="shrink-0 border-t border-divider bg-surface">
        <ChatComposer
          draftScope={draftScope}
          chatArchived={chat.archivedAt !== null}
          agentArchived={agent !== undefined && agent.archivedAt !== null}
          executorBlocked={!executor.canProceed}
          executorBlockedTone={executor.status === "error" ? "warning" : "info"}
          executorBlockedMessage={executor.gateHint}
          executorNotice={executor.status === "unbound" ? tChats("chatComposerUnboundHint") : undefined}
          suggestions={transcriptEmpty ? OPENING_SUGGESTIONS : undefined}
          activeRun={activeRun}
          sending={sendMessage.isPending}
          restoringChat={restoreChat.isPending}
          error={sendMessage.isError ? chatErrorMessage(sendMessage.error) : undefined}
          onSend={handleSend}
          onRestoreChat={() => restoreChat.mutate(chat.id)}
        />
      </div>

      {confirmingDelete && (
        <ConfirmDialog
          title={tChats("chatConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteChat.isPending}
          error={deleteChat.isError ? chatErrorMessage(deleteChat.error) : undefined}
          onClose={() => {
            deleteChat.reset();
            setConfirmingDelete(false);
          }}
          onConfirm={handleConfirmDelete}
        >
          <p className="text-muted">{tChats("chatDeleteWarning")}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
