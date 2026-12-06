export const GLOBAL_CHORD_TIMEOUT_MS = 1000;

const EDITABLE_SELECTOR = [
  "input",
  "textarea",
  "select",
  '[contenteditable="true"]',
  '[contenteditable=""]',
  '[contenteditable="plaintext-only"]',
  '[role="textbox"]',
  '[role="combobox"]',
  '[role="searchbox"]',
  '[role="listbox"]',
  '[role="spinbutton"]',
].join(", ");

const OPEN_MODAL_OR_MENU_SELECTOR = 'dialog[open], [role="dialog"], [role="alertdialog"], [role="menu"]';

let pendingChordUntil = 0;
let pendingChordTimer: ReturnType<typeof setTimeout> | null = null;

export function armGlobalChord(timeoutMs = GLOBAL_CHORD_TIMEOUT_MS): void {
  if (pendingChordTimer !== null) {
    clearTimeout(pendingChordTimer);
  }
  pendingChordUntil = Date.now() + timeoutMs;
  pendingChordTimer = setTimeout(() => {
    pendingChordUntil = 0;
    pendingChordTimer = null;
  }, timeoutMs);
}

export function clearGlobalChord(): void {
  if (pendingChordTimer !== null) {
    clearTimeout(pendingChordTimer);
    pendingChordTimer = null;
  }
  pendingChordUntil = 0;
}

export function isGlobalChordPending(): boolean {
  if (pendingChordUntil > 0 && Date.now() <= pendingChordUntil) {
    return true;
  }
  if (pendingChordUntil !== 0 || pendingChordTimer !== null) {
    clearGlobalChord();
  }
  return false;
}

function asElement(node: EventTarget | null | undefined): Element | null {
  if (!node) return null;
  if (node instanceof Element) return node;
  if (node instanceof Node) return node.parentElement;
  return null;
}

function isEditableContext(element: Element | null): boolean {
  if (!element) return false;
  if ((element as HTMLElement).isContentEditable === true) return true;
  return element.closest(EDITABLE_SELECTOR) !== null;
}

/** Shift+Cmd+J on macOS, Shift+Ctrl+J elsewhere: start a new chat. */
export function isNewChatShortcut(event: KeyboardEvent): boolean {
  return !event.isComposing && !event.altKey && event.shiftKey && (event.metaKey || event.ctrlKey)
    && event.key.toLowerCase() === "j";
}

export function shouldIgnorePageShortcut(
  event: KeyboardEvent,
  opts?: { allowShift?: boolean },
): boolean {
  if (event.defaultPrevented || event.repeat) return true;
  if (event.isComposing || event.keyCode === 229) return true;
  if (event.metaKey || event.ctrlKey || event.altKey || (!opts?.allowShift && event.shiftKey)) {
    return true;
  }

  const targetEl = asElement(event.target);
  const doc = targetEl?.ownerDocument ?? (typeof document !== "undefined" ? document : null);
  const activeEl = asElement(doc?.activeElement);

  if (isEditableContext(targetEl) || isEditableContext(activeEl)) {
    return true;
  }

  if (doc?.querySelector(OPEN_MODAL_OR_MENU_SELECTOR) !== null && doc !== null) {
    return true;
  }

  return false;
}
