import { dirname, relative, resolve, sep } from "node:path";
import eslint from "@eslint/js";
import tseslint from "typescript-eslint";

const packageRestrictions = {
  editor: ["react", "react-dom", "next", "@baton/core", "@baton/ui", "@baton/views"],
  core: ["@baton/editor", "react-dom", "next", "@baton/ui", "@baton/views"],
  ui: ["@baton/editor", "@baton/core", "@baton/views"],
  views: ["next"],
};

function stringValue(node) {
  if (node?.type === "Literal" && typeof node.value === "string") {
    return node.value;
  }
  if (node?.type === "TemplateLiteral" && node.expressions.length === 0) {
    return node.quasis[0].value.cooked;
  }
}

const isParentPath = (path) => path === ".." || path.startsWith("../") || path.startsWith(`..${sep}`);

const packageImports = {
  meta: { schema: [{ enum: Object.keys(packageRestrictions) }] },
  create(context) {
    const [pkg] = context.options;
    const root = resolve(import.meta.dirname, "packages", pkg);
    const folder = dirname(context.filename);

    function check(source) {
      const specifier = stringValue(source);
      if (specifier === undefined) return;
      const restricted = packageRestrictions[pkg].some((name) =>
        specifier === name || specifier.startsWith(`${name}/`));
      const isRelative = specifier === "." || specifier.startsWith("./") || isParentPath(specifier);
      const escapes = isRelative && isParentPath(relative(root, resolve(folder, specifier)));
      if (restricted || escapes) {
        context.report({ node: source, message: "Import {{specifier}} is restricted in {{pkg}}.",
          data: { specifier, pkg } });
      }
    }

    return {
      ImportDeclaration: (node) => check(node.source),
      ExportNamedDeclaration: (node) => check(node.source),
      ExportAllDeclaration: (node) => check(node.source),
      ImportExpression: (node) => check(node.source),
      TSExternalModuleReference: (node) => check(node.expression),
      TSImportType: (node) => check(node.source),
    };
  },
};

const globalObjects = new Set(["window", "globalThis", "self", "global"]);
const storage = ["localStorage", "sessionStorage"];

function propertyName(node, computed) {
  return !computed && node.type === "Identifier" ? node.name : stringValue(node);
}

function isGlobalObject(node) {
  return node?.type === "Identifier" && globalObjects.has(node.name);
}

function isPlatformObject(node, name) {
  return (node?.type === "Identifier" && node.name === name)
    || (node?.type === "MemberExpression" && isGlobalObject(node.object)
      && propertyName(node.property, node.computed) === name);
}

/** Reports reads of `object.property` (member access or destructuring) that `isRestricted` rejects. */
function accessRule(isRestricted, message) {
  return {
    create(context) {
      function check(node, object, property) {
        if (isRestricted(object, property)) context.report({ node, message, data: { property } });
      }

      function checkPattern(pattern, object) {
        if (pattern.type !== "ObjectPattern") return;
        for (const property of pattern.properties) {
          if (property.type === "Property") {
            check(property, object, propertyName(property.key, property.computed));
          }
        }
      }

      return {
        MemberExpression: (node) => check(node, node.object, propertyName(node.property, node.computed)),
        VariableDeclarator: (node) => checkPattern(node.id, node.init),
        AssignmentExpression: (node) => checkPattern(node.left, node.right),
      };
    },
  };
}

const platformAccess = accessRule((object, property) =>
  (storage.includes(property) && isGlobalObject(object))
    || (property === "cookie" && isPlatformObject(object, "document"))
    || (property === "env" && isPlatformObject(object, "process")),
"Platform access to {{property}} is handled by the application.");

const clipboardAccess = accessRule((object, property) =>
  property === "clipboard" && isPlatformObject(object, "navigator"),
"Clipboard access goes through useCopy or CopyButton from @baton/ui.");

// Engine dialect fields. Adapters in server/pkg/agent translate them into the canonical RunEvent contract and
// migration 037_normalize_run_events rewrote every stored row, so no frontend code, fixture, or test may name them.
const runEventDialectFields = new Set(["assistantMessageEvent", "toolCallId", "tool_use_id", "toolName"]);

const runEventDialect = {
  create(context) {
    const check = (node, key, computed) => {
      const property = propertyName(key, computed);
      if (runEventDialectFields.has(property)) {
        context.report({ node, data: { property },
          message: "{{property}} is an engine dialect field; use the canonical RunEvent payload (callId, name) instead." });
      }
    };
    return {
      MemberExpression: (node) => check(node, node.property, node.computed),
      // Object literal keys and destructuring patterns, including parameters.
      Property: (node) => check(node, node.key, node.computed),
      TSPropertySignature: (node) => check(node, node.key, node.computed),
    };
  },
};

// HTTP request validation failures have one wire code, "validation"; the old alias must not come back.
const legacyValidationCode = "validation_error";

const noLegacyValidationCode = {
  create(context) {
    const report = (node) => context.report({ node,
      message: `"${legacyValidationCode}" was merged into the single "validation" error code.` });
    return {
      Literal: (node) => { if (node.value === legacyValidationCode) report(node); },
      TemplateElement: (node) => { if (node.value.cooked === legacyValidationCode) report(node); },
    };
  },
};

// QueryClient writes whose entity rules live in @baton/core cache helpers and mutation hooks.
const cacheMutationMethods = new Set(["invalidateQueries", "setQueryData", "setQueriesData", "removeQueries", "resetQueries"]);

const viewCacheMutation = accessRule((_object, property) => cacheMutationMethods.has(property),
"{{property}} belongs in @baton/core: call its cache helper or mutation hook instead of mutating the QueryClient in a view.");

// User-facing Chinese copy lives in the views catalog; this sees strings, templates and JSX text, not comments or regexes.
const hanScript = /\p{Script=Han}/u;

const noCjkOutsideI18n = {
  create(context) {
    const report = (node) => context.report({ node,
      message: "Move Chinese copy into packages/views/i18n/catalog and render it with t()." });
    return {
      Literal: (node) => { if (typeof node.value === "string" && hanScript.test(node.value)) report(node); },
      TemplateElement: (node) => { if (hanScript.test(node.value.cooked ?? node.value.raw)) report(node); },
      JSXText: (node) => { if (hanScript.test(node.value)) report(node); },
    };
  },
};

// Semantic color tokens live in packages/ui/styles/tokens.css (see DESIGN.md); raw Tailwind gray/chromatic scales bypass light/dark theme tokens.
const rawPaletteCore = /^!?(?:bg|text|border(?:-[trblxyse])?|ring(?:-offset)?|inset-ring|outline|fill|stroke|from|via|to|decoration|divide|placeholder|caret|accent|(?:inset-|drop-)?shadow)-(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-(?:50|100|200|300|400|500|600|700|800|900|950)(?:\/(?:\d+(?:\.\d+)?|\[[^\]]+\]))?!?$/u;

function stripTailwindVariants(token) {
  let depth = 0;
  let start = 0;
  for (let i = 0; i < token.length; i++) {
    const ch = token[i];
    if (ch === "[") depth++;
    else if (ch === "]" && depth > 0) depth--;
    else if (ch === ":" && depth === 0) start = i + 1;
  }
  return token.slice(start);
}

const noRawTailwindPalette = {
  create(context) {
    const check = (node, value) => {
      if (typeof value !== "string") return;
      for (const token of value.split(/\s+/u)) {
        if (token && rawPaletteCore.test(stripTailwindVariants(token))) {
          context.report({
            node,
            data: { token },
            message: 'Raw Tailwind palette class "{{token}}" bypasses semantic design tokens; use packages/ui/styles/tokens.css (see DESIGN.md).',
          });
        }
      }
    };
    return {
      Literal: (node) => check(node, node.value),
      TemplateElement: (node) => check(node, node.value.cooked ?? node.value.raw),
    };
  },
};

const viewsRoot = resolve(import.meta.dirname, "packages/views");
// Layers every feature builds on, lowest first. A layer may import itself and the layers below it,
// but never a layer above it, a feature module, or the package barrel.
const sharedViewLayers = ["i18n", "platform", "shared"];

const sharedViewBoundaries = {
  create(context) {
    const folder = dirname(context.filename);
    const [own] = relative(viewsRoot, context.filename).split(/[\\/]/u);
    const ownRank = sharedViewLayers.indexOf(own);

    function check(source) {
      const specifier = stringValue(source);
      if (specifier === undefined) return;
      const selfImport = specifier === "@baton/views" || specifier.startsWith("@baton/views/");
      const isRelative = specifier === "." || specifier.startsWith("./") || isParentPath(specifier);
      if (!selfImport && !isRelative) return;
      const target = selfImport ? specifier.slice("@baton/views/".length) : relative(viewsRoot, resolve(folder, specifier));
      if (!selfImport && isParentPath(target)) return;
      const [top] = target.split(/[\\/]/u);
      const rank = sharedViewLayers.indexOf(top);
      if (rank < 0) {
        context.report({ node: source, data: { specifier },
          message: "Shared view layers must not import the feature module {{specifier}}; move the code into shared/ instead." });
      } else if (rank > ownRank) {
        context.report({ node: source, data: { specifier, own, top },
          message: "views/{{own}} must not import {{specifier}} from the higher views/{{top}} layer (i18n < platform < shared)." });
      }
    }

    return {
      ImportDeclaration: (node) => check(node.source),
      ExportNamedDeclaration: (node) => check(node.source),
      ExportAllDeclaration: (node) => check(node.source),
      ImportExpression: (node) => check(node.source),
      TSImportType: (node) => check(node.source),
    };
  },
};

export default tseslint.config(
  { ignores: ["**/dist/**", "**/dist-electron/**", "**/release/**", "**/.next/**", "**/.turbo/**", "**/coverage/**"] },
  eslint.configs.recommended,
  ...tseslint.configs.recommended,
  { plugins: { baton: { rules: {
    "package-imports": packageImports, "platform-access": platformAccess, "clipboard-access": clipboardAccess,
    "no-raw-run-event-dialect": runEventDialect, "no-view-cache-mutation": viewCacheMutation,
    "no-cjk-outside-i18n": noCjkOutsideI18n, "shared-view-boundaries": sharedViewBoundaries,
    "no-legacy-validation-code": noLegacyValidationCode, "no-raw-tailwind-palette": noRawTailwindPalette,
  } } } },
  ...Object.keys(packageRestrictions).map((pkg) => ({
    files: [`packages/${pkg}/**/*.{js,jsx,mjs,cjs,ts,tsx,mts,cts}`],
    rules: { "baton/package-imports": ["error", pkg] },
  })),
  {
    files: ["packages/core/**/*.{js,jsx,mjs,cjs,ts,tsx,mts,cts}"],
    rules: {
      "no-restricted-globals": ["error", ...storage],
      "baton/platform-access": "error",
    },
  },
  {
    files: ["packages/views/**/*.{js,jsx,mjs,cjs,ts,tsx,mts,cts}"],
    rules: { "baton/clipboard-access": "error" },
  },
  {
    files: ["packages/core/**/*.{ts,tsx}", "packages/views/**/*.{ts,tsx}"],
    rules: { "baton/no-raw-run-event-dialect": "error" },
  },
  {
    files: [
      "packages/**/*.{js,jsx,mjs,cjs,ts,tsx,mts,cts}",
      "apps/web/**/*.{js,jsx,mjs,cjs,ts,tsx,mts,cts}",
      "apps/desktop/**/*.{js,jsx,mjs,cjs,ts,tsx,mts,cts}",
    ],
    rules: { "baton/no-legacy-validation-code": "error" },
  },
  {
    files: ["packages/views/**/*.{ts,tsx}"],
    ignores: ["**/*.test.{ts,tsx}"],
    rules: { "baton/no-view-cache-mutation": "error" },
  },
  {
    files: [
      "packages/ui/**/*.{ts,tsx}",
      "packages/views/**/*.{ts,tsx}",
      "apps/web/**/*.{ts,tsx}",
      "apps/desktop/src/**/*.{ts,tsx}",
    ],
    ignores: ["packages/views/i18n/**", "**/*.test.{ts,tsx}"],
    rules: { "baton/no-cjk-outside-i18n": "error" },
  },
  {
    files: [
      "packages/ui/**/*.{ts,tsx}",
      "packages/views/**/*.{ts,tsx}",
      "apps/web/**/*.{ts,tsx}",
      "apps/desktop/src/**/*.{ts,tsx}",
    ],
    rules: { "baton/no-raw-tailwind-palette": "error" },
  },
  {
    files: sharedViewLayers.map((layer) => `packages/views/${layer}/**/*.{ts,tsx}`),
    ignores: ["**/*.test.{ts,tsx}"],
    rules: { "baton/shared-view-boundaries": "error" },
  },
);
