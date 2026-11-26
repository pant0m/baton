import { dirname, relative, resolve, sep } from "node:path";
import eslint from "@eslint/js";
import tseslint from "typescript-eslint";

const packageRestrictions = {
  core: ["react-dom", "next", "@baton/ui", "@baton/views"],
  ui: ["@baton/core", "@baton/views"],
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

const isParentPath = (path) => path === ".." || path.startsWith(`..${sep}`);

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

const platformAccess = {
  create(context) {
    function check(node, object, property) {
      if ((storage.includes(property) && isGlobalObject(object))
        || (property === "cookie" && isPlatformObject(object, "document"))
        || (property === "env" && isPlatformObject(object, "process"))) {
        context.report({ node, message: "Platform access to {{property}} is handled by the application.",
          data: { property } });
      }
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

export default tseslint.config(
  { ignores: ["**/dist/**", "**/.next/**", "**/.turbo/**", "**/coverage/**"] },
  eslint.configs.recommended,
  ...tseslint.configs.recommended,
  { plugins: { baton: { rules: { "package-imports": packageImports, "platform-access": platformAccess } } } },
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
);
