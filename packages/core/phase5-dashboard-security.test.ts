// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  createApiClient,
  dashboardSummaryQueryOptions,
  DashboardSummarySchema,
  encryptionStatusQueryOptions,
  EncryptionStatusSchema,
  modelPricingQueryOptions,
  ModelPricingSchema,
  paths,
  ProjectListItemSchema,
  projectMembersQueryOptions,
  ProjectMemberSchema,
  ProjectSchema,
  PublicWorkspaceInviteSchema,
  runtimeMetricsQueryOptions,
  RuntimeMetricsSchema,
  workKeys,
  WorkspaceInviteSchema,
  type RealtimeEvent,
} from "./index";

const now = "2026-12-01T12:00:00Z";
const expires = "2026-12-08T12:00:00Z";
const ws = "11111111-1111-4111-8111-111111111111";

test("dashboard summary schema and dashboardSummaryQueryOptions parse totals, daily, leaderboard, and error attribution", async () => {
  expect(paths.dashboard("acme")).toBe("/acme/dashboard");
  expect(paths.settingsSecurity("acme")).toBe("/acme/settings/security");

  const wire = {
    range: "30d" as const,
    totals: {
      run_count: 120,
      completed_runs: 102,
      failed_runs: 14,
      cancelled_runs: 4,
      success_rate_pct: 85,
      duration_ms: 540_000,
      total_tokens: 2_450_000,
      cost_usd: 18.75,
    },
    daily: [
      {
        date: "2026-11-30",
        run_count: 10,
        completed_runs: 9,
        failed_runs: 1,
        duration_ms: 45_000,
        input_tokens: 150_000,
        output_tokens: 50_000,
        total_tokens: 200_000,
        cost_usd: 1.52,
      },
    ],
    leaderboard: [
      {
        agent_id: "agent-1",
        agent_name: "Architect Fox",
        agent_avatar: "preset:animal-fox",
        run_count: 64,
        completed_runs: 60,
        failed_runs: 4,
        success_rate_pct: 93.75,
        avg_duration_ms: 8_400,
        total_tokens: 1_500_000,
        cost_usd: 11.4,
      },
    ],
    errors_by_category: [
      {
        category: "quota_exceeded",
        count: 8,
        share_pct: 57.14,
        latest_at: now,
      },
      {
        category: "verification_failed",
        count: 6,
        share_pct: 42.86,
        latest_at: null,
      },
    ],
    errors_by_agent: [
      {
        agent_id: "agent-1",
        agent_name: "Architect Fox",
        failed_runs: 4,
        top_category: "quota_exceeded",
      },
    ],
  };

  const parsed = DashboardSummarySchema.parse(wire);
  expect(parsed).toEqual({
    range: "30d",
    totals: {
      runCount: 120,
      completedRuns: 102,
      failedRuns: 14,
      cancelledRuns: 4,
      successRatePct: 85,
      durationMs: 540_000,
      totalTokens: 2_450_000,
      costUsd: 18.75,
    },
    daily: [
      {
        date: "2026-11-30",
        runCount: 10,
        completedRuns: 9,
        failedRuns: 1,
        durationMs: 45_000,
        inputTokens: 150_000,
        outputTokens: 50_000,
        totalTokens: 200_000,
        costUsd: 1.52,
      },
    ],
    leaderboard: [
      {
        agentId: "agent-1",
        agentName: "Architect Fox",
        agentAvatar: "preset:animal-fox",
        runCount: 64,
        completedRuns: 60,
        failedRuns: 4,
        successRatePct: 93.75,
        avgDurationMs: 8_400,
        totalTokens: 1_500_000,
        costUsd: 11.4,
      },
    ],
    errorsByCategory: [
      {
        category: "quota_exceeded",
        count: 8,
        sharePct: 57.14,
        latestAt: now,
      },
      {
        category: "verification_failed",
        count: 6,
        sharePct: 42.86,
        latestAt: null,
      },
    ],
    errorsByAgent: [
      {
        agentId: "agent-1",
        agentName: "Architect Fox",
        failedRuns: 4,
        topCategory: "quota_exceeded",
      },
    ],
  });

  const urls: string[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async input => {
    urls.push(String(input));
    return Response.json(wire);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws });
  const client = new QueryClient();

  await client.fetchQuery(dashboardSummaryQueryOptions(api, ws, { range: "7d" }));
  expect(urls[0]).toBe("https://baton.test/api/dashboard/summary?range=7d");

  await client.fetchQuery(dashboardSummaryQueryOptions(api, ws, { range: "90d", projectId: "proj/1" }));
  expect(urls[1]).toBe("https://baton.test/api/dashboard/summary?range=90d&project_id=proj%2F1");
});

test("runtime metrics, rate limits, and custom model pricing parse and serialize wire payloads", async () => {
  const metricsWire = {
    runtime_id: "rt-1",
    machine_id: "mac-studio",
    days: 182,
    daily: [
      {
        date: "2026-12-01",
        run_count: 14,
        completed_runs: 13,
        failed_runs: 1,
        total_tokens: 420_000,
        cost_usd: 3.15,
      },
    ],
    rate_limits: [
      {
        id: "rl-1",
        runtime_id: "rt-1",
        window_kind: "5h",
        utilization_pct: 84.5,
        resets_at: expires,
        detail: "Claude Max 5h window",
        updated_at: now,
      },
    ],
  };

  expect(RuntimeMetricsSchema.parse(metricsWire)).toEqual({
    runtimeId: "rt-1",
    machineId: "mac-studio",
    days: 182,
    daily: [
      {
        date: "2026-12-01",
        runCount: 14,
        completedRuns: 13,
        failedRuns: 1,
        totalTokens: 420_000,
        costUsd: 3.15,
      },
    ],
    rateLimits: [
      {
        id: "rl-1",
        runtimeId: "rt-1",
        windowKind: "5h",
        utilizationPct: 84.5,
        resetsAt: expires,
        detail: "Claude Max 5h window",
        updatedAt: now,
      },
    ],
  });

  const pricingWire = {
    id: "mp-1",
    workspace_id: ws,
    provider: "anthropic",
    model: "claude-sonnet-4-5",
    input_per_1m: 3,
    output_per_1m: 15,
    cache_read_per_1m: 0.3,
    cache_write_per_1m: 3.75,
    updated_by: "user-1",
    created_at: now,
    updated_at: now,
  };

  expect(ModelPricingSchema.parse(pricingWire)).toEqual({
    id: "mp-1",
    workspaceId: ws,
    provider: "anthropic",
    model: "claude-sonnet-4-5",
    inputPer1m: 3,
    outputPer1m: 15,
    cacheReadPer1m: 0.3,
    cacheWritePer1m: 3.75,
    updatedBy: "user-1",
    createdAt: now,
    updatedAt: now,
  });

  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.includes("/metrics") && method === "GET") return Response.json(metricsWire);
    if (url.includes("/rate-limits") && method === "PUT") {
      return Response.json({ rate_limits: metricsWire.rate_limits });
    }
    if (url.endsWith("/api/usage/model-pricing") && method === "GET") {
      return Response.json({ pricings: [pricingWire] });
    }
    if (url.endsWith("/api/usage/model-pricing") && method === "PUT") {
      return Response.json({ pricing: pricingWire });
    }
    if (url.includes("/api/usage/model-pricing/") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    return Response.json({}, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });
  const client = new QueryClient();

  const metrics = await client.fetchQuery(runtimeMetricsQueryOptions(api, ws, "rt/1", { days: 182, scope: "machine" }));
  expect(calls[0]?.url).toBe("https://baton.test/api/runtimes/rt%2F1/metrics?days=182&scope=machine");
  expect(metrics.rateLimits[0]?.windowKind).toBe("5h");

  const updatedLimits = await api.upsertRuntimeRateLimits("rt/1", {
    windows: [{ windowKind: "5h", utilizationPct: 84.5, resetsAt: expires, detail: "Claude Max 5h window" }],
  });
  expect(calls[1]).toEqual({
    url: "https://baton.test/api/runtimes/rt%2F1/rate-limits",
    method: "PUT",
    body: {
      windows: [
        {
          window_kind: "5h",
          utilization_pct: 84.5,
          resets_at: expires,
          detail: "Claude Max 5h window",
        },
      ],
    },
  });
  expect(updatedLimits.rateLimits).toHaveLength(1);

  const pricings = await client.fetchQuery(modelPricingQueryOptions(api, ws));
  expect(pricings.pricings[0]?.model).toBe("claude-sonnet-4-5");

  const savedPricing = await api.upsertModelPricing({
    provider: "anthropic",
    model: "claude-sonnet-4-5",
    inputPer1m: 3,
    outputPer1m: 15,
    cacheReadPer1m: 0.3,
    cacheWritePer1m: 3.75,
  });
  expect(calls[3]).toEqual({
    url: "https://baton.test/api/usage/model-pricing",
    method: "PUT",
    body: {
      provider: "anthropic",
      model: "claude-sonnet-4-5",
      input_per_1m: 3,
      output_per_1m: 15,
      cache_read_per_1m: 0.3,
      cache_write_per_1m: 3.75,
    },
  });
  expect(savedPricing.inputPer1m).toBe(3);

  await api.deleteModelPricing("mp/1");
  expect(calls[4]).toEqual({
    url: "https://baton.test/api/usage/model-pricing/mp%2F1",
    method: "DELETE",
    body: undefined,
  });
});

test("security encryption status, DEK rotation, private project members, and invite max_uses work end-to-end", async () => {
  const encStatusWire = {
    active_key_version: 3,
    active_key_created_at: now,
    last_rotated_at: now,
    retired_key_count: 2,
    encrypted_secret_count: 17,
    reencrypted_count: 17,
  };
  expect(EncryptionStatusSchema.parse(encStatusWire)).toEqual({
    activeKeyVersion: 3,
    activeKeyCreatedAt: now,
    lastRotatedAt: now,
    retiredKeyCount: 2,
    encryptedSecretCount: 17,
    reencryptedCount: 17,
  });

  const baseProjectWire = {
    id: "proj-priv",
    name: "Stealth Initiative",
    icon: "🔒",
    status: "in_progress",
    priority: "high",
    lead: null,
    start_date: null,
    target_date: null,
    workflow_id: "wf-1",
    uses_default: true,
    visibility: "private",
    member_count: 3,
    creator: { type: "member", id: "user-1" },
    created_at: now,
    updated_at: now,
    progress: { done: 1, total: 4, cancelled: 0, percent: 25 },
  };
  expect(ProjectListItemSchema.parse(baseProjectWire)).toMatchObject({
    id: "proj-priv",
    visibility: "private",
    memberCount: 3,
  });
  expect(ProjectSchema.parse({ ...baseProjectWire, description: "Confidential" })).toMatchObject({
    visibility: "private",
    memberCount: 3,
    description: "Confidential",
  });

  const memberWire = {
    project_id: "proj-priv",
    user_id: "user-2",
    role: "member",
    name: "Bob Chen",
    email: "bob@example.com",
    avatar: "preset:animal-shiba",
    added_by: "user-1",
    created_at: now,
  };
  expect(ProjectMemberSchema.parse(memberWire)).toEqual({
    projectId: "proj-priv",
    userId: "user-2",
    role: "member",
    name: "Bob Chen",
    email: "bob@example.com",
    avatar: "preset:animal-shiba",
    addedBy: "user-1",
    createdAt: now,
  });

  const inviteWire = {
    id: "inv-max",
    workspace_id: ws,
    email: "",
    role: "member",
    token_prefix: "bati_lim",
    invited_by: "user-1",
    inviter_name: "Alice",
    max_uses: 10,
    use_count: 4,
    expires_at: expires,
    accepted_by: null,
    accepted_at: null,
    revoked_at: null,
    created_at: now,
  };
  expect(WorkspaceInviteSchema.parse(inviteWire)).toMatchObject({
    id: "inv-max",
    maxUses: 10,
    useCount: 4,
  });
  expect(PublicWorkspaceInviteSchema.parse({
    id: "inv-max",
    workspace_id: ws,
    workspace_name: "Acme",
    workspace_slug: "acme",
    email: "",
    role: "member",
    inviter_name: "Alice",
    status: "pending",
    max_uses: 10,
    use_count: 4,
    expires_at: expires,
  })).toMatchObject({
    maxUses: 10,
    useCount: 4,
  });

  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/security/encryption") && method === "GET") return Response.json(encStatusWire);
    if (url.endsWith("/api/security/rotate-dek") && method === "POST") {
      return Response.json({ ...encStatusWire, active_key_version: 4, retired_key_count: 3 });
    }
    if (url.endsWith("/api/projects") && method === "POST") {
      return Response.json({ ...baseProjectWire, description: "" });
    }
    if (url.endsWith("/api/projects/proj-priv") && method === "PATCH") {
      return Response.json({ ...baseProjectWire, visibility: "workspace", description: "" });
    }
    if (url.endsWith("/api/projects/proj-priv/members") && method === "GET") {
      return Response.json({ members: [memberWire] });
    }
    if (url.endsWith("/api/projects/proj-priv/members") && method === "POST") {
      return Response.json({ member: memberWire });
    }
    if (url.endsWith("/api/projects/proj-priv/members/user%2F2") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/api/workspace/invites") && method === "POST") {
      return Response.json({
        invite: inviteWire,
        invite_url: "https://baton.test/invite/bati_lim",
        email_sent: false,
      });
    }
    return Response.json({}, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });
  const client = new QueryClient();

  const status = await client.fetchQuery(encryptionStatusQueryOptions(api, ws));
  expect(status.activeKeyVersion).toBe(3);

  const rotated = await api.rotateWorkspaceDek();
  expect(rotated.activeKeyVersion).toBe(4);
  expect(calls[1]?.url).toBe("https://baton.test/api/security/rotate-dek");
  expect(calls[1]?.method).toBe("POST");

  await api.createProject({ name: "Stealth Initiative", visibility: "private" });
  expect(calls[2]?.body).toMatchObject({ name: "Stealth Initiative", visibility: "private" });

  await api.updateProject("proj-priv", { visibility: "workspace" });
  expect(calls[3]?.body).toMatchObject({ visibility: "workspace" });

  const members = await client.fetchQuery(projectMembersQueryOptions(api, ws, "proj-priv"));
  expect(members.members[0]?.userId).toBe("user-2");

  const added = await api.addProjectMember("proj-priv", { userId: "user-2", role: "member" });
  expect(added.email).toBe("bob@example.com");
  expect(calls[5]?.body).toEqual({ user_id: "user-2", role: "member" });

  await api.removeProjectMember("proj-priv", "user/2");
  expect(calls[6]?.url).toBe("https://baton.test/api/projects/proj-priv/members/user%2F2");

  const invite = await api.createWorkspaceInvite({ role: "member", expiresInDays: 7, maxUses: 10 });
  expect(calls[7]?.body).toEqual({ email: "", role: "member", expires_in_days: 7, max_uses: 10 });
  expect(invite.invite.maxUses).toBe(10);
});

test("applyRealtimeEvents invalidates projectMembers caches on project:updated for the matching workspace only", () => {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  const projMembers = workKeys.projectMembers(ws, "proj-1");
  const projDetail = workKeys.project(ws, "proj-1");
  const projList = workKeys.projects(ws);
  const otherWsMembers = workKeys.projectMembers("22222222-2222-4222-8222-222222222222", "proj-1");

  for (const key of [projMembers, projDetail, projList, otherWsMembers]) {
    client.setQueryData(key, "cached");
  }

  const events: RealtimeEvent[] = [
    { type: "project:updated", workspace_id: ws, actor: null, payload: { id: "proj-1" } },
  ];
  applyRealtimeEvents(client, ws, events);

  expect(client.getQueryState(projMembers)?.isInvalidated).toBe(true);
  expect(client.getQueryState(projDetail)?.isInvalidated).toBe(true);
  expect(client.getQueryState(projList)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherWsMembers)?.isInvalidated).toBe(false);
});
