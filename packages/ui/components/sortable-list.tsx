import {
  closestCenter, DndContext, KeyboardSensor, PointerSensor, useSensor, useSensors, type UniqueIdentifier,
} from "@dnd-kit/core";
import { arrayMove, sortableKeyboardCoordinates, SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { useId, type ReactNode } from "react";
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
  move: (from: number, to: number) => void;
  children: ReactNode;
}) {
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition } =
    useSortable({ id: item.id, disabled: pending || last < 1 });
  return (
    <li ref={setNodeRef} className="flex flex-wrap items-start justify-between gap-2 py-3"
      style={{ transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined, transition }}>
      <div className="min-w-0 flex-1 basis-64">{children}</div>
      <div className="flex flex-wrap gap-1">
        <Button ref={setActivatorNodeRef} variant="ghost" className="touch-none" {...attributes} {...listeners}
          disabled={pending || last < 1} aria-label={labels.drag(item.label)} aria-roledescription={labels.handleType}><span aria-hidden="true">⠿</span></Button>
        <Button variant="ghost" aria-label={labels.up(item.label)} disabled={pending || index === 0}
          onClick={() => move(index, index - 1)}><span aria-hidden="true">↑</span></Button>
        <Button variant="ghost" aria-label={labels.down(item.label)} disabled={pending || index === last}
          onClick={() => move(index, index + 1)}><span aria-hidden="true">↓</span></Button>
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
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );
  const sortable = items.filter(item => item.sortable !== false);
  const ids = sortable.map(item => item.id);
  const name = (key: UniqueIdentifier) => items.find(item => item.id === key)?.label ?? String(key);
  const move = (from: number, to: number) => {
    if (pending || from < 0 || to < 0 || from === to) return;
    onReorder?.(arrayMove(ids, from, to));
  };
  const list = <ol className="divide-y divide-divider">
    {items.map(item => {
      const index = ids.indexOf(item.id);
      return onReorder && index >= 0 ?
        <SortableRow key={item.id} item={item} index={index} last={ids.length - 1} pending={pending}
          labels={labels} move={move}>{renderItem(item)}</SortableRow> :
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
    </DndContext>
  );
}
