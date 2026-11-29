"use client";

import { paths, useChat, useInfiniteChats, type Chat } from "@baton/core";
import { Avatar, Badge, Button, Callout, CloseIcon, IconButton, Input, PlusIcon, Select, SpeechIcon, StatusDot } from "@baton/ui";
import { useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { agentName } from "../shared/actor-options";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeCLIBadge } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { ChatAgentStartCards, orderStartableAgents } from "./chat-agent-start";
import { ChatConversationAlerts, ChatConversationPane, useChatConversation } from "./chat-conversation";
import { useChatExecutorData } from "./new-chat-dialog";
import type { QuickChatValue } from "./quick-chat-context";

/**
 * A non-modal panel pinned to the bottom-right corner: pick an agent, chat with it live, and hop to the full
 * page without leaving whatever the user was working on.
 */
export function QuickChatDrawer({ quickChat }: { quickChat: QuickChatValue }) {
  const workspace = useWorkspace();
  const api = useApi();
  const titleId = useId();
  const panelRef = useRef<HTMLElement>(null);
  const { chatId, preselectedAgentId, closeDrawer, selectChat } = quickChat;

  const chatsQuery = useInfiniteChats(api, workspace.id);
  const activeChatQuery = useChat(api, workspace.id, chatId ?? "", { enabled: Boolean(chatId) });
  const { agents } = useChatExecutorData();

  const recentChats = useMemo(() => {
    const byId = new Map<string, Chat>();
    for (const page of chatsQuery.data?.pages ?? []) {
      for (const chat of page.chats) {
        if (!byId.has(chat.id)) byId.set(chat.id, chat);
      }
    }
    return [...byId.values()];
  }, [chatsQuery.data]);
  const activeChat = activeChatQuery.data?.chat;
  const switchable = chatId && activeChat && !recentChats.some(chat => chat.id === chatId)
    ? [activeChat, ...recentChats]
    : recentChats;

  useLayoutEffect(() => {
    panelRef.current?.focus();
  }, []);

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key !== "Escape" || event.defaultPrevented || event.nativeEvent.isComposing) return;
    event.preventDefault();
    closeDrawer();
  }

  return (
    <section
      ref={panelRef}
      aria-labelledby={titleId}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      className="fixed right-5 bottom-5 z-40 flex h-[min(38rem,calc(100dvh-5rem))] w-[min(27rem,calc(100vw-2rem))] flex-col
        overflow-hidden rounded-panel border border-divider bg-surface text-ink shadow-(--shadow-popover) outline-none max-sm:right-4 max-sm:bottom-4"
    >
      <header className="grid shrink-0 gap-2 border-b border-divider bg-surface px-3 py-2.5">
        <div className="flex min-w-0 items-center gap-1.5">
          <span aria-hidden="true" className="flex size-6 shrink-0 items-center justify-center rounded-control bg-info-surface text-info-ink">
            <SpeechIcon />
          </span>
          <h2 id={titleId} className="min-w-0 flex-1 truncate pl-0.5 text-body font-semibold tracking-tight">
            {t("quickChatTitle")}
          </h2>
          {chatId && (
            <>
              <Button variant="ghost" size="sm" onClick={() => selectChat(undefined)}>
                <PlusIcon />
                {t("quickChatNew")}
              </Button>
              <NavigationLink
                variant="title"
                className="rounded-control px-2 py-1 text-caption text-muted! hover:bg-surface-subtle hover:text-ink!"
                href={paths.chat(workspace.slug, chatId)}
                onClick={closeDrawer}
              >
                {t("quickChatOpenFull")}
              </NavigationLink>
            </>
          )}
          <IconButton size="sm" aria-label={t("quickChatClose")}
            title={t("quickChatClose")} onClick={closeDrawer}>
            <CloseIcon />
          </IconButton>
        </div>
        {switchable.length > 0 && (
          <Select
            aria-label={t("quickChatSwitchLabel")}
            className="h-8 text-caption"
            value={chatId ?? ""}
            onChange={event => selectChat(event.target.value || undefined)}
          >
            <option value="">{chatId ? t("quickChatNew") : t("quickChatSwitchPlaceholder")}</option>
            {switchable.map(chat => (
              <option key={chat.id} value={chat.id}>{chat.title.trim() || agentName(chat.agentId, agents)}</option>
            ))}
          </Select>
        )}
      </header>

      {chatId ? (
        <QuickChatConversation key={chatId} chatId={chatId} onStartNew={() => selectChat(undefined)} />
      ) : (
        <QuickChatPicker preselectedAgentId={preselectedAgentId} onCreated={chat => selectChat(chat.id)} />
      )}
    </section>
  );
}

function QuickChatPicker({ preselectedAgentId, onCreated }: {
  preselectedAgentId?: string;
  onCreated: (chat: Chat) => void;
}) {
  const { agentsQuery, agents, runtimes, members, executorContext } = useChatExecutorData();
  const [title, setTitle] = useState("");
  const startable = orderStartableAgents(agents, preselectedAgentId);

  return (
    <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto px-3 py-4">
      <div className="grid gap-0.5">
        <p className="font-medium text-ink">{t("quickChatPickerHeading")}</p>
        <p className="text-caption text-muted">{t("quickChatPickerIntro")}</p>
      </div>
      <LoadFeedback queries={[agentsQuery]} />
      {agentsQuery.isSuccess && startable.length === 0 && (
        <p className="text-caption text-muted">{t("chatCreateNoActiveAgents")}</p>
      )}
      {startable.length > 0 && (
        <>
          <Input
            aria-label={t("chatCreateTitleLabel")}
            placeholder={t("chatCreateTitlePlaceholder")}
            value={title}
            className="h-8 text-caption"
            onChange={event => setTitle(event.target.value)}
          />
          <ChatAgentStartCards
            compact
            agents={startable}
            runtimes={runtimes}
            members={members}
            executorContext={executorContext}
            highlightedAgentId={preselectedAgentId}
            title={title}
            onCreated={onCreated}
          />
        </>
      )}
    </div>
  );
}

function QuickChatConversation({ chatId, onStartNew }: { chatId: string; onStartNew: () => void }) {
  const conversation = useChatConversation(chatId);
  const { chatQuery, agentsQuery, runtimesQuery, membersQuery, detail, chat, notFound, runtime, agentLabel, executor } = conversation;

  if (notFound || !detail || !chat) {
    return (
      <div className="grid content-start gap-3 overflow-y-auto px-3 py-4">
        {notFound ? (
          <Callout tone="warning" role="alert">
            <div className="grid justify-items-start gap-2">
              <span>{t("chatNotFound")}</span>
              <Button variant="secondary" size="sm" onClick={onStartNew}>{t("quickChatNew")}</Button>
            </div>
          </Callout>
        ) : (
          <LoadFeedback queries={[chatQuery, ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError)]} />
        )}
      </div>
    );
  }

  const dotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;
  const displayTitle = chat.title.trim() || agentLabel;
  const showAgentSubline = displayTitle !== agentLabel;
  return (
    <>
      <div className="grid shrink-0 gap-2 border-b border-divider bg-surface-subtle/40 px-3 py-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <Avatar name={agentLabel} kind="agent" size="sm" badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
          <div className="grid min-w-0 flex-1 gap-0.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <h3 className="min-w-0 truncate text-control font-medium text-ink">{displayTitle}</h3>
              {chat.archivedAt && <Badge tone="neutral">{t("chatArchivedBadge")}</Badge>}
            </div>
            {(showAgentSubline || runtime || executor.status === "ready") && (
              <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-caption text-muted">
                {showAgentSubline && <span className="truncate">{agentLabel}</span>}
                {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} />}
                {/* Trust boundary: always name the machine and owner that will see the plaintext. */}
                {executor.status === "ready" && <span className="wrap-anywhere">{executor.badgeText}</span>}
              </div>
            )}
          </div>
        </div>
        <ChatConversationAlerts conversation={conversation} />
      </div>
      <ChatConversationPane conversation={conversation} compact />
    </>
  );
}
