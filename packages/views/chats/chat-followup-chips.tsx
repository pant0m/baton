"use client";

import { chatSuggestionsQueryOptions, useRefreshChatSuggestions, type ChatMessage, type Run } from "@baton/core";
import { Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";

function isCompletedAssistantTurn(message: ChatMessage | undefined): message is ChatMessage {
  if (!message || message.role !== "assistant") return false;
  if (message.status !== "committed") return false;
  return message.body.trim().length > 0;
}

const VIEWPORT_MARGIN = 8;
// A pointer passing over a chip on its way elsewhere should not cover the reply with a card.
const OPEN_DELAY_MS = 500;

/** How far a card that starts at `left` must move so it stays inside the viewport; its start edge wins when it cannot fit. */
export function followUpCardShift(left: number, width: number, viewportWidth: number, margin = VIEWPORT_MARGIN): number {
  const overflowEnd = left + width - (viewportWidth - margin);
  const shifted = overflowEnd > 0 ? left - overflowEnd : left;
  return Math.max(shifted, margin) - left;
}

/** Opens above its chip, starting at the chip's start edge, and moves sideways to stay on screen. */
function FollowUpCard({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const [shift, setShift] = useState(0);
  useLayoutEffect(() => {
    function place() {
      const card = ref.current;
      const anchor = card?.parentElement;
      if (!card || !anchor) return;
      const viewport = document.documentElement.clientWidth || window.innerWidth;
      setShift(followUpCardShift(anchor.getBoundingClientRect().left, card.getBoundingClientRect().width, viewport));
    }
    place();
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  }, []);
  return <div ref={ref} data-followup-card="" style={{ left: shift }} className="absolute bottom-full z-20 pb-2">{children}</div>;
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
  /** Puts a prompt into the composer without sending. Surfaces without a composer leave it out. */
  onInsertPrompt?: (prompt: string) => void;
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
  const closeTimerRef = useRef<number | undefined>(undefined);
  const labelId = useId();
  const [localSending, setLocalSending] = useState(false);
  const [pendingTimedOut, setPendingTimedOut] = useState(false);
  const sendingLockRef = useRef(false);
  const mountedRef = useRef(true);
  const basePreviewId = useId();

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      window.clearTimeout(closeTimerRef.current);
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

  const label = <p id={labelId} className="text-caption font-medium text-muted">{t("chatFollowUpGroupLabel")}</p>;
  const rowClassName = "grid gap-2 border-t border-divider pt-3";

  if (visibleSuggestions.length === 0) {
    if (isPendingBatch && !pendingTimedOut) {
      return (
        <div data-followup-row="" className={rowClassName}>
          {label}
          <div
            role="status"
            aria-live="polite"
            aria-label={t("chatFollowUpLoading")}
            data-testid="followup-chips-skeleton"
            className="flex flex-wrap items-center gap-2"
          >
            <span className="h-7 w-24 animate-pulse rounded-full bg-surface-subtle motion-reduce:animate-none" />
            <span className="h-7 w-28 animate-pulse rounded-full bg-surface-subtle motion-reduce:animate-none" />
            <span className="h-7 w-20 animate-pulse rounded-full bg-surface-subtle motion-reduce:animate-none" />
          </div>
        </div>
      );
    }
    return suggestionsQuery.isError
      ? <p role="alert" className="text-caption text-danger-ink">{t("chatFollowUpLoadFailed")}</p>
      : null;
  }

  const chipsDisabled = isSending || localSending || refresh.isPending;

  const openPreviewId = chipsDisabled ? null : previewId;

  function openPreview(id: string, delayMs = 0) {
    window.clearTimeout(closeTimerRef.current);
    if (chipsDisabled) return;
    if (delayMs > 0) closeTimerRef.current = window.setTimeout(() => setPreviewId(id), delayMs);
    else setPreviewId(id);
  }

  function closePreview(id: string, delayMs = 0) {
    window.clearTimeout(closeTimerRef.current);
    const close = () => setPreviewId(current => (current === id ? null : current));
    if (delayMs > 0) closeTimerRef.current = window.setTimeout(close, delayMs);
    else close();
  }

  function editPrompt(prompt: string) {
    window.clearTimeout(closeTimerRef.current);
    setPreviewId(null);
    onInsertPrompt?.(prompt);
  }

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
    <div data-followup-row="" className={rowClassName}>
      {label}
      <div className="flex flex-wrap items-center gap-2" aria-busy={refresh.isPending || undefined}>
        <div role="group" aria-labelledby={labelId} className="flex flex-wrap items-center gap-2">
        {visibleSuggestions.map(item => {
          const cardId = `${basePreviewId}-${item.id}`;
          const showPreview = openPreviewId === item.id;
          return (
            <div
              key={item.id}
              className="relative inline-flex items-center"
              // An open card follows the pointer to the next chip at once.
              onMouseEnter={() => openPreview(item.id, openPreviewId ? 0 : OPEN_DELAY_MS)}
              // The delay lets the pointer cross from the chip into its card.
              onMouseLeave={() => closePreview(item.id, 150)}
              onFocus={() => openPreview(item.id)}
              onBlur={event => {
                if (!event.currentTarget.contains(event.relatedTarget as Node | null)) closePreview(item.id);
              }}
              onKeyDown={event => {
                if (event.key === "Escape" && showPreview) {
                  event.stopPropagation();
                  // Focus first: the chip's focus handler would reopen a card closed before it.
                  event.currentTarget.querySelector<HTMLButtonElement>("button[data-followup-chip]")?.focus();
                  closePreview(item.id);
                }
              }}
            >
              <button
                type="button"
                data-followup-chip=""
                data-primary={item.primary || undefined}
                disabled={chipsDisabled}
                aria-label={t("chatFollowUpSendAria", { label: item.label })}
                aria-describedby={showPreview ? `${cardId}-prompt` : undefined}
                onClick={event => {
                  if (event.shiftKey && onInsertPrompt) {
                    editPrompt(item.prompt);
                    return;
                  }
                  void handleOneClickSend(item.prompt);
                }}
                className={`inline-flex min-h-7 cursor-pointer items-center rounded-full border px-3 py-1 text-caption font-medium text-ink shadow-(--shadow-card) transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-60 ${
                  item.primary ? "border-action/45 bg-info-surface" : "border-divider bg-surface"
                } ${chipsDisabled ? "" : "hover:border-action/75"}`}
              >
                <span>{item.label}</span>
              </button>

              {showPreview && (
                <FollowUpCard>
                  <div
                    role="group"
                    aria-labelledby={`${cardId}-heading`}
                    data-testid={`followup-preview-${item.id}`}
                    className="grid w-max max-w-[min(20rem,calc(100vw-1rem))] min-w-[min(14rem,calc(100vw-1rem))] gap-2 rounded-panel border border-divider bg-surface p-2.5 text-caption shadow-(--shadow-popover)"
                  >
                    <span id={`${cardId}-heading`} className="text-dense font-medium text-muted">
                      {t("chatFollowUpPreviewHeading")}
                    </span>
                    <p id={`${cardId}-prompt`} className="max-h-48 overflow-y-auto whitespace-pre-wrap break-words text-ink select-text"
                      // A triple-click would also take the line breaks up to the buttons below.
                      onClick={event => {
                        if (event.detail === 3) window.getSelection()?.selectAllChildren(event.currentTarget);
                      }}>
                      {item.prompt}
                    </p>
                    <div className="flex justify-end gap-1.5">
                      {onInsertPrompt && (
                        <Button type="button" size="sm" variant="ghost" onClick={() => editPrompt(item.prompt)}>
                          {t("chatFollowUpEdit")}
                        </Button>
                      )}
                      <Button type="button" size="sm" variant="secondary" onClick={() => void handleOneClickSend(item.prompt)}>
                        {t("chatSend")}
                      </Button>
                    </div>
                  </div>
                </FollowUpCard>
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
    </div>
  );
}
