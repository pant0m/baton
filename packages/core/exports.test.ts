import { readFileSync } from "node:fs";
import { expect, test } from "vitest";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");

test("package.json exports match every domain re-exported from index.ts", () => {
  const index = read("./index.ts");
  const { exports } = JSON.parse(read("./package.json")) as { exports: Record<string, string> };

  const reexported = [...index.matchAll(/^export \* from "\.\/([^"/]+)\/index";$/gm)].map(([, name]) => name);
  const declared = Object.keys(exports).filter((key) => key !== ".").map((key) => key.slice("./".length));

  expect(reexported.length).toBeGreaterThan(0);
  expect(new Set(reexported).size).toBe(reexported.length);
  expect([...declared].sort()).toEqual([...reexported].sort());
  expect(exports["."]).toBe("./index.ts");
  for (const name of reexported) expect(exports[`./${name}`]).toBe(`./${name}/index.ts`);
});
