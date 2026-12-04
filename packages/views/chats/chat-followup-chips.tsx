"use client";

import { chatSuggestionsQueryOptions, useRefreshChatSuggestions, type ChatMessage, type Run } from "@baton/core";
import { Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";

function isCompletedAssistantTurn(message: ChatMessage | undefined): message is ChatMessage {
  if (!message || message.role !== "assistant") return false;
  if (message.status !== "committed") return false;
  return message.body.trim().length > 0;
}

function PencilInsertIcon() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="size-3.5 shrink-0"
    >
      <path d="M11.25 2.25a1.5 1.5 0 0 1 2.12 2.12L5.75 12l-3 .75.75-3 7.75-7.5Z" />
    </svg>
  );
}

export interface ChatFollowUpChipsProps {
  workspaceId: string;
  chatId: string;
  latestMessage?: ChatMessage;
  activeRun?: Run | null;
  queuedRunsCount?: number;
  readOnly?: boolean;
  isSending?: boolean;
  onSendPrompt: (prompt: string) => Promise<unknown> | void;
  onInsertPrompt: (prompt: string) => void;
}

export function ChatFollowUpChips({
  workspaceId,
  chatId,
  latestMessage,
  activeRun = null,
  queuedRunsCount = 0,
  readOnly = false,
  isSending = false,
  onSendPrompt,
  onInsertPrompt,
}: ChatFollowUpChipsProps) {
  const api = useApi();
  const [previewId, setPreviewId] = useState<string | null>(null);
  const [localSending, setLocalSending] = useState(false);
  const [pendingTimedOut, setPendingTimedOut] = useState(false);
  const sendingLockRef = useRef(false);
  const mountedRef = useRef(true);
  const basePreviewId = useId();

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const eligible =
    !readOnly
    && activeRun === null
    && queuedRunsCount === 0
    && isCompletedAssistantTurn(latestMessage);
  const latestMessageId = latestMessage?.id ?? "";

  const suggestionsQuery = useQuery({
    ...chatSuggestionsQueryOptions(api, workspaceId, chatId, latestMessageId),
    enabled: eligible && Boolean(workspaceId && chatId && latestMessageId) && typeof api.listChatSuggestions === "function",
    staleTime: 60_000,
  });
  const refresh = useRefreshChatSuggestions(api, workspaceId, chatId, latestMessageId);

  const batch = suggestionsQuery.data?.messageId === latestMessageId ? suggestionsQuery.data : undefined;
  const visibleSuggestions = (batch?.suggestions ?? []).slice(0, 3);
  const isPendingBatch = eligible && Boolean(batch?.pending) && visibleSuggestions.length === 0;

  useEffect(() => {
    setPendingTimedOut(false);
    if (!isPendingBatch) return;
    const timer = window.setTimeout(() => setPendingTimedOut(true), 15_000);
    return () => window.clearTimeout(timer);
  }, [isPendingBatch, latestMessageId]);

  if (!eligible) return null;

  if (visibleSuggestions.length === 0) {
    if (isPendingBatch && !pendingTimedOut) {
      return (
        <div
          role="status"
          aria-live="polite"
          aria-label={t("chatFollowUpLoading")}
          data-testid="followup-chips-skeleton"
          className="flex flex-wrap items-center gap-2 pt-0.5"
        >
          <span className="h-7 w-24 animate-pulse rounded-full bg-surface-subtle" />
          <span className="h-7 w-28 animate-pulse rounded-full bg-surface-subtle" />
          <span className="h-7 w-20 animate-pulse rounded-full bg-surface-subtle" />
        </div>
      );
    }
    return suggestionsQuery.isError
      ? <p role="alert" className="text-caption text-danger-ink">{t("chatFollowUpLoadFailed")}</p>
      : null;
  }

  const chipsDisabled = isSending || localSending || refresh.isPending;

  async function handleOneClickSend(prompt: string) {
    if (chipsDisabled || sendingLockRef.current) return;
    sendingLockRef.current = true;
    setLocalSending(true);
    setPreviewId(null);
    try {
      await onSendPrompt(prompt);
    } finally {
      sendingLockRef.current = false;
      if (mountedRef.current) {
        setLocalSending(false);
      }
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-2 pt-0.5" aria-busy={refresh.isPending || undefined}>
      <div role="group" aria-label={t("chatFollowUpGroupLabel")} className="flex flex-wrap items-center gap-2">
      {visibleSuggestions.map(item => {
        const tooltipId = `${basePreviewId}-${item.id}`;
        const showPreview = previewId === item.id;
        return (
          <div
            key={item.id}
            className="relative inline-flex items-center"
            onMouseEnter={() => setPreviewId(item.id)}
            onMouseLeave={() => setPreviewId(current => (current === item.id ? null : current))}
            onFocus={() => setPreviewId(item.id)}
            onBlur={event => {
              if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
                setPreviewId(current => (current === item.id ? null : current));
              }
            }}
            onKeyDown={event => {
              if (event.key === "Escape") {
                setPreviewId(null);
              }
            }}
          >
            <div
              data-primary={item.primary || undefined}
              className={`inline-flex items-center rounded-full border shadow-(--shadow-card) transition-colors ${
                item.primary ? "border-action/45 bg-info-surface" : "border-divider bg-surface"
              } ${
                chipsDisabled ? "opacity-60" : "hover:border-action/75"
              }`}
            >
              <button
                type="button"
                disabled={chipsDisabled}
                aria-label={t("chatFollowUpSendAria", { label: item.label })}
                aria-describedby={showPreview ? tooltipId : undefined}
                onClick={event => {
                  if (event.shiftKey) {
                    setPreviewId(null);
                    onInsertPrompt(item.prompt);
                    return;
                  }
                  void handleOneClickSend(item.prompt);
                }}
                className="inline-flex min-h-7 cursor-pointer items-center px-3 py-1 text-caption font-medium text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed"
              >
                <span>{item.label}</span>
              </button>
              <button
                type="button"
                disabled={chipsDisabled}
                aria-label={t("chatFollowUpEditAria", { label: item.label })}
                title={t("chatFollowUpEditAria", { label: item.label })}
                onClick={() => {
                  setPreviewId(null);
                  onInsertPrompt(item.prompt);
                }}
                className="inline-flex min-h-7 cursor-pointer items-center border-l border-divider/80 px-2 py-1 text-muted transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed"
              >
                <PencilInsertIcon />
              </button>
            </div>

            {showPreview && (
              <div
                id={tooltipId}
                role="tooltip"
                data-testid={`followup-preview-${item.id}`}
                className="pointer-events-none absolute bottom-full left-0 z-20 mb-2 grid max-w-xs min-w-48 gap-1 rounded-panel border border-divider bg-surface p-2.5 text-caption shadow-(--shadow-popover)"
              >
                <span className="text-dense font-medium text-muted">
                  {t("chatFollowUpPreviewHeading")}
                </span>
                <p className="whitespace-pre-wrap break-words text-ink">{item.prompt}</p>
              </div>
            )}
          </div>
        );
      })}
      </div>
      {batch?.canRefresh && (
        <Button type="button" size="sm" variant="ghost" loading={refresh.isPending} disabled={chipsDisabled}
          className="min-h-7! text-caption"
          onClick={() => {
            setPreviewId(null);
            refresh.mutate();
          }}>
          {t("chatFollowUpRefresh")}
        </Button>
      )}
      {refresh.isError && <p role="alert" className="w-full text-caption text-danger-ink">{t("chatFollowUpRefreshFailed")}</p>}
    </div>
  );
}
