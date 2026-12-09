import assert from "node:assert/strict";
import { test } from "node:test";
import type { ContextMenuInput } from "./context-menu.ts";
import { buildContextMenuTemplate } from "./context-menu.ts";

const defaultFlags: ContextMenuInput["editFlags"] = {
  canUndo: true,
  canRedo: false,
  canCut: true,
  canCopy: true,
  canPaste: true,
  canDelete: true,
  canSelectAll: true,
  canEditRichly: false,
};

test("returns an empty menu on bare non-editable background with no selection or link", () => {
  const items = buildContextMenuTemplate(
    { isEditable: false, selectionText: "   ", linkURL: "", editFlags: defaultFlags },
    "zh-CN",
    { copyText: () => {}, openExternal: () => {} },
  );
  assert.deepEqual(items, []);
});

test("builds editable field menu with edit flags in Simplified Chinese", () => {
  const items = buildContextMenuTemplate(
    { isEditable: true, selectionText: "", linkURL: "", editFlags: defaultFlags },
    "zh-CN",
    { copyText: () => {}, openExternal: () => {} },
  );
  assert.deepEqual(
    items.map((item) => item.role ?? item.type),
    ["undo", "redo", "separator", "cut", "copy", "paste", "delete", "separator", "selectAll"],
  );
  assert.equal(items[0]?.enabled, true);
  assert.equal(items[1]?.enabled, false);
  assert.equal(items[4]?.label, "复制");
});

test("builds copy and external link items and rewrites bridge URLs to public server origin", () => {
  const copied: string[] = [];
  const opened: string[] = [];
  const items = buildContextMenuTemplate(
    {
      isEditable: false,
      selectionText: "BAT-42",
      linkURL: "http://127.0.0.1:41234/acme/issues/BAT-42",
      editFlags: defaultFlags,
    },
    "en",
    {
      copyText: (text) => copied.push(text),
      openExternal: (url) => opened.push(url),
      resolvePublicUrl: (url) => url.replace("http://127.0.0.1:41234", "https://baton.example.test"),
    },
  );
  assert.equal(items.length, 5);
  assert.equal(items[0]?.role, "copy");
  assert.equal(items[3]?.label, "Copy Link");
  assert.equal(items[4]?.label, "Open in Browser");
  items[3]?.click?.(undefined as never, undefined, undefined as never);
  items[4]?.click?.(undefined as never, undefined, undefined as never);
  assert.deepEqual(copied, ["https://baton.example.test/acme/issues/BAT-42"]);
  assert.deepEqual(opened, ["https://baton.example.test/acme/issues/BAT-42"]);
});

test("ignores non-http link schemes", () => {
  const items = buildContextMenuTemplate(
    { isEditable: false, selectionText: "", linkURL: "javascript:alert(1)", editFlags: defaultFlags },
    "en",
    { copyText: () => {}, openExternal: () => {} },
  );
  assert.deepEqual(items, []);
});
