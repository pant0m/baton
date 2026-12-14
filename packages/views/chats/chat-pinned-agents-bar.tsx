"use client";

import {
  ApiError, useChatPinnedAgents, useCreateChat, useReorderChatPinnedAgents,
  type Agent, type Chat, type Member, type Runtime,
} from "@baton/core";
import { Avatar, Callout, StatusDot } from "@baton/ui";
import { closestCenter, DndContext, PointerSensor, useSensor, useSensors } from "@dnd-kit/core";
import { arrayMove, horizontalListSortingStrategy, SortableContext, useSortable } from "@dnd-kit/sortable";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { errorMessage } from "../shared/error-message";
import { chatErrorMessage, describeChatExecutor, type ChatExecutorContext } from "./chat-composer";

interface VisiblePinnedAgent {
  agent: Agent;
  position: number;
}

function tooltipAlignClass(index: number, count: number) {
  if (index === 0) return "left-0";
  if (index === count - 1 && count >= 5) return "right-0";
  return "left-1/2 -translate-x-1/2";
}

function SortablePinnedAgentItem({
  agent,
  index,
  count,
  canReorder,
  reorderHintId,
  dotTone,
  disabled,
  starting,
  onStart,
  onMove,
}: {
  agent: Agent;
  index: number;
  count: number;
  canReorder: boolean;
  reorderHintId: string;
  dotTone: "online" | "offline" | undefined;
  disabled: boolean;
  starting: boolean;
  onStart: () => void;
  onMove: (from: number, to: number) => void;
}) {
  const tooltipId = useId();
  const { listeners, setNodeRef, transform, transition, isDragging } = useSortable({
    id: agent.id,
    disabled: !canReorder,
  });

  return (
    <li
      ref={setNodeRef}
      data-pinned-agent-id={agent.id}
      className={`group/pinned relative shrink-0 motion-reduce:transition-none! ${isDragging ? "z-20 scale-105 opacity-80" : ""}`}
      style={{
        transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined,
        transition,
      }}
    >
      <button
        type="button"
        data-pinned-agent-button={agent.id}
        aria-label={t("chatPinnedAgentStart", { name: agent.name })}
        aria-describedby={canReorder ? `${tooltipId} ${reorderHintId}` : tooltipId}
        aria-keyshortcuts={canReorder ? "Shift+ArrowLeft Shift+ArrowRight" : undefined}
        disabled={disabled}
        onClick={onStart}
        onKeyDown={event => {
          if (!canReorder || !event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
          if (event.key === "ArrowLeft" && index > 0) {
            event.preventDefault();
            onMove(index, index - 1);
          } else if (event.key === "ArrowRight" && index < count - 1) {
            event.preventDefault();
            onMove(index, index + 1);
          }
        }}
        {...(canReorder ? listeners : undefined)}
        className={`relative flex cursor-pointer touch-none items-center justify-center rounded-lg p-0.5 transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-55 ${starting ? "opacity-60" : ""}`}
      >
        <Avatar
          name={agent.name}
          kind="agent"
          size="sm"
          avatar={agent.avatar}
          seed={agent.id}
          isChiefOfStaff={agent.isChiefOfStaff}
          badge={dotTone ? <StatusDot tone={dotTone} /> : undefined}
        />
      </button>
      <span
        id={tooltipId}
        role="tooltip"
        className={`pointer-events-none absolute top-full z-30 mt-1.5 max-w-44 truncate rounded-control border border-divider bg-surface px-2 py-0.5 text-dense font-medium text-ink opacity-0 shadow-(--shadow-popover) transition-opacity group-hover/pinned:opacity-100 group-focus-within/pinned:opacity-100 ${tooltipAlignClass(index, count)}`}
      >
        {agent.name}
      </span>
    </li>
  );
}

/**
 * Compact strip of the caller's pinned chat agents: click an avatar to start a new chat,
 * drag (or press Shift+ArrowLeft/ArrowRight) to reorder.
 */
export function ChatPinnedAgentsBar({
  agents,
  runtimes,
  members,
  executorContext,
  onCreated,
  className = "",
}: {
  agents: readonly Agent[] | undefined;
  runtimes: readonly Runtime[] | undefined;
  members: readonly Member[] | undefined;
  executorContext: ChatExecutorContext;
  onCreated: (chat: Chat) => void;
  className?: string;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const dndId = useId();
  const reorderHintId = useId();
  const listRef = useRef<HTMLOListElement>(null);
  const focusAfterMoveRef = useRef<string | null>(null);
  const [announcement, setAnnouncement] = useState({ text: "", id: 0 });

  const pinnedQuery = useChatPinnedAgents(api, workspace.id);
  const createChat = useCreateChat(api, workspace.id);
  const reorder = useReorderChatPinnedAgents(api, workspace.id);

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
  );

  const orderedPins = useMemo(
    () => [...(pinnedQuery.data?.pinnedAgents ?? [])].sort((a, b) => a.position - b.position),
    [pinnedQuery.data],
  );

  const visibleItems = useMemo<VisiblePinnedAgent[]>(() => {
    const out: VisiblePinnedAgent[] = [];
    for (const pin of orderedPins) {
      const agent = findById(agents, pin.agentId);
      if (agent && agent.archivedAt === null) {
        out.push({ agent, position: pin.position });
      }
    }
    return out;
  }, [orderedPins, agents]);

  const visibleIds = useMemo(() => visibleItems.map(item => item.agent.id), [visibleItems]);

  useEffect(() => {
    const targetId = focusAfterMoveRef.current;
    if (!targetId) return;
    focusAfterMoveRef.current = null;
    const button = listRef.current?.querySelector<HTMLButtonElement>(
      `[data-pinned-agent-button="${CSS.escape(targetId)}"]`,
    );
    button?.focus();
  }, [visibleIds]);

  if (visibleItems.length === 0) return null;

  const canReorder = visibleItems.length > 1 && !reorder.isPending && !createChat.isPending;

  function commitReorder(nextVisibleIds: string[]) {
    const remaining = nextVisibleIds.values();
    const visibleSet = new Set(nextVisibleIds);
    const fullOrder = orderedPins.map(pin => (
      visibleSet.has(pin.agentId) ? (remaining.next().value ?? pin.agentId) : pin.agentId
    ));
    void reorder.mutateAsync(fullOrder).catch(() => undefined);
  }

  function handleMove(from: number, to: number) {
    if (!canReorder || from < 0 || to < 0 || to >= visibleIds.length || from === to) return;
    const moved = visibleItems[from];
    if (!moved) return;
    focusAfterMoveRef.current = moved.agent.id;
    commitReorder(arrayMove(visibleIds, from, to));
    setAnnouncement(prev => ({
      text: t("chatPinnedAgentMoved", {
        name: moved.agent.name,
        position: to + 1,
        count: visibleIds.length,
      }),
      id: prev.id + 1,
    }));
  }

  function startWithAgent(agentId: string) {
    if (createChat.isPending) return;
    void createChat.mutateAsync({ agent_id: agentId }).then(onCreated).catch(() => undefined);
  }

  const reorderError = reorder.isError
    ? (reorder.error instanceof ApiError && reorder.error.code === "validation" && reorder.error.field === "agent_ids"
      ? t("chatPinnedAgentsStaleError")
      : errorMessage(reorder.error))
    : undefined;

  return (
    <section
      aria-label={t("chatPinnedAgentsLabel")}
      className={`shrink-0 ${className}`}
    >
      <p id={reorderHintId} className="sr-only">{t("chatPinnedAgentsReorderHint")}</p>
      <DndContext
        id={dndId}
        sensors={sensors}
        collisionDetection={closestCenter}
        onDragEnd={({ active, over }) => {
          if (!over || active.id === over.id) return;
          const from = visibleIds.indexOf(String(active.id));
          const to = visibleIds.indexOf(String(over.id));
          if (from < 0 || to < 0 || from === to) return;
          commitReorder(arrayMove(visibleIds, from, to));
        }}
      >
        <SortableContext items={visibleIds} strategy={horizontalListSortingStrategy}>
          <ol ref={listRef} className="flex flex-wrap items-center gap-1">
            {visibleItems.map(({ agent }, index) => {
              const executor = describeChatExecutor(agent, runtimes, members, executorContext);
              const dotTone = executor.runtimeOnline === true
                ? "online"
                : executor.runtimeOnline === false
                  ? "offline"
                  : undefined;
              const isStarting = createChat.isPending && createChat.variables?.agent_id === agent.id;
              return (
                <SortablePinnedAgentItem
                  key={agent.id}
                  agent={agent}
                  index={index}
                  count={visibleItems.length}
                  canReorder={canReorder}
                  reorderHintId={reorderHintId}
                  dotTone={dotTone}
                  disabled={!executor.canProceed || createChat.isPending}
                  starting={isStarting}
                  onStart={() => startWithAgent(agent.id)}
                  onMove={handleMove}
                />
              );
            })}
          </ol>
        </SortableContext>
      </DndContext>
      <p aria-live="polite" className="sr-only">
        <span key={announcement.id}>{announcement.text}</span>
      </p>
      {createChat.isError && (
        <div className="mt-2">
          <Callout tone="warning" role="alert">{chatErrorMessage(createChat.error)}</Callout>
        </div>
      )}
      {reorderError && (
        <p role="alert" className="mt-1.5 text-caption text-warning-ink">{reorderError}</p>
      )}
    </section>
  );
}
