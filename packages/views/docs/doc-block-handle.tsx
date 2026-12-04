"use client";

import type { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { TextSelection } from "@tiptap/pm/state";
import { useEffect, useRef } from "react";
import { t, type MessageKey } from "../i18n";

export type BlockConvertTarget =
  | "paragraph"
  | "h1"
  | "h2"
  | "h3"
  | "bulletList"
  | "orderedList"
  | "taskList"
  | "blockquote"
  | "codeBlock";

const CONVERT_OPTIONS: readonly { target: BlockConvertTarget; labelKey: MessageKey }[] = [
  { target: "paragraph", labelKey: "docBlockParagraph" },
  { target: "h1", labelKey: "docBlockHeading1" },
  { target: "h2", labelKey: "docBlockHeading" },
  { target: "h3", labelKey: "docBlockHeading3" },
  { target: "bulletList", labelKey: "docBlockBullet" },
  { target: "orderedList", labelKey: "docBlockOrdered" },
  { target: "taskList", labelKey: "docBlockTasks" },
  { target: "blockquote", labelKey: "docBlockQuote" },
  { target: "codeBlock", labelKey: "docBlockCode" },
];

export function topLevelBlockOffset(
  doc: PMNode,
  index: number,
): { pos: number; node: PMNode } | null {
  if (index < 0 || index >= doc.childCount) return null;
  let pos = 0;
  for (let i = 0; i < index; i++) {
    pos += doc.child(i).nodeSize;
  }
  return { pos, node: doc.child(index) };
}

export function topLevelBlockElements(pmRoot: Element | null): HTMLElement[] {
  if (!pmRoot) return [];
  return Array.from(pmRoot.children).filter(
    (child): child is HTMLElement =>
      child instanceof HTMLElement &&
      !child.hasAttribute("data-author-avatar") &&
      !child.classList.contains("ProseMirror-widget"),
  );
}

export function insertParagraphBelowBlock(
  editor: Editor,
  blockIndex: number,
): number | null {
  const target = topLevelBlockOffset(editor.state.doc, blockIndex);
  if (!target) return null;
  const insertPos = target.pos + target.node.nodeSize;
  const paragraph = editor.state.schema.nodes.paragraph?.create();
  if (!paragraph) return null;
  const tr = editor.state.tr.insert(insertPos, paragraph);
  const cursorPos = insertPos + 1;
  tr.setSelection(TextSelection.create(tr.doc, cursorPos));
  editor.view.dispatch(tr);
  editor.view.focus();
  return cursorPos;
}

export function duplicateTopLevelBlock(
  editor: Editor,
  blockIndex: number,
): boolean {
  const target = topLevelBlockOffset(editor.state.doc, blockIndex);
  if (!target) return false;
  const { pos, node } = target;
  const attrs = { ...node.attrs };
  if ("source" in attrs) attrs.source = null;
  if ("sourceStart" in attrs) attrs.sourceStart = null;
  if ("originalContent" in attrs) attrs.originalContent = null;
  if ("leadingBom" in attrs) attrs.leadingBom = false;
  const copy = node.type.create(attrs, node.content, node.marks);
  const insertPos = pos + node.nodeSize;
  const tr = editor.state.tr.insert(insertPos, copy);
  editor.view.dispatch(tr);
  return true;
}

export function deleteTopLevelBlock(
  editor: Editor,
  blockIndex: number,
): boolean {
  const { doc, schema } = editor.state;
  const target = topLevelBlockOffset(doc, blockIndex);
  if (!target) return false;
  const { pos, node } = target;
  if (doc.childCount <= 1) {
    const empty = schema.nodes.paragraph?.create();
    if (!empty) return false;
    const tr = editor.state.tr.replaceWith(0, doc.content.size, empty);
    editor.view.dispatch(tr);
    return true;
  }
  const tr = editor.state.tr.delete(pos, pos + node.nodeSize);
  editor.view.dispatch(tr);
  return true;
}

export function moveTopLevelBlock(
  editor: Editor,
  fromIndex: number,
  toGapIndex: number,
): boolean {
  const { doc } = editor.state;
  if (
    fromIndex < 0 ||
    fromIndex >= doc.childCount ||
    toGapIndex < 0 ||
    toGapIndex > doc.childCount ||
    toGapIndex === fromIndex ||
    toGapIndex === fromIndex + 1
  ) {
    return false;
  }
  const source = topLevelBlockOffset(doc, fromIndex);
  if (!source) return false;
  let targetPos = 0;
  for (let i = 0; i < toGapIndex; i++) {
    targetPos += doc.child(i).nodeSize;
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

const NON_TURNABLE_BLOCKS = new Set(["table", "horizontalRule", "rawBlock", "image"]);

export function isTurnableTopLevelBlock(node: PMNode): boolean {
  return !node.isAtom && !NON_TURNABLE_BLOCKS.has(node.type.name);
}

export function getTopLevelBlockKind(node: PMNode): BlockConvertTarget | null {
  switch (node.type.name) {
    case "paragraph":
      return "paragraph";
    case "heading": {
      const level = Number(node.attrs.level);
      if (level === 1) return "h1";
      if (level === 2) return "h2";
      if (level === 3) return "h3";
      return null;
    }
    case "bulletList":
      return "bulletList";
    case "orderedList":
      return "orderedList";
    case "taskList":
      return "taskList";
    case "blockquote":
      return "blockquote";
    case "codeBlock":
      return "codeBlock";
    default:
      return null;
  }
}

export function insertOrFocusBlockForSlash(
  editor: Editor,
  blockIndex: number,
): number | null {
  const target = topLevelBlockOffset(editor.state.doc, blockIndex);
  if (!target) return null;
  if (
    target.node.type.name === "paragraph" &&
    target.node.childCount === 0 &&
    target.node.textContent.length === 0
  ) {
    const cursorPos = target.pos + 1;
    const tr = editor.state.tr.setSelection(TextSelection.create(editor.state.doc, cursorPos));
    editor.view.dispatch(tr);
    editor.view.focus();
    return cursorPos;
  }
  return insertParagraphBelowBlock(editor, blockIndex);
}

export function convertTopLevelBlock(
  editor: Editor,
  blockIndex: number,
  target: BlockConvertTarget,
): boolean {
  const info = topLevelBlockOffset(editor.state.doc, blockIndex);
  if (!info) return false;
  const { pos, node } = info;
  if (!isTurnableTopLevelBlock(node)) return false;
  const from = editor.state.doc.resolve(Math.min(pos + 1, editor.state.doc.content.size));
  const to = editor.state.doc.resolve(Math.max(pos + 1, Math.min(pos + node.nodeSize - 1, editor.state.doc.content.size)));
  const selection = TextSelection.between(from, to);
  editor.view.dispatch(editor.state.tr.setSelection(selection));
  const chain = editor.chain().focus(null, { scrollIntoView: false }).clearNodes();
  let ok = false;
  switch (target) {
    case "paragraph":
      ok = chain.setParagraph().run();
      break;
    case "h1":
      ok = chain.setHeading({ level: 1 }).run();
      break;
    case "h2":
      ok = chain.setHeading({ level: 2 }).run();
      break;
    case "h3":
      ok = chain.setHeading({ level: 3 }).run();
      break;
    case "bulletList":
      ok = chain.toggleBulletList().run();
      break;
    case "orderedList":
      ok = chain.toggleOrderedList().run();
      break;
    case "taskList":
      ok = chain.toggleTaskList().run();
      break;
    case "blockquote":
      ok = chain.toggleBlockquote().run();
      break;
    case "codeBlock":
      ok = chain.setCodeBlock().run();
      break;
  }
  if (ok) {
    editor.commands.setTextSelection(editor.state.selection.to);
  }
  return ok;
}

export function DocBlockHandle({
  blockIndex,
  top,
  hasAuthorAvatars,
  turnable,
  currentKind,
  menuOpen,
  onAddBelow,
  onToggleMenu,
  onCloseMenu,
  onConvert,
  onDuplicate,
  onDelete,
  onDragStart,
  onDragEnd,
}: {
  blockIndex: number;
  top: number;
  hasAuthorAvatars: boolean;
  turnable: boolean;
  currentKind: BlockConvertTarget | null;
  menuOpen: boolean;
  onAddBelow: () => void;
  onToggleMenu: () => void;
  onCloseMenu: () => void;
  onConvert: (target: BlockConvertTarget) => void;
  onDuplicate: () => void;
  onDelete: () => void;
  onDragStart: (blockIndex: number) => void;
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
      data-block-handle={blockIndex}
      className={`absolute z-10 flex items-center gap-0.5 ${
        hasAuthorAvatars ? "-left-14" : "-left-10"
      }`}
      style={{ top: Math.max(0, top + 3) }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && menuOpen) {
          event.stopPropagation();
          onCloseMenu();
        }
      }}
    >
      <button
        type="button"
        aria-label={t("docBlockAddBelow")}
        title={t("docBlockAddBelow")}
        className="inline-flex size-5 cursor-pointer items-center justify-center rounded-control text-caption text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-action"
        onMouseDown={(e) => e.preventDefault()}
        onClick={onAddBelow}
      >
        +
      </button>
      <div className="relative">
        <button
          type="button"
          draggable
          aria-label={t("docBlockHandle")}
          title={t("docBlockHandle")}
          aria-expanded={menuOpen}
          aria-haspopup="menu"
          className="inline-flex size-5 cursor-grab items-center justify-center rounded-control text-caption text-muted transition-colors hover:bg-surface-subtle hover:text-ink active:cursor-grabbing focus-visible:outline-2 focus-visible:outline-action"
          onDragStart={(event) => {
            event.dataTransfer.setData("application/x-baton-block", String(blockIndex));
            event.dataTransfer.effectAllowed = "move";
            onDragStart(blockIndex);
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
            aria-label={t("docBlockMenuLabel")}
            className="absolute top-full left-0 z-30 mt-1 grid w-44 rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover)"
          >
            {turnable && (
              <>
                <div className="px-2 py-1 text-dense font-medium text-muted">
                  {t("docBlockTurnInto")}
                </div>
                {CONVERT_OPTIONS.map((opt) => (
                  <button
                    key={opt.target}
                    type="button"
                    role="menuitem"
                    aria-current={currentKind === opt.target ? "true" : undefined}
                    className="cursor-pointer rounded-control px-2 py-1 text-left text-caption text-ink hover:bg-surface-subtle aria-[current=true]:bg-info-surface aria-[current=true]:font-medium"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => onConvert(opt.target)}
                  >
                    {t(opt.labelKey)}
                  </button>
                ))}
                <div className="my-1 border-t border-divider" />
              </>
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
              {t("docBlockDelete")}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
