"use client";

import { ApiError, type Agent, type ChatBusyAction, type Member, type Run, type Runtime, type SendChatMessageInput } from "@baton/core";
import { Button, Callout, Field, Textarea } from "@baton/ui";
import { useRef, useState } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { useChatDraftStore } from "./chat-draft-store";

export interface ChatExecutorInfo {
  hasRuntime: boolean;
  runtimeOnline: boolean | null;
  machineName: string | null;
  ownerName: string | null;
  badgeText: string;
  disclosureText: string;
}

export function describeChatExecutor(
  agent: Agent | undefined,
  runtimes: readonly Runtime[] | undefined,
  members: readonly Member[] | undefined,
): ChatExecutorInfo {
  if (!agent || !agent.runtimeId) {
    return {
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorNoRuntime"),
      disclosureText: tChats("chatPrivacyNoticeNoRuntime"),
    };
  }
  const runtime = runtimes?.find(item => item.id === agent.runtimeId);
  if (!runtime) {
    return {
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorUnavailable"),
      disclosureText: tChats("chatPrivacyNoticeUnavailableRuntime"),
    };
  }
  const owner = members?.find(item => item.userId === runtime.ownerUserId);
  const ownerName = owner?.name ?? tChats("chatExecutorUnknownOwner");
  return {
    hasRuntime: true,
    runtimeOnline: runtime.online,
    machineName: runtime.machineName,
    ownerName,
    badgeText: format(tChats("chatExecutorBadge"), { machine: runtime.machineName, owner: ownerName }),
    disclosureText: format(tChats("chatPrivacyNotice"), { machine: runtime.machineName, owner: ownerName }),
  };
}

export function chatErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "chat_archived": return tChats("chatErrorArchived");
      case "run_not_steerable": return tChats("chatErrorNotSteerable");
      case "busy_run_state_changed": return tChats("chatErrorStateChanged");
      case "client_op_conflict": return tChats("chatErrorClientOpConflict");
      case "agent_already_archived": return t("errorAgentAlreadyArchived");
      default: break;
    }
  }
  return errorMessage(error);
}

let fallbackOpCounter = 0;

function generateClientOpId(): string {
  if (typeof globalThis.crypto?.randomUUID === "function") {
    return globalThis.crypto.randomUUID();
  }
  fallbackOpCounter += 1;
  return `chat-op-${Date.now()}-${fallbackOpCounter}`;
}

export function ChatComposer({
  chatId,
  chatArchived,
  agentArchived,
  activeRun,
  sending,
  restoringChat,
  error,
  onSend,
  onRestoreChat,
}: {
  chatId: string;
  chatArchived: boolean;
  agentArchived: boolean;
  activeRun: Run | null;
  sending: boolean;
  restoringChat: boolean;
  error?: string;
  onSend: (input: SendChatMessageInput) => Promise<boolean>;
  onRestoreChat: () => void;
}) {
  const draft = useChatDraftStore(state => state.drafts[chatId] ?? "");
  const recoveryNotice = useChatDraftStore(state => state.recoveryNotices[chatId]);
  const setDraft = useChatDraftStore(state => state.setDraft);
  const clearDraft = useChatDraftStore(state => state.clearDraft);
  const dismissRecoveryNotice = useChatDraftStore(state => state.dismissRecoveryNotice);

  const [validationError, setValidationError] = useState<string>();
  const [busyPreference, setBusyPreference] = useState<{ runId: string; mode: ChatBusyAction }>();
  const pendingOpRef = useRef<{ body: string; opId: string } | null>(null);

  const readOnly = chatArchived || agentArchived;
  const isBusy = activeRun !== null && (activeRun.status === "claimed" || activeRun.status === "running");
  const isSteerable = isBusy && activeRun.steerable;
  const selectedMode: ChatBusyAction = isSteerable
    ? (busyPreference?.runId === activeRun.id ? busyPreference.mode : "steer")
    : "queue";

  async function submit() {
    if (readOnly || sending) return;
    if (!draft.trim()) {
      setValidationError(tChats("chatBodyRequired"));
      return;
    }
    setValidationError(undefined);
    const body = draft;
    const opId = pendingOpRef.current?.body === body
      ? pendingOpRef.current.opId
      : generateClientOpId();
    pendingOpRef.current = { body, opId };

    const input: SendChatMessageInput = isBusy
      ? (selectedMode === "steer" && isSteerable
        ? { body, client_op_id: opId, busy_action: "steer", target_run_id: activeRun.id }
        : { body, client_op_id: opId, busy_action: "queue" })
      : { body, client_op_id: opId };

    const succeeded = await onSend(input);
    if (succeeded) {
      pendingOpRef.current = null;
      clearDraft(chatId);
    }
  }

  return (
    <section className="grid min-w-0 gap-3 rounded-panel border border-divider bg-surface p-4">
      {chatArchived && (
        <Callout tone="warning" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>{tChats("chatArchivedBanner")}</span>
            <Button variant="ghost" loading={restoringChat} onClick={onRestoreChat}>
              {tChats("chatRestore")}
            </Button>
          </div>
        </Callout>
      )}
      {agentArchived && (
        <Callout tone="warning" role="status">
          {tChats("chatAgentArchivedBanner")}
        </Callout>
      )}
      {recoveryNotice && (
        <Callout tone="info" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>
              {tChats(recoveryNotice === "merged" ? "chatDraftRecoveredMergedNotice" : "chatDraftRecoveredNotice")}
            </span>
            <Button variant="ghost" onClick={() => dismissRecoveryNotice(chatId)}>
              {tChats("chatDraftDismissNotice")}
            </Button>
          </div>
        </Callout>
      )}

      <form
        className="grid min-w-0 gap-3"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        {!readOnly && isBusy && (
          isSteerable ? (
            <div
              role="radiogroup"
              aria-label={tChats("chatBusyModeLabel")}
              className="flex flex-wrap items-center gap-2"
            >
              <label className="inline-flex cursor-pointer items-center gap-2 rounded-control border border-divider px-3 py-1.5 text-caption">
                <input
                  type="radio"
                  name={`chat-busy-mode-${chatId}`}
                  value="steer"
                  checked={selectedMode === "steer"}
                  disabled={sending}
                  onChange={() => setBusyPreference({ runId: activeRun.id, mode: "steer" })}
                />
                <span>{tChats("chatBusySteer")}</span>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 rounded-control border border-divider px-3 py-1.5 text-caption">
                <input
                  type="radio"
                  name={`chat-busy-mode-${chatId}`}
                  value="queue"
                  checked={selectedMode === "queue"}
                  disabled={sending}
                  onChange={() => setBusyPreference({ runId: activeRun.id, mode: "queue" })}
                />
                <span>{tChats("chatBusyQueue")}</span>
              </label>
            </div>
          ) : (
            <p role="status" className="text-caption text-muted">
              {tChats("chatBusyStartingHint")}
            </p>
          )
        )}

        <Field
          label={tChats("chatComposerLabel")}
          error={validationError ?? error}
          hint={!readOnly ? tChats("chatSendShortcutHint") : undefined}
        >
          {props => (
            <Textarea
              {...props}
              rows={3}
              value={draft}
              disabled={readOnly || sending}
              placeholder={tChats("chatComposerPlaceholder")}
              onChange={event => {
                setDraft(chatId, event.target.value);
                if (validationError) setValidationError(undefined);
              }}
              onKeyDown={event => {
                if ((event.metaKey || event.ctrlKey) && event.key === "Enter" && !event.nativeEvent.isComposing) {
                  event.preventDefault();
                  void submit();
                }
              }}
            />
          )}
        </Field>

        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button type="submit" loading={sending} disabled={readOnly}>
            {tChats("chatSend")}
          </Button>
        </div>
      </form>
    </section>
  );
}
