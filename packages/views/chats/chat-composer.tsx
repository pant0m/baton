"use client";

import {
  ApiError,
  generateClientOpId,
  type Agent,
  type ChatBusyAction,
  type ChatDraftScope,
  type Member,
  type Run,
  type Runtime,
  type SendChatMessageInput,
} from "@baton/core";
import { Button, Callout, Field, Textarea } from "@baton/ui";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { useChatDraftStore } from "./chat-draft-store";

export type ChatExecutorStatus = "loading" | "error" | "unbound" | "ready";

export interface ChatExecutorContext {
  agentsPending?: boolean;
  agentsError?: boolean;
  runtimesPending?: boolean;
  runtimesError?: boolean;
  membersPending?: boolean;
  membersError?: boolean;
  membersTruncated?: boolean;
  currentUser?: { id: string; name: string };
}

export interface ChatExecutorInfo {
  status: ChatExecutorStatus;
  canProceed: boolean;
  hasRuntime: boolean;
  runtimeOnline: boolean | null;
  machineName: string | null;
  ownerName: string | null;
  badgeText: string;
  disclosureText: string;
  gateHint?: string;
}

export function describeChatExecutor(
  agent: Agent | undefined,
  runtimes: readonly Runtime[] | undefined,
  members: readonly Member[] | undefined,
  context: ChatExecutorContext = {},
): ChatExecutorInfo {
  if (!agent) {
    if (context.agentsPending) {
      return {
        status: "loading",
        canProceed: false,
        hasRuntime: false,
        runtimeOnline: null,
        machineName: null,
        ownerName: null,
        badgeText: tChats("chatExecutorLoading"),
        disclosureText: tChats("chatPrivacyNoticeLoading"),
        gateHint: tChats("chatExecutorGateLoading"),
      };
    }
    if (context.agentsError) {
      return {
        status: "error",
        canProceed: false,
        hasRuntime: false,
        runtimeOnline: null,
        machineName: null,
        ownerName: null,
        badgeText: tChats("chatExecutorLoadFailed"),
        disclosureText: tChats("chatPrivacyNoticeLoadFailed"),
        gateHint: tChats("chatExecutorGateFailed"),
      };
    }
    return {
      status: "unbound",
      canProceed: true,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorNoRuntime"),
      disclosureText: tChats("chatPrivacyNoticeNoRuntime"),
    };
  }

  if (!agent.runtimeId) {
    return {
      status: "unbound",
      canProceed: true,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorNoRuntime"),
      disclosureText: tChats("chatPrivacyNoticeNoRuntime"),
    };
  }

  if (context.runtimesPending || (!context.runtimesError && runtimes === undefined)) {
    return {
      status: "loading",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorLoading"),
      disclosureText: tChats("chatPrivacyNoticeLoading"),
      gateHint: tChats("chatExecutorGateLoading"),
    };
  }

  if (context.runtimesError) {
    return {
      status: "error",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorLoadFailed"),
      disclosureText: tChats("chatPrivacyNoticeLoadFailed"),
      gateHint: tChats("chatExecutorGateFailed"),
    };
  }

  const runtime = runtimes?.find(item => item.id === agent.runtimeId);
  if (!runtime) {
    return {
      status: "error",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: tChats("chatExecutorUnavailable"),
      disclosureText: tChats("chatPrivacyNoticeUnavailableRuntime"),
      gateHint: tChats("chatExecutorGateFailed"),
    };
  }

  const owner = members?.find(item => item.userId === runtime.ownerUserId);
  const currentUserOwner = context.currentUser?.id === runtime.ownerUserId ? context.currentUser : undefined;

  if (!owner && !currentUserOwner) {
    if (context.membersPending || (!context.membersError && members === undefined)) {
      return {
        status: "loading",
        canProceed: false,
        hasRuntime: true,
        runtimeOnline: runtime.online,
        machineName: runtime.machineName,
        ownerName: null,
        badgeText: tChats("chatExecutorLoading"),
        disclosureText: tChats("chatPrivacyNoticeLoading"),
        gateHint: tChats("chatExecutorGateLoading"),
      };
    }
    if (context.membersError) {
      return {
        status: "error",
        canProceed: false,
        hasRuntime: true,
        runtimeOnline: runtime.online,
        machineName: runtime.machineName,
        ownerName: null,
        badgeText: tChats("chatExecutorLoadFailed"),
        disclosureText: tChats("chatPrivacyNoticeLoadFailed"),
        gateHint: tChats("chatExecutorGateFailed"),
      };
    }
  }

  const ownerName = owner?.name
    ?? currentUserOwner?.name
    ?? (context.membersTruncated ? tChats("chatExecutorOtherMember") : tChats("chatExecutorUnknownOwner"));

  return {
    status: "ready",
    canProceed: true,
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
      case "busy_runs_require_action": return tChats("chatErrorBusyRequiresAction");
      case "run_not_steerable": return tChats("chatErrorNotSteerable");
      case "busy_run_state_changed": return tChats("chatErrorStateChanged");
      case "client_op_conflict": return tChats("chatErrorClientOpConflict");
      case "agent_already_archived": return t("errorAgentAlreadyArchived");
      default: break;
    }
  }
  return errorMessage(error);
}

export function ChatComposer({
  draftScope,
  chatArchived,
  agentArchived,
  executorBlocked = false,
  executorBlockedTone = "info",
  executorBlockedMessage,
  executorNotice,
  suggestions = [],
  activeRun,
  sending,
  restoringChat,
  error,
  onSend,
  onRestoreChat,
}: {
  draftScope: ChatDraftScope;
  chatArchived: boolean;
  agentArchived: boolean;
  executorBlocked?: boolean;
  executorBlockedTone?: "info" | "warning";
  executorBlockedMessage?: string;
  /** Non-blocking executor hint shown beside the send button, e.g. the agent has no runtime yet. */
  executorNotice?: string;
  /** Opening prompts that only fill an empty composer; they never send on their own. */
  suggestions?: readonly string[];
  activeRun: Run | null;
  sending: boolean;
  restoringChat: boolean;
  error?: string;
  onSend: (input: SendChatMessageInput) => Promise<boolean>;
  onRestoreChat: () => void;
}) {
  const draft = useChatDraftStore(draftScope, state => state.draft);
  const recoveryNotice = useChatDraftStore(draftScope, state => state.recoveryNotice);
  const setDraft = useChatDraftStore(draftScope, state => state.setDraft);
  const clearDraft = useChatDraftStore(draftScope, state => state.clearDraft);
  const dismissRecoveryNotice = useChatDraftStore(draftScope, state => state.dismissRecoveryNotice);

  const [validationError, setValidationError] = useState<string>();
  const [busyPreference, setBusyPreference] = useState<{ runId: string; mode: ChatBusyAction }>();
  const pendingOpIdRef = useRef<string | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    pendingOpIdRef.current = null;
  }, [draftScope.userId, draftScope.workspaceId, draftScope.chatId, draft]);

  const readOnly = chatArchived || agentArchived;
  const canSend = !readOnly && !executorBlocked;
  const isBusy = activeRun !== null && (activeRun.status === "claimed" || activeRun.status === "running");
  const isSteerable = activeRun !== null && activeRun.status === "running" && activeRun.steerable;
  const selectedMode: ChatBusyAction = isSteerable
    ? (busyPreference?.runId === activeRun.id ? busyPreference.mode : "steer")
    : "queue";

  async function submit() {
    if (!canSend || sending) return;
    if (!draft.trim()) {
      setValidationError(tChats("chatBodyRequired"));
      return;
    }
    setValidationError(undefined);
    const body = draft;
    const opId = pendingOpIdRef.current ?? generateClientOpId();
    pendingOpIdRef.current = opId;

    const input: SendChatMessageInput = isBusy
      ? (selectedMode === "steer" && isSteerable
        ? { body, client_op_id: opId, busy_action: "steer", target_run_id: activeRun.id }
        : { body, client_op_id: opId, busy_action: "queue" })
      : { body, client_op_id: opId };

    const succeeded = await onSend(input);
    if (succeeded) {
      pendingOpIdRef.current = null;
      clearDraft();
    }
  }

  return (
    <section className="mx-auto grid w-full max-w-3xl min-w-0 gap-3 px-4 py-3 md:px-6">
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
      {!readOnly && executorBlocked && executorBlockedMessage && (
        <Callout tone={executorBlockedTone} role={executorBlockedTone === "warning" ? "alert" : "status"}>
          {executorBlockedMessage}
        </Callout>
      )}
      {recoveryNotice && (
        <Callout tone="info" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>
              {tChats(recoveryNotice === "merged" ? "chatDraftRecoveredMergedNotice" : "chatDraftRecoveredNotice")}
            </span>
            <Button variant="ghost" onClick={dismissRecoveryNotice}>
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
                  name={`chat-busy-mode-${draftScope.chatId}`}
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
                  name={`chat-busy-mode-${draftScope.chatId}`}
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

        {canSend && !draft && suggestions.length > 0 && (
          <div role="group" aria-label={tChats("chatSuggestionsLabel")} className="flex flex-wrap gap-2">
            {suggestions.map(suggestion => (
              <Button
                key={suggestion}
                variant="ghost"
                className="min-h-8 border border-divider py-1 text-caption"
                onClick={() => {
                  setDraft(suggestion);
                  textareaRef.current?.focus();
                }}
              >
                {suggestion}
              </Button>
            ))}
          </div>
        )}

        <Field
          label={tChats("chatComposerLabel")}
          error={validationError ?? error}
          hint={canSend ? tChats("chatSendShortcutHint") : undefined}
        >
          {props => (
            <Textarea
              {...props}
              ref={textareaRef}
              rows={3}
              value={draft}
              disabled={readOnly || sending}
              placeholder={tChats("chatComposerPlaceholder")}
              onChange={event => {
                pendingOpIdRef.current = null;
                setDraft(event.target.value);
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
          {canSend && executorNotice && (
            <p role="status" className="mr-auto text-caption text-muted">{executorNotice}</p>
          )}
          <Button type="submit" loading={sending} disabled={!canSend}>
            {tChats("chatSend")}
          </Button>
        </div>
      </form>
    </section>
  );
}
