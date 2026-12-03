// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient,
  ReviewDiffResponseSchema,
  reviewDiffQueryOptions,
  ReviewLineCommentSchema,
  RunDiffFileSchema,
  RunDiffSchema,
  useCreateReviewLineCommentMutation,
  useDeleteReviewLineCommentMutation,
  workKeys,
} from "../index";

const now = "2026-12-01T01:00:00Z";
const ws = "ws-1";

const wireDiff = {
  run_id: "run-1",
  base_sha: "abc1234",
  head_sha: "def5678",
  branch_name: "baton/bat-42",
  files: [
    { path: "src/app.ts", status: "M", additions: 12, deletions: 4, binary: false },
    { path: "src/future.ts", status: "X", additions: 1, deletions: 0 },
  ],
  patch_text: "diff --git a/src/app.ts b/src/app.ts\n--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1 +1 @@\n-a\n+b\n",
  truncated: false,
  secret_redacted: true,
  total_additions: 13,
  total_deletions: 4,
  created_at: now,
};

const wireLineComment = {
  id: "lc/1",
  issue_id: "issue-1",
  review_id: "rev/1",
  run_id: "run-1",
  file_path: "src/app.ts",
  line_side: "new",
  line_number: 12,
  end_line_number: 14,
  code_snippet: "return value;",
  body: "Handle nil error here",
  author_type: "member",
  author_id: "user-1",
  author_name: "Alice",
  resolved_at: null,
  created_at: now,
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

test("review diff and line comment schemas map fields, apply defaults, and fall back to unknown", () => {
  expect(RunDiffFileSchema.parse({ path: "a.ts", status: "Z" })).toEqual({
    path: "a.ts",
    status: "unknown",
    additions: 0,
    deletions: 0,
    binary: false,
  });

  expect(RunDiffSchema.parse(wireDiff)).toEqual({
    runId: "run-1",
    issueId: null,
    baseSha: "abc1234",
    headSha: "def5678",
    branchName: "baton/bat-42",
    files: [
      { path: "src/app.ts", status: "M", additions: 12, deletions: 4, binary: false },
      { path: "src/future.ts", status: "unknown", additions: 1, deletions: 0, binary: false },
    ],
    patchText: wireDiff.patch_text,
    truncated: false,
    secretRedacted: true,
    totalAdditions: 13,
    totalDeletions: 4,
    createdAt: now,
  });

  expect(ReviewLineCommentSchema.parse({
    ...wireLineComment,
    line_side: "both",
    author_type: "bot",
    end_line_number: null,
  })).toEqual({
    id: "lc/1",
    issueId: "issue-1",
    reviewId: "rev/1",
    runId: "run-1",
    filePath: "src/app.ts",
    lineSide: "unknown",
    lineNumber: 12,
    endLineNumber: null,
    codeSnippet: "return value;",
    body: "Handle nil error here",
    authorType: "unknown",
    authorId: "user-1",
    authorName: "Alice",
    resolvedAt: null,
    createdAt: now,
  });

  expect(ReviewDiffResponseSchema.parse({
    review_id: "rev/1",
    run_id: null,
    diff: null,
    line_comments: null,
  })).toEqual({
    reviewId: "rev/1",
    runId: null,
    diff: null,
    changedFiles: null,
    lineComments: [],
  });
});

test("review diff query and line comment mutations hit expected routes and invalidate review diff cache", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/issues/BAT%2F1/reviews/rev%2F1/diff") && method === "GET") {
      return Response.json({
        review_id: "rev/1",
        run_id: "run-1",
        diff: wireDiff,
        line_comments: [wireLineComment],
      });
    }
    if (url.endsWith("/api/issues/BAT%2F1/reviews/rev%2F1/line-comments") && method === "POST") {
      return Response.json(wireLineComment, { status: 201 });
    }
    if (url.endsWith("/api/issues/BAT%2F1/reviews/rev%2F1/line-comments/lc%2F1") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  const diffData = await client.fetchQuery(reviewDiffQueryOptions(api, ws, "BAT/1", "rev/1"));
  expect(diffData.reviewId).toBe("rev/1");
  expect(diffData.diff?.totalAdditions).toBe(13);
  expect(diffData.lineComments).toHaveLength(1);

  const key = workKeys.reviewDiff(ws, "BAT/1", "rev/1");
  const otherKey = workKeys.reviewDiff(ws, "BAT/1", "rev/2");
  client.setQueryData(key, diffData);
  client.setQueryData(otherKey, diffData);

  const created = await useCreateReviewLineCommentMutation(api, ws).mutateAsync({
    issueId: "BAT/1",
    reviewId: "rev/1",
    input: {
      filePath: "src/app.ts",
      lineSide: "new",
      lineNumber: 12,
      endLineNumber: 14,
      codeSnippet: "return value;",
      body: "Handle nil error here",
    },
  });
  expect(created.id).toBe("lc/1");
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/issues/BAT%2F1/reviews/rev%2F1/line-comments",
    method: "POST",
    body: {
      file_path: "src/app.ts",
      line_side: "new",
      line_number: 12,
      end_line_number: 14,
      code_snippet: "return value;",
      body: "Handle nil error here",
    },
  });
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherKey)?.isInvalidated).toBe(false);

  client.setQueryData(key, diffData);
  await useDeleteReviewLineCommentMutation(api, ws).mutateAsync({
    issueId: "BAT/1",
    reviewId: "rev/1",
    commentId: "lc/1",
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/issues/BAT%2F1/reviews/rev%2F1/line-comments/lc%2F1",
    method: "DELETE",
    body: undefined,
  });
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
});
