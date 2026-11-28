"use client";

import {
  generateClientOpId,
  type Agent,
  type ChatBusyAction,
  type ChatDraftScope,
  type Member,
  type Run,
  type Runtime,
  type SendChatMessageInput,
} from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useEffect, useId, useRef, useState } from "react";
import { errorDescriber } from "../shared/error-message";
import { t } from "../i18n";
import { useChatDraftStore } from "./chat-draft-store";
import { findById, findMember } from "../shared/actor-directory";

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
        badgeText: t("chatExecutorLoading"),
        disclosureText: t("chatPrivacyNoticeLoading"),
        gateHint: t("chatExecutorGateLoading"),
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
        badgeText: t("chatExecutorLoadFailed"),
        disclosureText: t("chatPrivacyNoticeLoadFailed"),
        gateHint: t("chatExecutorGateFailed"),
      };
    }
    return {
      status: "unbound",
      canProceed: true,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorNoRuntime"),
      disclosureText: t("chatPrivacyNoticeNoRuntime"),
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
      badgeText: t("chatExecutorNoRuntime"),
      disclosureText: t("chatPrivacyNoticeNoRuntime"),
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
      badgeText: t("chatExecutorLoading"),
      disclosureText: t("chatPrivacyNoticeLoading"),
      gateHint: t("chatExecutorGateLoading"),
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
      badgeText: t("chatExecutorLoadFailed"),
      disclosureText: t("chatPrivacyNoticeLoadFailed"),
      gateHint: t("chatExecutorGateFailed"),
    };
  }

  const runtime = findById(runtimes, agent.runtimeId);
  if (!runtime) {
    return {
      status: "error",
      canProceed: false,
      hasRuntime: false,
      runtimeOnline: null,
      machineName: null,
      ownerName: null,
      badgeText: t("chatExecutorUnavailable"),
      disclosureText: t("chatPrivacyNoticeUnavailableRuntime"),
      gateHint: t("chatExecutorGateFailed"),
    };
  }

  const owner = findMember(members, runtime.ownerUserId);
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
        badgeText: t("chatExecutorLoading"),
        disclosureText: t("chatPrivacyNoticeLoading"),
        gateHint: t("chatExecutorGateLoading"),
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
        badgeText: t("chatExecutorLoadFailed"),
        disclosureText: t("chatPrivacyNoticeLoadFailed"),
        gateHint: t("chatExecutorGateFailed"),
      };
    }
  }

  const ownerName = owner?.name
    ?? currentUserOwner?.name
    ?? (context.membersTruncated ? t("chatExecutorOtherMember") : t("chatExecutorUnknownOwner"));

  return {
    status: "ready",
    canProceed: true,
    hasRuntime: true,
    runtimeOnline: runtime.online,
    machineName: runtime.machineName,
    ownerName,
    badgeText: t("chatExecutorBadge", { machine: runtime.machineName, owner: ownerName }),
    disclosureText: t("chatPrivacyNotice", { machine: runtime.machineName, owner: ownerName }),
  };
}

export const chatErrorMessage = errorDescriber({
  chat_archived: "chatErrorArchived",
  busy_runs_require_action: "chatErrorBusyRequiresAction",
  run_not_steerable: "chatErrorNotSteerable",
  busy_run_state_changed: "chatErrorStateChanged",
  client_op_conflict: "chatErrorClientOpConflict",
  agent_already_archived: "errorAgentAlreadyArchived",
});

export function ChatComposer({
  draftScope,
  compact = false,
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
  /** Tighter spacing for narrow surfaces such as the quick-chat drawer. */
  compact?: boolean;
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
  const composerId = useId();
  const errorId = useId();
  const displayError = validationError ?? error;

  useEffect(() => {
    pendingOpIdRef.current = null;
  }, [draftScope.userId, draftScope.workspaceId, draftScope.chatId, draft]);

  useEffect(() => {
    const element = textareaRef.current;
    if (!element) return;
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, 220)}px`;
  }, [draft]);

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
      setValidationError(t("chatBodyRequired"));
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
    <section className={compact
      ? "grid w-full min-w-0 gap-2.5 px-3 py-2.5"
      : "mx-auto grid w-full max-w-3xl min-w-0 gap-3 px-4 py-3 md:px-6"}>
      {chatArchived && (
        <Callout tone="warning" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>{t("chatArchivedBanner")}</span>
            <Button variant="ghost" loading={restoringChat} onClick={onRestoreChat}>
              {t("chatRestore")}
            </Button>
          </div>
        </Callout>
      )}
      {agentArchived && (
        <Callout tone="warning" role="status">
          {t("chatAgentArchivedBanner")}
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
              {t(recoveryNotice === "merged" ? "chatDraftRecoveredMergedNotice" : "chatDraftRecoveredNotice")}
            </span>
            <Button variant="ghost" onClick={dismissRecoveryNotice}>
              {t("chatDraftDismissNotice")}
            </Button>
          </div>
        </Callout>
      )}

      <form
        className="grid min-w-0 gap-2.5"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        {canSend && !draft && suggestions.length > 0 && (
          <div role="group" aria-label={t("chatSuggestionsLabel")} className="flex flex-wrap gap-2">
            {suggestions.map(suggestion => (
              <Button
                key={suggestion}
                variant="ghost"
                className="min-h-8 rounded-full border border-divider bg-canvas/60 px-3 py-1 text-caption hover:border-action/40 hover:bg-info-surface/60"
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

        <div className={`grid min-w-0 gap-2 rounded-panel border p-2.5 transition-colors ${
          readOnly
            ? "border-divider bg-surface-subtle/60 opacity-80"
            : displayError
              ? "border-error bg-surface ring-1 ring-error/20"
              : "border-divider bg-canvas/50 focus-within:border-action focus-within:bg-surface focus-within:ring-2 focus-within:ring-action/15"
        }`}>
          <label htmlFor={composerId} className="sr-only">{t("chatComposerLabel")}</label>
          <textarea
            id={composerId}
            ref={textareaRef}
            rows={2}
            value={draft}
            disabled={readOnly || sending}
            aria-invalid={displayError ? true : undefined}
            aria-describedby={displayError ? errorId : undefined}
            placeholder={t("chatComposerPlaceholder")}
            className="max-h-56 min-h-[3.25rem] w-full resize-none bg-transparent px-1.5 py-1 text-body text-ink placeholder:text-muted focus:outline-none disabled:cursor-not-allowed"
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

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider/70 pt-2">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              {!readOnly && isBusy ? (
                isSteerable ? (
                  <div
                    role="radiogroup"
                    aria-label={t("chatBusyModeLabel")}
                    className="inline-flex flex-wrap items-center gap-0.5 rounded-control border border-divider bg-surface-subtle p-0.5"
                  >
                    {(["steer", "queue"] as const).map(option => {
                      const checked = selectedMode === option;
                      return (
                        <label
                          key={option}
                          className={`inline-flex cursor-pointer items-center rounded-[0.275rem] px-2.5 py-1 text-caption font-medium transition-colors ${
                            checked ? "bg-surface text-ink shadow-(--shadow-card)" : "text-muted hover:text-ink"
                          }`}
                        >
                          <input
                            type="radio"
                            className="sr-only"
                            name={`chat-busy-mode-${draftScope.chatId}`}
                            value={option}
                            checked={checked}
                            disabled={sending}
                            onChange={() => setBusyPreference({ runId: activeRun.id, mode: option })}
                          />
                          <span>{t(option === "steer" ? "chatBusySteer" : "chatBusyQueue")}</span>
                        </label>
                      );
                    })}
                  </div>
                ) : (
                  <p role="status" className="text-caption text-muted">
                    {t("chatBusyStartingHint")}
                  </p>
                )
              ) : canSend && executorNotice ? (
                <p role="status" className="text-caption text-muted">{executorNotice}</p>
              ) : canSend ? (
                <span className="px-1 text-caption text-muted">{t("chatSendShortcutHint")}</span>
              ) : null}
            </div>

            <Button type="submit" loading={sending} disabled={!canSend} className="min-h-8 px-4 py-1.5 text-caption">
              {t("chatSend")}
            </Button>
          </div>
        </div>

        {displayError && (
          <p id={errorId} role="alert" className="text-caption text-error">{displayError}</p>
        )}
      </form>
    </section>
  );
}
