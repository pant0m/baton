import { expect, test } from "vitest";
import { modelThinkingLevels, thinkingOptions } from "./agent-display";

const list = {
  defaultModel: "claude-opus-5-5",
  models: [
    { id: "opus", provider: "anthropic", modelId: "claude-opus-5-5", name: "Opus 5.5", thinkingLevels: ["low", "medium", "high", "xhigh", "max"] },
    { id: "claude-mythos-5-2", provider: "anthropic", modelId: "claude-mythos-5-2", name: "Mythos 5.2", thinkingLevels: ["low", "high"] },
    { id: "haiku", provider: "anthropic", modelId: "claude-haiku-4-5", name: "Haiku 4.5", thinkingLevels: [] },
  ],
};

test("the selected model, or the runtime default for an empty model, decides the thinking levels", () => {
  expect(modelThinkingLevels(list, " claude-mythos-5-2 ")).toEqual(["low", "high"]);
  expect(modelThinkingLevels(list, "")).toEqual(["low", "medium", "high", "xhigh", "max"]);
  expect(modelThinkingLevels(list, "claude-opus-5-5")).toEqual(["low", "medium", "high", "xhigh", "max"]);
  expect(modelThinkingLevels(list, "haiku")).toEqual([]);
  expect(modelThinkingLevels(list, "typed/model")).toEqual([]);
  expect(modelThinkingLevels(undefined, "opus")).toEqual([]);
});

test("thinking options keep the default and the saved level, and every level when the model does not say", () => {
  expect(thinkingOptions([], "")).toEqual(["", "off", "minimal", "low", "medium", "high", "xhigh", "max"]);
  expect(thinkingOptions(["high", "low", "future"], "")).toEqual(["", "low", "high"]);
  expect(thinkingOptions(["low", "high"], "max")).toEqual(["", "low", "high", "max"]);
  expect(thinkingOptions(["low", "high"], "unknown")).toEqual(["", "low", "high"]);
});
