"use client";

import { membersQueryOptions, paths, useCreateChat, type ChatVisibility } from "@baton/core";
import { Avatar, Button, Callout, Dialog, Field, Input, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AgentWorkloadBadges, useAgentWorkload } from "../shared/agent-workload";
import { useWorkspaceAgents } from "../shared/actor-options";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { RuntimeCLIBadge, RuntimeStatus, useRuntimes } from "../shared/runtime-display";
import { chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";
import { findById } from "../shared/actor-directory";

/** Loads what the executor disclosure needs: agents, runtimes and members, plus their loading state. */
export function useChatExecutorData() {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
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
  return {
    agentsQuery, runtimesQuery, membersQuery, executorContext,
    agents: agentsQuery.data?.agents, runtimes: runtimesQuery.data?.runtimes, members: membersQuery.data?.members,
  };
}

/** Starts a private chat; `initialAgentId` preselects an agent (e.g. from its detail page). */
export function NewChatDialog({ initialAgentId, onClose }: { initialAgentId?: string; onClose: () => void }) {
  const { agents = [], runtimes, members, executorContext } = useChatExecutorData();
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const createChat = useCreateChat(api, workspace.id);
  const workload = useAgentWorkload();
  const activeAgents = agents.filter(agent => agent.archivedAt === null);
  const preferredAgent = activeAgents.find(agent =>
    Boolean(agent.runtimeId && runtimes?.some(rt => rt.id === agent.runtimeId && rt.online)),
  ) ?? activeAgents[0];
  const [selectedAgentId, setSelectedAgentId] = useState<string>(() => initialAgentId ?? "");
  const [title, setTitle] = useState("");
  const [visibility, setVisibility] = useState<ChatVisibility>("private");
  const [validationError, setValidationError] = useState<string>();

  // Never swap a preselected agent for another one: a just-created agent can be missing from a stale list.
  const resolvedAgentId = activeAgents.some(agent => agent.id === selectedAgentId)
    ? selectedAgentId
    : selectedAgentId && selectedAgentId === initialAgentId ? "" : (preferredAgent?.id ?? "");
  const selectedAgent = activeAgents.find(agent => agent.id === resolvedAgentId);
  const selectedExecutor = describeChatExecutor(selectedAgent, runtimes, members, executorContext, visibility);

  function submit() {
    if (!resolvedAgentId) {
      setValidationError(t("chatCreateAgentRequired"));
      return;
    }
    if (!selectedExecutor.canProceed) return;
    setValidationError(undefined);
    const trimmedTitle = title.trim();
    createChat.mutate(
      {
        agent_id: resolvedAgentId,
        ...(trimmedTitle ? { title: trimmedTitle } : {}),
        ...(visibility === "workspace" ? { visibility } : {}),
      },
      {
        onSuccess: created => {
          onClose();
          push(paths.chat(workspace.slug, created.id));
        },
      },
    );
  }

  return (
    <Dialog title={t("chatCreateTitle")} onClose={onClose} busy={createChat.isPending}>
      <form
        className="grid gap-4"
        onSubmit={event => {
          event.preventDefault();
          submit();
        }}
      >
        {activeAgents.length === 0 ? (
          <p className="text-muted">{t("chatCreateNoActiveAgents")}</p>
        ) : (
          <>
            <fieldset className="grid gap-2">
              <legend className="font-medium text-ink">{t("chatCreateAgentLabel")}</legend>
              <div className="grid max-h-64 gap-2 overflow-y-auto">
                {activeAgents.map(agent => {
                  const executor = describeChatExecutor(agent, runtimes, members, executorContext);
                  const load = workload.get(agent.id);
                  const online = load?.online ?? executor.runtimeOnline;
                  const checked = agent.id === resolvedAgentId;
                  const runtime = agent.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
                  return (
                    <label
                      key={agent.id}
                      className={`flex cursor-pointer items-start gap-3 rounded-control border p-3 transition-colors ${checked ? "border-action bg-info-surface" : "border-divider bg-surface hover:border-border-strong"}`}
                    >
                      <input
                        type="radio"
                        name="new-chat-agent"
                        value={agent.id}
                        checked={checked}
                        disabled={createChat.isPending}
                        className="mt-2 shrink-0"
                        onChange={() => {
                          setSelectedAgentId(agent.id);
                          setValidationError(undefined);
                        }}
                      />
                      <Avatar name={agent.name} kind="agent" size="sm" className="mt-0.5"
                        avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
                        badge={online !== null ? <StatusDot tone={online ? "online" : "offline"} /> : undefined} />
                      <span className="grid min-w-0 flex-1 gap-0.5">
                        <span className="flex flex-wrap items-center gap-2">
                          <span className="font-medium text-ink wrap-anywhere">{agent.name}</span>
                          {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} />}
                          {online !== null && load?.online !== false && <RuntimeStatus online={online} />}
                          <AgentWorkloadBadges workload={load} />
                        </span>
                        {agent.description && (
                          <span className="text-caption text-muted wrap-anywhere">{agent.description}</span>
                        )}
                        <span className="text-caption text-muted wrap-anywhere">{executor.badgeText}</span>
                      </span>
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

            <Field label={t("chatCreateTitleLabel")}>
              {props => (
                <Input
                  {...props}
                  value={title}
                  disabled={createChat.isPending}
                  placeholder={t("chatCreateTitlePlaceholder")}
                  onChange={event => setTitle(event.target.value)}
                />
              )}
            </Field>

            <fieldset className="grid gap-2">
              <legend className="font-medium text-ink">{t("chatVisibilityLabel")}</legend>
              <div className="grid gap-2 sm:grid-cols-2">
                {([
                  { value: "private", label: "chatVisibilityPrivate", hint: "chatVisibilityPrivateHint" },
                  { value: "workspace", label: "chatVisibilityWorkspace", hint: "chatVisibilityWorkspaceHint" },
                ] as const).map(option => {
                  const checked = visibility === option.value;
                  return (
                    <label
                      key={option.value}
                      className={`flex cursor-pointer items-start gap-2.5 rounded-control border p-2.5 transition-colors ${
                        checked ? "border-action bg-info-surface" : "border-divider bg-surface hover:border-border-strong"
                      }`}
                    >
                      <input
                        type="radio"
                        name="new-chat-visibility"
                        value={option.value}
                        checked={checked}
                        disabled={createChat.isPending}
                        className="mt-1 shrink-0"
                        onChange={() => setVisibility(option.value)}
                      />
                      <span className="grid gap-0.5">
                        <span className="text-control font-medium text-ink">{t(option.label)}</span>
                        <span className="text-caption text-muted">{t(option.hint)}</span>
                      </span>
                    </label>
                  );
                })}
              </div>
            </fieldset>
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
              {t("chatCreateSubmit")}
            </Button>
          )}
        </div>
      </form>
    </Dialog>
  );
}
