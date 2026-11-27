"use client";

import { matchesSection, paths, useInfiniteChats, type Chat } from "@baton/core";
import { Badge, Button, Checkbox } from "@baton/ui";
import { useId, useMemo, useState, type ReactNode } from "react";
import { agentName } from "../agents/actor-options";
import { tChats } from "../i18n/zh-chats";
import { IssueTime } from "../issues/issue-display";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeStatus } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { describeChatExecutor } from "./chat-composer";
import { NewChatDialog, useChatExecutorData } from "./new-chat-dialog";

function ChatList({ selected }: { selected: boolean }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { pathname } = useNavigation();
  const headingId = useId();
  const [includeArchived, setIncludeArchived] = useState(false);
  const [creating, setCreating] = useState(false);

  const chatsQuery = useInfiniteChats(api, workspace.id, { includeArchived });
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

  return (
    <section
      aria-labelledby={headingId}
      className={`flex min-h-0 w-full flex-1 flex-col bg-surface md:w-80 md:flex-none md:shrink-0 md:border-r md:border-divider
        ${selected ? "max-md:hidden" : ""}`}
    >
      <h2 id={headingId} className="sr-only">{tChats("chatListLabel")}</h2>
      <header className="grid shrink-0 gap-3 border-b border-divider p-4">
        <div className="flex items-start justify-between gap-3">
          <div className="grid min-w-0 gap-1">
            <h1 className="text-heading font-semibold tracking-tight">{tChats("chatsTitle")}</h1>
            <p className="text-caption text-muted">{tChats("chatsIntro")}</p>
          </div>
          <Button className="shrink-0" onClick={() => setCreating(true)}>{tChats("chatNew")}</Button>
        </div>
        <label className="inline-flex cursor-pointer items-center gap-2 text-caption text-ink">
          <Checkbox
            checked={includeArchived}
            onChange={event => setIncludeArchived(event.target.checked)}
          />
          <span>{tChats("chatShowArchived")}</span>
        </label>
      </header>

      <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto p-2">
        <LoadFeedback
          queries={[
            chatsQuery,
            ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError),
          ]}
        />

        {chats?.length === 0 && (
          <p className="p-2 text-caption text-muted">
            {tChats(includeArchived ? "chatsEmptyWithArchived" : "chatsEmpty")}
          </p>
        )}

        {!!chats?.length && (
          <ul className="grid gap-1">
            {chats.map(chat => {
              const href = paths.chatDetail(workspace.slug, chat.id);
              const current = pathname === href;
              const agent = agents?.find(item => item.id === chat.agentId);
              const displayAgentName = agentName(chat.agentId, agents);
              const executor = describeChatExecutor(agent, runtimes, members, executorContext);
              return (
                <li
                  key={chat.id}
                  className={`relative grid min-w-0 gap-1 rounded-control px-3 py-2
                    ${current ? "bg-info-surface" : "hover:bg-canvas"}`}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    {/* The link stretches over the row so the whole item is clickable while its name stays the title. */}
                    <NavigationLink
                      className="min-w-0 truncate font-medium after:absolute after:inset-0 after:rounded-control"
                      href={href}
                    >
                      {chat.title.trim() || displayAgentName}
                    </NavigationLink>
                    {chat.archivedAt && <Badge>{tChats("chatArchivedBadge")}</Badge>}
                  </div>
                  <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-caption text-muted">
                    <Badge>{displayAgentName}</Badge>
                    {executor.runtimeOnline !== null && <RuntimeStatus online={executor.runtimeOnline} />}
                    <span className="ml-auto inline-flex items-center gap-1">
                      <span className="sr-only">{tChats("chatUpdatedAt")}</span>
                      <IssueTime value={chat.updatedAt} />
                    </span>
                  </div>
                </li>
              );
            })}
          </ul>
        )}

        {chatsQuery.hasNextPage && (
          <div className="justify-self-center">
            <Button
              variant="ghost"
              loading={chatsQuery.isFetchingNextPage}
              onClick={() => void chatsQuery.fetchNextPage()}
            >
              {tChats("chatLoadMore")}
            </Button>
          </div>
        )}
      </div>

      {creating && <NewChatDialog onClose={() => setCreating(false)} />}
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
      <div className={`flex min-h-0 min-w-0 flex-1 flex-col ${selected ? "" : "max-md:hidden"}`}>{children}</div>
    </div>
  );
}

/** The chat list route's main pane: nothing is selected yet. */
export function ChatsPage() {
  return (
    <div className="grid flex-1 place-items-center p-6">
      <p className="max-w-sm text-center text-muted">{tChats("chatSelectPrompt")}</p>
    </div>
  );
}
