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
import { useEffect, useMemo, useRef, useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { format, t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { IssueTime } from "../issues/issue-display";
import { Markdown } from "../issues/markdown";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeStatus, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { ChatComposer, chatErrorMessage, describeChatExecutor } from "./chat-composer";
import { chatDraftStore, clearChatDraft } from "./chat-draft-store";
import { ChatStreamTurn } from "./chat-stream-turn";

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
        <IssueTime value={message.createdAt} />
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

export function ChatDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();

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

  const ackedRecoveryKeysRef = useRef(new Set<string>());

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
  const executor = describeChatExecutor(agent, runtimes, membersQuery.data?.members);
  const orderedMessages = useMemo(
    () => (detail ? sortMessages(detail.messages) : []),
    [detail],
  );

  // Recover durable server-persisted draft once per run_id and immediately ack so reloads never lose or replay it.
  useEffect(() => {
    if (!pendingRecovery) return;
    const key = `${id}:${pendingRecovery.runId}`;
    chatDraftStore.getState().applyRecoveredDraftOnce(id, pendingRecovery.runId, pendingRecovery.body);
    if (!ackedRecoveryKeysRef.current.has(key)) {
      ackedRecoveryKeysRef.current.add(key);
      ackRecovery.mutate(
        { chatId: id, runId: pendingRecovery.runId },
        {
          onError: () => {
            ackedRecoveryKeysRef.current.delete(key);
          },
        },
      );
    }
  }, [ackRecovery, id, pendingRecovery]);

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
        const key = `${id}:${runId}`;
        chatDraftStore.getState().applyRecoveredDraftOnce(id, runId, result.restoredDraft);
        if (!ackedRecoveryKeysRef.current.has(key)) {
          ackedRecoveryKeysRef.current.add(key);
          ackRecovery.mutate(
            { chatId: id, runId },
            {
              onError: () => {
                ackedRecoveryKeysRef.current.delete(key);
              },
            },
          );
        }
      }
    } catch {
      // Error surfaced via stopRun.error in ChatStreamTurn.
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
        clearChatDraft(id);
        push(paths.chats(workspace.slug));
      },
    });
  }

  const activeRun = detail?.activeRun && (detail.activeRun.status === "claimed" || detail.activeRun.status === "running")
    ? detail.activeRun
    : null;
  const queuedRuns = detail?.queuedRuns ?? [];
  const headerError = archiveChat.isError
    ? chatErrorMessage(archiveChat.error)
    : restoreChat.isError
      ? chatErrorMessage(restoreChat.error)
      : updateChat.isError && !editingTitle
        ? chatErrorMessage(updateChat.error)
        : undefined;

  return (
    <section className="mx-auto grid max-w-4xl min-w-0 gap-6">
      <div className="justify-self-start">
        <NavigationLink href={paths.chats(workspace.slug)}>{tChats("chatBackToList")}</NavigationLink>
      </div>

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

      {detail && chat && (
        <>
          <header className="grid gap-3 rounded-panel border border-divider bg-surface p-4">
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
                  <div className="flex flex-wrap items-center gap-2">
                    <h1 className="text-title font-semibold tracking-tight wrap-anywhere">
                      {chat.title.trim() || agentLabel}
                    </h1>
                    {chat.archivedAt && <Badge>{tChats("chatArchivedBadge")}</Badge>}
                    <Button variant="ghost" onClick={openTitleEdit}>{tChats("chatRename")}</Button>
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-2 text-caption">
                  <Badge>{agentLabel}</Badge>
                  <Badge>{executor.badgeText}</Badge>
                  {executor.runtimeOnline !== null && <RuntimeStatus online={executor.runtimeOnline} />}
                </div>
                <p className="text-caption text-muted">{executor.disclosureText}</p>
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
          </header>

          <section className="grid min-w-0 gap-3" aria-label={tChats("chatsTitle")}>
            {orderedMessages.length === 0 && !activeRun && queuedRuns.length === 0 && (
              <p className="rounded-panel border border-divider bg-surface p-6 text-muted">
                {tChats("chatMessagesEmpty")}
              </p>
            )}

            {orderedMessages.map(message => (
              <ChatMessageCard
                key={message.id}
                message={message}
                agentLabel={agentLabel}
                slug={workspace.slug}
                members={members}
                membersReady={!membersQuery.isPending}
                membersTruncated={membersQuery.data?.truncated ?? false}
              />
            ))}

            {activeRun && (
              <ChatStreamTurn
                chatId={chat.id}
                activeRun={activeRun}
                agentLabel={agentLabel}
                members={members}
                membersReady={!membersQuery.isPending}
                membersTruncated={membersQuery.data?.truncated ?? false}
                stopping={stopRun.isPending}
                stopError={stopRun.isError ? chatErrorMessage(stopRun.error) : undefined}
                onStop={() => void handleStop(activeRun.id)}
              />
            )}

            {queuedRuns.length > 0 && (
              <Callout tone="info" role="status">
                <div className="flex flex-wrap items-center justify-between gap-2 text-caption">
                  <span className="font-medium">
                    {format(tChats("chatQueuedCount"), { count: queuedRuns.length })}
                  </span>
                  <span className="text-muted">{tChats("chatQueuedHint")}</span>
                </div>
              </Callout>
            )}
          </section>

          <ChatComposer
            chatId={chat.id}
            chatArchived={chat.archivedAt !== null}
            agentArchived={agent !== undefined && agent.archivedAt !== null}
            activeRun={activeRun}
            sending={sendMessage.isPending}
            restoringChat={restoreChat.isPending}
            error={sendMessage.isError ? chatErrorMessage(sendMessage.error) : undefined}
            onSend={handleSend}
            onRestoreChat={() => restoreChat.mutate(chat.id)}
          />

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
        </>
      )}
    </section>
  );
}
