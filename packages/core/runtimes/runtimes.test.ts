// @vitest-environment node
import { MutationObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  CLI_KINDS,
  cliKindLabel,
  cliKindTone,
  createApiClient,
  createRuntimeProfileBody,
  DeleteRuntimeProfileResultSchema,
  deriveRuntimeProfileSlug,
  isKnownCliKind,
  isProfileCliKind,
  isValidRuntimeProfileSlug,
  KNOWN_CLI_KINDS,
  parseRuntimeProfileResponse,
  RuntimeProfileListSchema,
  RuntimeModelListSchema,
  RuntimeProfileSchema,
  runtimeProfilesQueryOptions,
  RuntimeSchema,
  updateRuntimeProfileBody,
  updateRuntimeSharingBody,
  useCreateRuntimeProfile,
  useDeleteRuntimeProfile,
  useRenameRuntimeMachineMutation,
  useRuntimeProfiles,
  useUpdateRuntimeProfile,
  useUpdateRuntimeSharingMutation,
  workKeys,
} from "../index";

const now = "2026-12-01T12:00:00Z";
const ws = "11111111-1111-4111-8111-111111111111";

const wireProfile = {
  id: "prof-id-1",
  workspace_id: ws,
  created_by: "user-1",
  machine_id: "machine-1",
  name: "Claude Gateway Wrapper",
  slug: "claude-gateway",
  runtime_key: "prof_claude-gateway",
  protocol_family: "claude",
  command_path: "/usr/local/bin/claude-wrapper",
  fixed_args: ["--profile", "prod"],
  env_keys: ["ANTHROPIC_BASE_URL", "API_TIMEOUT_MS"],
  description: "Enterprise Bedrock proxy wrapper",
  enabled: true,
  created_at: now,
  updated_at: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@tanstack/react-query")>();
  return {
    ...actual,
    useQueryClient: () => client,
    useQuery: (options: ConstructorParameters<typeof QueryObserver>[1]) => {
      const observer = new actual.QueryObserver(client, options);
      return observer.getCurrentResult();
    },
    useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
      mutateAsync: new actual.MutationObserver(client, options).mutate,
    }),
  };
});

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("CLI_KINDS has all 34 engines in exact order with exact labels and profile helpers", () => {
  const expected: Array<[string, string, string]> = [
    ["pi", "Pi", "info"],
    ["claude", "Claude Code", "warning"],
    ["codex", "Codex", "success"],
    ["grok", "Grok", "accent"],
    ["praisonai", "PraisonAI", "danger"],
    ["opencode", "OpenCode", "accent"],
    ["gemini", "Gemini CLI", "info"],
    ["cursor_cli", "Cursor CLI", "accent"],
    ["qwen", "Qwen Code", "success"],
    ["copilot", "GitHub Copilot", "info"],
    ["cline", "Cline", "warning"],
    ["amp", "Amp", "danger"],
    ["kiro", "Kiro CLI", "accent"],
    ["antigravity", "Antigravity", "info"],
    ["kimi", "Kimi Code", "info"],
    ["traecli", "Trae CLI", "accent"],
    ["qoder", "Qoder CLI", "success"],
    ["qoderclicn", "Qoder CLI CN", "success"],
    ["codebuddy", "CodeBuddy", "info"],
    ["codearts", "CodeArts", "warning"],
    ["deveco", "DevEco Code", "warning"],
    ["zcode", "ZCode", "accent"],
    ["mcode", "MiniMax Code", "danger"],
    ["dsh", "DeepSeek CLI", "info"],
    ["qwenpaw", "QwenPaw", "success"],
    ["omp", "Oh-My-Pi", "info"],
    ["hermes", "Hermes", "accent"],
    ["openclaw", "OpenClaw", "warning"],
    ["zeroclaw", "ZeroClaw", "warning"],
    ["droid", "Factory Droid", "danger"],
    ["devin", "Devin CLI", "accent"],
    ["reasonix", "Reasonix", "info"],
    ["dim", "Dim CLI", "success"],
    ["muse", "Muse Code", "accent"],
  ];

  expect(KNOWN_CLI_KINDS).toEqual(expected.map(([kind]) => kind));
  for (const [kind, label, tone] of expected) {
    expect(isKnownCliKind(kind)).toBe(true);
    expect(CLI_KINDS[kind as keyof typeof CLI_KINDS]).toEqual({ kind, label, tone });
    expect(cliKindLabel(kind)).toBe(label);
    expect(cliKindTone(kind)).toBe(tone);
  }

  const parsed = RuntimeProfileSchema.parse(wireProfile);
  expect(isProfileCliKind("prof_claude-gateway")).toBe(true);
  expect(cliKindLabel("prof_claude-gateway", [parsed])).toBe("Claude Gateway Wrapper");
  expect(cliKindTone("prof_claude-gateway", [parsed])).toBe("warning");
});

test("runtime profile schemas, slug helpers, and body builders map snake_case wire fields cleanly", () => {
  const parsed = RuntimeProfileSchema.parse(wireProfile);
  expect(parsed).toEqual({
    id: "prof-id-1",
    workspaceId: ws,
    createdBy: "user-1",
    machineId: "machine-1",
    name: "Claude Gateway Wrapper",
    slug: "claude-gateway",
    runtimeKey: "prof_claude-gateway",
    protocolFamily: "claude",
    commandPath: "/usr/local/bin/claude-wrapper",
    fixedArgs: ["--profile", "prod"],
    envKeys: ["ANTHROPIC_BASE_URL", "API_TIMEOUT_MS"],
    description: "Enterprise Bedrock proxy wrapper",
    enabled: true,
    createdAt: now,
    updatedAt: now,
  });

  expect(RuntimeProfileListSchema.parse({})).toEqual({ profiles: [] });
  expect(parseRuntimeProfileResponse({ profile: wireProfile })).toEqual(parsed);
  expect(parseRuntimeProfileResponse(wireProfile)).toEqual(parsed);
  expect(DeleteRuntimeProfileResultSchema.parse({ deleted: true })).toEqual({ deleted: true });

  expect(deriveRuntimeProfileSlug("  My Claude Wrapper!  ")).toBe("my-claude-wrapper");
  expect(isValidRuntimeProfileSlug("my-claude_wrapper1")).toBe(true);
  expect(isValidRuntimeProfileSlug("-bad-slug")).toBe(false);
  expect(isValidRuntimeProfileSlug("")).toBe(false);

  expect(createRuntimeProfileBody({
    name: "Claude Gateway",
    slug: "claude-gateway",
    protocolFamily: "claude",
    commandPath: "/usr/local/bin/claude-wrapper",
    fixedArgs: ["--fast"],
    envOverrides: { API_KEY: "secret" },
    machineId: "machine-1",
    description: "Desc",
    enabled: true,
  })).toEqual({
    name: "Claude Gateway",
    slug: "claude-gateway",
    protocol_family: "claude",
    command_path: "/usr/local/bin/claude-wrapper",
    fixed_args: ["--fast"],
    env_overrides: { API_KEY: "secret" },
    machine_id: "machine-1",
    description: "Desc",
    enabled: true,
  });

  expect(updateRuntimeProfileBody({
    name: "Updated Name",
    enabled: false,
  })).toEqual({
    name: "Updated Name",
    enabled: false,
  });
});

test("runtime profile API client, hooks, and realtime sync invalidate caches cleanly", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/runtime-profiles") && method === "GET") {
      return Response.json({ profiles: [wireProfile] });
    }
    if (url.endsWith("/api/runtime-profiles") && method === "POST") {
      return Response.json({ profile: wireProfile }, { status: 201 });
    }
    if (url.endsWith("/api/runtime-profiles/prof-id-1") && method === "PATCH") {
      return Response.json({ ...wireProfile, enabled: false });
    }
    if (url.endsWith("/api/runtime-profiles/prof-id-1") && method === "DELETE") {
      return Response.json({ deleted: true });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(runtimeProfilesQueryOptions(api, ws))).resolves.toMatchObject({
    profiles: [{ id: "prof-id-1", runtimeKey: "prof_claude-gateway" }],
  });
  expect(useRuntimeProfiles(api, ws).data?.profiles).toHaveLength(1);

  client.setQueryData(workKeys.runtimeProfiles(ws), { profiles: [] });
  client.setQueryData(workKeys.runtimes(ws), { runtimes: [] });

  await useCreateRuntimeProfile(api, ws).mutateAsync({
    name: "Claude Gateway Wrapper",
    slug: "claude-gateway",
    protocolFamily: "claude",
    commandPath: "/usr/local/bin/claude-wrapper",
    fixedArgs: ["--profile", "prod"],
    envOverrides: { ANTHROPIC_BASE_URL: "https://gateway.internal" },
    machineId: "machine-1",
    description: "Enterprise Bedrock proxy wrapper",
    enabled: true,
  });

  expect(calls.find(call => call.method === "POST")).toEqual({
    url: "https://baton.test/api/runtime-profiles",
    method: "POST",
    body: {
      name: "Claude Gateway Wrapper",
      slug: "claude-gateway",
      protocol_family: "claude",
      command_path: "/usr/local/bin/claude-wrapper",
      fixed_args: ["--profile", "prod"],
      env_overrides: { ANTHROPIC_BASE_URL: "https://gateway.internal" },
      machine_id: "machine-1",
      description: "Enterprise Bedrock proxy wrapper",
      enabled: true,
    },
  });
  expect(client.getQueryState(workKeys.runtimeProfiles(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.runtimes(ws))?.isInvalidated).toBe(true);

  const updated = await useUpdateRuntimeProfile(api, ws).mutateAsync({
    id: "prof-id-1",
    input: { enabled: false },
  });
  expect(updated.enabled).toBe(false);
  expect(calls.find(call => call.method === "PATCH")).toEqual({
    url: "https://baton.test/api/runtime-profiles/prof-id-1",
    method: "PATCH",
    body: { enabled: false },
  });

  const deleted = await useDeleteRuntimeProfile(api, ws).mutateAsync("prof-id-1");
  expect(deleted).toEqual({ deleted: true });
  expect(calls.find(call => call.method === "DELETE")).toMatchObject({
    url: "https://baton.test/api/runtime-profiles/prof-id-1",
    method: "DELETE",
  });

  // Reset invalidation flags and verify realtime runtime_profile:changed invalidates caches
  client.setQueryData(workKeys.runtimeProfiles(ws), { profiles: [] });
  client.setQueryData(workKeys.runtimes(ws), { runtimes: [] });
  applyRealtimeEvents(client, ws, [
    {
      type: "runtime_profile:changed",
      workspace_id: ws,
      actor: null,
      payload: { id: "prof-id-1" },
    },
  ]);
  expect(client.getQueryState(workKeys.runtimeProfiles(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.runtimes(ws))?.isInvalidated).toBe(true);
});

const wireRuntime = {
  id: "rt-1", workspace_id: ws, owner_user_id: "user-1", machine_id: "machine-1", machine_name: "Build box",
  cli_kind: "claude", cli_version: "2.1.0", max_concurrency: 4, boot_id: "boot-1", generation: 1,
  last_heartbeat_at: now, created_at: now, updated_at: now, online: true,
};

test("runtime sharing fields default for older servers and unknown modes stay unknown", () => {
  expect(RuntimeSchema.parse(wireRuntime)).toMatchObject({
    machineName: "Build box", reportedMachineName: "Build box", sharingMode: "workspace", sharedUserIds: [],
  });
  expect(RuntimeSchema.parse({
    ...wireRuntime, reported_machine_name: "mbp.local", sharing_mode: "members", shared_user_ids: ["user-2"],
  })).toMatchObject({ machineName: "Build box", reportedMachineName: "mbp.local", sharingMode: "members", sharedUserIds: ["user-2"] });
  expect(RuntimeSchema.parse({ ...wireRuntime, sharing_mode: "team" }).sharingMode).toBe("unknown");
  expect(() => RuntimeSchema.parse({ ...wireRuntime, shared_user_ids: "user-2" })).toThrow();

  expect(updateRuntimeSharingBody({ sharingMode: "members", sharedUserIds: ["user-2"] }))
    .toEqual({ sharing_mode: "members", shared_user_ids: ["user-2"] });
  expect(updateRuntimeSharingBody({ sharingMode: "private", sharedUserIds: ["user-2"] }))
    .toEqual({ sharing_mode: "private", shared_user_ids: [] });
});

test("renaming or sharing a machine writes the machine route and refreshes the runtime list", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const method = init?.method ?? "GET";
    calls.push({ url: String(input), method, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    return Response.json({ runtimes: [{ ...wireRuntime, machine_name: "Team box", sharing_mode: "private", shared_user_ids: [] }] });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  client.setQueryData(workKeys.runtimes(ws), { runtimes: [] });
  const renamed = await useRenameRuntimeMachineMutation(api, ws).mutateAsync({ runtimeId: "rt-1", machineName: "Team box" });
  expect(renamed.runtimes[0]).toMatchObject({ machineName: "Team box", sharingMode: "private" });
  expect(client.getQueryState(workKeys.runtimes(ws))?.isInvalidated).toBe(true);

  client.setQueryData(workKeys.runtimes(ws), { runtimes: [] });
  await useUpdateRuntimeSharingMutation(api, ws).mutateAsync({
    runtimeId: "rt-1", input: { sharingMode: "members", sharedUserIds: ["user-2", "user-3"] },
  });
  expect(client.getQueryState(workKeys.runtimes(ws))?.isInvalidated).toBe(true);
  expect(calls).toEqual([
    { url: "https://baton.test/api/runtimes/rt-1", method: "PATCH", body: { machine_name: "Team box" } },
    { url: "https://baton.test/api/runtimes/rt-1/sharing", method: "PUT", body: { sharing_mode: "members", shared_user_ids: ["user-2", "user-3"] } },
  ]);
});

test("runtime models carry the thinking levels a model accepts, empty when the server does not say", () => {
  expect(RuntimeModelListSchema.parse({
    default_model: "claude-opus-5-5",
    models: [
      { id: "opus", provider: "anthropic", model_id: "claude-opus-5-5", name: "Opus 5.5", thinking_levels: ["low", "high", "future"] },
      { id: "older", thinking_levels: null },
      { id: "odd", thinking_levels: "high" },
      { id: "oldest" },
    ],
  })).toEqual({
    defaultModel: "claude-opus-5-5",
    models: [
      { id: "opus", provider: "anthropic", modelId: "claude-opus-5-5", name: "Opus 5.5", thinkingLevels: ["low", "high", "future"] },
      { id: "older", provider: "", modelId: "", name: "", thinkingLevels: [] },
      { id: "odd", provider: "", modelId: "", name: "", thinkingLevels: [] },
      { id: "oldest", provider: "", modelId: "", name: "", thinkingLevels: [] },
    ],
    unavailable: [],
  });
});

test("models the CLI cannot run stay apart from the usable ones, and an older executor may omit them", () => {
  expect(RuntimeModelListSchema.parse({
    models: [{ id: "opus" }],
    unavailable: [
      { id: "claude-fable-5-2", name: "Fable 5.2", reason: "Requires a newer version of Claude Code" },
      { id: "claude-odd" },
    ],
  })).toMatchObject({
    models: [{ id: "opus" }],
    unavailable: [
      { id: "claude-fable-5-2", name: "Fable 5.2", reason: "Requires a newer version of Claude Code" },
      { id: "claude-odd", name: "", reason: "" },
    ],
  });
  expect(RuntimeModelListSchema.parse({ models: [] }).unavailable).toEqual([]);
  expect(RuntimeModelListSchema.parse({ models: [], unavailable: null }).unavailable).toEqual([]);
  expect(RuntimeModelListSchema.parse({ models: [], unavailable: "claude-fable-5-2" }).unavailable).toEqual([]);
});
