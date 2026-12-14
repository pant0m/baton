import type { Issue } from "@baton/core";
import { prefersReducedMotion } from "@baton/ui";
import {
  closestCorners, DndContext, DragOverlay, KeyboardSensor, PointerSensor, pointerWithin, useSensor, useSensors,
  type CollisionDetection, type DragOverEvent, type DroppableContainer, type KeyboardCoordinateGetter, type UniqueIdentifier,
} from "@dnd-kit/core";
import { useId, useRef, useState, type ReactNode } from "react";
import { t } from "../i18n";
import type { MoveTarget } from "./issue-card";

function dropTarget(container: DroppableContainer | undefined): MoveTarget | undefined {
  return container?.data.current?.target;
}

const pointerCollisions: CollisionDetection = args => {
  const { pointerCoordinates, droppableContainers, droppableRects } = args;
  if (!pointerCoordinates) return [];
  const hits = pointerWithin(args);
  const hit = hits.find(entry => !entry.data?.droppableContainer.data.current?.pointerOnly) ?? hits[0];
  if (!hit) return [];
  const container = hit.data?.droppableContainer;
  if (container?.data.current?.pointerOnly) {
    // In the gaps between cards, use the next visible card rather than the column's end.
    const statusKey = dropTarget(container)?.statusKey;
    const next = droppableContainers.flatMap(entry => {
      const rect = droppableRects.get(entry.id);
      const target = dropTarget(entry);
      return target?.statusKey === statusKey && target?.slot.kind === "card" && rect && pointerCoordinates.y < rect.top
        ? [{ id: entry.id, top: rect.top }] : [];
    }).sort((a, b) => a.top - b.top)[0];
    if (next) return [{ id: next.id, data: { below: false } }];
  }
  const rect = droppableRects.get(hit.id);
  return [{ ...hit, data: { ...hit.data, below: !!rect && pointerCoordinates.y >= rect.top + rect.height / 2 } }];
};

function keyboardTarget(event: KeyboardEvent, { context }: Parameters<KeyboardCoordinateGetter>[1]) {
  const { active, over, collisionRect, droppableRects, droppableContainers } = context;
  if (!active || !collisionRect || !["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(event.code)) return;
  event.preventDefault();
  const from = dropTarget(droppableContainers.get(over?.id ?? active.id));
  if (!from) return;
  const targets = droppableContainers.getEnabled().filter(entry => {
    const rect = droppableRects.get(entry.id);
    if (!rect || entry.data.current?.pointerOnly) return false;
    const sameColumn = dropTarget(entry)?.statusKey === from.statusKey;
    switch (event.code) {
      case "ArrowUp": return sameColumn && rect.top < collisionRect.top;
      case "ArrowDown": return sameColumn && rect.top > collisionRect.top;
      case "ArrowLeft": return !sameColumn && rect.left < collisionRect.left;
      case "ArrowRight": return !sameColumn && rect.left > collisionRect.left;
      default: return false;
    }
  });
  const [closest] = closestCorners({ active, collisionRect, droppableRects, droppableContainers: targets, pointerCoordinates: null });
  const rect = closest && droppableRects.get(closest.id);
  if (rect) return { id: closest.id, x: rect.left, y: rect.top };
}

function dragTarget(issue: Issue, { over, collisions }: DragOverEvent): MoveTarget | undefined {
  const target: MoveTarget | undefined = over?.data.current?.target;
  const below: unknown = collisions?.[0]?.data?.below;
  if (target && target.statusKey !== issue.statusKey && target.slot.kind === "card" && typeof below === "boolean") {
    return { ...target, slot: { ...target.slot, below } };
  }
  return target;
}

export function Board({ children, onMove, statusName, dropPosition }: {
  children: (dragged: Issue | null) => ReactNode;
  onMove: (issue: Issue, target: MoveTarget) => void;
  statusName: (key: string) => string;
  dropPosition: (issue: Issue, target: MoveTarget) => { position: number; count: number } | null;
}) {
  const id = useId();
  const [dragged, setDragged] = useState<Issue | null>(null);
  const [preview, setPreview] = useState("");
  const keyboardOver = useRef<UniqueIdentifier | null>(null);
  const collisions: CollisionDetection = args => {
    if (args.pointerCoordinates) return pointerCollisions(args);
    const id = keyboardOver.current ?? args.active.id;
    return args.droppableContainers.some(container => container.id === id) ? [{ id }] : [];
  };
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: (event, args) => {
      const target = keyboardTarget(event, args);
      if (!target) return;
      keyboardOver.current = target.id;
      return { x: target.x, y: target.y };
    } }),
  );

  return (
    <DndContext id={id} sensors={sensors} collisionDetection={collisions}
      onDragStart={({ active }) => {
        keyboardOver.current = null;
        setDragged(active.data.current?.issue ?? null);
      }}
      onDragCancel={() => {
        setDragged(null);
        setPreview("");
      }}
      onDragOver={event => {
        const issue: Issue | undefined = event.active.data.current?.issue;
        const target = issue && dragTarget(issue, event);
        if (!issue || !target) {
          setPreview(t("issueCannotDrop"));
          return;
        }
        const position = dropPosition(issue, target);
        setPreview(position ? t("issueDragOver", {
          name: issue.identifier, status: statusName(target.statusKey), ...position,
        }) : "");
      }}
      onDragEnd={event => {
        setDragged(null);
        setPreview("");
        const issue: Issue | undefined = event.active.data.current?.issue;
        const target = issue && dragTarget(issue, event);
        if (issue && target) onMove(issue, target);
      }}
      accessibility={{
        screenReaderInstructions: { draggable: t("sortInstructions") },
        announcements: {
          onDragStart: ({ active }) => t("sortPickedUp", { name: active.data.current?.issue?.identifier ?? active.id }),
          onDragOver: () => undefined,
          onDragEnd: event => {
            const issue: Issue | undefined = event.active.data.current?.issue;
            return issue && !event.over
              ? t("issueDropUnchanged", { name: issue.identifier }) : undefined;
          },
          onDragCancel: ({ active }) => t("sortCanceled", { name: active.data.current?.issue?.identifier ?? active.id }),
        },
      }}>
      {children(dragged)}
      <span aria-live="polite" className="sr-only">{preview}</span>
      <DragOverlay dropAnimation={prefersReducedMotion() ? null : { duration: 220, easing: "cubic-bezier(0.32, 0.72, 0, 1)" }}>{dragged && <div aria-hidden="true"
        className="pointer-events-none grid scale-[1.02] gap-1.5 rounded-control border border-border-strong bg-surface p-3 shadow-(--shadow-popover) motion-reduce:scale-100">
        <span className="font-mono text-[11.5px] leading-4 tabular-nums text-muted">{dragged.identifier}</span>
        <span className="text-[13.5px] leading-snug font-medium text-ink wrap-anywhere">{dragged.title}</span>
      </div>}</DragOverlay>
    </DndContext>
  );
}
