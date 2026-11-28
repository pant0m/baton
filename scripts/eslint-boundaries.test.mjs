import assert from "node:assert/strict";
import { test } from "node:test";
import { ESLint } from "eslint";

const eslint = new ESLint();

const forbidden = {
  core: [
    'import "react-dom";',
    'import "react-dom/client";',
    'import "next/navigation";',
    'import "@baton/ui/button";',
    'export * from "@baton/views/settings";',
    'import "../../ui/button";',
    'import "../nested/../../../packages/views/settings";',
    'import("react-dom/client");',
    'import(`@baton/ui/button`);',
    'import("../../ui/button");',
    'void localStorage;',
    'void sessionStorage;',
    'void window.localStorage;',
    'void globalThis.sessionStorage;',
    'void window["sessionStorage"];',
    'const { localStorage: storage } = window; void storage;',
    'void document.cookie;',
    'void window.document.cookie;',
    'void globalThis["document"]["cookie"];',
    'const { cookie } = document; void cookie;',
    'void process.env;',
    'void process["env"];',
    'void globalThis.process.env;',
    'const { env: config } = process; void config;',
    'let env; ({ env } = process); void env;',
  ],
  ui: [
    'import "@baton/core/api";',
    'import "@baton/views/settings";',
    'import "../../core/api";',
    'import("@baton/core/api");',
  ],
  views: [
    'import "next";',
    'import("next/navigation");',
    'import "../../core/api";',
    'import("../../ui/button");',
    'void navigator.clipboard;',
    'void navigator.clipboard.writeText("x");',
    'void navigator["clipboard"].readText();',
    'void window.navigator.clipboard;',
    'void globalThis["navigator"]["clipboard"];',
    'const { clipboard } = navigator; void clipboard;',
    'let clipboard; ({ clipboard } = window.navigator); void clipboard;',
  ],
};

const allowed = {
  core: [
    'import "zod";',
    'import "../api/client";',
    'import("../api/client");',
    'void globalThis.fetch;',
    'void document.title;',
    'void process.pid;',
    'const localStorage = new Map(); void localStorage;',
  ],
  ui: [
    'import "@radix-ui/react-dialog";',
    'void navigator.clipboard.writeText("x");',
  ],
  views: [
    'import "@baton/core/api";',
    'import("@baton/ui/button");',
    'import { useCopy } from "@baton/ui"; void useCopy;',
    'void navigator.language;',
    'const clipboard = { writeText() {} }; void clipboard.writeText;',
    'Object.defineProperty(navigator, "clipboard", { value: {} });',
  ],
};

for (const [pkg, sources] of Object.entries(forbidden)) {
  for (const source of sources) {
    test(`rejects ${source} in ${pkg}`, async () => {
      const [result] = await eslint.lintText(source, { filePath: `packages/${pkg}/nested/example.ts` });
      assert.equal(result.fatalErrorCount, 0, JSON.stringify(result.messages));
      assert.ok(result.messages.some(({ ruleId, severity }) =>
        severity === 2 && (ruleId?.startsWith("baton/") || ruleId?.startsWith("no-restricted-"))), JSON.stringify(result.messages));
    });
  }
}

for (const [pkg, sources] of Object.entries(allowed)) {
  for (const source of sources) {
    test(`allows ${source} in ${pkg}`, async () => {
      const [result] = await eslint.lintText(source, { filePath: `packages/${pkg}/nested/example.ts` });
      assert.deepEqual(result.messages, []);
    });
  }
}
