import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, it } from "node:test";
import { DEFAULT_MAX_CONCURRENCY, defaultDesktopConfig, loadPersistedConfig } from "./desktop-config.ts";

describe("desktop executor concurrency", () => {
  let dir = "";
  let file = "";
  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), "baton-desktop-config-"));
    file = join(dir, "desktop-config.json");
  });
  afterEach(() => {
    rmSync(dir, { recursive: true, force: true });
  });

  it("starts a new installation at the per-CLI default of 6", () => {
    assert.equal(DEFAULT_MAX_CONCURRENCY, 6);
    assert.equal(defaultDesktopConfig().maxConcurrency, 6);
    assert.equal(loadPersistedConfig(file).maxConcurrency, 6);
  });

  it("applies the default to a saved file that never stored a value", () => {
    writeFileSync(file, JSON.stringify({ machineName: "build-01" }));
    assert.equal(loadPersistedConfig(file).maxConcurrency, 6);
  });

  it("keeps the value an existing installation saved", () => {
    for (const saved of [2, 1, 16, 4]) {
      writeFileSync(file, JSON.stringify({ maxConcurrency: saved }));
      assert.equal(loadPersistedConfig(file).maxConcurrency, saved);
    }
  });

  it("clamps a saved value into 1 to 16", () => {
    writeFileSync(file, JSON.stringify({ maxConcurrency: 40 }));
    assert.equal(loadPersistedConfig(file).maxConcurrency, 16);
  });
});
