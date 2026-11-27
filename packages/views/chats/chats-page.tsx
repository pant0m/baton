"use client";

import {
  membersQueryOptions,
  paths,
  useCreateChat,
  useInfiniteChats,
  type Agent,
  type Chat,
  type Member,
  type Runtime,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, Dialog, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { IssueTime } from "../issues/issue-display";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeStatus, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";

function NewChatDialog({
  agents,
  runtimes,
  members,
  executorContext,
  onClose,
}: {
  agents: readonly Agent[];
  runtimes?: readonly Runtime[];
  members?: readonly Member[];
  executorContext: ChatExecutorContext;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const createChat = useCreateChat(api, workspace.id);
  const activeAgents = agents.filter(agent => agent.archivedAt === null);
  const [selectedAgentId, setSelectedAgentId] = useState<string>(() => activeAgents[0]?.id ?? "");
  const [title, setTitle] = useState("");
  const [validationError, setValidationError] = useState<string>();

  const resolvedAgentId = activeAgents.some(agent => agent.id === selectedAgentId)
    ? selectedAgentId
    : (activeAgents[0]?.id ?? "");
  const selectedAgent = activeAgents.find(agent => agent.id === resolvedAgentId);
  const selectedExecutor = describeChatExecutor(selectedAgent, runtimes, members, executorContext);

  function submit() {
    if (!resolvedAgentId) {
      setValidationError(tChats("chatCreateAgentRequired"));
      return;
    }
    if (!selectedExecutor.canProceed) return;
    setValidationError(undefined);
    const trimmedTitle = title.trim();
    createChat.mutate(
      {
        agent_id: resolvedAgentId,
        ...(trimmedTitle ? { title: trimmedTitle } : {}),
      },
      {
        onSuccess: created => {
          onClose();
          push(paths.chatDetail(workspace.slug, created.id));
        },
      },
    );
  }

  return (
    <Dialog title={tChats("chatCreateTitle")} onClose={onClose} busy={createChat.isPending}>
      <form
        className="grid gap-4"
        onSubmit={event => {
          event.preventDefault();
          submit();
        }}
      >
        {activeAgents.length === 0 ? (
          <p className="text-muted">{tChats("chatCreateNoActiveAgents")}</p>
        ) : (
          <>
            <fieldset className="grid gap-2">
              <legend className="font-medium text-ink">{tChats("chatCreateAgentLabel")}</legend>
              <div className="grid max-h-64 gap-2 overflow-y-auto">
                {activeAgents.map(agent => {
                  const executor = describeChatExecutor(agent, runtimes, members, executorContext);
                  const checked = agent.id === resolvedAgentId;
                  return (
                    <label
                      key={agent.id}
                      className={`grid cursor-pointer gap-1 rounded-control border p-3 ${checked ? "border-action bg-info-surface" : "border-divider bg-surface"}`}
                    >
                      <span className="flex flex-wrap items-center gap-2">
                        <input
                          type="radio"
                          name="new-chat-agent"
                          value={agent.id}
                          checked={checked}
                          disabled={createChat.isPending}
                          onChange={() => {
                            setSelectedAgentId(agent.id);
                            setValidationError(undefined);
                          }}
                        />
                        <span className="font-medium text-ink wrap-anywhere">{agent.name}</span>
                        {executor.runtimeOnline !== null && <RuntimeStatus online={executor.runtimeOnline} />}
                      </span>
                      {agent.description && (
                        <span className="text-caption text-muted wrap-anywhere">{agent.description}</span>
                      )}
                      <span className="text-caption text-muted wrap-anywhere">{executor.badgeText}</span>
                    </label>
                  );
                })}
              </div>
              {validationError && <p role="alert" className="text-caption text-error">{validationError}</p>}
            </fieldset>

            {selectedAgent && (
              <Callout
                tone={selectedExecutor.status === "error" ? "warning" : "info"}
                role={selectedExecutor.status === "error" ? "alert" : "status"}
              >
                <div className="grid gap-1">
                  <span>{selectedExecutor.disclosureText}</span>
                  {!selectedExecutor.canProceed && selectedExecutor.gateHint && (
                    <span className="text-caption">{selectedExecutor.gateHint}</span>
                  )}
                </div>
              </Callout>
            )}

            <Field label={tChats("chatCreateTitleLabel")}>
              {props => (
                <Input
                  {...props}
                  value={title}
                  disabled={createChat.isPending}
                  placeholder={tChats("chatCreateTitlePlaceholder")}
                  onChange={event => setTitle(event.target.value)}
                />
              )}
            </Field>
          </>
        )}

        {createChat.isError && (
          <Callout tone="warning" role="alert">{chatErrorMessage(createChat.error)}</Callout>
        )}

        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" disabled={createChat.isPending} onClick={onClose}>
            {t("cancel")}
          </Button>
          {activeAgents.length > 0 && (
            <Button type="submit" loading={createChat.isPending} disabled={!selectedExecutor.canProceed}>
              {tChats("chatCreateSubmit")}
            </Button>
          )}
        </div>
      </form>
    </Dialog>
  );
}

export function ChatsPage() {
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const [includeArchived, setIncludeArchived] = useState(false);
  const [creating, setCreating] = useState(false);

  const chatsQuery = useInfiniteChats(api, workspace.id, { includeArchived });
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));

  const agents = agentsQuery.data?.agents;
  const runtimes = runtimesQuery.data?.runtimes;
  const members = membersQuery.data?.members;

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
        <NewChatDialog
          agents={agents ?? []}
          runtimes={runtimes}
          members={members}
          executorContext={executorContext}
          onClose={() => setCreating(false)}
        />
      )}
    </section>
  );
}
