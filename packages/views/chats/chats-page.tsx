"use client";

import {
  canAdministerWorkspace,
  matchesSection, paths, useChatPinnedAgents, useCreateChat, useInfiniteChats,
  type Agent, type ChatListItem, type ChatVisibilityFilter, type Member, type Runtime,
} from "@baton/core";
import {
  Avatar, Button, Callout, Checkbox, Input, PlusIcon, popoverEnterClassName, SearchIcon, SegmentedControl, StatusDot,
} from "@baton/ui";
import { lazy, Suspense, useEffect, useId, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { agentName } from "../shared/actor-options";
import { ChatAgentPinButton } from "../shared/chat-agent-pin-button";
import { LoadFeedback, OverlayLoading } from "../shared/load-feedback";
import { isNewChatShortcut } from "../shared/shortcut-guard";
import { orderStartableAgents } from "./chat-agent-start";
import { chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";
import { useChatExecutorData } from "./chat-executor-data";
import { ChatListRow } from "./chat-list-row";
import { ChatPinnedAgentsBar } from "./chat-pinned-agents-bar";

const NewChatDialog = lazy(() =>
  import("./new-chat-dialog").then(({ NewChatDialog }) => ({ default: NewChatDialog })),
);

function QuickNewChatPopover({
  anchorRef,
  agents,
  runtimes,
  members,
  executorContext,
  onClose,
  onOpenAdvanced,
}: {
  anchorRef: RefObject<HTMLDivElement | null>;
  agents: readonly Agent[] | undefined;
  runtimes: readonly Runtime[] | undefined;
  members: readonly Member[] | undefined;
  executorContext: ChatExecutorContext;
  /** `cancelled` is set when the member backs out with Escape, so focus can go back where it was. */
  onClose: (cancelled?: boolean) => void;
  onOpenAdvanced: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const createChat = useCreateChat(api, workspace.id);
  const pinnedQuery = useChatPinnedAgents(api, workspace.id);
  const pinnedIds = useMemo(
    () => new Set((pinnedQuery.data?.pinnedAgents ?? []).map(pin => pin.agentId)),
    [pinnedQuery.data],
  );
  const [filter, setFilter] = useState("");
  const [pinError, setPinError] = useState<string>();
  const inputRef = useRef<HTMLInputElement>(null);

  const orderedAgents = useMemo(() => orderStartableAgents(agents), [agents]);
  const query = filter.trim().toLowerCase();
  const matchingAgents = useMemo(() => {
    if (!query) return orderedAgents;
    return orderedAgents.filter(agent =>
      agent.name.toLowerCase().includes(query) || agent.description.toLowerCase().includes(query),
    );
  }, [orderedAgents, query]);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  useEffect(() => {
    function handlePointerDown(event: PointerEvent) {
      if (event.target instanceof Node && !anchorRef.current?.contains(event.target)) {
        onClose();
      }
    }
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose(true);
      }
    }
    document.addEventListener("pointerdown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("pointerdown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [anchorRef, onClose]);

  function startWithAgent(agentId: string) {
    if (createChat.isPending) return;
    void createChat.mutateAsync({ agent_id: agentId }).then(created => {
      onClose();
      push(paths.chat(workspace.slug, created.id));
    }).catch(() => undefined);
  }

  return (
    <div
      role="dialog"
      aria-label={t("chatQuickPickerLabel")}
      className={`absolute top-full right-0 z-40 mt-1.5 w-64 overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-right" })}`}
    >
      <div className="border-b border-divider p-2">
        <div className="relative">
          <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted">
            <SearchIcon />
          </span>
          <Input
            ref={inputRef}
            type="search"
            aria-label={t("chatQuickPickerSearchLabel")}
            placeholder={t("chatQuickPickerSearchPlaceholder")}
            value={filter}
            disabled={createChat.isPending}
            onChange={event => setFilter(event.currentTarget.value)}
            className="h-8 pl-8 text-caption"
          />
        </div>
      </div>

      <div className="max-h-64 overflow-y-auto p-1.5">
        <p className="px-2 pt-1 pb-1.5 text-dense font-medium text-muted">
          {t("chatQuickPickerHeading")}
        </p>

        {orderedAgents.length === 0 ? (
          <p className="px-2 py-4 text-center text-caption text-muted">
            {t("chatCreateNoActiveAgents")}
          </p>
        ) : matchingAgents.length === 0 ? (
          <p className="px-2 py-4 text-center text-caption text-muted">
            {t("chatQuickPickerNoMatch")}
          </p>
        ) : (
          <ul className="grid gap-0.5">
            {matchingAgents.map(agent => {
              const executor = describeChatExecutor(agent, runtimes, members, executorContext);
              const dotTone = executor.runtimeOnline === true
                ? "online"
                : executor.runtimeOnline === false
                  ? "offline"
                  : undefined;
              const isStarting = createChat.isPending && createChat.variables?.agent_id === agent.id;
              const nameId = `quick-picker-agent-${agent.id}`;
              return (
                <li key={agent.id} className="flex items-center gap-0.5">
                  <button
                    type="button"
                    disabled={!executor.canProceed || createChat.isPending}
                    title={executor.gateHint ?? agent.description ?? undefined}
                    onClick={() => startWithAgent(agent.id)}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 rounded-control px-2 py-1.5 text-left transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-55"
                  >
                    <Avatar
                      name={agent.name}
                      kind="agent"
                      size="xs"
                      avatar={agent.avatar}
                      seed={agent.id}
                      isChiefOfStaff={agent.isChiefOfStaff}
                      badge={dotTone ? <StatusDot tone={dotTone} /> : undefined}
                    />
                    <span id={nameId} className="min-w-0 flex-1 truncate text-control font-medium text-ink">
                      {agent.name}
                    </span>
                    {isStarting && (
                      <span aria-hidden="true" className="text-caption text-muted">…</span>
                    )}
                  </button>
                  <ChatAgentPinButton
                    agentId={agent.id}
                    isPinned={pinnedIds.has(agent.id)}
                    describedBy={nameId}
                    onError={setPinError}
                  />
                </li>
              );
            })}
          </ul>
        )}

        {createChat.isError && (
          <div className="px-1 pt-1.5">
            <Callout tone="warning" role="alert">{chatErrorMessage(createChat.error)}</Callout>
          </div>
        )}
      </div>
      {pinError ? (
        <div className="border-t border-divider p-1.5">
          <Callout tone="warning" role="status" aria-live="polite">{pinError}</Callout>
        </div>
      ) : null}

      <div className="border-t border-divider bg-surface-subtle/40 p-1.5">
        <button
          type="button"
          disabled={createChat.isPending}
          onClick={onOpenAdvanced}
          className="w-full cursor-pointer rounded-control px-2 py-1.5 text-left text-caption text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:opacity-55"
        >
          {t("chatQuickPickerAdvanced")}
        </button>
      </div>
    </div>
  );
}

function ChatList({ selected }: { selected: boolean }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { me } = useAuth();
  const { push } = useNavigation();
  const headingId = useId();
  const sectionRef = useRef<HTMLElement>(null);
  const pickerAnchorRef = useRef<HTMLDivElement>(null);
  const pickerTriggerRef = useRef<HTMLButtonElement>(null);
  const returnFocusRef = useRef<HTMLElement | null>(null);
  const [includeArchived, setIncludeArchived] = useState(false);
  const [visibility, setVisibility] = useState<ChatVisibilityFilter>("all");
  const [search, setSearch] = useState("");
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (!isNewChatShortcut(event)) return;
      event.preventDefault();
      returnFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      // On a narrow screen an open chat hides the list and its picker, so the full dialog opens over the chat instead.
      if (sectionRef.current && getComputedStyle(sectionRef.current).display === "none") setAdvancedOpen(true);
      else setPickerOpen(true);
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  function closePicker(cancelled?: boolean) {
    setPickerOpen(false);
    if (!cancelled) return;
    const target = returnFocusRef.current;
    (target?.isConnected ? target : pickerTriggerRef.current)?.focus();
  }

  const chatsQuery = useInfiniteChats(api, workspace.id, { includeArchived, visibility });
  const { agentsQuery, runtimesQuery, membersQuery, executorContext, agents, runtimes, members } = useChatExecutorData();

  const chats = useMemo(() => {
    if (!chatsQuery.data) return undefined;
    const byId = new Map<string, ChatListItem>();
    for (const page of chatsQuery.data.pages) {
      for (const chat of page.chats) {
        if (!byId.has(chat.id)) byId.set(chat.id, chat);
      }
    }
    return [...byId.values()];
  }, [chatsQuery.data]);

  const query = search.trim().toLowerCase();
  const visibleChats = useMemo(() => {
    if (!chats) return undefined;
    if (!query) return chats;
    return chats.filter(chat => {
      const displayAgent = agentName(chat.agentId, agents).toLowerCase();
      return chat.title.toLowerCase().includes(query) || displayAgent.includes(query);
    });
  }, [chats, query, agents]);

  return (<>
    <section
      ref={sectionRef}
      aria-labelledby={headingId}
      className={`flex min-h-0 w-full flex-1 flex-col bg-surface md:w-60 md:flex-none md:shrink-0 md:border-r md:border-divider lg:w-72 xl:w-80
        ${selected ? "max-md:hidden" : ""}`}
    >
      <h2 id={headingId} className="sr-only">{t("chatListLabel")}</h2>
      <header className="flex h-12 shrink-0 items-center border-b border-divider px-3">
        <div className="flex w-full items-center gap-1">
          <h1 className="mr-auto text-body font-semibold tracking-tight">{t("chatsTitle")}</h1>
          <Button variant="ghost" aria-label={t("chatFilters")} aria-expanded={filtersOpen}
            className="relative size-7 min-h-0! p-0!" onClick={() => setFiltersOpen(open => !open)}>
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor"><path d="M2 4h12M4 8h8M6 12h4" /></svg>
            {(query || visibility !== "all" || includeArchived) && <span className="absolute right-0 top-0 size-1.5 rounded-full bg-action" />}
          </Button>
          <div ref={pickerAnchorRef} className="relative shrink-0">
            <Button
              ref={pickerTriggerRef}
              variant="ghost" aria-label={t("chatNew")} className="size-7 min-h-0! p-0!"
              aria-haspopup="dialog"
              aria-expanded={pickerOpen}
              onClick={event => {
                returnFocusRef.current = event.currentTarget;
                setPickerOpen(open => !open);
              }}
            >
              <PlusIcon />
            </Button>
            {pickerOpen && (
              <QuickNewChatPopover
                anchorRef={pickerAnchorRef}
                agents={agents}
                runtimes={runtimes}
                members={members}
                executorContext={executorContext}
                onClose={closePicker}
                onOpenAdvanced={() => {
                  setPickerOpen(false);
                  setAdvancedOpen(true);
                }}
              />
            )}
          </div>
        </div>
      </header>
      {filtersOpen && <div className="grid gap-2 border-b border-divider px-3 py-2">
        <div className="relative">
          <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted">
            <SearchIcon />
          </span>
          <Input
            type="search"
            aria-label={t("chatSearchLabel")}
            placeholder={t("chatSearchPlaceholder")}
            value={search}
            onChange={event => setSearch(event.target.value)}
            className="h-8 pl-8 text-caption"
          />
        </div>
        <SegmentedControl
          label={t("chatVisibilityFilterLabel")}
          size="sm"
          value={visibility}
          onChange={setVisibility}
          options={[
            { value: "all", label: t("chatVisibilityAll") },
            { value: "workspace", label: t("chatVisibilityWorkspace") },
            { value: "private", label: t("chatVisibilityPrivate") },
          ]}
        />
        <label className="inline-flex cursor-pointer items-center gap-2 text-caption text-muted">
          <Checkbox
            checked={includeArchived}
            onChange={event => setIncludeArchived(event.target.checked)}
          />
          <span>{t("chatShowArchived")}</span>
        </label>
        </div>}

      <ChatPinnedAgentsBar
        agents={agents}
        runtimes={runtimes}
        members={members}
        executorContext={executorContext}
        onCreated={created => push(paths.chat(workspace.slug, created.id))}
        className="border-b border-divider px-3 py-2"
      />

      <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto p-2">
        <LoadFeedback
          queries={[
            chatsQuery,
            ...[agentsQuery, runtimesQuery, membersQuery].filter(item => item.isError),
          ]}
        />

        {visibleChats?.length === 0 && (
          <p className="px-3 py-6 text-center text-caption text-muted">
            {query
              ? t("chatSearchEmpty")
              : t(includeArchived ? "chatsEmptyWithArchived" : "chatsEmpty")}
          </p>
        )}

        {!!visibleChats?.length && (
          <ul className="grid gap-1">
            {visibleChats.map(chat => {
              const agent = findById(agents, chat.agentId);
              const executor = describeChatExecutor(agent, runtimes, members, executorContext);
              return <ChatListRow key={chat.id} chat={chat} agent={agent} agentName={agentName(chat.agentId, agents)}
                runtimeOnline={executor.runtimeOnline}
                canManage={chat.ownerUserId === me.user.id || (chat.visibility === "workspace" && canAdministerWorkspace(workspace.role))} />;
            })}
          </ul>
        )}

        {chatsQuery.hasNextPage && (
          <div className="justify-self-center">
            <Button
              variant="secondary"
              size="sm"
              loading={chatsQuery.isFetchingNextPage}
              onClick={() => void chatsQuery.fetchNextPage()}
            >
              {t("chatLoadMore")}
            </Button>
          </div>
        )}
      </div>
    </section>
    {advancedOpen && (
      <Suspense fallback={<OverlayLoading />}><NewChatDialog onClose={() => setAdvancedOpen(false)} /></Suspense>
    )}
  </>);
}

/**
 * Two-pane chat workbench shared by the chat list and chat detail routes. Wide screens show the list beside
 * the selected chat; narrow screens show only one of them, depending on whether a chat is selected.
 */
export function ChatsWorkbench({ children }: { children: ReactNode }) {
  useLanguage();
  const workspace = useWorkspace();
  const { pathname } = useNavigation();
  const list = paths.chats(workspace.slug);
  const selected = pathname !== list && matchesSection(pathname, list);
  return (
    <div className="flex min-h-0 min-w-0 flex-1">
      <ChatList selected={selected} />
      <div className={`flex min-h-0 min-w-0 flex-1 flex-col bg-canvas ${selected ? "" : "max-md:hidden"}`}>{children}</div>
    </div>
  );
}

export function ChatsPage() {
  useLanguage();
  return <p className="grid flex-1 place-items-center p-6 text-control text-muted">{t("chatSelectPrompt")}</p>;
}
