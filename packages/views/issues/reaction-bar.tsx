import { QUICK_REACTION_EMOJIS, useToggleIssueReactionMutation, type IssueDetail } from "@baton/core";
import { popoverEnterClassName } from "@baton/ui";
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export interface ReactionBarItem {
  emoji: string;
  count: number;
  reactedByMe: boolean;
}

export function ReactionBar({
  reactions,
  pending = false,
  disabled = false,
  onToggle,
  addLabel,
  toggleLabel,
  error,
  testId,
  dataAttrName,
  dataAttrValue,
}: {
  reactions: readonly ReactionBarItem[];
  pending?: boolean;
  disabled?: boolean;
  onToggle: (emoji: string) => void;
  addLabel: string;
  toggleLabel: (emoji: string) => string;
  error?: string;
  testId?: string;
  dataAttrName?: string;
  dataAttrValue?: string;
}) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const pickerRef = useRef<HTMLDivElement>(null);
  const activeReactions = reactions.filter(item => item.count > 0);

  useEffect(() => {
    if (!pickerOpen) return;
    function onPointerDown(event: PointerEvent) {
      if (event.target instanceof Node && !pickerRef.current?.contains(event.target)) {
        setPickerOpen(false);
      }
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setPickerOpen(false);
    }
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [pickerOpen]);

  const dataAttrs = dataAttrName && dataAttrValue ? { [dataAttrName]: dataAttrValue } : {};

  return (
    <div className="flex flex-wrap items-center gap-1.5" data-testid={testId} {...dataAttrs}>
      {activeReactions.map(reaction => (
        <button
          key={reaction.emoji}
          type="button"
          aria-pressed={reaction.reactedByMe}
          aria-label={toggleLabel(reaction.emoji)}
          disabled={pending || disabled}
          onClick={() => onToggle(reaction.emoji)}
          className={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-caption tabular-nums transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
            reaction.reactedByMe
              ? "border-action/45 bg-info-surface font-medium text-info-ink"
              : "border-divider bg-surface-subtle/60 text-muted hover:border-border-strong hover:text-ink"
          }`}
        >
          <span>{reaction.emoji}</span>
          <span>{reaction.count}</span>
        </button>
      ))}
      <div ref={pickerRef} className="relative inline-flex items-center gap-1">
        <button
          type="button"
          aria-label={addLabel}
          aria-expanded={pickerOpen}
          disabled={disabled}
          onClick={() => setPickerOpen(open => !open)}
          className="inline-flex h-6 min-w-6 cursor-pointer items-center justify-center rounded-full border border-divider/80 bg-surface-subtle/40 px-1.5 text-dense text-muted transition-colors hover:border-border-strong hover:bg-surface-subtle hover:text-ink disabled:cursor-not-allowed disabled:opacity-50"
        >
          <span aria-hidden="true">+☺</span>
        </button>
        {pickerOpen && (
          <div
            role="group"
            aria-label={addLabel}
            className={`inline-flex items-center gap-0.5 rounded-full border border-divider bg-surface px-1.5 py-0.5 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-left" })}`}
          >
            {QUICK_REACTION_EMOJIS.map(emoji => (
              <button
                key={emoji}
                type="button"
                aria-label={toggleLabel(emoji)}
                disabled={pending || disabled}
                onClick={() => {
                  onToggle(emoji);
                  setPickerOpen(false);
                }}
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-full text-body transition-transform hover:scale-110 hover:bg-surface-subtle motion-reduce:transition-none motion-reduce:hover:scale-100"
              >
                {emoji}
              </button>
            ))}
          </div>
        )}
      </div>
      {error && <p role="alert" className="w-full text-caption text-error">{error}</p>}
    </div>
  );
}

export function IssueReactionsBar({ issue }: { issue: IssueDetail }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const toggleReaction = useToggleIssueReactionMutation(api, wsId);
  const supported = typeof (api as { toggleIssueReaction?: unknown }).toggleIssueReaction === "function";

  function handleToggle(emoji: string) {
    if (!supported) return;
    void toggleReaction.mutateAsync({ id: issue.id, emoji }).catch(() => undefined);
  }

  return (
    <ReactionBar
      reactions={issue.reactions ?? []}
      pending={toggleReaction.isPending}
      disabled={!supported}
      onToggle={handleToggle}
      addLabel={t("issueAddReaction")}
      toggleLabel={emoji => t("issueReactionToggle", { emoji })}
      error={toggleReaction.isError ? errorMessage(toggleReaction.error) : undefined}
      testId="issue-reactions"
      dataAttrName="data-issue-reactions"
      dataAttrValue={issue.id}
    />
  );
}
