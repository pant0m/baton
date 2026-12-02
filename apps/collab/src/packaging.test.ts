import { readFileSync } from "node:fs";
import { expect, test } from "vitest";

test("local collaboration checkpoints are excluded from build and source contexts", () => {
  for (const [path, pattern] of [
    [".gitignore", ".baton-collab/"],
    [".dockerignore", "**/.baton-collab/"],
  ]) {
    const rules = readFileSync(
      new URL("../../../" + path, import.meta.url),
      "utf8",
    );
    expect(rules.split(/\r?\n/), path).toContain(pattern);
  }
});
