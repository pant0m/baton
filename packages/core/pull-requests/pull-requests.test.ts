// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient,
  IssuePullRequestListSchema,
  IssuePullRequestSchema,
  issuePullRequestsQueryOptions,
  useLinkIssuePullRequestMutation,
  useUnlinkIssuePullRequestMutation,
  workKeys,
} from "../index";

const now = "2026-11-30T16:00:00Z";
const ws = "ws-1";

const wirePR = {
  id: "pr/1",
  workspace_id: ws,
  issue_id: "issue-1",
  provider: "github",
  repo_full_name: "acme/baton",
  number: 128,
  title: "feat: add harness verification",
  url: "https://github.com/acme/baton/pull/128",
  head_branch: "baton/bat-42-harness",
  state: "merged",
  ci_status: "success",
  additions: 240,
  deletions: 18,
  changed_files: 7,
  link_source: "auto_pr",
  merged_at: now,
  created_at: now,
  updated_at: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("pull request schemas parse fields and fall back on unknown provider/state", () => {
  expect(IssuePullRequestSchema.parse(wirePR)).toEqual({
    id: "pr/1",
    workspaceId: ws,
    issueId: "issue-1",
    provider: "github",
    repoFullName: "acme/baton",
    number: 128,
    title: "feat: add harness verification",
    url: wirePR.url,
    headBranch: "baton/bat-42-harness",
    state: "merged",
    ciStatus: "success",
    additions: 240,
    deletions: 18,
    changedFiles: 7,
    linkSource: "auto_pr",
    mergedAt: now,
    createdAt: now,
    updatedAt: now,
  });

  expect(IssuePullRequestSchema.parse({
    ...wirePR,
    provider: "bitbucket",
    state: "queued",
    merged_at: null,
    additions: null,
    deletions: null,
    changed_files: null,
  })).toMatchObject({
    provider: "unknown",
    state: "unknown",
    mergedAt: null,
    additions: 0,
    deletions: 0,
    changedFiles: 0,
  });

  expect(IssuePullRequestListSchema.parse({ pull_requests: null })).toEqual({ pullRequests: [] });
});

test("pull request query and link/unlink mutations hit expected routes and invalidate issue caches", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/issues/issue-1/pull-requests") && method === "GET") {
      return Response.json({ pull_requests: [wirePR] });
    }
    if (url.endsWith("/api/issues/issue-1/pull-requests") && method === "POST") {
      return Response.json({ pull_request: wirePR }, { status: 201 });
    }
    if (url.endsWith("/api/issues/issue-1/pull-requests/pr%2F1") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(issuePullRequestsQueryOptions(api, ws, "issue-1"))).resolves.toMatchObject({
    pullRequests: [{ id: "pr/1", number: 128 }],
  });

  client.setQueryData(workKeys.issuePullRequests(ws, "issue-1"), { pullRequests: [] });
  client.setQueryData(workKeys.issue(ws, "issue-1"), { id: "issue-1" });
  await useLinkIssuePullRequestMutation(api, ws).mutateAsync({
    issueId: "issue-1",
    input: { url: wirePR.url, provider: "github", headBranch: "baton/bat-42-harness" },
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/issues/issue-1/pull-requests",
    method: "POST",
    body: { url: wirePR.url, provider: "github", head_branch: "baton/bat-42-harness" },
  });
  expect(client.getQueryState(workKeys.issuePullRequests(ws, "issue-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issue(ws, "issue-1"))?.isInvalidated).toBe(true);

  client.setQueryData(workKeys.issuePullRequests(ws, "issue-1"), { pullRequests: [wirePR] });
  await useUnlinkIssuePullRequestMutation(api, ws).mutateAsync({ issueId: "issue-1", prId: "pr/1" });
  expect(calls.at(-1)).toMatchObject({
    url: "https://baton.test/api/issues/issue-1/pull-requests/pr%2F1",
    method: "DELETE",
  });
  expect(client.getQueryState(workKeys.issuePullRequests(ws, "issue-1"))?.isInvalidated).toBe(true);
});
