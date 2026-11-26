import type { Issue } from "@baton/core";
import {
  closestCorners, DndContext, DragOverlay, KeyboardSensor, PointerSensor, pointerWithin, useSensor, useSensors,
  type CollisionDetection, type DroppableContainer, type KeyboardCoordinateGetter, type UniqueIdentifier,
} from "@dnd-kit/core";
import { useId, useRef, useState, type ReactNode } from "react";
import { format, t } from "../i18n";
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

export function Board({ children, onMove, statusName }: {
  children: (dragged: Issue | null) => ReactNode;
  onMove: (issue: Issue, target: MoveTarget) => void;
  statusName: (key: string) => string;
}) {
  const id = useId();
  const [dragged, setDragged] = useState<Issue | null>(null);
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
      onDragCancel={() => setDragged(null)}
      onDragEnd={({ active, over, collisions }) => {
        setDragged(null);
        const issue: Issue | undefined = active.data.current?.issue;
        const target: MoveTarget | undefined = over?.data.current?.target;
        if (!issue || !target) return;
        const below: unknown = collisions?.[0]?.data?.below;
        const slot = target.slot.kind === "card" && typeof below === "boolean" ? { ...target.slot, below } : target.slot;
        onMove(issue, { ...target, slot });
      }}
      accessibility={{
        screenReaderInstructions: { draggable: t("sortInstructions") },
        announcements: {
          onDragStart: ({ active }) => format(t("sortPickedUp"), { name: active.data.current?.issue?.identifier ?? active.id }),
          onDragOver: ({ active, over }) => {
            const name = active.data.current?.issue?.identifier ?? active.id;
            const target: MoveTarget | undefined = over?.data.current?.target;
            return target ? format(t("issueDragOver"), { name, status: statusName(target.statusKey) }) : t("issueCannotDrop");
          },
          onDragEnd: ({ active, over }) => format(t(over ? "sortDropped" : "sortCanceled"), {
            name: active.data.current?.issue?.identifier ?? active.id,
          }),
          onDragCancel: ({ active }) => format(t("sortCanceled"), { name: active.data.current?.issue?.identifier ?? active.id }),
        },
      }}>
      {children(dragged)}
      <DragOverlay dropAnimation={null}>{dragged && <div aria-hidden="true"
        className="pointer-events-none grid gap-1 rounded-control border border-action bg-surface p-3 shadow-md">
        <span className="text-caption text-muted">{dragged.identifier}</span>
        <span className="font-medium wrap-anywhere">{dragged.title}</span>
      </div>}</DragOverlay>
    </DndContext>
  );
}
