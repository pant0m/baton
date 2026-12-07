import { expect, test, vi } from "vitest";
import {
  AgentFallbackRouteSchema,
  AgentSchema,
  AgentSmokeTestResultSchema,
  AgentWorkloadListSchema,
  AgentWorkloadSchema,
  FallbackRouteErrorSchema,
  agentBody,
  createApiClient,
} from "../index";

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

test("tool call details default to everyone, keep unknown settings visible, and send explicit changes", () => {
  expect(AgentSchema.parse(baseAgent).toolDetailsVisibility).toBe("everyone");
  expect(AgentSchema.parse({ ...baseAgent, tool_details_visibility: "restricted" }).toolDetailsVisibility).toBe("restricted");
  expect(AgentSchema.parse({ ...baseAgent, tool_details_visibility: "creator_only" }).toolDetailsVisibility).toBe("unknown");
  expect(agentBody({ toolDetailsVisibility: "restricted" }).tool_details_visibility).toBe("restricted");
  expect(JSON.parse(JSON.stringify(agentBody({ name: "Renamed" })))).not.toHaveProperty("tool_details_visibility");
});

test("agent visibility defaults to workspace and sends explicit private settings", () => {
  expect(AgentSchema.parse(baseAgent).visibility).toBe("workspace");
  const shared = ["df00a9c3-bd87-46e6-9a1e-93a069c37be7"];
  expect(AgentSchema.parse({ ...baseAgent, visibility: "members", shared_user_ids: shared })).toMatchObject({ visibility: "members", sharedUserIds: shared });
  expect(AgentSchema.parse({ ...baseAgent, visibility: "members" }).sharedUserIds).toBeUndefined();
  expect(AgentSchema.safeParse({ ...baseAgent, shared_user_ids: ["invalid"] }).success).toBe(false);
  expect(AgentSchema.parse({ ...baseAgent, visibility: "private" }).visibility).toBe("private");
  expect(AgentSchema.parse({ ...baseAgent, visibility: "future" }).visibility).toBe("unknown");
  expect(agentBody({ visibility: "private" }).visibility).toBe("private");
});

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
    conversationStarters: [{ label: "Quick Audit", prompt: "Inspect open blockers" }],
  })).toMatchObject({
    name: "Guardrailed Agent",
    max_run_tokens: 50_000,
    max_run_cost_usd: 1.5,
    doom_loop_protection: false,
    conversation_starters: [{ label: "Quick Audit", prompt: "Inspect open blockers" }],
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
    lastRunChatId: null,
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
    lastRunChatId: null,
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
      lastRunChatId: null,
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

  expect(AgentWorkloadSchema.parse({
    agent_id: "agent-health",
    online: true,
    queued: 0,
    running: 0,
    run_count: 5,
    last_active_at: now,
    machine_name: "macbook-pro",
    cli_kind: "claude",
    configured_model: "claude-sonnet-4-5",
    last_run_id: "run-99",
    last_run_chat_id: "chat-99",
    last_run_status: "failed",
    last_run_failure_kind: "quota_exceeded",
    last_run_failure_message: "Rate limit reached",
    last_run_finished_at: now,
  })).toEqual({
    agentId: "agent-health",
    online: true,
    queued: 0,
    running: 0,
    runCount: 5,
    lastActiveAt: now,
    lastRunChatId: "chat-99",
    machineName: "macbook-pro",
    cliKind: "claude",
    configuredModel: "claude-sonnet-4-5",
    lastRunId: "run-99",
    lastRunStatus: "failed",
    lastRunFailureKind: "quota_exceeded",
    lastRunFailureMessage: "Rate limit reached",
    lastRunFinishedAt: now,
  });
});

test("AgentSmokeTestResultSchema and smokeTestAgent endpoint parse chatId and runId", async () => {
  expect(AgentSmokeTestResultSchema.parse({ chat_id: "chat-smoke", run_id: "run-smoke" })).toEqual({
    chatId: "chat-smoke",
    runId: "run-smoke",
  });

  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(
    Response.json({ chat_id: "chat-smoke", run_id: "run-smoke" }, { status: 201 }),
  );
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "ws-1", getCsrfToken: () => "csrf" });
  const result = await api.smokeTestAgent("agent/1");
  expect(result).toEqual({ chatId: "chat-smoke", runId: "run-smoke" });
  expect(fetch.mock.calls[0]?.[0]).toBe("https://baton.test/api/agents/agent%2F1/smoke-test");
  expect(fetch.mock.calls[0]?.[1]?.method).toBe("POST");
});

test("AgentSchema and AgentFallbackRouteSchema parse fallback routes with unknown error fallback and serialize snake_case", async () => {
  expect(AgentSchema.parse(baseAgent).fallbackRoutes).toEqual([]);
  expect(AgentSchema.parse({ ...baseAgent, fallback_routes: null }).fallbackRoutes).toEqual([]);

  expect(FallbackRouteErrorSchema.parse("quota_exceeded")).toBe("quota_exceeded");
  expect(FallbackRouteErrorSchema.parse("future_error")).toBe("unknown");

  const parsedRoute = AgentFallbackRouteSchema.parse({
    runtime_id: "rt-backup",
    model: "gpt-5.4",
    thinking_level: "future_level",
    on_errors: ["quota_exceeded", "auth_failed", "future_reason"],
  });
  expect(parsedRoute).toEqual({
    runtimeId: "rt-backup",
    model: "gpt-5.4",
    thinkingLevel: "unknown",
    onErrors: ["quota_exceeded", "auth_failed", "unknown"],
  });

  const agentWithRoutes = AgentSchema.parse({
    ...baseAgent,
    fallback_routes: [{
      runtime_id: "rt-backup",
      model: "claude-haiku-4-5",
      thinking_level: "low",
      on_errors: ["quota_exceeded", "runtime_offline"],
    }],
  });
  expect(agentWithRoutes.fallbackRoutes).toEqual([{
    runtimeId: "rt-backup",
    model: "claude-haiku-4-5",
    thinkingLevel: "low",
    onErrors: ["quota_exceeded", "runtime_offline"],
  }]);

  expect(agentBody({
    name: "Routed Agent",
    fallbackRoutes: [{
      runtimeId: "rt-backup",
      model: "gpt-5.4",
      thinkingLevel: "medium",
      onErrors: ["quota_exceeded", "transient"],
    }],
  })).toMatchObject({
    name: "Routed Agent",
    fallback_routes: [{
      runtime_id: "rt-backup",
      model: "gpt-5.4",
      thinking_level: "medium",
      on_errors: ["quota_exceeded", "transient"],
    }],
  });

  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(Response.json({
    ...baseAgent,
    fallback_routes: [{
      runtime_id: "rt-backup",
      model: "gpt-5.4",
      thinking_level: "",
      on_errors: ["heartbeat_expired"],
    }],
  }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "ws-1", getCsrfToken: () => "csrf" });
  const updated = await api.updateAgent("agent-1", {
    fallbackRoutes: [{ runtimeId: "rt-backup", model: "gpt-5.4", onErrors: ["heartbeat_expired"] }],
  });
  expect(updated.fallbackRoutes).toEqual([{
    runtimeId: "rt-backup",
    model: "gpt-5.4",
    thinkingLevel: "",
    onErrors: ["heartbeat_expired"],
  }]);
  expect(JSON.parse(String(fetch.mock.calls[0]?.[1]?.body))).toEqual({
    fallback_routes: [{
      runtime_id: "rt-backup",
      model: "gpt-5.4",
      thinking_level: "",
      on_errors: ["heartbeat_expired"],
    }],
  });
});

test("fallback routes keep the model triggers and read a trigger from a newer server as unknown", () => {
  const parsed = AgentSchema.parse({
    ...baseAgent,
    fallback_routes: [{ runtime_id: "rt-backup", model: "grok-4.7", on_errors: ["model_unavailable", "thinking_level_unsupported", "future_failure"] }],
  });
  expect(parsed.fallbackRoutes[0]?.onErrors).toEqual(["model_unavailable", "thinking_level_unsupported", "unknown"]);
});

test("AgentSchema exposes optional built-in instructions", () => {
  expect(AgentSchema.parse({ ...baseAgent, builtin_instructions: "x" }).builtinInstructions).toBe("x");
  expect(AgentSchema.parse(baseAgent).builtinInstructions).toBeUndefined();
});

test("agent heartbeats preserve bindings and tolerate older or unknown statuses", () => {
  for (const status of ["online", "offline", "unbound"]) {
    expect(AgentSchema.parse({ ...baseAgent, runtime_status: status })).toMatchObject({ runtimeId: "rt-1", runtimeStatus: status });
  }
  expect(AgentSchema.parse(baseAgent).runtimeStatus).toBeUndefined();
  expect(AgentSchema.parse({ ...baseAgent, runtime_status: null }).runtimeStatus).toBeUndefined();
  expect(AgentSchema.parse({ ...baseAgent, runtime_status: "future" }).runtimeStatus).toBe("unknown");
});
