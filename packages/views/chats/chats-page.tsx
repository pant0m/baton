"use client";

import {
  membersQueryOptions,
  paths,
  useChats,
  useCreateChat,
  type Agent,
  type Member,
  type Runtime,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, Dialog, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { IssueTime } from "../issues/issue-display";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeStatus, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { chatErrorMessage, describeChatExecutor } from "./chat-composer";

function NewChatDialog({
  agents,
  runtimes,
  members,
  onClose,
}: {
  agents: readonly Agent[];
  runtimes?: readonly Runtime[];
  members?: readonly Member[];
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
  const selectedExecutor = describeChatExecutor(selectedAgent, runtimes, members);

  function submit() {
    if (!resolvedAgentId) {
      setValidationError(tChats("chatCreateAgentRequired"));
      return;
    }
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
                  const executor = describeChatExecutor(agent, runtimes, members);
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
              <Callout tone="info" role="status">
                {selectedExecutor.disclosureText}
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
            <Button type="submit" loading={createChat.isPending}>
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
  const api = useApi();
  const [includeArchived, setIncludeArchived] = useState(false);
  const [creating, setCreating] = useState(false);

  const chatsQuery = useChats(api, workspace.id, { includeArchived });
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));

  const agents = agentsQuery.data?.agents;
  const runtimes = runtimesQuery.data?.runtimes;
  const members = membersQuery.data?.members;
  const chats = chatsQuery.data?.chats;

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
        <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
          {chats.map(chat => {
            const agent = agents?.find(item => item.id === chat.agentId);
            const displayAgentName = agentName(chat.agentId, agents);
            const displayTitle = chat.title.trim() || displayAgentName;
            const executor = describeChatExecutor(agent, runtimes, members);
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
      )}

      {creating && (
        <NewChatDialog
          agents={agents ?? []}
          runtimes={runtimes}
          members={members}
          onClose={() => setCreating(false)}
        />
      )}
    </section>
  );
}
