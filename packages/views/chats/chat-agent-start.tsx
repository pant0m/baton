"use client";

import { useChatPinnedAgents, useCreateChat, type Agent, type Chat, type Member, type Runtime } from "@baton/core";
import { Avatar, Badge, Button, Callout, StatusDot } from "@baton/ui";
import { useMemo, useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { ChatAgentPinButton } from "../shared/chat-agent-pin-button";
import { RuntimeCLIBadge } from "../shared/runtime-display";
import { chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";
import { findById } from "../shared/actor-directory";

/** Active agents sorted with Chief of Staff first, and an optional highlighted agent moved to the very front. */
export function orderStartableAgents(agents: readonly Agent[] | undefined, highlightedAgentId?: string): Agent[] {
  const active = (agents ?? [])
    .filter(agent => agent.archivedAt === null)
    .sort((left, right) => Number(right.isChiefOfStaff) - Number(left.isChiefOfStaff));
  if (!highlightedAgentId) return active;
  const highlighted = active.find(agent => agent.id === highlightedAgentId);
  return highlighted ? [highlighted, ...active.filter(agent => agent !== highlighted)] : active;
}

/**
 * One-click chat starters: each card names the agent, its CLI engine and model, and the machine and owner
 * that will receive the plaintext, so the trust boundary is visible before anything is sent.
 */
export function ChatAgentStartCards({
  agents, runtimes, members, executorContext, highlightedAgentId, title, compact = false, onCreated,
}: {
  agents: readonly Agent[];
  runtimes: readonly Runtime[] | undefined;
  members: readonly Member[] | undefined;
  executorContext: ChatExecutorContext;
  highlightedAgentId?: string;
  title?: string;
  compact?: boolean;
  onCreated: (chat: Chat) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createChat = useCreateChat(api, workspace.id);
  const pinnedQuery = useChatPinnedAgents(api, workspace.id);
  const pinnedIds = useMemo(
    () => new Set((pinnedQuery.data?.pinnedAgents ?? []).map(pin => pin.agentId)),
    [pinnedQuery.data],
  );
  const [pinError, setPinError] = useState<{ agentId: string; message: string }>();
  const pendingAgentId = createChat.isPending ? createChat.variables?.agent_id : undefined;

  function start(agentId: string) {
    const trimmedTitle = title?.trim();
    void createChat.mutateAsync(
      { agent_id: agentId, ...(trimmedTitle ? { title: trimmedTitle } : {}) },
    ).then(onCreated).catch(() => undefined);
  }

  return (
    <div className="grid gap-2.5">
      <ul className={`grid gap-2 ${compact ? "" : "sm:grid-cols-2"}`}>
        {agents.map(agent => {
          const executor = describeChatExecutor(agent, runtimes, members, executorContext);
          const runtime = agent.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
          const highlighted = agent.id === highlightedAgentId;
          const dotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;
          return (
            <li
              key={agent.id}
              className={`flex min-w-0 items-start gap-3 rounded-control border p-3 transition-colors ${
                highlighted
                  ? "border-action/50 bg-info-surface ring-1 ring-action/20"
                  : "border-divider bg-surface hover:border-border-strong"
              }`}
            >
              <Avatar name={agent.name} kind="agent" size="sm" className="mt-0.5"
                avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
                badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
              <div className="grid min-w-0 flex-1 gap-1">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <span id={`chat-start-agent-${agent.id}`} className="font-medium text-ink wrap-anywhere">{agent.name}</span>
                  {agent.isChiefOfStaff && <Badge tone="info">{t("chatChiefOfStaffBadge")}</Badge>}
                  {highlighted && <Badge tone="info">{t("quickChatSuggested")}</Badge>}
                  {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} />}
                  <Badge tone="neutral">
                    {agent.model ? t("chatModelBadge", { model: agent.model }) : t("chatModelDefault")}
                  </Badge>
                </div>
                <p className="text-caption text-muted wrap-anywhere">{executor.badgeText}</p>
                {pinError?.agentId === agent.id && <Callout tone="warning" role="status" aria-live="polite">{pinError.message}</Callout>}
              </div>
              <div className="mt-0.5 flex shrink-0 items-center gap-1">
                <ChatAgentPinButton
                  agentId={agent.id}
                  isPinned={pinnedIds.has(agent.id)}
                  describedBy={`chat-start-agent-${agent.id}`}
                  onError={message => setPinError(message ? { agentId: agent.id, message } : undefined)}
                />
                <Button
                  variant={highlighted ? "primary" : "secondary"}
                  size="sm"
                  aria-label={t("chatLaunchpadStartWith", { name: agent.name })}
                  title={executor.gateHint}
                  loading={pendingAgentId === agent.id}
                  disabled={!executor.canProceed || createChat.isPending}
                  onClick={() => start(agent.id)}
                >
                  {t("chatLaunchpadStart")}
                </Button>
              </div>
            </li>
          );
        })}
      </ul>
      {createChat.isError && <Callout tone="warning" role="alert">{chatErrorMessage(createChat.error)}</Callout>}
    </div>
  );
}
