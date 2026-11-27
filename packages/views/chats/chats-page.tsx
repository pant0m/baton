"use client";

import { paths, useInfiniteChats, type Chat } from "@baton/core";
import { Badge, Button, Checkbox } from "@baton/ui";
import { useMemo, useState } from "react";
import { agentName } from "../agents/actor-options";
import { tChats } from "../i18n/zh-chats";
import { IssueTime } from "../issues/issue-display";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeStatus } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { describeChatExecutor } from "./chat-composer";
import { NewChatDialog, useChatExecutorData } from "./new-chat-dialog";

export function ChatsPage() {
  const workspace = useWorkspace();
  const api = useApi();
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
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{tChats("chatsTitle")}</h1>
          <p className="text-caption text-muted">{tChats("chatsIntro")}</p>
        </div>
        <Button onClick={() => setCreating(true)}>{tChats("chatNew")}</Button>
      </header>

      <div className="flex flex-wrap items-center justify-between gap-3">
        <label className="inline-flex cursor-pointer items-center gap-2 text-caption text-ink">
          <Checkbox
            checked={includeArchived}
            onChange={event => setIncludeArchived(event.target.checked)}
          />
          <span>{tChats("chatShowArchived")}</span>
        </label>
      </div>

      <LoadFeedback
        queries={[
          chatsQuery,
          ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError),
        ]}
      />

      {chats?.length === 0 && (
        <p className="rounded-panel border border-divider bg-surface p-6 text-muted">
          {tChats(includeArchived ? "chatsEmptyWithArchived" : "chatsEmpty")}
        </p>
      )}

      {!!chats?.length && (
        <div className="grid gap-3">
          <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
            {chats.map(chat => {
              const agent = agents?.find(item => item.id === chat.agentId);
              const displayAgentName = agentName(chat.agentId, agents);
              const displayTitle = chat.title.trim() || displayAgentName;
              const executor = describeChatExecutor(agent, runtimes, members, executorContext);
              return (
                <li key={chat.id} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
                  <div className="grid min-w-0 gap-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <NavigationLink
                        className="font-medium wrap-anywhere"
                        href={paths.chatDetail(workspace.slug, chat.id)}
                      >
                        {displayTitle}
                      </NavigationLink>
                      {chat.archivedAt && <Badge>{tChats("chatArchivedBadge")}</Badge>}
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
                      <Badge>{displayAgentName}</Badge>
                      <span>{executor.badgeText}</span>
                      {executor.runtimeOnline !== null && <RuntimeStatus online={executor.runtimeOnline} />}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1 text-caption text-muted">
                    <span>{tChats("chatUpdatedAt")}</span>
                    <IssueTime value={chat.updatedAt} />
                  </div>
                </li>
              );
            })}
          </ul>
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
      )}

      {creating && (
        <NewChatDialog onClose={() => setCreating(false)} />
      )}
    </section>
  );
}
