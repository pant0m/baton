import { describe, expect, test } from "vitest";
import {
  createOnboardingGuideStore,
  evaluateOnboardingProgress,
  ONBOARDING_GUIDE_STORAGE_KEY,
} from "./onboarding-guide-store";
import { createMemoryStorage } from "./storage";

describe("evaluateOnboardingProgress", () => {
  test("recommends runtime first when nothing is configured", () => {
    expect(evaluateOnboardingProgress({ hasAgentTask: false })).toEqual({
      runtimeDone: false,
      hasOnlineRuntime: false,
      agentDone: false,
      taskDone: false,
      completedCount: 0,
      allDone: false,
      recommendedStep: "runtime",
    });
  });

  test("distinguishes offline vs online runtimes and advances recommendation to agent", () => {
    expect(evaluateOnboardingProgress({
      runtimes: [{ online: false }],
      agents: [{ archivedAt: "2026-11-28T00:00:00Z" }],
      hasAgentTask: false,
    })).toEqual({
      runtimeDone: true,
      hasOnlineRuntime: false,
      agentDone: false,
      taskDone: false,
      completedCount: 1,
      allDone: false,
      recommendedStep: "agent",
    });

    expect(evaluateOnboardingProgress({
      runtimes: [{ online: false }, { online: true }],
      agents: [],
      hasAgentTask: false,
    })).toEqual({
      runtimeDone: true,
      hasOnlineRuntime: true,
      agentDone: false,
      taskDone: false,
      completedCount: 1,
      allDone: false,
      recommendedStep: "agent",
    });
  });

  test("advances recommendation to task once an active agent exists and marks allDone when all three complete", () => {
    expect(evaluateOnboardingProgress({
      runtimes: [{ online: true }],
      agents: [{ archivedAt: null }],
      hasAgentTask: false,
    })).toEqual({
      runtimeDone: true,
      hasOnlineRuntime: true,
      agentDone: true,
      taskDone: false,
      completedCount: 2,
      allDone: false,
      recommendedStep: "task",
    });

    expect(evaluateOnboardingProgress({
      runtimes: [{ online: true }],
      agents: [{ archivedAt: null }],
      hasAgentTask: true,
    })).toEqual({
      runtimeDone: true,
      hasOnlineRuntime: true,
      agentDone: true,
      taskDone: true,
      completedCount: 3,
      allDone: true,
      recommendedStep: "task",
    });
  });

  test("keeps recommending missing earlier steps even if a task already has an agent assignee", () => {
    expect(evaluateOnboardingProgress({
      runtimes: [],
      agents: [{ archivedAt: null }],
      hasAgentTask: true,
    })).toEqual({
      runtimeDone: false,
      hasOnlineRuntime: false,
      agentDone: true,
      taskDone: true,
      completedCount: 2,
      allDone: false,
      recommendedStep: "runtime",
    });
  });
});

describe("createOnboardingGuideStore", () => {
  test("isolates dismiss, collapse, and reopen state per workspace and persists across instances", () => {
    const storage = createMemoryStorage();
    const first = createOnboardingGuideStore(storage);

    expect(first.getState().dismissed).toEqual({});
    expect(first.getState().collapsed).toEqual({});

    first.getState().setCollapsed("ws-1", true);
    first.getState().dismiss("ws-1");
    first.getState().setCollapsed("ws-2", true);

    expect(first.getState().dismissed).toEqual({ "ws-1": true });
    expect(first.getState().collapsed).toEqual({ "ws-1": true, "ws-2": true });

    const second = createOnboardingGuideStore(storage);
    expect(second.getState().dismissed).toEqual({ "ws-1": true });
    expect(second.getState().collapsed).toEqual({ "ws-1": true, "ws-2": true });

    second.getState().reopen("ws-1");
    expect(second.getState().dismissed["ws-1"]).toBe(false);
    expect(second.getState().collapsed["ws-1"]).toBe(false);
    expect(second.getState().collapsed["ws-2"]).toBe(true);

    second.getState().setCollapsed("ws-1", true);
    second.getState().dismiss("ws-1");
    second.getState().reset("ws-1");
    expect(second.getState().dismissed["ws-1"]).toBe(false);
    expect(second.getState().collapsed["ws-1"]).toBeUndefined();
    expect(second.getState().collapsed["ws-2"]).toBe(true);
  });

  test("recovers cleanly from malformed or non-boolean persisted payloads", () => {
    const corrupt = createMemoryStorage();
    corrupt.setItem(ONBOARDING_GUIDE_STORAGE_KEY, "{not-valid-json");
    const fromCorrupt = createOnboardingGuideStore(corrupt);
    expect(fromCorrupt.getState().dismissed).toEqual({});
    expect(fromCorrupt.getState().collapsed).toEqual({});

    const mixed = createMemoryStorage();
    mixed.setItem(ONBOARDING_GUIDE_STORAGE_KEY, JSON.stringify({
      state: {
        dismissed: { "ws-ok": true, "ws-bad": "yes", "": true },
        collapsed: ["not-an-object"],
      },
      version: 0,
    }));
    const fromMixed = createOnboardingGuideStore(mixed);
    expect(fromMixed.getState().dismissed).toEqual({ "ws-ok": true });
    expect(fromMixed.getState().collapsed).toEqual({});
  });
});
