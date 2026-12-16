"use client";

import type { Editor } from "@tiptap/core";
import { Button, Input, popoverEnterClassName } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { t, type MessageKey } from "../i18n";

type BlockTypeOption = {
  id: string;
  labelKey: MessageKey;
  isActive: (editor: Editor) => boolean;
  apply: (editor: Editor) => void;
};

const focusNoScroll = (ed: Editor) => ed.chain().focus(null, { scrollIntoView: false });

const BLOCK_TYPE_OPTIONS: readonly BlockTypeOption[] = [
  {
    id: "paragraph",
    labelKey: "docBlockParagraph",
    isActive: (ed) =>
      ed.isActive("paragraph") &&
      !ed.isActive("bulletList") &&
      !ed.isActive("orderedList") &&
      !ed.isActive("taskList") &&
      !ed.isActive("blockquote"),
    apply: (ed) => focusNoScroll(ed).clearNodes().setParagraph().run(),
  },
  {
    id: "h1",
    labelKey: "docBlockHeading1",
    isActive: (ed) => ed.isActive("heading", { level: 1 }),
    apply: (ed) => focusNoScroll(ed).clearNodes().setHeading({ level: 1 }).run(),
  },
  {
    id: "h2",
    labelKey: "docBlockHeading",
    isActive: (ed) => ed.isActive("heading", { level: 2 }),
    apply: (ed) => focusNoScroll(ed).clearNodes().setHeading({ level: 2 }).run(),
  },
  {
    id: "h3",
    labelKey: "docBlockHeading3",
    isActive: (ed) => ed.isActive("heading", { level: 3 }),
    apply: (ed) => focusNoScroll(ed).clearNodes().setHeading({ level: 3 }).run(),
  },
  {
    id: "bulletList",
    labelKey: "docBlockBullet",
    isActive: (ed) => ed.isActive("bulletList"),
    apply: (ed) => focusNoScroll(ed).clearNodes().toggleBulletList().run(),
  },
  {
    id: "orderedList",
    labelKey: "docBlockOrdered",
    isActive: (ed) => ed.isActive("orderedList"),
    apply: (ed) => focusNoScroll(ed).clearNodes().toggleOrderedList().run(),
  },
  {
    id: "taskList",
    labelKey: "docBlockTasks",
    isActive: (ed) => ed.isActive("taskList"),
    apply: (ed) => focusNoScroll(ed).clearNodes().toggleTaskList().run(),
  },
  {
    id: "blockquote",
    labelKey: "docBlockQuote",
    isActive: (ed) => ed.isActive("blockquote"),
    apply: (ed) => focusNoScroll(ed).clearNodes().toggleBlockquote().run(),
  },
];

function normalizeLinkHref(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (/^(https?:|mailto:|\/[^/]|#)/i.test(trimmed)) return trimmed;
  if (/^[a-z][a-z0-9+.-]*:/i.test(trimmed)) return null;
  return `https://${trimmed}`;
}

export function DocSelectionToolbar({
  editor,
  from,
  to,
  onComment,
  onCreateIssue,
  onClose,
}: {
  editor: Editor;
  from: number;
  to: number;
  onComment: () => void;
  onCreateIssue?: () => void;
  onClose: () => void;
}) {
  const [blockMenuOpen, setBlockMenuOpen] = useState(false);
  const [linkOpen, setLinkOpen] = useState(false);
  const [linkDraft, setLinkDraft] = useState("");
  const [, setRevision] = useState(0);

  const inCodeBlock = editor.isActive("codeBlock");
  const deepHeadingLevel = editor.isActive("heading") ? Number(editor.getAttributes("heading").level) : 0;
  const currentBlock =
    BLOCK_TYPE_OPTIONS.find((opt) => opt.isActive(editor)) ?? BLOCK_TYPE_OPTIONS[0]!;
  const currentBlockLabel =
    deepHeadingLevel >= 4 && deepHeadingLevel <= 6
      ? `H${deepHeadingLevel}`
      : t(currentBlock.labelKey);
  const linkActive = editor.isActive("link");

  function runCommand(fn: () => void) {
    fn();
    setRevision((n) => n + 1);
  }

  function openLinkEditor() {
    const existing = String(editor.getAttributes("link").href ?? "");
    setLinkDraft(existing);
    setBlockMenuOpen(false);
    setLinkOpen((prev) => !prev);
  }

  function submitLink(event: FormEvent) {
    event.preventDefault();
    const href = normalizeLinkHref(linkDraft);
    const chain = focusNoScroll(editor).setTextSelection({ from, to });
    if (!href) {
      chain.extendMarkRange("link").unsetLink().run();
    } else {
      chain.setLink({ href }).run();
    }
    setLinkOpen(false);
    setRevision((n) => n + 1);
  }

  function removeLink() {
    focusNoScroll(editor)
      .setTextSelection({ from, to })
      .extendMarkRange("link")
      .unsetLink()
      .run();
    setLinkOpen(false);
    setRevision((n) => n + 1);
  }

  const iconButtonClass = (active: boolean) =>
    `inline-flex h-7 min-w-7 cursor-pointer items-center justify-center rounded-control px-1.5 text-caption transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action ${
      active
        ? "bg-info-surface font-semibold text-info-ink"
        : "text-ink/85 hover:bg-surface-subtle hover:text-ink"
    }`;

  return (
    <div
      role="toolbar"
      aria-label={t("docSelectionToolbar")}
      className={`relative grid gap-1.5 rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-bottom", above: true })}`}
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          event.stopPropagation();
          if (linkOpen) {
            setLinkOpen(false);
            editor.view.focus();
          } else if (blockMenuOpen) {
            setBlockMenuOpen(false);
            editor.view.focus();
          } else {
            onClose();
            editor.view.focus();
          }
        }
      }}
    >
      <div className="flex flex-wrap items-center gap-0.5">
        {!inCodeBlock && (
          <>
            <div className="relative">
              <button
                type="button"
                aria-label={t("docFormatBlockType")}
                aria-expanded={blockMenuOpen}
                aria-haspopup="listbox"
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-control px-2 text-caption font-medium text-ink/90 hover:bg-surface-subtle"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  setLinkOpen(false);
                  setBlockMenuOpen((prev) => !prev);
                }}
              >
                <span>{currentBlockLabel}</span>
                <span aria-hidden="true" className="text-[10px] text-muted">
                  ▾
                </span>
              </button>
              {blockMenuOpen && (
                <div
                  role="listbox"
                  aria-label={t("docFormatBlockType")}
                  className={`absolute top-full left-0 z-20 mt-1 grid min-w-32 rounded-control border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-left" })}`}
                >
                  {BLOCK_TYPE_OPTIONS.map((opt) => {
                    const selected = !(deepHeadingLevel >= 4 && deepHeadingLevel <= 6) && opt.id === currentBlock.id;
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        role="option"
                        aria-selected={selected}
                        className="cursor-pointer rounded-control px-2.5 py-1 text-left text-caption text-ink hover:bg-surface-subtle aria-selected:bg-info-surface aria-selected:font-medium"
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => {
                          runCommand(() => opt.apply(editor));
                          setBlockMenuOpen(false);
                        }}
                      >
                        {t(opt.labelKey)}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>

            <span aria-hidden="true" className="mx-0.5 h-4 w-px bg-divider" />

            <button
              type="button"
              aria-label={t("docFormatBold")}
              title={t("docFormatBold")}
              aria-pressed={editor.isActive("bold")}
              className={iconButtonClass(editor.isActive("bold"))}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => runCommand(() => focusNoScroll(editor).toggleBold().run())}
            >
              <span className="font-bold">B</span>
            </button>
            <button
              type="button"
              aria-label={t("docFormatItalic")}
              title={t("docFormatItalic")}
              aria-pressed={editor.isActive("italic")}
              className={iconButtonClass(editor.isActive("italic"))}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => runCommand(() => focusNoScroll(editor).toggleItalic().run())}
            >
              <span className="italic">I</span>
            </button>
            <button
              type="button"
              aria-label={t("docFormatStrike")}
              title={t("docFormatStrike")}
              aria-pressed={editor.isActive("strike")}
              className={iconButtonClass(editor.isActive("strike"))}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => runCommand(() => focusNoScroll(editor).toggleStrike().run())}
            >
              <span className="line-through">S</span>
            </button>
            <button
              type="button"
              aria-label={t("docFormatCode")}
              title={t("docFormatCode")}
              aria-pressed={editor.isActive("code")}
              className={iconButtonClass(editor.isActive("code"))}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => runCommand(() => focusNoScroll(editor).toggleCode().run())}
            >
              <span className="font-mono text-dense">&lt;/&gt;</span>
            </button>
            <button
              type="button"
              aria-label={t("docFormatHighlight")}
              title={t("docFormatHighlight")}
              aria-pressed={editor.isActive("highlight")}
              className={iconButtonClass(editor.isActive("highlight"))}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => runCommand(() => focusNoScroll(editor).toggleHighlight().run())}
            >
              <span className="rounded-xs bg-warning-surface px-1 font-medium">H</span>
            </button>
            <button
              type="button"
              aria-label={t("docFormatLink")}
              title={t("docFormatLink")}
              aria-pressed={linkActive || linkOpen}
              className={iconButtonClass(linkActive || linkOpen)}
              onMouseDown={(e) => e.preventDefault()}
              onClick={openLinkEditor}
            >
              <span aria-hidden="true">🔗</span>
            </button>

            <span aria-hidden="true" className="mx-0.5 h-4 w-px bg-divider" />
          </>
        )}

        <button
          type="button"
          className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-control px-2 text-caption font-medium text-ink hover:bg-surface-subtle"
          onMouseDown={(e) => e.preventDefault()}
          onClick={onComment}
        >
          {t("docSelectionComment")}
        </button>
        {!inCodeBlock && onCreateIssue && (
          <button
            type="button"
            className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-control px-2 text-caption font-medium text-ink hover:bg-surface-subtle"
            onMouseDown={(e) => e.preventDefault()}
            onClick={onCreateIssue}
          >
            {t("docSelectionCreateIssue")}
          </button>
        )}
      </div>

      {!inCodeBlock && linkOpen && (
        <form
          onSubmit={submitLink}
          className="flex flex-wrap items-center gap-1.5 border-t border-divider pt-1.5"
        >
          <Input
            autoFocus
            value={linkDraft}
            placeholder={t("docFormatLinkPlaceholder")}
            aria-label={t("docFormatLink")}
            className="h-7 min-w-44 flex-1 text-caption"
            onChange={(event) => setLinkDraft(event.currentTarget.value)}
          />
          <Button type="submit" size="sm">
            {t("docFormatLinkApply")}
          </Button>
          {linkActive && (
            <Button type="button" size="sm" variant="ghost" onClick={removeLink}>
              {t("docFormatLinkRemove")}
            </Button>
          )}
        </form>
      )}
    </div>
  );
}
