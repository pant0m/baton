import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative, resolve, sep } from "node:path";
import { test } from "node:test";
import { ESLint } from "eslint";
import ts from "typescript";

const eslint = new ESLint();
const isParentPath = (path) => path === ".." || path.startsWith(`..${sep}`);

const queryClient = "declare const client: Record<string, (...args: unknown[]) => Promise<void>>;";

const forbidden = {
  editor: [
    'import "react";',
    'import "react-dom/client";',
    'import("next/navigation");',
    'import "@baton/core";',
    'import "@baton/ui";',
    'import "@baton/views";',
  ],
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
    'declare const payload: Record<string, unknown>; void payload.toolCallId;',
    'export const event = { kind: "tool_start", payload: { toolCallId: "call" } };',
    'export const code = "validation_error";',
  ],
  ui: [
    'import "@baton/core/api";',
    'import "@baton/views/settings";',
    'import "../../core/api";',
    'import("@baton/core/api");',
    'export const code = `validation_error`;',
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
    'export const payload = { toolCallId: "call" };',
    'export const payload = { "tool_use_id": "call" };',
    'export const payload = { ["toolName"]: "search" };',
    'export const payload = { type: "message_update", assistantMessageEvent: { delta: "x" } };',
    'export const read = ({ toolName }: { toolName: string }) => toolName;',
    'export type Payload = { toolCallId: string };',
    'export const code = "validation_error";',
    'export const isValidation = (code: string) => code === "validation_error";',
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
    'export const payload = { callId: "call", name: "search", args: {}, isError: false };',
    'export const code = "validation"; export const message = "validation_error is gone";',
    'declare const tool: { callId?: string; name?: string }; void tool.callId; void tool.name;',
    'import { normalizeRunEvent } from "@baton/core"; void normalizeRunEvent;',
    `${queryClient} void client.fetchQuery({}); void client.getQueryData(["me"]); void client.cancelQueries();`,
    'import { invalidateIssueReviewState } from "@baton/core"; void invalidateIssueReviewState;',
  ],
};

test("run event dialect fields are rejected in @baton/core and @baton/views sources and tests", async () => {
  const source = 'export const event = { payload: { toolCallId: "c", toolName: "n" } }; void event.payload.toolCallId;';
  for (const filePath of ["packages/core/runs/event-log.ts", "packages/core/runs/event-log.test.ts",
    "packages/views/runs/example.test.tsx", "packages/views/chats/example.tsx"]) {
    const [result] = await eslint.lintText(source, { filePath });
    assert.deepEqual(result.messages.map(({ ruleId }) => ruleId), Array(3).fill("baton/no-raw-run-event-dialect"), filePath);
  }
});

test("engine fakes outside the frontend packages may emit dialect fields", async () => {
  const [result] = await eslint.lintText('export const frame = { toolCallId: "c", toolName: "n" };',
    { filePath: "e2e/support/example.mjs" });
  assert.deepEqual(result.messages, []);
});

test("the legacy validation_error code is rejected in every package, test, and the web app", async () => {
  for (const filePath of ["packages/core/api/example.test.ts", "packages/views/shared/example.test.ts",
    "packages/ui/components/example.tsx", "apps/web/app/example.ts"]) {
    const [result] = await eslint.lintText('export const codes = ["validation_error", `validation_error`];', { filePath });
    assert.deepEqual(result.messages.map(({ ruleId }) => ruleId), Array(2).fill("baton/no-legacy-validation-code"), filePath);
  }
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

test("raw Tailwind palette classes are rejected across UI, views, web, and desktop sources and tests", async () => {
  const source = [
    "declare const active: boolean;",
    'export const a = <div className="rounded-panel border border-zinc-800 bg-zinc-950 text-sky-400/80" />;',
    'export const b = `px-2 ${active ? "dark:hover:bg-emerald-500/15" : "has-[:checked]:ring-offset-gray-900!"}`;',
    'export const c = "!text-red-500 border-x-slate-200/[0.4]";',
  ].join("\n");
  for (const filePath of [
    "packages/ui/components/example.tsx",
    "packages/views/issues/example.tsx",
    "packages/views/issues/example.test.tsx",
    "apps/web/app/example.tsx",
    "apps/desktop/src/example.tsx",
  ]) {
    const [result] = await eslint.lintText(source, { filePath });
    assert.equal(result.fatalErrorCount, 0, JSON.stringify(result.messages));
    assert.deepEqual(result.messages.map(({ ruleId }) => ruleId), Array(7).fill("baton/no-raw-tailwind-palette"), filePath);
  }
});

test("semantic design tokens, physical white/black utilities, and non-UI packages pass baton/no-raw-tailwind-palette", async () => {
  const cases = [
    [
      "packages/views/issues/example.tsx",
      'export const view = <div className="rounded-panel border border-divider bg-surface-subtle text-ink hover:bg-action-hover ring-black/5 dark:ring-white/10" />;',
    ],
    [
      "packages/ui/components/example.tsx",
      'export const badge = <span className="bg-danger-surface text-danger-ink ring-info-ink/15 bg-online text-error bg-chart/85" />;',
    ],
    [
      "packages/views/docs/example.tsx",
      'export const link = "https://example.com/bg-red-500"; // bg-zinc-950 in comment is ignored',
    ],
    [
      "packages/core/agents/example.ts",
      'export const note = "bg-zinc-950";',
    ],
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
    'export type Issue = import("../issues/issue-display").IssueDisplay;',
    'export type Page = typeof import("../squads/squads-page");',
    'import "../index";',
    'import "..";',
    'import "@baton/views";',
    'import "@baton/views/issues/issue-display";',
    'export type Views = typeof import("@baton/views");',
    'import "../test-support";',
  ],
  allowed: [
    'import "./sibling";',
    'import "../i18n";',
    'import "../i18n/catalog/common";',
    'import "@baton/views/i18n";',
    'export type Key = import("../i18n").MessageKey;',
    'import "@baton/core"; import "@baton/ui"; import "react";',
  ],
};

// Lowest first: each layer may import itself and the layers below it.
const sharedViewLayers = ["i18n", "platform", "shared"];
const layerImports = {
  i18n: ['import "../i18n/format";', 'export type T = import("../i18n/catalog/common").Messages;'],
  platform: ['import "../platform/navigation";', 'export type N = import("../platform/navigation").Navigation;'],
  shared: ['import "../shared/markdown";', 'export type M = import("../shared/markdown").MarkdownProps;'],
};

async function sharedViewMessages(layer, source) {
  const [result] = await eslint.lintText(source, { filePath: `packages/views/${layer}/example.ts` });
  assert.equal(result.fatalErrorCount, 0, JSON.stringify(result.messages));
  return result.messages;
}

for (const [rank, layer] of sharedViewLayers.entries()) {
  for (const source of sharedViewImports.forbidden) {
    test(`rejects ${source} in views/${layer}`, async () => {
      const messages = await sharedViewMessages(layer, source);
      assert.ok(messages.some(({ ruleId, severity }) => severity === 2 && ruleId === "baton/shared-view-boundaries"),
        JSON.stringify(messages));
    });
  }
  for (const source of sharedViewImports.allowed) {
    test(`allows ${source} in views/${layer}`, async () => {
      assert.deepEqual(await sharedViewMessages(layer, source), []);
    });
  }
  for (const [other, sources] of Object.entries(layerImports)) {
    const allowedDirection = sharedViewLayers.indexOf(other) <= rank;
    for (const source of sources) {
      test(`${allowedDirection ? "allows" : "rejects"} ${source} in views/${layer}`, async () => {
        const messages = await sharedViewMessages(layer, source);
        if (allowedDirection) assert.deepEqual(messages, []);
        else assert.deepEqual(messages.map(({ ruleId }) => ruleId), ["baton/shared-view-boundaries"]);
      });
    }
  }
}

test("TSImportType sources are checked by baton/package-imports", async () => {
  for (const [filePath, source] of [
    ["packages/core/nested/example.ts", 'export type Settings = import("@baton/views/settings").Settings;'],
    ["packages/ui/nested/example.ts", 'export type Api = typeof import("@baton/core/api");'],
  ]) {
    const [result] = await eslint.lintText(source, { filePath });
    assert.deepEqual(result.messages.map(({ ruleId }) => ruleId), ["baton/package-imports"], filePath);
  }
});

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

// The real import graph: every non-test module in packages/{core,ui,views}, with relative and @baton/* imports
// (static, dynamic, re-exports and `import("…")` types) resolved to files. Lint rules keep layers apart; this keeps
// the whole graph acyclic, both between files and between packages/views feature folders.
const packagesRoot = join(import.meta.dirname, "..", "packages");
const graphPackages = ["core", "ui", "views"];
const isTestModule = (name) => /\.test\.tsx?$|(?:^|-)test-support\.tsx?$/u.test(name);

function sourceFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return entry.name === "node_modules" ? [] : sourceFiles(path);
    return /\.tsx?$/u.test(entry.name) && !entry.name.endsWith(".d.ts") && !isTestModule(entry.name) ? [path] : [];
  });
}

function importGraph() {
  const files = new Set(graphPackages.flatMap((pkg) => sourceFiles(join(packagesRoot, pkg))));
  const aliases = new Map(graphPackages.flatMap((pkg) => {
    const { exports } = JSON.parse(readFileSync(join(packagesRoot, pkg, "package.json"), "utf8"));
    return Object.entries(exports).map(([key, target]) =>
      [`@baton/${pkg}${key.slice(1)}`, join(packagesRoot, pkg, target)]);
  }));
  const resolveModule = (from, specifier) => {
    if (aliases.has(specifier)) return aliases.get(specifier);
    if (!specifier.startsWith(".")) return undefined;
    const base = resolve(dirname(from), specifier);
    return [base, `${base}.ts`, `${base}.tsx`, join(base, "index.ts"), join(base, "index.tsx")].find((path) => files.has(path));
  };
  return new Map([...files].map((file) => {
    const { importedFiles } = ts.preProcessFile(readFileSync(file, "utf8"), true, true);
    const targets = importedFiles.map(({ fileName }) => resolveModule(file, fileName)).filter((path) => files.has(path));
    return [file, new Set(targets)];
  }));
}

/** Tarjan's strongly connected components; every component with more than one node (or a self-edge) is a cycle. */
function cycles(graph) {
  const index = new Map(), low = new Map(), stack = [], onStack = new Set(), found = [];
  const visit = (node) => {
    index.set(node, index.size); low.set(node, index.get(node)); stack.push(node); onStack.add(node);
    for (const next of graph.get(node) ?? []) {
      if (!index.has(next)) { visit(next); low.set(node, Math.min(low.get(node), low.get(next))); }
      else if (onStack.has(next)) low.set(node, Math.min(low.get(node), index.get(next)));
    }
    if (low.get(node) !== index.get(node)) return;
    const component = [];
    let member;
    do { member = stack.pop(); onStack.delete(member); component.push(member); } while (member !== node);
    if (component.length > 1 || graph.get(node)?.has(node)) found.push(component.sort());
  };
  for (const node of graph.keys()) if (!index.has(node)) visit(node);
  return found;
}

test("cycle detection reports file and folder cycles", () => {
  const graph = new Map([["a", new Set(["b"])], ["b", new Set(["c"])], ["c", new Set(["a"])], ["d", new Set(["d"])], ["e", new Set()]]);
  assert.deepEqual(cycles(graph), [["a", "b", "c"], ["d"]]);
});

test("packages/core, ui and views have no circular file imports", () => {
  const graph = importGraph();
  assert.ok(graph.size > 200, `only ${graph.size} modules found`);
  const found = cycles(graph).map((cycle) => cycle.map((file) => relative(packagesRoot, file)));
  assert.deepEqual(found, []);
});

test("packages/views feature folders have no circular imports", () => {
  const viewsDir = join(packagesRoot, "views");
  const folderOf = (file) => {
    const parts = relative(viewsDir, file).split(sep);
    return parts.length > 1 && !isParentPath(parts[0]) ? parts[0] : undefined;
  };
  const folders = new Map();
  const edges = new Map();
  for (const [file, targets] of importGraph()) {
    const from = folderOf(file);
    if (!from) continue;
    folders.set(from, folders.get(from) ?? new Set());
    for (const target of targets) {
      const to = folderOf(target);
      if (!to || to === from) continue;
      folders.get(from).add(to);
      edges.set(`${from} -> ${to}`, `${relative(viewsDir, file)} -> ${relative(viewsDir, target)}`);
    }
  }
  assert.ok(folders.size > 10, `only ${folders.size} view folders found`);
  const found = cycles(folders).map((cycle) => ({ folders: cycle,
    imports: [...edges].filter(([edge]) => cycle.includes(edge.split(" -> ")[0]) && cycle.includes(edge.split(" -> ")[1]))
      .map(([, example]) => example) }));
  assert.deepEqual(found, []);
});
