// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  createApiClient,
  fetchWorkspaceCodeSettings,
  fetchWorkspaceRepositories,
  updateWorkspaceCodeSettings,
  WorkspaceCodeSettingsEnvelopeSchema,
  WorkspaceCodeSettingsSchema,
  workspaceCodeSettingsQueryOptions,
  WorkspaceRepositoryListSchema,
  WorkspaceRepositorySchema,
  workspaceRepositoriesQueryOptions,
} from "../index";

const now = "2026-11-30T10:00:00Z";

const wireCodeSettings = {
  pr_sidebar_enabled: true,
  auto_link_pr: true,
  add_co_authored_by: false,
  on_pr_merged_status_key: "done",
  github_oauth_configured: true,
  vcs_webhook_secret_configured: true,
};

const wireRepo = {
  id: "res-1",
  project_id: "proj-1",
  project_name: "Baton Core",
  project_icon: null,
  kind: "repository",
  label: "Main Repo",
  ref: { url: "https://github.com/org/baton", git_ref: "main", auto_pr: true },
  created_at: now,
};

test("code settings and repository schemas map snake_case fields and safe defaults", () => {
  expect(WorkspaceCodeSettingsSchema.parse({
    pr_sidebar_enabled: false,
    auto_link_pr: true,
    add_co_authored_by: true,
    on_pr_merged_status_key: "",
  })).toEqual({
    prSidebarEnabled: false,
    autoLinkPr: true,
    addCoAuthoredBy: true,
    onPrMergedStatusKey: "",
    githubOauthConfigured: false,
    vcsWebhookSecretConfigured: false,
  });

  expect(WorkspaceCodeSettingsEnvelopeSchema.parse({
    code_settings: wireCodeSettings,
  })).toEqual({
    prSidebarEnabled: true,
    autoLinkPr: true,
    addCoAuthoredBy: false,
    onPrMergedStatusKey: "done",
    githubOauthConfigured: true,
    vcsWebhookSecretConfigured: true,
  });

  expect(WorkspaceRepositorySchema.parse(wireRepo)).toEqual({
    id: "res-1",
    projectId: "proj-1",
    projectName: "Baton Core",
    projectIcon: "",
    kind: "repository",
    label: "Main Repo",
    ref: wireRepo.ref,
    createdAt: now,
  });

  expect(WorkspaceRepositorySchema.parse({
    ...wireRepo,
    kind: "future_source",
    label: null,
    ref: null,
  })).toMatchObject({
    kind: "unknown",
    label: "",
    ref: {},
  });

  expect(WorkspaceRepositoryListSchema.parse({ repositories: null })).toEqual({ repositories: [] });
});

test("code settings and workspace repositories helpers send expected requests and query options", async () => {
  const calls: Array<{ url: string; method: string; headers: Headers; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const headers = new Headers(init?.headers);
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, headers, body });

    if (url.endsWith("/api/workspace/code-settings") && method === "GET") {
      return Response.json({ code_settings: wireCodeSettings });
    }
    if (url.endsWith("/api/workspace/code-settings") && method === "PATCH") {
      return Response.json({
        code_settings: { ...wireCodeSettings, add_co_authored_by: true, on_pr_merged_status_key: "in_review" },
      });
    }
    if (url.endsWith("/api/workspace/repositories") && method === "GET") {
      return Response.json({ repositories: [wireRepo] });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => "ws-1",
    getCsrfToken: () => "csrf-1",
  });

  const fetched = await fetchWorkspaceCodeSettings(api);
  expect(fetched.githubOauthConfigured).toBe(true);
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe("ws-1");

  const updated = await updateWorkspaceCodeSettings(api, {
    addCoAuthoredBy: true,
    onPrMergedStatusKey: "in_review",
    vcsWebhookSecret: "whsec_test_123",
  });
  expect(updated).toMatchObject({
    addCoAuthoredBy: true,
    onPrMergedStatusKey: "in_review",
    vcsWebhookSecretConfigured: true,
  });
  expect(calls.at(-1)?.method).toBe("PATCH");
  expect(calls.at(-1)?.headers.get("X-CSRF-Token")).toBe("csrf-1");
  expect(calls.at(-1)?.body).toEqual({
    add_co_authored_by: true,
    on_pr_merged_status_key: "in_review",
    vcs_webhook_secret: "whsec_test_123",
  });

  const repos = await fetchWorkspaceRepositories(api);
  expect(repos.repositories).toHaveLength(1);
  expect(repos.repositories[0]?.projectIcon).toBe("");

  const queryClient = new QueryClient();
  await expect(queryClient.fetchQuery(workspaceCodeSettingsQueryOptions(api, "ws-2"))).resolves.toMatchObject({
    prSidebarEnabled: true,
  });
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe("ws-2");

  await expect(queryClient.fetchQuery(workspaceRepositoriesQueryOptions(api, "ws-2"))).resolves.toMatchObject({
    repositories: [{ id: "res-1", projectId: "proj-1" }],
  });
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe("ws-2");
});
