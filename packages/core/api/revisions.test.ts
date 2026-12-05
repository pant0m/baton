import { expect, test, vi } from "vitest";
import {
  AgentPromptRevisionListSchema, AgentPromptRevisionSchema, SkillRevisionListSchema, SkillRevisionSchema, createApiClient,
  type ApiClient,
} from "../index";

const now = "2026-12-05T01:00:00.123456Z";
const hash = "a".repeat(64);
const skillRevision = {
  id: "rev-1", revision: 2, source_kind: "rollback", name: "review", description: "Review changes", file_count: 1,
  content_sha256: hash, created_by_type: "agent", created_by_id: "chief", created_at: now,
};
const skillRevisionView = {
  id: "rev-1", revision: 2, sourceKind: "rollback", name: "review", description: "Review changes", fileCount: 1,
  contentSha256: hash, createdByType: "agent", createdById: "chief", createdAt: now,
};
const skillSnapshot = { ...skillRevision, content: "# Review", files: [{ rel_path: "docs/a.md", content: "a" }] };
const skillSnapshotView = { ...skillRevisionView, content: "# Review", files: [{ relPath: "docs/a.md", content: "a" }] };
const skill = {
  id: "s", workspace_id: "ws", name: "review", description: "Review changes", source_kind: "manual", source_url: "",
  source_ref: "", created_by: "owner", created_at: now, updated_at: now, content: "# Review", files: [],
};
const promptRevision = {
  id: "prompt-1", revision: 1, source_kind: "baseline", description: "Plans work", conversation_starter_count: 1,
  content_sha256: hash, created_by_type: "member", created_by_id: "owner", created_at: now,
};
const promptRevisionView = {
  id: "prompt-1", revision: 1, sourceKind: "baseline", description: "Plans work", conversationStarterCount: 1,
  contentSha256: hash, createdByType: "member", createdById: "owner", createdAt: now,
};
const starter = { label: "Plan", prompt: "Plan the release" };
const promptSnapshot = { ...promptRevision, instructions: "Plan first.", conversation_starters: [starter] };
const promptSnapshotView = { ...promptRevisionView, instructions: "Plan first.", conversationStarters: [starter] };
const agent = {
  id: "a", workspace_id: "ws", runtime_id: null, name: "Planner", description: "Plans work", instructions: "Plan first.",
  model: "", thinking_level: "", env_var_keys: [], custom_args: [], max_concurrency: 1, conversation_starters: [starter],
  archived_at: null, created_by: "owner", created_at: now, updated_at: now,
};

test.each<[(api: ApiClient) => Promise<unknown>, string, string, unknown, unknown]>([
  [api => api.listSkillRevisions("a/b"), "GET", "/skills/a%2Fb/revisions",
    { current_sha256: hash, revisions: [skillRevision] }, { currentSha256: hash, revisions: [skillRevisionView] }],
  [api => api.getSkillRevision("s", 2), "GET", "/skills/s/revisions/2", skillSnapshot, skillSnapshotView],
  [api => api.rollbackSkill("s", 2, { workspaceId: "ws" }), "POST", "/skills/s/revisions/2/rollback", skill,
    expect.objectContaining({ id: "s", content: "# Review", files: [] })],
  [api => api.listAgentPromptRevisions("a"), "GET", "/agents/a/prompt-revisions",
    { current_sha256: hash, revisions: [promptRevision] }, { currentSha256: hash, revisions: [promptRevisionView] }],
  [api => api.getAgentPromptRevision("a", 1), "GET", "/agents/a/prompt-revisions/1", promptSnapshot, promptSnapshotView],
  [api => api.rollbackAgentPrompt("a", 1), "POST", "/agents/a/prompt-revisions/1/rollback", agent,
    expect.objectContaining({ id: "a", instructions: "Plan first.", conversationStarters: [starter] })],
])("calls revision endpoint %#", async (call, method, path, response, result) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(Response.json(response));
  const api = createApiClient({ baseUrl: "https://baton.test/", fetch, getWorkspaceId: () => "ws", getCsrfToken: () => "csrf" });
  await expect(call(api)).resolves.toEqual(result);
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe(`https://baton.test/api${path}`);
  expect(init).toMatchObject({ method });
  const headers = new Headers(init?.headers);
  expect(headers.get("X-Workspace-ID")).toBe("ws");
  expect(headers.get("X-CSRF-Token")).toBe(method === "GET" ? null : "csrf");
  expect(init?.body).toBeUndefined();
});

test("falls back for sources, authors and optional fields a newer or older server may send", () => {
  const sparse: Partial<typeof skillRevision> = { ...skillRevision };
  delete sparse.description;
  delete sparse.file_count;
  expect(SkillRevisionListSchema.parse({ revisions: null })).toEqual({ currentSha256: "", revisions: [] });
  expect(SkillRevisionListSchema.parse({ current_sha256: hash, revisions: [{ ...sparse, source_kind: "merge", created_by_type: "squad" }] }))
    .toEqual({ currentSha256: hash, revisions: [{ ...skillRevisionView, description: "", fileCount: 0, sourceKind: "unknown", createdByType: "unknown" }] });
  expect(SkillRevisionSchema.parse({ ...skillSnapshot, files: null })).toEqual({ ...skillSnapshotView, files: [] });
  expect(AgentPromptRevisionListSchema.parse({ revisions: [{ ...promptRevision, source_kind: "import" }] }))
    .toEqual({ currentSha256: "", revisions: [{ ...promptRevisionView, sourceKind: "unknown" }] });
  expect(AgentPromptRevisionSchema.parse({ ...promptRevision, conversation_starters: null }))
    .toEqual({ ...promptRevisionView, instructions: "", conversationStarters: [] });
});

test.each([
  [api => api.listSkillRevisions("s"), { revisions: [{ ...skillRevision, revision: 0 }] }],
  [api => api.listSkillRevisions("s"), { revisions: [{ ...skillRevision, content_sha256: undefined }] }],
  [api => api.listSkillRevisions("s"), [skillRevision]],
  [api => api.getSkillRevision("s", 2), { ...skillSnapshot, content: undefined }],
  [api => api.getSkillRevision("s", 2), { ...skillSnapshot, files: [{ path: "a.md", content: "a" }] }],
  [api => api.listAgentPromptRevisions("a"), { revisions: [{ ...promptRevision, created_at: "yesterday" }] }],
  [api => api.getAgentPromptRevision("a", 1), { ...promptSnapshot, conversation_starters: [{ label: "Plan" }] }],
] satisfies Array<readonly [(api: ApiClient) => Promise<unknown>, unknown]>)("rejects malformed revision responses %#", async (call, response) => {
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json(response)) });
  await expect(call(api)).rejects.toMatchObject({ status: 200, code: "invalid_response" });
});

test("keeps the not-found and validation envelopes of revision routes", async () => {
  const api = createApiClient({
    baseUrl: "",
    fetch: vi.fn()
      .mockResolvedValueOnce(Response.json({ error: { code: "not_found", message: "skill revision not found" } }, { status: 404 }))
      .mockResolvedValueOnce(Response.json({ error: { code: "skill_name_conflict", message: "taken", existing_id: "other" } }, { status: 409 })),
  });
  await expect(api.getSkillRevision("s", 9)).rejects.toMatchObject({ status: 404, code: "not_found" });
  await expect(api.rollbackSkill("s", 1)).rejects.toMatchObject({ status: 409, code: "skill_name_conflict", details: { existingId: "other" } });
});
