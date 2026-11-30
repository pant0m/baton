import { expect, test, vi } from "vitest";
import { AgentSchema, AgentWorkloadListSchema, AgentWorkloadSchema, agentBody, createApiClient } from "../index";

const now = "2026-11-29T18:00:00Z";
const baseAgent = {
  id: "agent-1",
  workspace_id: "ws-1",
  runtime_id: "rt-1",
  name: "Guardrailed Agent",
  description: "Executes safely",
  instructions: "Verify before committing.",
  model: "claude-sonnet-4-5",
  thinking_level: "high",
  env_var_keys: ["API_KEY"],
  custom_args: ["--strict"],
  max_concurrency: 2,
  archived_at: null,
  created_by: "user-1",
  created_at: now,
  updated_at: now,
};

test("AgentSchema applies safe defaults when guardrail wire fields are omitted or null", () => {
  const omitted = AgentSchema.parse(baseAgent);
  expect(omitted.maxRunTokens).toBeNull();
  expect(omitted.maxRunCostUsd).toBeNull();
  expect(omitted.doomLoopProtection).toBe(true);

  const explicitNulls = AgentSchema.parse({
    ...baseAgent,
    max_run_tokens: null,
    max_run_cost_usd: null,
    doom_loop_protection: null,
  });
  expect(explicitNulls.maxRunTokens).toBeNull();
  expect(explicitNulls.maxRunCostUsd).toBeNull();
  expect(explicitNulls.doomLoopProtection).toBe(true);

  const configured = AgentSchema.parse({
    ...baseAgent,
    max_run_tokens: 120_000,
    max_run_cost_usd: 2.75,
    doom_loop_protection: false,
  });
  expect(configured.maxRunTokens).toBe(120_000);
  expect(configured.maxRunCostUsd).toBe(2.75);
  expect(configured.doomLoopProtection).toBe(false);
});

test("agentBody and create/update endpoints serialize snake_case guardrail fields", async () => {
  expect(agentBody({
    name: "Guardrailed Agent",
    maxRunTokens: 50_000,
    maxRunCostUsd: 1.5,
    doomLoopProtection: false,
  })).toMatchObject({
    name: "Guardrailed Agent",
    max_run_tokens: 50_000,
    max_run_cost_usd: 1.5,
    doom_loop_protection: false,
  });

  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({
      ...baseAgent,
      max_run_tokens: 50_000,
      max_run_cost_usd: 1.5,
      doom_loop_protection: false,
    }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({
      ...baseAgent,
      max_run_tokens: null,
      max_run_cost_usd: null,
      doom_loop_protection: true,
    }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "ws-1", getCsrfToken: () => "csrf" });

  const created = await api.createAgent({
    name: "Guardrailed Agent",
    maxRunTokens: 50_000,
    maxRunCostUsd: 1.5,
    doomLoopProtection: false,
    autoBindDefaults: false,
  });
  expect(created).toMatchObject({
    maxRunTokens: 50_000,
    maxRunCostUsd: 1.5,
    doomLoopProtection: false,
  });
  expect(JSON.parse(String(fetch.mock.calls[0]?.[1]?.body))).toEqual({
    name: "Guardrailed Agent",
    max_run_tokens: 50_000,
    max_run_cost_usd: 1.5,
    doom_loop_protection: false,
    auto_bind_defaults: false,
  });

  const updated = await api.updateAgent("agent-1", {
    maxRunTokens: null,
    maxRunCostUsd: null,
    doomLoopProtection: true,
  });
  expect(updated).toMatchObject({
    maxRunTokens: null,
    maxRunCostUsd: null,
    doomLoopProtection: true,
  });
  expect(JSON.parse(String(fetch.mock.calls[1]?.[1]?.body))).toEqual({
    max_run_tokens: null,
    max_run_cost_usd: null,
    doom_loop_protection: true,
  });
});

test("AgentWorkloadSchema parses runCount and lastActiveAt with backwards-compatible defaults", () => {
  expect(AgentWorkloadSchema.parse({
    agent_id: "agent-1",
    online: true,
    queued: 2,
    running: 1,
  })).toEqual({
    agentId: "agent-1",
    online: true,
    queued: 2,
    running: 1,
    runCount: 0,
    lastActiveAt: null,
  });

  expect(AgentWorkloadSchema.parse({
    agent_id: "agent-2",
    online: false,
    queued: 0,
    running: 0,
    run_count: null,
    last_active_at: null,
  })).toEqual({
    agentId: "agent-2",
    online: false,
    queued: 0,
    running: 0,
    runCount: 0,
    lastActiveAt: null,
  });

  expect(AgentWorkloadListSchema.parse({
    agents: [{
      agent_id: "agent-3",
      online: true,
      queued: 1,
      running: 3,
      run_count: 42,
      last_active_at: now,
    }],
  })).toEqual({
    agents: [{
      agentId: "agent-3",
      online: true,
      queued: 1,
      running: 3,
      runCount: 42,
      lastActiveAt: now,
    }],
  });

  expect(() => AgentWorkloadSchema.parse({
    agent_id: "agent-bad",
    online: true,
    queued: 0,
    running: 0,
    run_count: -1,
  })).toThrow();

  expect(() => AgentWorkloadSchema.parse({
    agent_id: "agent-bad-ts",
    online: true,
    queued: 0,
    running: 0,
    last_active_at: "not-a-timestamp",
  })).toThrow();
});
