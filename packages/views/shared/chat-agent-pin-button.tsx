"use client";

import { usePinChatAgent, useUnpinChatAgent } from "@baton/core";
import { IconButton, PinIcon } from "@baton/ui";
import type { MouseEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { describeError } from "./error-message";

export function ChatAgentPinButton({
  agentId,
  isPinned,
  describedBy,
  size = "sm",
  className = "",
  onError,
}: {
  agentId: string;
  isPinned: boolean;
  describedBy?: string;
  size?: "sm" | "md";
  className?: string;
  onError?: (message: string | undefined) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const pinAgent = usePinChatAgent(api, workspace.id);
  const unpinAgent = useUnpinChatAgent(api, workspace.id);
  const pending = pinAgent.isPending || unpinAgent.isPending;

  function handleClick(event: MouseEvent<HTMLButtonElement>) {
    event.stopPropagation();
    if (pending) return;
    onError?.(undefined);
    const request = isPinned
      ? unpinAgent.mutateAsync(agentId)
      : pinAgent.mutateAsync(agentId);
    void request.catch((cause: unknown) => {
      onError?.(describeError(cause, { chat_pinned_agent_limit: "chatPinnedAgentLimitError" }));
    });
  }

  const label = t(isPinned ? "chatUnpinAgentTitle" : "chatPinAgentTitle");

  return (
    <IconButton
      size={size}
      data-pin-agent-id={agentId}
      aria-label={label}
      aria-describedby={describedBy}
      aria-pressed={isPinned}
      title={label}
      disabled={pending}
      onClick={handleClick}
      className={`${isPinned ? "bg-info-surface text-action!" : "text-muted/70 hover:text-ink"} ${className}`}
    >
      <PinIcon filled={isPinned} />
    </IconButton>
  );
}
