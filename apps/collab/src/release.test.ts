import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
test("release includes the standalone Node bundle in its checksum manifest", () => {
  const script = readFileSync(
    new URL("../../../scripts/build-release.mjs", import.meta.url),
    "utf8",
  );
  expect(script).toContain("baton-collab.cjs");
  expect(script).toContain("sha256File(collabAsset)");
});
