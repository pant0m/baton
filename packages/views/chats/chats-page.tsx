"use client";

import {
  matchesSection, paths, useCreateChat, useInfiniteChats,
  type Agent, type Chat, type ChatVisibilityFilter, type Member, type Runtime,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, Checkbox, EmptyState, Input, SearchIcon, SegmentedControl, SpeechIcon, StatusDot,
} from "@baton/ui";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { t } from "../i18n";
import { IssueTime } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { agentName } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { RuntimeCLIBadge, RuntimeStatus } from "../shared/runtime-display";
import { ChatAgentStartCards, orderStartableAgents } from "./chat-agent-start";
import { chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";
import { NewChatDialog, useChatExecutorData } from "./new-chat-dialog";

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
  onClose: () => void;
  onOpenAdvanced: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const createChat = useCreateChat(api, workspace.id);
  const [filter, setFilter] = useState("");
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
        onClose();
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
    createChat.mutate(
      { agent_id: agentId },
      {
        onSuccess: created => {
          onClose();
          push(paths.chat(workspace.slug, created.id));
        },
      },
    );
  }

  return (
    <div
      role="dialog"
      aria-label={t("chatQuickPickerLabel")}
      className="absolute top-full right-0 z-40 mt-1.5 w-72 overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-popover)"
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
              const runtime = agent.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
              const dotTone = executor.runtimeOnline === true
                ? "online"
                : executor.runtimeOnline === false
                  ? "offline"
                  : undefined;
              const isStarting = createChat.isPending && createChat.variables?.agent_id === agent.id;
              return (
                <li key={agent.id}>
                  <button
                    type="button"
                    disabled={!executor.canProceed || createChat.isPending}
                    title={executor.gateHint ?? agent.description ?? undefined}
                    onClick={() => startWithAgent(agent.id)}
                    className="flex w-full cursor-pointer items-center gap-2.5 rounded-control px-2 py-1.5 text-left transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-55"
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
                    <span className="min-w-0 flex-1 truncate text-control font-medium text-ink">
                      {agent.name}
                    </span>
                    {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} />}
                    {isStarting && (
                      <span aria-hidden="true" className="text-caption text-muted">…</span>
                    )}
                  </button>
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
  const { pathname } = useNavigation();
  const headingId = useId();
  const pickerAnchorRef = useRef<HTMLDivElement>(null);
  const [includeArchived, setIncludeArchived] = useState(false);
  const [visibility, setVisibility] = useState<ChatVisibilityFilter>("all");
  const [search, setSearch] = useState("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const chatsQuery = useInfiniteChats(api, workspace.id, { includeArchived, visibility });
  const { agentsQuery, runtimesQuery, membersQuery, executorContext, agents, runtimes, members } = useChatExecutorData();

  const chats = useMemo(() => {
    if (!chatsQuery.data) return undefined;
    const byId = new Map<string, Chat>();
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

  return (
    <section
      aria-labelledby={headingId}
      className={`flex min-h-0 w-full flex-1 flex-col bg-surface md:w-80 md:flex-none md:shrink-0 md:border-r md:border-divider
        ${selected ? "max-md:hidden" : ""}`}
    >
      <h2 id={headingId} className="sr-only">{t("chatListLabel")}</h2>
      <header className="grid shrink-0 gap-3 border-b border-divider p-4">
        <div className="flex items-center justify-between gap-3">
          <div className="grid min-w-0 gap-0.5">
            <h1 className="text-heading font-semibold tracking-tight">{t("chatsTitle")}</h1>
            <p className="text-caption text-muted">{t("chatsIntro")}</p>
          </div>
          <div ref={pickerAnchorRef} className="relative shrink-0">
            <Button
              className="shrink-0"
              aria-haspopup="dialog"
              aria-expanded={pickerOpen}
              onClick={() => setPickerOpen(open => !open)}
            >
              {t("chatNew")}
            </Button>
            {pickerOpen && (
              <QuickNewChatPopover
                anchorRef={pickerAnchorRef}
                agents={agents}
                runtimes={runtimes}
                members={members}
                executorContext={executorContext}
                onClose={() => setPickerOpen(false)}
                onOpenAdvanced={() => {
                  setPickerOpen(false);
                  setAdvancedOpen(true);
                }}
              />
            )}
          </div>
        </div>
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
      </header>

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
              const href = paths.chat(workspace.slug, chat.id);
              const current = pathname === href;
              const agent = findById(agents, chat.agentId);
              const displayAgentName = agentName(chat.agentId, agents);
              const runtime = agent?.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
              const executor = describeChatExecutor(agent, runtimes, members, executorContext);
              const dotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;
              return (
                <li
                  key={chat.id}
                  className={`relative flex min-w-0 items-start gap-2.5 rounded-control px-3 py-2.5 transition-colors
                    ${current ? "bg-info-surface ring-1 ring-inset ring-action/20" : "hover:bg-canvas"}`}
                >
                  <Avatar name={displayAgentName} kind="agent" size="sm" className="mt-0.5"
                    avatar={agent?.avatar} seed={agent?.id ?? chat.agentId} isChiefOfStaff={agent?.isChiefOfStaff}
                    badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
                  <div className="grid min-w-0 flex-1 gap-1">
                    <div className="flex min-w-0 items-center gap-1.5">
                      {/* The link stretches over the row so the whole item is clickable while its name stays the title. */}
                      <NavigationLink
                        variant="title"
                        className="min-w-0 flex-1 truncate text-[13.5px] after:absolute after:inset-0 after:rounded-control"
                        href={href}
                      >
                        {chat.title.trim() || displayAgentName}
                      </NavigationLink>
                      {chat.visibility === "workspace" && (
                        <Badge tone="info">{t("chatVisibilityWorkspaceBadge")}</Badge>
                      )}
                      {chat.archivedAt && <Badge tone="neutral">{t("chatArchivedBadge")}</Badge>}
                    </div>
                    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-caption text-muted">
                      <span className="truncate">{displayAgentName}</span>
                      {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} />}
                      {executor.runtimeOnline !== null && <RuntimeStatus online={executor.runtimeOnline} />}
                      <span className="ml-auto inline-flex shrink-0 items-center gap-1 text-caption">
                        <span className="sr-only">{t("chatUpdatedAt")}</span>
                        <IssueTime value={chat.updatedAt} />
                      </span>
                    </div>
                  </div>
                </li>
              );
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

      {advancedOpen && <NewChatDialog onClose={() => setAdvancedOpen(false)} />}
    </section>
  );
}

/**
 * Two-pane chat workbench shared by the chat list and chat detail routes. Wide screens show the list beside
 * the selected chat; narrow screens show only one of them, depending on whether a chat is selected.
 */
export function ChatsWorkbench({ children }: { children: ReactNode }) {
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

/**
 * The chat list route's main pane: nothing is selected yet. With active agents it doubles as a launchpad that
 * starts a chat in one click; otherwise it stays a calm empty state.
 */
export function ChatsPage() {
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const { agents, runtimes, members, executorContext } = useChatExecutorData();
  const startable = orderStartableAgents(agents);

  if (startable.length === 0) {
    return (
      <div className="grid flex-1 place-items-center p-6">
        <EmptyState
          icon={<SpeechIcon />}
          title={t("chatsTitle")}
          description={t("chatSelectPrompt")}
          className="w-full max-w-md"
        />
      </div>
    );
  }

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <section className="mx-auto grid w-full max-w-3xl content-start gap-5 px-4 py-8 md:px-6 md:py-12">
        <div className="grid justify-items-start gap-3">
          <span aria-hidden="true" className="flex size-10 items-center justify-center rounded-panel border border-divider bg-surface text-muted shadow-(--shadow-card)">
            <SpeechIcon />
          </span>
          <div className="grid gap-1">
            <h2 className="text-title font-semibold tracking-tight">{t("chatsTitle")}</h2>
            <p className="max-w-prose text-muted">{t("chatSelectPrompt")}</p>
          </div>
        </div>
        <div className="grid gap-2.5">
          <p className="text-caption font-medium text-muted">{t("chatLaunchpadAgentsLabel")}</p>
          <ChatAgentStartCards
            agents={startable}
            runtimes={runtimes}
            members={members}
            executorContext={executorContext}
            onCreated={chat => push(paths.chat(workspace.slug, chat.id))}
          />
        </div>
      </section>
    </div>
  );
}
