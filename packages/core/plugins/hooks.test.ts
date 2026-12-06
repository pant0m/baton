// @vitest-environment node
import { expect, test } from "vitest";
import { GitPluginPreviewSchema, PluginTemplateSchema, summarizePluginHooks } from "../index";

test("separates commands that will run from instruction text", () => {
  const summary = summarizePluginHooks({ hooks: {
    PreComplete: [{ matcher: "*", hooks: [
      { type: "command", name: "Lint", command: "npm run lint" },
      { type: "check", name: "tests", description: "Run unit tests" },
      { type: "check", command: "go test ./..." },
    ] }],
    Stop: [{ type: "prompt", prompt: "Confirm the changelog is updated." }],
  } });
  expect(summary.commands).toEqual([
    { event: "PreComplete", name: "Lint", command: "npm run lint" },
    { event: "PreComplete", name: "", command: "go test ./..." },
  ]);
  expect(summary.instructions).toEqual([
    { event: "PreComplete", text: "Run unit tests", requiresCheck: true },
    { event: "Stop", text: "Confirm the changelog is updated.", requiresCheck: false },
  ]);
});

test("ignores malformed hook files", () => {
  for (const value of [{}, { hooks: [] }, { Stop: "nope" }, { Stop: [1, null, { hooks: "x" }] }]) {
    expect(summarizePluginHooks(value)).toEqual({ commands: [], instructions: [] });
  }
});

test("templates and Git previews keep their hooks for the install preview", () => {
  const hooks = { hooks: { PreComplete: [{ type: "check", name: "tests" }] } };
  expect(PluginTemplateSchema.parse({ name: "gate", hooks_json: hooks }).hooksJson).toEqual(hooks);
  expect(PluginTemplateSchema.parse({ name: "plain" }).hooksJson).toEqual({});
  expect(GitPluginPreviewSchema.parse({ hooks_json: hooks }).hooksJson).toEqual(hooks);
  expect(GitPluginPreviewSchema.parse({}).hooksJson).toEqual({});
});
