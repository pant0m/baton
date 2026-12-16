"use client";

import type { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import type { EditorView } from "@tiptap/pm/view";
import { useEffect, useRef } from "react";
import { t, type MessageKey } from "../i18n";

export type ListKind = "bulletList" | "orderedList" | "taskList";

export interface ListItemTarget {
  listPos: number;
  listType: ListKind;
  itemPos: number;
  itemIndex: number;
  siblingCount: number;
  isTaskItem: boolean;
}

const LIST_CONVERT_OPTIONS: readonly { target: ListKind; labelKey: MessageKey }[] = [
  { target: "bulletList", labelKey: "docBlockBullet" },
  { target: "orderedList", labelKey: "docBlockOrdered" },
  { target: "taskList", labelKey: "docBlockTasks" },
];

export function isListKind(name: string): name is ListKind {
  return name === "bulletList" || name === "orderedList" || name === "taskList";
}

function isListItemNode(node: PMNode): boolean {
  return node.type.name === "listItem" || node.type.name === "taskItem";
}

function stripSourceAttrs(attrs: Record<string, unknown>): Record<string, unknown> {
  const next = { ...attrs };
  if ("source" in next) next.source = null;
  if ("sourceStart" in next) next.sourceStart = null;
  if ("originalContent" in next) next.originalContent = null;
  if ("leadingBom" in next) next.leadingBom = false;
  return next;
}

function listItemOffset(
  listNode: PMNode,
  listPos: number,
  itemIndex: number,
): { pos: number; node: PMNode } | null {
  if (itemIndex < 0 || itemIndex >= listNode.childCount) return null;
  let pos = listPos + 1;
  for (let i = 0; i < itemIndex; i++) {
    pos += listNode.child(i).nodeSize;
  }
  return { pos, node: listNode.child(itemIndex) };
}

function matchItemAt(
  view: EditorView,
  listNode: PMNode,
  listPos: number,
  li: HTMLElement,
): ListItemTarget | null {
  if (!isListKind(listNode.type.name)) return null;
  let childPos = listPos + 1;
  for (let i = 0; i < listNode.childCount; i++) {
    const child = listNode.child(i);
    if (isListItemNode(child) && view.nodeDOM(childPos) === li) {
      return {
        listPos,
        listType: listNode.type.name,
        itemPos: childPos,
        itemIndex: i,
        siblingCount: listNode.childCount,
        isTaskItem: child.type.name === "taskItem",
      };
    }
    childPos += child.nodeSize;
  }
  return null;
}

export function resolveListItemFromElement(
  view: EditorView,
  li: HTMLElement,
): ListItemTarget | null {
  const { doc } = view.state;
  try {
    const pos = view.posAtDOM(li, 0);
    if (pos >= 0 && pos <= doc.content.size) {
      const $pos = doc.resolve(pos);
      for (let depth = $pos.depth; depth >= 1; depth--) {
        const node = $pos.node(depth);
        if (isListKind(node.type.name)) {
          const hit = matchItemAt(view, node, $pos.before(depth), li);
          if (hit) return hit;
        }
      }
    }
  } catch {
    // Fall back to direct nodeDOM scan for custom NodeViews (e.g. TaskItem).
  }

  let found: ListItemTarget | null = null;
  doc.descendants((node, pos) => {
    if (found) return false;
    if (isListKind(node.type.name)) {
      const hit = matchItemAt(view, node, pos, li);
      if (hit) {
        found = hit;
        return false;
      }
    }
    return true;
  });
  return found;
}

export function directListItemElements(
  view: EditorView,
  listPos: number,
): HTMLElement[] {
  const listNode = view.state.doc.nodeAt(listPos);
  if (!listNode || !isListKind(listNode.type.name)) return [];
  const result: HTMLElement[] = [];
  let childPos = listPos + 1;
  for (let i = 0; i < listNode.childCount; i++) {
    const child = listNode.child(i);
    const dom = view.nodeDOM(childPos);
    if (dom instanceof HTMLElement) {
      result.push(dom);
    }
    childPos += child.nodeSize;
  }
  return result;
}

export function moveListItem(
  editor: Editor,
  listPos: number,
  fromIndex: number,
  toGapIndex: number,
): boolean {
  const { doc } = editor.state;
  const listNode = doc.nodeAt(listPos);
  if (!listNode || !isListKind(listNode.type.name)) return false;
  if (
    fromIndex < 0 ||
    fromIndex >= listNode.childCount ||
    toGapIndex < 0 ||
    toGapIndex > listNode.childCount ||
    toGapIndex === fromIndex ||
    toGapIndex === fromIndex + 1
  ) {
    return false;
  }
  const source = listItemOffset(listNode, listPos, fromIndex);
  if (!source) return false;
  let targetPos = listPos + 1;
  for (let i = 0; i < toGapIndex; i++) {
    targetPos += listNode.child(i).nodeSize;
  }
  const fromPos = source.pos;
  const fromEnd = fromPos + source.node.nodeSize;
  const tr = editor.state.tr;
  if (toGapIndex > fromIndex) {
    tr.insert(targetPos, source.node);
    tr.delete(fromPos, fromEnd);
  } else {
    tr.delete(fromPos, fromEnd);
    tr.insert(targetPos, source.node);
  }
  editor.view.dispatch(tr);
  return true;
}

export function duplicateListItem(
  editor: Editor,
  listPos: number,
  itemIndex: number,
): boolean {
  const { doc } = editor.state;
  const listNode = doc.nodeAt(listPos);
  if (!listNode || !isListKind(listNode.type.name)) return false;
  const target = listItemOffset(listNode, listPos, itemIndex);
  if (!target) return false;
  const copy = target.node.type.create(
    { ...target.node.attrs },
    target.node.content,
    target.node.marks,
  );
  const tr = editor.state.tr.insert(target.pos + target.node.nodeSize, copy);
  editor.view.dispatch(tr);
  return true;
}

export function deleteListItem(
  editor: Editor,
  listPos: number,
  itemIndex: number,
): boolean {
  const { doc, schema } = editor.state;
  const listNode = doc.nodeAt(listPos);
  if (!listNode || !isListKind(listNode.type.name)) return false;
  const target = listItemOffset(listNode, listPos, itemIndex);
  if (!target) return false;

  if (listNode.childCount > 1) {
    editor.view.dispatch(editor.state.tr.delete(target.pos, target.pos + target.node.nodeSize));
    return true;
  }

  const $list = doc.resolve(listPos);
  const parent = $list.parent;
  const listEnd = listPos + listNode.nodeSize;
  if (parent.childCount <= 1) {
    const empty = schema.nodes.paragraph?.create();
    if (!empty) return false;
    editor.view.dispatch(editor.state.tr.replaceWith(listPos, listEnd, empty));
    return true;
  }
  editor.view.dispatch(editor.state.tr.delete(listPos, listEnd));
  return true;
}

export function convertListItemType(
  editor: Editor,
  listPos: number,
  itemIndex: number,
  targetType: ListKind,
): boolean {
  const { doc, schema } = editor.state;
  const listNode = doc.nodeAt(listPos);
  if (!listNode || !isListKind(listNode.type.name)) return false;
  if (itemIndex < 0 || itemIndex >= listNode.childCount) return false;
  const itemNode = listNode.child(itemIndex);
  const alreadyMatches =
    listNode.type.name === targetType &&
    (targetType === "taskList"
      ? itemNode.type.name === "taskItem"
      : itemNode.type.name === "listItem");
  if (alreadyMatches) return false;

  const targetListType = schema.nodes[targetType];
  const targetItemType = targetType === "taskList" ? schema.nodes.taskItem : schema.nodes.listItem;
  if (!targetListType || !targetItemType) return false;

  const convertedItem =
    targetType === "taskList"
      ? itemNode.type.name === "taskItem"
        ? itemNode
        : targetItemType.create({ checked: false }, itemNode.content, itemNode.marks)
      : itemNode.type.name === "listItem"
        ? itemNode
        : targetItemType.create(null, itemNode.content, itemNode.marks);

  const beforeItems = listNode.content.content.slice(0, itemIndex);
  const afterItems = listNode.content.content.slice(itemIndex + 1);
  const cleanOriginalAttrs = stripSourceAttrs(listNode.attrs);

  const $list = doc.resolve(listPos);
  const parent = $list.parent;
  const parentIndex = $list.index();

  let replaceFrom = listPos;
  let replaceTo = listPos + listNode.nodeSize;
  let targetItems: PMNode[] = [convertedItem];

  if (beforeItems.length === 0 && parentIndex > 0) {
    const prevSibling = parent.child(parentIndex - 1);
    if (prevSibling.type.name === targetType) {
      replaceFrom -= prevSibling.nodeSize;
      targetItems = [...prevSibling.content.content, ...targetItems];
    }
  }
  if (afterItems.length === 0 && parentIndex + 1 < parent.childCount) {
    const nextSibling = parent.child(parentIndex + 1);
    if (nextSibling.type.name === targetType) {
      replaceTo += nextSibling.nodeSize;
      targetItems = [...targetItems, ...nextSibling.content.content];
    }
  }

  const replacement: PMNode[] = [];
  if (beforeItems.length > 0) {
    replacement.push(listNode.type.create(cleanOriginalAttrs, beforeItems));
  }
  replacement.push(targetListType.create(null, targetItems));
  if (afterItems.length > 0) {
    replacement.push(listNode.type.create(cleanOriginalAttrs, afterItems));
  }

  editor.view.dispatch(editor.state.tr.replaceWith(replaceFrom, replaceTo, replacement));
  return true;
}

export function extractListItemText(
  editor: Editor,
  listPos: number,
  itemIndex: number,
): string {
  const listNode = editor.state.doc.nodeAt(listPos);
  if (!listNode || !isListKind(listNode.type.name)) return "";
  const target = listItemOffset(listNode, listPos, itemIndex);
  if (!target) return "";
  return target.node.textBetween(0, target.node.content.size, "\n").trim();
}

export function DocListItemHandle({
  listPos,
  itemIndex,
  listType,
  top,
  left,
  menuOpen,
  onToggleMenu,
  onCloseMenu,
  onConvert,
  onCreateIssue,
  onDuplicate,
  onDelete,
  onDragStart,
  onDragEnd,
}: {
  listPos: number;
  itemIndex: number;
  listType: ListKind;
  top: number;
  left: number;
  menuOpen: boolean;
  onToggleMenu: () => void;
  onCloseMenu: () => void;
  onConvert: (target: ListKind) => void;
  onCreateIssue?: () => void;
  onDuplicate: () => void;
  onDelete: () => void;
  onDragStart: (listPos: number, itemIndex: number) => void;
  onDragEnd: () => void;
}) {
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!menuOpen) return;
    function handleOutsidePointerDown(event: PointerEvent) {
      if (containerRef.current && !containerRef.current.contains(event.target as Node)) {
        onCloseMenu();
      }
    }
    document.addEventListener("pointerdown", handleOutsidePointerDown, true);
    return () => document.removeEventListener("pointerdown", handleOutsidePointerDown, true);
  }, [menuOpen, onCloseMenu]);

  return (
    <div
      ref={containerRef}
      data-list-item-handle={`${listPos}:${itemIndex}`}
      className="absolute z-10 flex items-center"
      style={{ top: Math.max(0, top + 2), left }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && menuOpen) {
          event.stopPropagation();
          onCloseMenu();
        }
      }}
    >
      <div className="relative">
        <button
          type="button"
          draggable
          aria-label={t("docListItemHandle")}
          title={t("docListItemHandle")}
          aria-expanded={menuOpen}
          aria-haspopup="menu"
          className="inline-flex size-4 cursor-grab items-center justify-center rounded-control text-dense text-muted transition-colors hover:bg-surface-subtle hover:text-ink active:cursor-grabbing focus-visible:outline-2 focus-visible:outline-action"
          onDragStart={(event) => {
            event.stopPropagation();
            event.dataTransfer.setData("application/x-baton-list-item", `${listPos}:${itemIndex}`);
            event.dataTransfer.effectAllowed = "move";
            onDragStart(listPos, itemIndex);
          }}
          onDragEnd={onDragEnd}
          onClick={onToggleMenu}
        >
          <span aria-hidden="true" className="leading-none tracking-tighter">
            ⋮⋮
          </span>
        </button>

        {menuOpen && (
          <div
            role="menu"
            aria-label={t("docListItemMenuLabel")}
            className="absolute top-full left-0 z-30 mt-1 grid w-40 rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover)"
          >
            <div className="px-2 py-1 text-dense font-medium text-muted">
              {t("docBlockTurnInto")}
            </div>
            {LIST_CONVERT_OPTIONS.map((opt) => (
              <button
                key={opt.target}
                type="button"
                role="menuitem"
                aria-current={listType === opt.target ? "true" : undefined}
                className="cursor-pointer rounded-control px-2 py-1 text-left text-caption text-ink hover:bg-surface-subtle aria-[current=true]:bg-info-surface aria-[current=true]:font-medium"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => onConvert(opt.target)}
              >
                {t(opt.labelKey)}
              </button>
            ))}
            <div className="my-1 border-t border-divider" />
            {onCreateIssue && (
              <button
                type="button"
                role="menuitem"
                className="cursor-pointer rounded-control px-2 py-1 text-left text-caption text-ink hover:bg-surface-subtle"
                onMouseDown={(e) => e.preventDefault()}
                onClick={onCreateIssue}
              >
                {t("docSelectionCreateIssue")}
              </button>
            )}
            <button
              type="button"
              role="menuitem"
              className="cursor-pointer rounded-control px-2 py-1 text-left text-caption text-ink hover:bg-surface-subtle"
              onMouseDown={(e) => e.preventDefault()}
              onClick={onDuplicate}
            >
              {t("docBlockDuplicate")}
            </button>
            <button
              type="button"
              role="menuitem"
              className="cursor-pointer rounded-control px-2 py-1 text-left text-caption text-danger-ink hover:bg-danger-surface"
              onMouseDown={(e) => e.preventDefault()}
              onClick={onDelete}
            >
              {t("delete")}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
