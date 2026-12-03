"use client";

import { chatSuggestionsQueryOptions, type ChatMessage, type ChatSuggestion, type Run } from "@baton/core";
import { Button } from "@baton/ui";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";

const fallbackCopy = {
  next_steps: ["chatFollowUpNextSteps", "chatFollowUpNextStepsPrompt"],
  verify: ["chatFollowUpVerify", "chatFollowUpVerifyPrompt"],
  risks: ["chatFollowUpRisks", "chatFollowUpRisksPrompt"],
  summarize: ["chatFollowUpSummarize", "chatFollowUpSummarizePrompt"],
  alternatives: ["chatFollowUpAlternatives", "chatFollowUpAlternativesPrompt"],
  example: ["chatFollowUpExample", "chatFollowUpExamplePrompt"],
} as const;

function localizeSuggestion(item: ChatSuggestion) {
  if ("prompt" in item) return [item];
  if (item.action === "unknown") return [];
  const [label, prompt] = fallbackCopy[item.action];
  const instruction = t(prompt);
  return [{ id: item.id, label: t(label), prompt: item.topic ? t("chatFollowUpWithTopic", { topic: item.topic, instruction }) : instruction }];
}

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
  const [refresh, setRefresh] = useState(0);
  const [localSending, setLocalSending] = useState(false);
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
    ...chatSuggestionsQueryOptions(api, workspaceId, chatId, { messageId: latestMessageId, refresh }),
    enabled: eligible && Boolean(workspaceId && chatId && latestMessageId) && typeof api.listChatSuggestions === "function",
    staleTime: 60_000,
    placeholderData: keepPreviousData,
  });

  if (!eligible) return null;

  const visibleSuggestions = (suggestionsQuery.data?.suggestions ?? []).flatMap(localizeSuggestion).slice(0, 3);
  if (visibleSuggestions.length === 0 && !suggestionsQuery.isError) return null;

  const chipsDisabled = isSending || localSending || suggestionsQuery.isPlaceholderData;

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
    <div
      aria-busy={suggestionsQuery.isFetching || undefined}
      className="flex flex-wrap items-center gap-2 pt-0.5"
    >
      <div
        role="group"
        aria-label={t("chatFollowUpGroupLabel")}
        className="flex flex-wrap items-center gap-2"
      >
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
              className={`inline-flex items-center rounded-full border border-divider bg-surface shadow-(--shadow-card) transition-colors ${
                chipsDisabled ? "opacity-60" : "hover:border-action/45 hover:bg-info-surface/40"
              }`}
            >
              <button
                type="button"
                disabled={chipsDisabled}
                aria-label={t("chatFollowUpSendAria", { label: item.label })}
                aria-describedby={showPreview ? tooltipId : undefined}
                onClick={() => void handleOneClickSend(item.prompt)}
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
      <Button type="button" size="sm" variant="ghost" loading={suggestionsQuery.isFetching}
        disabled={isSending || localSending} className="min-h-7! text-caption"
        onClick={() => {
          setPreviewId(null);
          if (suggestionsQuery.isError) void suggestionsQuery.refetch();
          else setRefresh(value => value + 1);
        }}>
        {t("chatFollowUpRefresh")}
      </Button>
      {suggestionsQuery.isError && <p role="alert" className="text-caption text-danger-ink">{t("chatFollowUpRefreshFailed")}</p>}
    </div>
  );
}
