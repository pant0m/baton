"use client";

import {
  agentWorkloadQueryOptions, agentsQueryOptions, chatsInfiniteQueryOptions, createQuickChatTabsStore, paths, selectQuickChatTabs,
  type Agent, type ChatListItem, type ChatSummary, type QuickChatTabRecord,
} from "@baton/core";
import { Avatar, Button, CloseIcon, HistoryIcon, IconButton, Menu, PlusIcon, StatusDot, type MenuItem } from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type Ref, type RefObject } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { localBrowserStorage } from "../platform/local-storage";
import { NavigationLink, useNavigation } from "../platform/navigation";
import type { QuickChatValue } from "../platform/quick-chat";
import { useWorkspace } from "../platform/workspace-guard";
import { fitTabs } from "./bottom-bar-fit";

const DRAWER_WIDTH = 27 * 16;
const VIEWPORT_MARGIN = 20;
const noRecord: QuickChatTabRecord = { opened: [], closed: [] };

/** Keeps the drawer's right edge in line with the control that opened it while it still fits on screen. */
function anchorOf(element: HTMLElement) {
  const viewport = window.innerWidth;
  const drawer = Math.min(DRAWER_WIDTH, viewport - 32);
  const right = viewport - element.getBoundingClientRect().right;
  return Math.round(Math.max(VIEWPORT_MARGIN, Math.min(right, viewport - drawer - VIEWPORT_MARGIN)));
}

function useWidth(target: RefObject<HTMLElement | null>, active: boolean) {
  const [width, setWidth] = useState<number>();
  useLayoutEffect(() => {
    const element = target.current;
    if (!active || !element || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(entries => {
      const next = entries.at(-1)?.contentRect.width;
      if (next !== undefined) setWidth(Math.floor(next));
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [target, active]);
  return width;
}

function chatTitle(chat: ChatListItem, agents: readonly Agent[] | undefined) {
  return chat.title.trim() || agents?.find(agent => agent.id === chat.agentId)?.name || t("chatsTitle");
}

function chatStatus(chat: ChatListItem) {
  return chat.running ? t("quickChatTabReplying") : chat.unread ? t("quickChatTabUnread") : undefined;
}

function chatLabel(chat: ChatListItem, agents: readonly Agent[] | undefined) {
  const title = chatTitle(chat, agents);
  const status = chatStatus(chat);
  return status ? t("quickChatTabName", { title, status }) : title;
}

function ChatStateMark({ chat }: { chat: ChatListItem }) {
  if (chat.running) {
    return <span aria-hidden="true" className="size-2.5 shrink-0 animate-spin rounded-spinner border-[1.5px] border-info-ink border-r-transparent motion-reduce:animate-none" />;
  }
  return chat.unread ? <StatusDot tone="busy" /> : null;
}

/**
 * The strip under the content on wide windows: what the agents are doing on the left, quick chat tabs and entry points on the right.
 * It reopens the same quick chat drawer as the shortcuts.
 */
export function BottomBar({ quickChat, showQuickChat, collapsed, chatSummary, newChatRef, onTrigger }: {
  quickChat: QuickChatValue;
  /** False where the page itself is the chat surface. */
  showQuickChat: boolean;
  collapsed: boolean;
  chatSummary: ChatSummary | undefined;
  newChatRef: Ref<HTMLButtonElement>;
  /** Remembers which control opened the drawer so focus can go back to it. */
  onTrigger: (element: HTMLElement) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const { push } = useNavigation();
  const workload = useQuery(agentWorkloadQueryOptions(api, workspace.id));
  const working = workload.data?.agents.filter(agent => agent.running > 0).length ?? 0;
  const waiting = workload.data?.agents.reduce((total, agent) => total + (agent.online ? 0 : agent.queued), 0) ?? 0;

  const [tabsStore] = useState(() => createQuickChatTabsStore(localBrowserStorage));
  const recordKey = `${me.user.id}:${workspace.id}`;
  const record = useSyncExternalStore(
    tabsStore.subscribe,
    () => tabsStore.getState().records[recordKey] ?? noRecord,
    () => noRecord,
  );
  // Another window of the same browser writes the record under the same key; take its version instead of the stale one.
  useEffect(() => {
    const key = tabsStore.persist.getOptions().name;
    function onStorage(event: StorageEvent) {
      if (event.key === key) void tabsStore.persist.rehydrate();
    }
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, [tabsStore]);
  const [historyTrigger, setHistoryTrigger] = useState<HTMLButtonElement | null>(null);
  const hasActivity = (chatSummary?.runningCount ?? 0) + (chatSummary?.unreadCount ?? 0) > 0;
  const listEnabled = showQuickChat && (hasActivity || record.opened.length > 0 || record.closed.length > 0
    || quickChat.open || historyTrigger !== null);
  const chatsQuery = useInfiniteQuery({ ...chatsInfiniteQueryOptions(api, workspace.id), enabled: listEnabled });
  const agentsQuery = useQuery({ ...agentsQueryOptions(api, workspace.id), enabled: listEnabled });
  const agents = agentsQuery.data?.agents;
  const chats = useMemo(() => {
    const byId = new Map<string, ChatListItem>();
    for (const page of chatsQuery.data?.pages ?? []) {
      for (const chat of page.chats) if (!byId.has(chat.id)) byId.set(chat.id, chat);
    }
    return [...byId.values()];
  }, [chatsQuery.data]);

  const tabsArea = useRef<HTMLDivElement>(null);
  const width = useWidth(tabsArea, showQuickChat);
  const activeChatId = quickChat.open ? quickChat.chatId : undefined;
  const all = selectQuickChatTabs({ chats, record, activeChatId });
  const fit = fitTabs(width, all.visible.length);
  const { visible, overflow, revived } = selectQuickChatTabs({ chats, record, activeChatId, capacity: fit.capacity });

  const revivedKey = revived.join(",");
  useEffect(() => {
    if (revivedKey) tabsStore.getState().restoreTabs(me.user.id, workspace.id, revivedKey.split(","));
  }, [revivedKey, tabsStore, me.user.id, workspace.id]);

  const { open, chatId } = quickChat;
  useEffect(() => {
    if (open && chatId) tabsStore.getState().recordOpened(me.user.id, workspace.id, chatId);
  }, [open, chatId, tabsStore, me.user.id, workspace.id]);

  function toggleChat(id: string, trigger: HTMLElement) {
    onTrigger(trigger);
    quickChat.toggleChat(id, anchorOf(trigger));
  }

  function closeTab(chat: ChatListItem) {
    tabsStore.getState().closeTab(me.user.id, workspace.id, chat);
    if (quickChat.open && quickChat.chatId === chat.id) quickChat.closeDrawer();
  }

  const recentChats = chats.filter(chat => chat.archivedAt === null).slice(0, 10);
  const historyItems: MenuItem[] = [
    ...recentChats.map(chat => ({
      id: chat.id,
      label: chatTitle(chat, agents),
      description: chatStatus(chat),
      onSelect: (trigger: HTMLButtonElement) => {
        onTrigger(trigger);
        quickChat.openDrawer({ chatId: chat.id, anchorRight: anchorOf(trigger) });
      },
    })),
    { id: "all-chats", label: t("quickChatAllChats"), separatorBefore: true, onSelect: () => push(paths.chats(workspace.slug)) },
  ];

  return (
    <section aria-label={t("shellBarLabel")}
      className={`fixed right-0 bottom-0 z-30 hidden h-8 items-center gap-3 border-t border-divider bg-chrome pr-2 pl-3 text-caption
        text-muted md:flex md:transition-[left] md:duration-(--duration-sheet) md:ease-(--ease-sheet) motion-reduce:transition-none ${collapsed ? "md:left-14" : "md:left-[13.75rem]"}`}>
      <div className="flex min-w-0 shrink items-center gap-3 overflow-hidden whitespace-nowrap">
        {workload.data && (
          <NavigationLink variant="title" href={paths.issuesPreset(workspace.slug, "running")}
            className="inline-flex shrink-0 items-center gap-1.5 font-normal! text-muted! hover:text-ink!">
            <StatusDot tone={working > 0 ? "busy" : "offline"} />
            <span className="tabular-nums">{t("shellBarAgentsWorking", { count: working })}</span>
          </NavigationLink>
        )}
        {waiting > 0 && (
          <NavigationLink variant="title" href={paths.runtimes(workspace.slug)}
            className="inline-flex min-w-0 items-center gap-1.5 font-normal! text-warning-ink! hover:text-ink!">
            <StatusDot tone="warning" />
            <span className="truncate tabular-nums">{t("shellBarRunsWaiting", { count: waiting })}</span>
          </NavigationLink>
        )}
      </div>
      {showQuickChat && (
        <>
          <div ref={tabsArea} className="flex min-w-[9.25rem] flex-1 items-center justify-end gap-1 overflow-hidden px-0.5">
            {visible.length > 0 && (
              <div role="group" aria-label={t("quickChatTitle")} className="flex min-w-0 items-center gap-1">
                {visible.map(chat => {
                  const label = chatLabel(chat, agents);
                  const agent = agents?.find(item => item.id === chat.agentId);
                  const active = activeChatId === chat.id;
                  return (
                    <div key={chat.id} style={{ width: fit.width }} className="group relative flex shrink-0">
                      <button type="button" aria-label={label} title={label} aria-expanded={active}
                        onClick={event => toggleChat(chat.id, event.currentTarget)}
                        className={`flex h-6 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-control pr-6 pl-1 text-left text-caption
                          transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-[-2px]
                          focus-visible:outline-action ${active ? "bg-surface text-ink shadow-(--shadow-card)" : chat.unread ? "text-ink" : ""}`}>
                        <Avatar name={agent?.name ?? chatTitle(chat, agents)} kind="agent" size="xs" avatar={agent?.avatar}
                          seed={chat.agentId} isChiefOfStaff={agent?.isChiefOfStaff} />
                        <span className="min-w-0 flex-1 truncate">{chatTitle(chat, agents)}</span>
                        <ChatStateMark chat={chat} />
                      </button>
                      <IconButton size="sm" aria-label={t("quickChatTabClose", { title: chatTitle(chat, agents) })}
                        onClick={() => closeTab(chat)}
                        className="absolute top-0.5 right-0.5 size-5! min-h-0! opacity-0 transition-opacity duration-(--duration-micro) group-hover:opacity-100 focus-visible:opacity-100 motion-reduce:transition-none">
                        <CloseIcon />
                      </IconButton>
                    </div>
                  );
                })}
              </div>
            )}
            {overflow.length > 0 && (
              <Menu label={t("quickChatTabsMore", { count: overflow.length })} align="end"
                icon={<span className="tabular-nums">+{overflow.length}</span>}
                triggerClassName="h-6! min-h-0! px-1.5! text-caption!"
                items={overflow.map(chat => ({
                  id: chat.id,
                  label: chatTitle(chat, agents),
                  description: chatStatus(chat),
                  onSelect: trigger => toggleChat(chat.id, trigger),
                }))} />
            )}
          </div>
          <div className="flex shrink-0 items-center gap-0.5 border-l border-divider pl-1.5">
            <Button ref={newChatRef} variant="ghost" size="sm" aria-keyshortcuts="Meta+Shift+J Control+Shift+J"
              className="h-6! min-h-0!" onClick={event => {
                onTrigger(event.currentTarget);
                quickChat.startNewChat(anchorOf(event.currentTarget));
              }}>
              <PlusIcon />
              {t("quickChatNew")}
            </Button>
            <IconButton size="sm" aria-label={t("quickChatHistory")} title={t("quickChatHistory")}
              aria-haspopup="menu" aria-expanded={historyTrigger !== null} className="size-6! min-h-0!"
              onClick={event => {
                const trigger = event.currentTarget;
                setHistoryTrigger(current => (current ? null : trigger));
              }}>
              <HistoryIcon />
            </IconButton>
            {historyTrigger && (
              <Menu label={t("quickChatHistory")} anchor={{ trigger: historyTrigger }} items={historyItems}
                header={chatsQuery.isSuccess && recentChats.length === 0
                  ? <p className="text-caption text-muted">{t("quickChatHistoryEmpty")}</p>
                  : undefined}
                onDismiss={() => setHistoryTrigger(null)} />
            )}
          </div>
        </>
      )}
    </section>
  );
}
