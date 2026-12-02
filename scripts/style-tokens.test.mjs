import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

// Tailwind resolves `text-X` to `--color-X` when both `--text-X` and
// `--color-X` exist, so the font size is dropped without any build error.
function sharedNames(css) {
  const names = (prefix) =>
    new Set([...css.matchAll(new RegExp(`--${prefix}-([a-z0-9-]+)\\s*:`, "g"))].map((m) => m[1]));
  const colors = names("color");
  return [...names("text")].filter((name) => colors.has(name)).sort();
}

test("a font size token and a color token sharing a name are detected", () => {
  assert.deepEqual(sharedNames("--text-control: 13px; --color-control: #000; --color-muted: #666;"), ["control"]);
});

test("design tokens keep font size names and color names apart", () => {
  const css = readFileSync(new URL("../packages/ui/styles/tokens.css", import.meta.url), "utf8");
  assert.deepEqual(sharedNames(css), []);
});
