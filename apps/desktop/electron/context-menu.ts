import type { ContextMenuParams, MenuItemConstructorOptions } from "electron";
import type { QuitDialogLocale } from "./quit-guard.ts";

const contextMenuCopy = {
  "zh-CN": {
    undo: "撤销",
    redo: "重做",
    cut: "剪切",
    copy: "复制",
    paste: "粘贴",
    delete: "删除",
    selectAll: "全选",
    copyLink: "复制链接",
    openLink: "在浏览器中打开",
  },
  en: {
    undo: "Undo",
    redo: "Redo",
    cut: "Cut",
    copy: "Copy",
    paste: "Paste",
    delete: "Delete",
    selectAll: "Select All",
    copyLink: "Copy Link",
    openLink: "Open in Browser",
  },
} satisfies Record<QuitDialogLocale, Record<string, string>>;

export type ContextMenuInput = Pick<ContextMenuParams, "isEditable" | "selectionText" | "linkURL" | "editFlags">;

export interface ContextMenuActions {
  copyText: (text: string) => void;
  openExternal: (url: string) => void;
  /** Rewrites internal bridge links (127.0.0.1 bridge origin) to the public server URL when copying or opening externally. */
  resolvePublicUrl?: (url: string) => string;
}

function isHttpUrl(url: string): boolean {
  return url.startsWith("http://") || url.startsWith("https://");
}

/**
 * Builds the native Electron context menu template for regions that do not handle
 * their own DOM context menu (inputs, selected text, and links). Returns an empty
 * array for bare background clicks so the desktop window stays quiet.
 */
export function buildContextMenuTemplate(
  params: ContextMenuInput,
  locale: QuitDialogLocale,
  actions: ContextMenuActions,
): MenuItemConstructorOptions[] {
  const copy = contextMenuCopy[locale];
  const items: MenuItemConstructorOptions[] = [];
  const hasSelection = params.selectionText.trim().length > 0;
  const rawLink = params.linkURL.trim();
  const safeLink = isHttpUrl(rawLink) ? (actions.resolvePublicUrl ? actions.resolvePublicUrl(rawLink) : rawLink) : "";

  if (params.isEditable) {
    items.push(
      { role: "undo", label: copy.undo, enabled: params.editFlags.canUndo },
      { role: "redo", label: copy.redo, enabled: params.editFlags.canRedo },
      { type: "separator" },
      { role: "cut", label: copy.cut, enabled: params.editFlags.canCut },
      { role: "copy", label: copy.copy, enabled: params.editFlags.canCopy },
      { role: "paste", label: copy.paste, enabled: params.editFlags.canPaste },
      { role: "delete", label: copy.delete, enabled: params.editFlags.canDelete },
      { type: "separator" },
      { role: "selectAll", label: copy.selectAll, enabled: params.editFlags.canSelectAll },
    );
  } else if (hasSelection) {
    items.push(
      { role: "copy", label: copy.copy, enabled: params.editFlags.canCopy },
      { role: "selectAll", label: copy.selectAll, enabled: params.editFlags.canSelectAll },
    );
  }

  if (safeLink) {
    if (items.length > 0) items.push({ type: "separator" });
    items.push(
      { label: copy.copyLink, click: () => actions.copyText(safeLink) },
      { label: copy.openLink, click: () => actions.openExternal(safeLink) },
    );
  }

  return items;
}
