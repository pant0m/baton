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

function SortableRow({ item, index, last, pending, compact, labels, move, children }: {
  item: Item;
  index: number;
  last: number;
  pending: boolean;
  compact: boolean;
  labels: SortableListLabels;
  move: (from: number, to: number, button: HTMLButtonElement) => void;
  children: ReactNode;
}) {
  const dragUnavailable = pending || last < 1;
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging } =
    useSortable({ id: item.id, disabled: dragUnavailable });

  const controlSize = compact ? "size-6 min-h-6! px-0! py-0! text-caption" : "";

  return (
    <li ref={setNodeRef} data-sortable-id={item.id}
      className={`relative motion-reduce:transition-none! ${
        compact ? "grid py-0.5" : "flex flex-wrap items-start justify-between gap-2 py-3"
      } ${isDragging ? "z-10 rounded-control bg-surface/95 opacity-95 shadow-(--shadow-popover) ring-1 ring-divider" : ""}`}
      style={{ transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined, transition }}>
      <div className={compact ? "min-w-0" : "min-w-0 flex-1 basis-64"}>{children}</div>
      {!(compact && last < 1) && (
        <div className="flex flex-wrap gap-1">
          <Button ref={setActivatorNodeRef} variant="ghost" className={`touch-none aria-disabled:cursor-not-allowed! aria-disabled:opacity-60 ${controlSize}`} {...attributes} {...(!dragUnavailable && listeners)}
            aria-disabled={dragUnavailable || undefined} aria-label={labels.drag(item.label)} aria-roledescription={labels.handleType}><span aria-hidden="true">⠿</span></Button>
          <Button data-move="up" variant="ghost" className={`aria-disabled:cursor-not-allowed! aria-disabled:opacity-60 ${controlSize}`} aria-label={labels.up(item.label)}
            aria-disabled={pending || index === 0 || undefined} onClick={event => move(index, index - 1, event.currentTarget)}><span aria-hidden="true">↑</span></Button>
          <Button data-move="down" variant="ghost" className={`aria-disabled:cursor-not-allowed! aria-disabled:opacity-60 ${controlSize}`} aria-label={labels.down(item.label)}
            aria-disabled={pending || index === last || undefined} onClick={event => move(index, index + 1, event.currentTarget)}><span aria-hidden="true">↓</span></Button>
        </div>
      )}
    </li>
  );
}

export function SortableList<T extends Item>({ items, labels, pending = false, compact = false, onReorder, renderItem }: {
  items: readonly T[];
  labels: SortableListLabels;
  pending?: boolean;
  compact?: boolean;
  onReorder?: (ids: string[]) => void;
  renderItem: (item: T) => ReactNode;
}) {
  const id = useId();
  const listRef = useRef<HTMLOListElement>(null);
  const requested = useRef<{ id: string; index: number; direction: "up" | "down"; button: HTMLButtonElement }>(null);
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
  useEffect(() => {
    function dropOnFocusChange(event: FocusEvent) {
      if (requested.current && event.target !== requested.current.button) requested.current = null;
    }
    document.addEventListener("focusin", dropOnFocusChange);
    return () => document.removeEventListener("focusin", dropOnFocusChange);
  }, []);

  useEffect(() => {
    const request = requested.current;
    if (!request) return;
    const sortable = items.filter(item => item.sortable !== false);
    const index = sortable.findIndex(item => item.id === request.id);
    const active = document.activeElement;
    if (!onReorder || index < 0 || (active !== request.button && active !== document.body)) {
      requested.current = null;
      return;
    }
    // An optimistic move may still roll back after its first focus restoration.
    if (!pending) requested.current = null;
    if (index === request.index) return;
    request.index = index;
    const direction = index === 0 ? "down" : index === sortable.length - 1 ? "up" : request.direction;
    const row = Array.from(listRef.current?.children ?? []).find(
      row => row.getAttribute("data-sortable-id") === request.id,
    );
    const button = row?.querySelector<HTMLButtonElement>(`[data-move="${direction}"]`);
    if (button) {
      request.button = button;
      button.focus();
    }
  }, [items, pending, onReorder]);

  const list = <ol ref={listRef} className="divide-y divide-divider">
    {items.map(item => {
      const index = ids.indexOf(item.id);
      return onReorder && index >= 0 ?
        <SortableRow key={item.id} item={item} index={index} last={ids.length - 1} pending={pending} compact={compact}
          labels={labels} move={(from, to, button) => {
            if (!move(from, to)) return;
            requested.current = { id: item.id, index: from, direction: to < from ? "up" : "down", button };
            setAnnouncement(previous => ({
              text: labels.position(item.label, to + 1, ids.length),
              id: previous.id + 1,
            }));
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
