import { afterEach, describe, expect, it, vi } from "vitest";
import {
  armGlobalChord,
  clearGlobalChord,
  isGlobalChordPending,
  isNewChatShortcut,
  shouldIgnorePageShortcut,
} from "./shortcut-guard";

afterEach(() => {
  clearGlobalChord();
  document.body.innerHTML = "";
  vi.useRealTimers();
});

function keyEvent(
  target: EventTarget,
  init: KeyboardEventInit & { keyCode?: number } = {},
): KeyboardEvent {
  const { keyCode, ...rest } = init;
  const event = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, key: "j", ...rest });
  Object.defineProperty(event, "target", { value: target });
  if (keyCode !== undefined) {
    Object.defineProperty(event, "keyCode", { value: keyCode });
  }
  return event;
}

describe("shouldIgnorePageShortcut", () => {
  it("allows plain single-key shortcuts on non-editable page elements", () => {
    const button = document.createElement("button");
    document.body.appendChild(button);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j" }))).toBe(false);
    expect(shouldIgnorePageShortcut(keyEvent(button, { key: "p" }))).toBe(false);
  });

  it("blocks modifier keys unless allowShift is explicitly enabled for shifted punctuation like ?", () => {
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "J", shiftKey: true }))).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "?", shiftKey: true }))).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "?", shiftKey: true }), { allowShift: true })).toBe(false);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "k", metaKey: true }))).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "k", ctrlKey: true }))).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "k", altKey: true }))).toBe(true);
  });

  it("blocks defaultPrevented, key repeat, and IME composition (isComposing or keyCode 229)", () => {
    const prevented = keyEvent(document.body, { key: "j" });
    prevented.preventDefault();
    expect(shouldIgnorePageShortcut(prevented)).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j", repeat: true }))).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j", isComposing: true }))).toBe(true);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "Process", keyCode: 229 }))).toBe(true);
  });

  it("blocks editable targets and ARIA text/selection widgets", () => {
    for (const html of [
      "<input type='text' />",
      "<textarea></textarea>",
      "<select><option>a</option></select>",
      "<div contenteditable='true'><span>text</span></div>",
      "<div contenteditable=''><span>text</span></div>",
      "<div contenteditable='plaintext-only'><span>text</span></div>",
      "<div role='textbox'></div>",
      "<div role='combobox'></div>",
      "<div role='searchbox'></div>",
      "<div role='listbox'></div>",
      "<div role='spinbutton'></div>",
    ]) {
      document.body.innerHTML = html;
      const el = document.body.firstElementChild as HTMLElement;
      const leaf = (el.firstElementChild as HTMLElement | null) ?? el;
      expect(shouldIgnorePageShortcut(keyEvent(leaf, { key: "j" }))).toBe(true);
    }

    // Also blocks when document.activeElement is an input even if event.target is window/body.
    document.body.innerHTML = "<input id='search' />";
    const input = document.getElementById("search") as HTMLInputElement;
    input.focus();
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j" }))).toBe(true);
  });

  it("blocks when an open dialog, alertdialog, or menu is present in the document", () => {
    const closedDialog = document.createElement("dialog");
    document.body.appendChild(closedDialog);
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j" }))).toBe(false);

    closedDialog.setAttribute("open", "");
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j" }))).toBe(true);

    document.body.innerHTML = "<div role='menu'><button role='menuitem'>Item</button></div>";
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j" }))).toBe(true);

    document.body.innerHTML = "<div role='alertdialog'>Confirm</div>";
    expect(shouldIgnorePageShortcut(keyEvent(document.body, { key: "j" }))).toBe(true);
  });
});

describe("global G-chord coordination", () => {
  it("tracks pending chord state and expires automatically after the timeout", () => {
    vi.useFakeTimers();
    expect(isGlobalChordPending()).toBe(false);

    armGlobalChord(1000);
    expect(isGlobalChordPending()).toBe(true);

    vi.advanceTimersByTime(999);
    expect(isGlobalChordPending()).toBe(true);

    vi.advanceTimersByTime(2);
    expect(isGlobalChordPending()).toBe(false);

    armGlobalChord(1000);
    expect(isGlobalChordPending()).toBe(true);
    clearGlobalChord();
    expect(isGlobalChordPending()).toBe(false);
  });
});

describe("isNewChatShortcut", () => {
  it("matches Shift with Cmd or Ctrl and J, and nothing else", () => {
    expect(isNewChatShortcut(keyEvent(document.body, { key: "J", shiftKey: true, metaKey: true }))).toBe(true);
    expect(isNewChatShortcut(keyEvent(document.body, { key: "J", shiftKey: true, ctrlKey: true }))).toBe(true);
    expect(isNewChatShortcut(keyEvent(document.body, { key: "j", metaKey: true }))).toBe(false);
    expect(isNewChatShortcut(keyEvent(document.body, { key: "J", shiftKey: true }))).toBe(false);
    expect(isNewChatShortcut(keyEvent(document.body, { key: "J", shiftKey: true, metaKey: true, altKey: true }))).toBe(false);
    expect(isNewChatShortcut(keyEvent(document.body, { key: "K", shiftKey: true, metaKey: true }))).toBe(false);
    expect(isNewChatShortcut(keyEvent(document.body, { key: "J", shiftKey: true, metaKey: true, isComposing: true }))).toBe(false);
  });
});
