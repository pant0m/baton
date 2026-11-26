import eslint from "@eslint/js";
import tseslint from "typescript-eslint";

const coreRestrictedImports = [
  "react-dom",
  "next",
  "@baton/ui",
  "@baton/views",
];

export default tseslint.config(
  { ignores: ["**/dist/**", "**/.next/**", "**/.turbo/**", "**/coverage/**"] },
  eslint.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["packages/core/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-imports": ["error", {
        paths: coreRestrictedImports,
        patterns: ["next/*"],
      }],
      "no-restricted-globals": ["error", "localStorage", "sessionStorage"],
      "no-restricted-properties": ["error", {
        object: "document",
        property: "cookie",
        message: "Browser cookies are handled by apps/web.",
      }],
      "no-restricted-syntax": ["error", {
        selector: "MemberExpression[object.name='process'][property.name='env']",
        message: "Environment access is handled by the application.",
      }],
    },
  },
  {
    files: ["packages/ui/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-imports": ["error", {
        paths: ["@baton/core", "@baton/views"],
      }],
    },
  },
  {
    files: ["packages/views/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-imports": ["error", {
        paths: ["next"],
        patterns: ["next/*"],
      }],
    },
  },
);
