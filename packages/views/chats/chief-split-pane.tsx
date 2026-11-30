"use client";

import { paths, useCreateChat, useInfiniteChats, type Chat } from "@baton/core";
import { Avatar, Badge, Button, Callout, CloseIcon, IconButton, PlusIcon, StatusDot } from "@baton/ui";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import type { ChiefSplitPaneProps } from "../platform/quick-chat";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import { RuntimeCLIBadge } from "../shared/runtime-display";
import { chatErrorMessage } from "./chat-composer";
import {
  CHIEF_OF_STAFF_STARTERS,
  ChatConversationAlerts,
  ChatConversationPane,
  useChatConversation,
} from "./chat-conversation";
import { useChatExecutorData } from "./new-chat-dialog";

/**
 * Embedded Chief of Staff conversation pane rendered beside the live Kanban board in split workspace mode.
 */
export function ChiefSplitPane({ onClose }: ChiefSplitPaneProps) {
  const api = useApi();
  const workspace = useWorkspace();
  const headingId = useId();
  const chatsQuery = useInfiniteChats(api, workspace.id);
  const { agentsQuery, agents } = useChatExecutorData();
  const createChat = useCreateChat(api, workspace.id);
  const [selectedChatId, setSelectedChatId] = useState<string>();
  const [pendingStarter, setPendingStarter] = useState<{ chatId: string; prompt: string }>();

  const chiefOfStaff = useMemo(
    () => (agents ?? []).find(agent => agent.isChiefOfStaff && agent.archivedAt === null),
    [agents],
  );

  const chiefChats = useMemo(() => {
    if (!chiefOfStaff) return [];
    const byId = new Map<string, Chat>();
    for (const page of chatsQuery.data?.pages ?? []) {
      for (const chat of page.chats) {
        if (chat.agentId === chiefOfStaff.id && chat.archivedAt === null && !byId.has(chat.id)) {
          byId.set(chat.id, chat);
        }
      }
    }
    return [...byId.values()];
  }, [chatsQuery.data, chiefOfStaff]);

  const activeChatId = selectedChatId ?? chiefChats[0]?.id;

  function startChiefChat(starterPrompt?: string) {
    if (!chiefOfStaff || createChat.isPending) return;
    createChat.mutate(
      { agent_id: chiefOfStaff.id },
      {
        onSuccess: created => {
          setSelectedChatId(created.id);
          if (starterPrompt) setPendingStarter({ chatId: created.id, prompt: starterPrompt });
        },
      },
    );
  }

  return (
    <section
      aria-labelledby={headingId}
      className="flex h-full min-h-0 flex-col overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
    >
      <header className="flex shrink-0 items-center justify-between gap-2 border-b border-divider bg-surface px-3 py-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <Avatar name={chiefOfStaff?.name ?? t("chatChiefOfStaffBadge")} kind="agent" size="xs" />
          <h2 id={headingId} className="truncate text-control font-semibold text-ink">
            {chiefOfStaff?.name ?? t("issueChiefSplitTitle")}
          </h2>
          <Badge tone="info">{t("chatChiefOfStaffBadge")}</Badge>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {chiefOfStaff && activeChatId && (
            <Button
              variant="ghost"
              size="sm"
              loading={createChat.isPending}
              onClick={() => startChiefChat()}
            >
              <PlusIcon />
              {t("quickChatNew")}
            </Button>
          )}
          {activeChatId && (
            <NavigationLink
              variant="title"
              className="rounded-control px-2 py-1 text-caption text-muted! hover:bg-surface-subtle hover:text-ink!"
              href={paths.chat(workspace.slug, activeChatId)}
            >
              {t("quickChatOpenFull")}
            </NavigationLink>
          )}
          <IconButton
            size="sm"
            aria-label={t("issueChiefSplitClose")}
            title={t("issueChiefSplitClose")}
            onClick={onClose}
          >
            <CloseIcon />
          </IconButton>
        </div>
      </header>

      {activeChatId ? (
        <EmbeddedChiefConversation
          key={activeChatId}
          chatId={activeChatId}
          initialDraft={pendingStarter?.chatId === activeChatId ? pendingStarter.prompt : undefined}
          onInitialDraftApplied={() => setPendingStarter(undefined)}
          onReset={() => setSelectedChatId(undefined)}
        />
      ) : (
        <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto px-3 py-4">
          <LoadFeedback queries={[agentsQuery, chatsQuery]} />
          {createChat.isError && (
            <Callout tone="warning" role="alert">{chatErrorMessage(createChat.error)}</Callout>
          )}
          {agentsQuery.isSuccess && !chiefOfStaff && (
            <div className="grid justify-items-start gap-2.5 rounded-control border border-divider bg-surface-subtle/40 p-3">
              <p className="text-caption text-muted">{t("issueChiefSplitEmpty")}</p>
              <NavigationLink variant="button" href={paths.agents(workspace.slug)} className="text-caption">
                {t("quickChatEmptyGoAgents")}
              </NavigationLink>
            </div>
          )}
          {chiefOfStaff && (
            <>
              <div className="grid gap-1">
                <p className="text-control font-medium text-ink">{t("issueChiefSplitSubtitle")}</p>
                <p className="text-caption text-muted">{t("quickChatChiefDesc")}</p>
              </div>
              <div>
                <Button size="sm" loading={createChat.isPending} onClick={() => startChiefChat()}>
                  {t("issueChiefSplitStart")}
                </Button>
              </div>
              <div role="group" aria-label={t("chatChiefStartersLabel")} className="grid gap-2">
                {CHIEF_OF_STAFF_STARTERS.map(starter => (
                  <button
                    key={starter.id}
                    type="button"
                    disabled={createChat.isPending}
                    onClick={() => startChiefChat(starter.prompt)}
                    className="grid cursor-pointer content-start gap-1 rounded-panel border border-divider bg-canvas/60 p-3 text-left transition-colors hover:border-action/50 hover:bg-info-surface/50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-60"
                  >
                    <span className="text-control font-semibold text-ink">{starter.title}</span>
                    <span className="text-caption leading-relaxed text-muted">{starter.description}</span>
                  </button>
                ))}
              </div>
            </>
          )}
        </div>
      )}
    </section>
  );
}

function EmbeddedChiefConversation({
  chatId,
  initialDraft,
  onInitialDraftApplied,
  onReset,
}: {
  chatId: string;
  initialDraft?: string;
  onInitialDraftApplied: () => void;
  onReset: () => void;
}) {
  const conversation = useChatConversation(chatId);
  const { chatQuery, agentsQuery, runtimesQuery, membersQuery, detail, chat, notFound, runtime, agentLabel, executor, draftStore } = conversation;
  const appliedRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    if (!initialDraft || appliedRef.current === initialDraft) return;
    appliedRef.current = initialDraft;
    draftStore.getState().setDraft(initialDraft);
    onInitialDraftApplied();
  }, [initialDraft, draftStore, onInitialDraftApplied]);

  if (notFound || !detail || !chat) {
    return (
      <div className="grid content-start gap-3 overflow-y-auto px-3 py-4">
        {notFound ? (
          <Callout tone="warning" role="alert">
            <div className="grid justify-items-start gap-2">
              <span>{t("chatNotFound")}</span>
              <Button variant="secondary" size="sm" onClick={onReset}>{t("quickChatNew")}</Button>
            </div>
          </Callout>
        ) : (
          <LoadFeedback queries={[chatQuery, ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError)]} />
        )}
      </div>
    );
  }

  const dotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;

  return (
    <>
      <div className="grid shrink-0 gap-1.5 border-b border-divider bg-surface-subtle/40 px-3 py-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-muted">
          {dotTone && <StatusDot tone={dotTone} />}
          {chat.visibility === "workspace" && <Badge tone="info">{t("chatVisibilityWorkspaceBadge")}</Badge>}
          {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} />}
          {executor.status === "ready" && <span className="truncate">{executor.badgeText}</span>}
          {!runtime && executor.status !== "ready" && <span className="truncate">{agentLabel}</span>}
        </div>
        <ChatConversationAlerts conversation={conversation} />
      </div>
      <ChatConversationPane conversation={conversation} compact />
    </>
  );
}
