import assert from "node:assert/strict";
import { test } from "node:test";
import { ESLint } from "eslint";

const eslint = new ESLint();

const queryClient = "declare const client: Record<string, (...args: unknown[]) => Promise<void>>;";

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
    'declare const payload: Record<string, unknown>; void payload.assistantMessageEvent;',
    'declare const payload: Record<string, unknown>; void payload?.toolCallId;',
    'declare const payload: Record<string, unknown>; void payload["tool_use_id"];',
    'declare const payload: Record<string, unknown>; void payload.toolName;',
    'declare const payload: Record<string, unknown>; const { toolName } = payload; void toolName;',
    `${queryClient} void client.invalidateQueries({ queryKey: ["ws", "w"] });`,
    `${queryClient} client.setQueryData(["me"], null);`,
    `${queryClient} client.setQueriesData({ queryKey: ["ws"] }, null);`,
    `${queryClient} client.removeQueries({ queryKey: ["ws"] });`,
    `${queryClient} void client.resetQueries();`,
    `${queryClient} void client?.invalidateQueries();`,
    `${queryClient} void client["setQueryData"](["me"], null);`,
    `${queryClient} const { invalidateQueries } = client; void invalidateQueries;`,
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
    'const payload = { toolCallId: "call", toolName: "search", tool_use_id: "call" }; void payload;',
    'declare const tool: { callId?: string; name?: string }; void tool.callId; void tool.name;',
    'import { normalizeRunEvent } from "@baton/core"; void normalizeRunEvent;',
    `${queryClient} void client.fetchQuery({}); void client.getQueryData(["me"]); void client.cancelQueries();`,
    'import { invalidateIssueReviewState } from "@baton/core"; void invalidateIssueReviewState;',
  ],
};

test("raw run event dialect fields stay readable outside packages/views", async () => {
  const [result] = await eslint.lintText(
    'declare const payload: Record<string, unknown>; void payload.toolCallId; void payload.assistantMessageEvent;',
    { filePath: "packages/core/runs/example.ts" },
  );
  assert.deepEqual(result.messages, []);
});

test("view tests and @baton/core may mutate the QueryClient", async () => {
  const source = `${queryClient} void client.invalidateQueries(); void client.setQueryData(["me"], null);`;
  for (const filePath of ["packages/views/nested/example.test.tsx", "packages/views/nested/example.test.ts",
    "packages/core/workspace/example.ts"]) {
    const [result] = await eslint.lintText(source, { filePath });
    assert.deepEqual(result.messages, [], filePath);
  }
});

test("view cache mutations report baton/no-view-cache-mutation", async () => {
  const [result] = await eslint.lintText(`${queryClient} void client.invalidateQueries();`,
    { filePath: "packages/views/issues/example.tsx" });
  assert.deepEqual(result.messages.map(({ ruleId }) => ruleId), ["baton/no-view-cache-mutation"]);
});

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

const cjkSources = [
  'export const label = "中文";',
  'export const label = `任务 ${1}`;',
  "export const label = '待办';",
  'export const item = { title: "小队" };',
  'export const element = <p>私密对话</p>;',
  'export const element = <button aria-label="关闭" />;',
];

for (const filePath of ["packages/ui/components/example.tsx", "packages/views/issues/example.tsx",
  "packages/views/shared/example.tsx", "apps/web/app/example.tsx"]) {
  for (const source of cjkSources) {
    test(`rejects Chinese copy ${source} in ${filePath}`, async () => {
      const [result] = await eslint.lintText(source, { filePath });
      assert.equal(result.fatalErrorCount, 0, JSON.stringify(result.messages));
      assert.deepEqual(result.messages.map(({ ruleId }) => ruleId), ["baton/no-cjk-outside-i18n"]);
    });
  }
}

test("Chinese copy is allowed in the catalog, tests, @baton/core, comments and regexes", async () => {
  const cases = [
    ["packages/views/i18n/catalog/example.ts", 'export const messages = { title: "任务" } as const;'],
    ["packages/views/i18n/index.ts", 'export const title = "任务";'],
    ["packages/views/issues/example.test.tsx", 'export const element = <p>任务</p>;'],
    ["apps/web/platform/example.test.ts", 'export const title = "任务";'],
    ["packages/core/chats/example.ts", 'export const intent = /建个任务/u; export const word = "任务";'],
    ["packages/views/issues/example.tsx", '// 任务\nexport const split = /[\\s,，、]+/u; export const tasks = /任务/u;'],
    ["packages/views/labels/example.ts", 'export const separator = "、";'],
  ];
  for (const [filePath, source] of cases) {
    const [result] = await eslint.lintText(source, { filePath });
    assert.deepEqual(result.messages, [], filePath);
  }
});

const sharedViewImports = {
  forbidden: [
    'import "../issues/issue-display";',
    'import { AppShell } from "../layout/app-shell"; void AppShell;',
    'export * from "../chats/chat-composer";',
    'export { SquadsPage } from "../squads/squads-page";',
    'void import("../settings/settings-controls");',
    'import "../index";',
    'import "..";',
    'import "@baton/views";',
    'import "@baton/views/issues/issue-display";',
    'import "../test-support";',
  ],
  allowed: [
    'import "./sibling";',
    'import "../shared/markdown";',
    'import "../platform/navigation";',
    'import "../i18n";',
    'import "../i18n/catalog/common";',
    'import "@baton/views/i18n";',
    'import "@baton/core"; import "@baton/ui"; import "react";',
  ],
};

for (const layer of ["shared", "platform"]) {
  for (const source of sharedViewImports.forbidden) {
    test(`rejects ${source} in views/${layer}`, async () => {
      const [result] = await eslint.lintText(source, { filePath: `packages/views/${layer}/example.ts` });
      assert.equal(result.fatalErrorCount, 0, JSON.stringify(result.messages));
      assert.ok(result.messages.some(({ ruleId, severity }) => severity === 2 && ruleId === "baton/shared-view-boundaries"),
        JSON.stringify(result.messages));
    });
  }
  for (const source of sharedViewImports.allowed) {
    test(`allows ${source} in views/${layer}`, async () => {
      const [result] = await eslint.lintText(source, { filePath: `packages/views/${layer}/example.ts` });
      assert.deepEqual(result.messages, []);
    });
  }
}

test("features and shared-layer tests may import feature modules", async () => {
  for (const [filePath, source] of [
    ["packages/views/issues/example.ts", 'import "../layout/app-shell"; import "../shared/markdown";'],
    ["packages/views/platform/example.test.tsx", 'import "../issues/issue-page"; import "../layout/app-shell";'],
    ["packages/views/shared/example.test.ts", 'import "../chats/chat-composer";'],
  ]) {
    const [result] = await eslint.lintText(source, { filePath });
    assert.deepEqual(result.messages, [], filePath);
  }
});
