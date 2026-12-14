"use client";

import { paths, useChat, useChatPinnedAgents, useCreateChat, useInfiniteChats, type Chat } from "@baton/core";
import { Avatar, Badge, Button, Callout, CloseIcon, Combobox, IconButton, Input, Menu, PlusIcon, SpeechIcon, StatusDot } from "@baton/ui";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { agentName } from "../shared/actor-options";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeCLIBadge } from "../shared/runtime-display";
import { ChatAgentPinButton } from "../shared/chat-agent-pin-button";
import { LoadFeedback } from "../shared/load-feedback";
import { ChatAgentStartCards, orderStartableAgents } from "./chat-agent-start";
import { ChatConversationAlerts, ChatConversationPane, useChatConversation } from "./chat-conversation";
import { ChatPinnedAgentsBar } from "./chat-pinned-agents-bar";
import { ChatSynthesisDialog } from "./chat-synthesis-dialog";
import { useChatExecutorData } from "./chat-executor-data";
import type { QuickChatPrefill, QuickChatValue } from "../platform/quick-chat";

/**
 * A non-modal panel pinned to the bottom-right corner: pick an agent, chat with it live, and hop to the full
 * page without leaving whatever the user was working on.
 */
export function QuickChatDrawer({ quickChat }: { quickChat: QuickChatValue }) {
  const workspace = useWorkspace();
  const api = useApi();
  const titleId = useId();
  const switcherId = useId();
  const panelRef = useRef<HTMLElement>(null);
  // What the reader types to find a chat; until then the switcher shows the open chat's title.
  const [switchQuery, setSwitchQuery] = useState<string>();
  const {
    chatId, preselectedAgentId, targetChief, pendingPrefill, closeDrawer, selectChat, clearTargetChief, consumePrefill,
  } = quickChat;

  const chatsQuery = useInfiniteChats(api, workspace.id);
  const activeChatQuery = useChat(api, workspace.id, chatId ?? "", { enabled: Boolean(chatId) });
  const { agentsQuery, agents } = useChatExecutorData();
  const createChiefChat = useCreateChat(api, workspace.id);
  const chiefAutoStartRef = useRef(false);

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
  useEffect(() => setSwitchQuery(undefined), [chatId]);
  const chatTitle = (chat: Chat) => chat.title.trim() || agentName(chat.agentId, agents);
  const openChat = switchable.find(chat => chat.id === chatId);

  useEffect(() => {
    if (!targetChief) {
      chiefAutoStartRef.current = false;
      return;
    }
    if (chatId || !agentsQuery.isSuccess || !chatsQuery.isSuccess) return;
    const chief = (agents ?? []).find(agent => agent.isChiefOfStaff && agent.archivedAt === null);
    if (!chief) {
      clearTargetChief();
      return;
    }
    const existing = recentChats.find(chat => chat.agentId === chief.id && chat.archivedAt === null);
    if (existing) {
      selectChat(existing.id);
      return;
    }
    if (chiefAutoStartRef.current) return;
    chiefAutoStartRef.current = true;
    void createChiefChat.mutateAsync({ agent_id: chief.id }).then(
      created => selectChat(created.id),
      () => {
        chiefAutoStartRef.current = false;
        clearTargetChief();
      },
    );
  }, [
    targetChief,
    chatId,
    agentsQuery.isSuccess,
    chatsQuery.isSuccess,
    agents,
    recentChats,
    clearTargetChief,
    selectChat,
    createChiefChat,
  ]);

  useLayoutEffect(() => {
    panelRef.current?.focus();
  }, []);

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key !== "Escape" || event.defaultPrevented || event.nativeEvent.isComposing) return;
    if (event.target instanceof Element && event.target.closest("dialog")) return;
    event.preventDefault();
    closeDrawer();
  }

  return (
    <section
      ref={panelRef}
      data-chat-surface=""
      aria-labelledby={titleId}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      style={quickChat.anchorRight === undefined ? undefined : { "--quick-chat-right": `${quickChat.anchorRight}px` } as CSSProperties}
      className="fixed right-5 bottom-[max(1.25rem,calc(var(--shell-bottom-inset,0px)+0.375rem))] z-40 flex h-[min(38rem,calc(100dvh-5rem))]
        w-[min(27rem,calc(100vw-2rem))] origin-bottom-right flex-col overflow-hidden rounded-panel border border-divider bg-surface text-ink shadow-(--shadow-popover)
        outline-none transition-[opacity,transform,translate,scale] duration-(--duration-sheet) ease-(--ease-sheet) starting:translate-y-2 starting:scale-[0.97] starting:opacity-0
        motion-reduce:transition-none max-sm:right-4 max-sm:bottom-4 md:right-[var(--quick-chat-right,1.25rem)]"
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
          <>
            <label htmlFor={switcherId} className="sr-only">{t("quickChatSwitchLabel")}</label>
            <Combobox
              id={switcherId}
              floating
              className="[&_input]:h-8 [&_input]:text-caption"
              value={switchQuery ?? (openChat ? chatTitle(openChat) : "")}
              placeholder={t("quickChatSwitchPlaceholder")}
              groups={[{ options: switchable.map(chat => ({ value: chat.id, label: chatTitle(chat), description: agentName(chat.agentId, agents) })) }]}
              labels={{ list: t("quickChatSwitchLabel"), loading: t("loading"), noMatches: t("chatSearchEmpty"), custom: () => "" }}
              onChange={value => {
                if (switchable.some(chat => chat.id === value)) {
                  setSwitchQuery(undefined);
                  selectChat(value);
                } else {
                  setSwitchQuery(value);
                }
              }}
            />
          </>
        )}
      </header>

      {chatId ? (
        <QuickChatConversation
          key={chatId}
          chatId={chatId}
          pendingPrefill={pendingPrefill}
          onConsumePrefill={consumePrefill}
          onStartNew={() => selectChat(undefined)}
        />
      ) : (
        <QuickChatPicker
          preselectedAgentId={preselectedAgentId}
          recentChats={recentChats}
          onSelectChat={selectChat}
          onClose={closeDrawer}
          onCreated={chat => selectChat(chat.id)}
        />
      )}
    </section>
  );
}

function QuickChatPicker({ preselectedAgentId, recentChats, onSelectChat, onClose, onCreated }: {
  preselectedAgentId?: string;
  recentChats: readonly Chat[];
  onSelectChat: (chatId: string) => void;
  onClose: () => void;
  onCreated: (chat: Chat) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { agentsQuery, agents, runtimes, members, executorContext } = useChatExecutorData();
  const createChat = useCreateChat(api, workspace.id);
  const pinnedQuery = useChatPinnedAgents(api, workspace.id);
  const pinnedIds = useMemo(
    () => new Set((pinnedQuery.data?.pinnedAgents ?? []).map(pin => pin.agentId)),
    [pinnedQuery.data],
  );
  const [title, setTitle] = useState("");
  const [chiefPinError, setChiefPinError] = useState<string>();
  const startable = orderStartableAgents(agents, preselectedAgentId);
  const chiefOfStaff = startable.find(agent => agent.isChiefOfStaff);
  const existingChiefChat = chiefOfStaff
    ? recentChats.find(chat => chat.agentId === chiefOfStaff.id && chat.archivedAt === null)
    : undefined;
  const remainingStartable = chiefOfStaff
    ? startable.filter(agent => agent.id !== chiefOfStaff.id)
    : startable;

  function openChiefOfStaff() {
    if (!chiefOfStaff) return;
    if (existingChiefChat) {
      onSelectChat(existingChiefChat.id);
      return;
    }
    const trimmedTitle = title.trim();
    void createChat.mutateAsync(
      { agent_id: chiefOfStaff.id, ...(trimmedTitle ? { title: trimmedTitle } : {}) },
    ).then(onCreated).catch(() => undefined);
  }

  return (
    <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto px-3 py-4">
      <div className="grid gap-0.5">
        <p className="font-medium text-ink">{t("quickChatPickerHeading")}</p>
        <p className="text-caption text-muted">{t("quickChatPickerIntro")}</p>
      </div>
      <ChatPinnedAgentsBar
        agents={agents}
        runtimes={runtimes}
        members={members}
        executorContext={executorContext}
        onCreated={onCreated}
      />
      <LoadFeedback queries={[agentsQuery]} />
      {agentsQuery.isSuccess && startable.length === 0 && (
        <div className="grid justify-items-start gap-2.5 rounded-control border border-divider bg-surface-subtle/40 p-3">
          <p className="text-caption text-muted">{t("chatCreateNoActiveAgents")}</p>
          <NavigationLink
            variant="button"
            href={paths.agents(workspace.slug)}
            onClick={onClose}
            className="text-caption"
          >
            {t("quickChatEmptyGoAgents")}
          </NavigationLink>
        </div>
      )}
      {chiefOfStaff && (
        <div className="grid gap-2.5 rounded-panel border border-action/40 bg-info-surface/60 p-3 ring-1 ring-action/15">
          <div className="flex items-start justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              <Avatar name={chiefOfStaff.name} kind="agent" size="sm" avatar={chiefOfStaff.avatar} seed={chiefOfStaff.id} isChiefOfStaff={chiefOfStaff.isChiefOfStaff} />
              <div className="grid min-w-0 gap-0.5">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span id={`quick-chat-chief-${chiefOfStaff.id}`} className="font-semibold text-ink wrap-anywhere">{chiefOfStaff.name}</span>
                  <Badge tone="info">{t("chatChiefOfStaffBadge")}</Badge>
                </div>
                <span className="text-caption font-medium text-info-ink">{t("quickChatChiefHeading", { name: chiefOfStaff.name.trim() || t("chiefDefaultName") })}</span>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              <ChatAgentPinButton
                agentId={chiefOfStaff.id}
                isPinned={pinnedIds.has(chiefOfStaff.id)}
                describedBy={`quick-chat-chief-${chiefOfStaff.id}`}
                onError={setChiefPinError}
              />
              <Button
                size="sm"
                loading={createChat.isPending}
                onClick={openChiefOfStaff}
              >
                {t("quickChatChiefStart")}
              </Button>
            </div>
          </div>
          <p className="text-caption leading-relaxed text-muted">{t("quickChatChiefDesc")}</p>
          {chiefPinError && <Callout tone="warning" role="status" aria-live="polite">{chiefPinError}</Callout>}
        </div>
      )}
      {remainingStartable.length > 0 && (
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
            agents={remainingStartable}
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

function QuickChatConversation({
  chatId,
  pendingPrefill,
  onConsumePrefill,
  onStartNew,
}: {
  chatId: string;
  pendingPrefill?: QuickChatPrefill;
  onConsumePrefill: (prefillId: number) => void;
  onStartNew: () => void;
}) {
  const conversation = useChatConversation(chatId);
  const {
    chatQuery, agentsQuery, runtimesQuery, membersQuery, detail, chat, notFound, agent, runtime, agentLabel, executor, draftStore,
  } = conversation;
  const [synthesisOpen, setSynthesisOpen] = useState(false);
  const consumedPrefillRef = useRef<number | undefined>(undefined);

  useEffect(() => {
    if (!pendingPrefill || consumedPrefillRef.current === pendingPrefill.id) return;
    consumedPrefillRef.current = pendingPrefill.id;
    draftStore.getState().setDraft(pendingPrefill.text);
    onConsumePrefill(pendingPrefill.id);
  }, [pendingPrefill, draftStore, onConsumePrefill]);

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
  const moreItems = [
    ...(detail.messages.length ? [{ id: "synthesis", label: t("chatSynthesisOpen"), onSelect: () => setSynthesisOpen(true) }] : []),
    ...(!chat.archivedAt ? [{ id: "schedule", label: t("wakeupScheduleButton"), onSelect: conversation.openWakeupSchedule }] : []),
  ];
  return (
    <>
      <div className="grid shrink-0 gap-2 border-b border-divider bg-surface-subtle/40 px-3 py-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <Avatar name={agentLabel} kind="agent" size="sm" avatar={agent?.avatar} seed={agent?.id ?? chat.agentId} isChiefOfStaff={agent?.isChiefOfStaff} badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
          <div className="grid min-w-0 flex-1 gap-0.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <h3 className="min-w-0 truncate text-control font-medium text-ink">{displayTitle}</h3>
              {chat.visibility === "workspace" && <Badge tone="info">{t("chatVisibilityWorkspaceBadge")}</Badge>}
              {chat.archivedAt && <Badge tone="neutral">{t("archived")}</Badge>}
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
          {moreItems.length > 0 && (
            <Menu label={t("moreActions")} icon="⋯" align="end" triggerClassName="size-7 min-h-0! p-0!" items={moreItems} />
          )}
        </div>
        <ChatConversationAlerts conversation={conversation} />
      </div>
      <ChatConversationPane conversation={conversation} compact />
      {synthesisOpen && detail.messages.length > 0 && (
        <ChatSynthesisDialog
          chatId={chat.id}
          messages={detail.messages}
          onClose={() => setSynthesisOpen(false)}
        />
      )}
    </>
  );
}
