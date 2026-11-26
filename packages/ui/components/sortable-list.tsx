import {
  closestCenter, DndContext, KeyboardSensor, PointerSensor, useSensor, useSensors, type UniqueIdentifier,
} from "@dnd-kit/core";
import { arrayMove, sortableKeyboardCoordinates, SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Button } from "./button";

export type SortableListLabels = {
  drag: (name: string) => string;
  up: (name: string) => string;
  down: (name: string) => string;
  instructions: string;
  handleType: string;
  pickedUp: (name: string) => string;
  position: (name: string, position: number, count: number) => string;
  dropped: (name: string) => string;
  canceled: (name: string) => string;
};

type Item = { id: string; label: string; sortable?: boolean };

function SortableRow({ item, index, last, pending, labels, move, children }: {
  item: Item;
  index: number;
  last: number;
  pending: boolean;
  labels: SortableListLabels;
  move: (from: number, to: number) => boolean;
  children: ReactNode;
}) {
  const up = useRef<HTMLButtonElement>(null);
  const down = useRef<HTMLButtonElement>(null);
  const requested = useRef<{ to: number; direction: -1 | 1 }>(null);
  const dragUnavailable = pending || last < 1;
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition } =
    useSortable({ id: item.id, disabled: dragUnavailable });

  useEffect(() => {
    const request = requested.current;
    if (!request) return;
    if (index === request.to) {
      const button = index === 0 ? down : index === last ? up : request.direction === -1 ? up : down;
      button.current?.focus();
      requested.current = null;
    } else if (!pending) {
      requested.current = null;
    }
  }, [index, last, pending]);

  function moveBy(direction: -1 | 1) {
    const to = index + direction;
    if (move(index, to)) requested.current = { to, direction };
  }
  return (
    <li ref={setNodeRef} className="flex flex-wrap items-start justify-between gap-2 py-3"
      style={{ transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined, transition }}>
      <div className="min-w-0 flex-1 basis-64">{children}</div>
      <div className="flex flex-wrap gap-1">
        <Button ref={setActivatorNodeRef} variant="ghost" className="touch-none aria-disabled:opacity-60" {...attributes} {...(!dragUnavailable && listeners)}
          aria-disabled={dragUnavailable || undefined} aria-label={labels.drag(item.label)} aria-roledescription={labels.handleType}><span aria-hidden="true">⠿</span></Button>
        <Button ref={up} variant="ghost" className="aria-disabled:opacity-60" aria-label={labels.up(item.label)}
          aria-disabled={pending || index === 0 || undefined} onClick={() => moveBy(-1)}><span aria-hidden="true">↑</span></Button>
        <Button ref={down} variant="ghost" className="aria-disabled:opacity-60" aria-label={labels.down(item.label)}
          aria-disabled={pending || index === last || undefined} onClick={() => moveBy(1)}><span aria-hidden="true">↓</span></Button>
      </div>
    </li>
  );
}

export function SortableList<T extends Item>({ items, labels, pending = false, onReorder, renderItem }: {
  items: readonly T[];
  labels: SortableListLabels;
  pending?: boolean;
  onReorder?: (ids: string[]) => void;
  renderItem: (item: T) => ReactNode;
}) {
  const id = useId();
  const [announcement, setAnnouncement] = useState({ text: "", id: 0 });
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );
  const sortable = items.filter(item => item.sortable !== false);
  const ids = sortable.map(item => item.id);
  const name = (key: UniqueIdentifier) => items.find(item => item.id === key)?.label ?? String(key);
  const move = (from: number, to: number) => {
    if (!onReorder || pending || from < 0 || to < 0 || to >= ids.length || from === to) return false;
    onReorder(arrayMove(ids, from, to));
    return true;
  };
  const list = <ol className="divide-y divide-divider">
    {items.map(item => {
      const index = ids.indexOf(item.id);
      return onReorder && index >= 0 ?
        <SortableRow key={item.id} item={item} index={index} last={ids.length - 1} pending={pending}
          labels={labels} move={(from, to) => {
            if (!move(from, to)) return false;
            setAnnouncement(previous => ({
              text: labels.position(item.label, to + 1, ids.length),
              id: previous.id + 1,
            }));
            return true;
          }}>{renderItem(item)}</SortableRow> :
        <li key={item.id} className="py-3">{renderItem(item)}</li>;
    })}
  </ol>;
  if (!onReorder || ids.length === 0) return list;
  return (
    <DndContext id={id} sensors={sensors} collisionDetection={closestCenter} onDragEnd={({ active, over }) => {
      if (over) move(ids.indexOf(String(active.id)), ids.indexOf(String(over.id)));
    }} accessibility={{
      screenReaderInstructions: { draggable: labels.instructions },
      announcements: {
        onDragStart: ({ active }) => labels.pickedUp(name(active.id)),
        onDragOver: ({ active, over }) => over ? labels.position(name(active.id), ids.indexOf(String(over.id)) + 1, ids.length) : undefined,
        onDragEnd: ({ active, over }) => over ? labels.dropped(name(active.id)) : labels.canceled(name(active.id)),
        onDragCancel: ({ active }) => labels.canceled(name(active.id)),
      },
    }}>
      <SortableContext items={ids} strategy={verticalListSortingStrategy}>{list}</SortableContext>
      <p aria-live="polite" className="sr-only"><span key={announcement.id}>{announcement.text}</span></p>
    </DndContext>
  );
}
