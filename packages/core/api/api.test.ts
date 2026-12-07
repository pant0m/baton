// @vitest-environment node
import { z } from "zod";
import { describe, expect, test, vi } from "vitest";
import { createApiClient, type ApiClient } from "./client";
import { ApiError } from "./errors";
import {
  AccessTokenSchema,
  AccountDeletionPreflightSchema,
  CreatedAccessTokenSchema,
  SendCodeSchema,
  VerifyCodeSchema,
  WorkspaceSchema,
} from "./schema";

const baseUrl = "http://baton.test";
const user = { id: "user-1", email: "ada@example.test", name: "Ada" };
const workspace = { id: "workspace-1", name: "Acme", slug: "acme", issue_prefix: "ACM", role: "owner" };
const createdAt = "2026-11-27T12:00:00Z";
const token = { id: "token-1", name: "CLI", prefix: "baton", created_at: createdAt, expires_at: null };

function jsonResponse(body: unknown, init: ResponseInit = {}): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
    ...init,
  });
}

function clientWithResponse(response: Response) {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(response);
  const api = createApiClient({ baseUrl, fetch: fetchMock });
  return { api, fetchMock };
}

describe("response schemas", () => {
  test.each([["admin", "admin"], ["future-role", "member"]])(
    "workspace role %s parses as %s",
    (role, expected) => {
      expect(WorkspaceSchema.parse({ ...workspace, role })).toEqual({
        id: workspace.id, name: workspace.name, slug: workspace.slug,
        issuePrefix: workspace.issue_prefix, role: expected, agentIssueCompletion: "allowed",
      });
    },
  );

  test("workspace schema parses agent_issue_completion and falls back to allowed", () => {
    expect(WorkspaceSchema.parse({ ...workspace, agent_issue_completion: "checked" }).agentIssueCompletion).toBe("checked");
    expect(WorkspaceSchema.parse({ ...workspace, agent_issue_completion: "reviewed" }).agentIssueCompletion).toBe("reviewed");
    for (const unknown of [undefined, null, "", "strict", 42, {}]) {
      expect(WorkspaceSchema.parse({ ...workspace, agent_issue_completion: unknown }).agentIssueCompletion).toBe("allowed");
    }
  });

  test("auth schemas return camelCase fields", () => {
    expect(SendCodeSchema.parse({ sent: true, expires_in: 600, dev_code: "123456" })).toEqual({
      expiresIn: 600, devCode: "123456",
    });
    expect(VerifyCodeSchema.parse({ user, is_new: true })).toEqual({
      user: { ...user, aboutMe: "", avatar: "", interfaceLanguage: null, timezone: null }, isNew: true,
    });
    expect(VerifyCodeSchema.parse({
      user: { ...user, about_me: "Prefer Go", avatar: "preset:animal-fox", interface_language: "en", timezone: "Asia/Shanghai" }, is_new: false,
    })).toEqual({
      user: { ...user, aboutMe: "Prefer Go", avatar: "preset:animal-fox", interfaceLanguage: "en", timezone: "Asia/Shanghai" },
      isNew: false,
    });
    // Older servers or unexpected timezone payloads safely fall back to null.
    for (const weird of [null, "", "   ", 123, {}]) {
      expect(VerifyCodeSchema.parse({ user: { ...user, timezone: weird }, is_new: false }).user.timezone).toBeNull();
    }
  });

  test("token schemas return camelCase ISO timestamps and nulls", () => {
    const common = { id: token.id, name: token.name, prefix: token.prefix, createdAt };
    expect(AccessTokenSchema.parse({ ...token, last_used_at: createdAt })).toEqual({
      ...common, expiresAt: null, lastUsedAt: createdAt,
    });
    expect(CreatedAccessTokenSchema.parse({ ...token, token: "secret", expires_at: createdAt })).toEqual({
      ...common, token: "secret", expiresAt: createdAt,
    });
  });
});

describe("ApiClient", () => {
  test("sendCode returns devCode null when the server omits dev_code", async () => {
    const { api } = clientWithResponse(jsonResponse({ sent: true, expires_in: 600 }));
    await expect(api.sendCode("ada@example.test")).resolves.toEqual({
      devCode: null,
      expiresIn: 600,
    });
  });

  test("requests send credentials and the workspace header", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(jsonResponse({
      user: { id: "user-1", email: "ada@example.test", name: "Ada" },
      workspaces: [],
    }));
    const api = createApiClient({
      baseUrl,
      fetch: fetchMock,
      getWorkspaceId: () => "workspace-1",
    });

    await api.getMe();
    const request = fetchMock.mock.calls[0]?.[1];
    expect(request?.credentials).toBe("include");
    expect(new Headers(request?.headers).get("X-Workspace-ID")).toBe("workspace-1");
  });

  test("non-GET requests send the csrf header; GET requests do not", async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse({
        user: { id: "user-1", email: "ada@example.test", name: "Ada" },
        workspaces: [],
      }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    const api = createApiClient({ baseUrl, fetch: fetchMock, getCsrfToken: () => "csrf-1" });

    await api.getMe();
    await api.logout();

    expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).has("X-CSRF-Token")).toBe(false);
    expect(new Headers(fetchMock.mock.calls[1]?.[1]?.headers).get("X-CSRF-Token")).toBe("csrf-1");
  });

  test("a throwing CSRF provider rejects before fetch with a request_failed ApiError", async () => {
    const cause = new Error("CSRF token unavailable");
    const fetchMock = vi.fn<typeof fetch>();
    const api = createApiClient({ baseUrl, fetch: fetchMock, getCsrfToken: () => { throw cause; } });

    const error = await api.logout().catch((reason: unknown) => reason);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 0, code: "request_failed", cause });
    expect(fetchMock).not.toHaveBeenCalled();
  });

  test("requests with JSON bodies send a content type and bodyless requests do not", async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse({ sent: true, expires_in: 600 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    const api = createApiClient({ baseUrl, fetch: fetchMock });

    await api.sendCode("ada@example.test");
    await api.logout();

    expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get("Content-Type")).toBe(
      "application/json",
    );
    expect(new Headers(fetchMock.mock.calls[1]?.[1]?.headers).has("Content-Type")).toBe(false);
  });

  test("204 responses resolve to undefined without parsing a body", async () => {
    const response = new Response(null, { status: 204 });
    const json = vi.spyOn(response, "json");
    const { api } = clientWithResponse(response);

    await expect(api.revokeSession("session-1")).resolves.toBeUndefined();
    expect(json).not.toHaveBeenCalled();
  });

  test.each([
    ["a 204 from a server without provider sign-out", new Response(null, { status: 204 }), null],
    ["an empty object", jsonResponse({}), null],
    ["a provider sign-out URL", jsonResponse({ end_session_url: "https://sso.example.com/logout?id_token_hint=x" }),
      "https://sso.example.com/logout?id_token_hint=x"],
    ["a value that is not a URL string", jsonResponse({ end_session_url: 42 }), null],
  ])("logout parses %s", async (_case, response, endSessionUrl) => {
    const { api } = clientWithResponse(response);
    await expect(api.logout()).resolves.toEqual({ endSessionUrl });
  });

  test("non-2xx with error body throws ApiError with status, code and field", async () => {
    const { api } = clientWithResponse(jsonResponse({
      error: { code: "validation", message: "Invalid slug", field: "slug" },
    }, { status: 400 }));

    const error = await api.createWorkspace({ name: "Acme", slug: "a" }).catch((value: unknown) => value);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 400, code: "validation", field: "slug" });
  });

  test("non-2xx with HTML body throws ApiError with code unknown", async () => {
    const { api } = clientWithResponse(new Response("<html>Bad gateway</html>", {
      status: 502,
      headers: { "Content-Type": "text/html" },
    }));

    await expect(api.getMe()).rejects.toMatchObject({ status: 502, code: "unknown" });
  });

  test("a rate limit response exposes a positive integer Retry-After value", async () => {
    const { api } = clientWithResponse(jsonResponse({
      error: { code: "rate_limited", message: "Try later" },
    }, { status: 429, headers: { "Retry-After": "42" } }));

    await expect(api.sendCode("ada@example.test")).rejects.toMatchObject({
      code: "rate_limited",
      retryAfter: 42,
    });
  });

  test.each([undefined, "later", "0", "-1", "1.5", "0x2A", "4e1", " 42 ", "042", "1000000000"])(
    "Retry-After %s leaves retryAfter undefined",
    async (retryAfter) => {
      const response = jsonResponse({
        error: { code: "rate_limited", message: "Try later" },
      }, { status: 429 });
      // Fetch's Headers trims whitespace when a value is set.
      vi.spyOn(response.headers, "get").mockReturnValue(retryAfter ?? null);
      const { api } = clientWithResponse(response);

      await expect(api.sendCode("ada@example.test")).rejects.toMatchObject({
        code: "rate_limited",
        retryAfter: undefined,
      });
    },
  );

  test("network failure rejects with ApiError status 0 and code network", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockRejectedValue(new TypeError("Connection refused"));
    const api = createApiClient({ baseUrl, fetch: fetchMock });

    const error = await api.getMe().catch((value: unknown) => value);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 0, code: "network" });
  });
});

describe("invalid success responses", () => {
  test.each([
    ["non-JSON", () => new Response("<html>OK</html>", { status: 200 }), SyntaxError],
    ["wrong shape", () => jsonResponse({ user: null, workspaces: [] }), z.ZodError],
    ["missing JSON", () => new Response(null, { status: 204 }), z.ZodError],
  ] as const)("%s rejects with ApiError and the original cause", async (_case, makeResponse, Cause) => {
    const response = makeResponse();
    const { api } = clientWithResponse(response);
    const error = await api.getMe().catch((reason: unknown) => reason);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      status: response.status, code: "invalid_response", cause: expect.any(Cause),
    });
  });
});

test("redirect mode prevents following a redirect and reports a network ApiError", async () => {
  const fetchMock = vi.fn<typeof fetch>(async (_url, init) => {
    if (init?.redirect === "error") throw new TypeError("Unexpected redirect");
    return jsonResponse({ user, workspaces: [] });
  });
  const api = createApiClient({ baseUrl, fetch: fetchMock, getWorkspaceId: () => "workspace-1" });
  const error = await api.getMe().catch((reason: unknown) => reason);
  expect(fetchMock).toHaveBeenCalledWith(`${baseUrl}/api/me`, expect.objectContaining({ redirect: "error" }));
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 0, code: "network" });
});

const requests: [string, (api: ApiClient) => Promise<unknown>, string, string, unknown, () => Response][] = [
  ["sendCode", (api) => api.sendCode(user.email), "POST", "/api/auth/send-code",
    { email: user.email }, () => jsonResponse({ sent: true, expires_in: 600 })],
  ["verifyCode", (api) => api.verifyCode(user.email, "123456"), "POST", "/api/auth/verify-code",
    { email: user.email, code: "123456" }, () => jsonResponse({ user, is_new: false })],
  ["logout", (api) => api.logout(), "POST", "/api/auth/logout",
    undefined, () => new Response(null, { status: 204 })],
  ["signOutMember", (api) => api.signOutMember("u-2"), "POST", "/api/members/u-2/sign-out",
    undefined, () => new Response(null, { status: 204 })],
  ["getMe", (api) => api.getMe(), "GET", "/api/me",
    undefined, () => jsonResponse({ user, workspaces: [workspace] })],
  ["updateName", (api) => api.updateName(user.name), "PATCH", "/api/me",
    { name: user.name }, () => jsonResponse({ user })],
  ["initialize language", (api) => api.updateMe({ interfaceLanguage: "en", interfaceLanguageIfUnset: true }), "PATCH", "/api/me",
    { interface_language: "en", interface_language_if_unset: true }, () => jsonResponse({ user: { ...user, interface_language: "en" } })],
  ["set timezone", (api) => api.updateMe({ timezone: "Asia/Shanghai" }), "PATCH", "/api/me",
    { timezone: "Asia/Shanghai" }, () => jsonResponse({ user: { ...user, timezone: "Asia/Shanghai" } })],
  ["clear timezone", (api) => api.updateMe({ timezone: null }), "PATCH", "/api/me",
    { timezone: null }, () => jsonResponse({ user: { ...user, timezone: null } })],
  ["createWorkspace", (api) => api.createWorkspace({ name: "Acme", slug: "acme", issuePrefix: "ACM" }),
    "POST", "/api/workspaces", { name: "Acme", slug: "acme", issue_prefix: "ACM" },
    () => jsonResponse(workspace)],
  ["createWorkspace without a prefix", (api) => api.createWorkspace({ name: "Acme", slug: "acme" }),
    "POST", "/api/workspaces", { name: "Acme", slug: "acme" }, () => jsonResponse(workspace)],
  ["createWorkspace with an empty prefix", (api) => api.createWorkspace({ name: "Acme", slug: "acme", issuePrefix: "" }),
    "POST", "/api/workspaces", { name: "Acme", slug: "acme" }, () => jsonResponse(workspace)],
  ["listTokens", (api) => api.listTokens(), "GET", "/api/tokens",
    undefined, () => jsonResponse({ tokens: [{ ...token, last_used_at: null }] })],
  ["createToken with expiry", (api) => api.createToken({ name: "CLI", expiresInDays: 30 }),
    "POST", "/api/tokens", { name: "CLI", expires_in_days: 30 },
    () => jsonResponse({ ...token, token: "secret" })],
  ["createToken without expiry", (api) => api.createToken({ name: "CLI", expiresInDays: null }),
    "POST", "/api/tokens", { name: "CLI", expires_in_days: null },
    () => jsonResponse({ ...token, token: "secret" })],
  ["revokeToken", (api) => api.revokeToken("token/1"), "DELETE", "/api/tokens/token%2F1",
    undefined, () => new Response(null, { status: 204 })],
];

test.each(requests)("%s sends the expected method, URL and body", async (_case, run, method, path, body, response) => {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(response());
  await run(createApiClient({ baseUrl: `${baseUrl}/`, fetch: fetchMock }));
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith(`${baseUrl}${path}`, expect.objectContaining({
    method, body: body === undefined ? undefined : expect.any(String),
  }));
  if (body !== undefined) {
    expect(JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body))).toEqual(body);
  }
});

test("a base URL with repeated trailing slashes produces a single separator", async () => {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(jsonResponse({ user, workspaces: [] }));
  await createApiClient({ baseUrl: `${baseUrl}//`, fetch: fetchMock }).getMe();
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith(`${baseUrl}/api/me`, expect.anything());
});

describe("account deletion preflight", () => {
  const solo = { id: "solo", name: "Solo", slug: "solo", role: "owner", member_count: 1 };
  const team = { id: "team", name: "Team", slug: "team", role: "admin", member_count: 3 };

  test("parses the plan into camelCase fields", () => {
    expect(AccountDeletionPreflightSchema.parse({
      email: "ada@example.test", can_delete: true, blockers: [],
      workspaces_to_delete: [solo], workspaces_to_leave: [team],
    })).toEqual({
      email: "ada@example.test", canDelete: true, blockers: [],
      workspacesToDelete: [{ id: "solo", name: "Solo", slug: "solo", role: "owner", memberCount: 1 }],
      workspacesToLeave: [{ id: "team", name: "Team", slug: "team", role: "admin", memberCount: 3 }],
    });
  });

  test("tolerates missing lists and keeps unknown blockers blocking", () => {
    expect(AccountDeletionPreflightSchema.parse({ email: "ada@example.test" })).toEqual({
      email: "ada@example.test", canDelete: true, blockers: [], workspacesToDelete: [], workspacesToLeave: [],
    });
    const parsed = AccountDeletionPreflightSchema.parse({
      email: "ada@example.test", can_delete: true, workspaces_to_delete: null,
      blockers: [{ kind: "billing_hold", workspace: { id: "w", name: "W", slug: "w", role: "future-role" } }],
    });
    expect(parsed.canDelete).toBe(false);
    expect(parsed.blockers).toEqual([{ kind: "unknown", workspace: { id: "w", name: "W", slug: "w", role: "member", memberCount: 0 } }]);
    expect(AccountDeletionPreflightSchema.parse({ email: "ada@example.test", can_delete: false }).canDelete).toBe(false);
  });

  test("rejects a plan without an email", () => {
    expect(AccountDeletionPreflightSchema.safeParse({ blockers: [] }).success).toBe(false);
  });

  test("client calls the account routes without a workspace header", async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse({ email: "ada@example.test", can_delete: true, blockers: [], workspaces_to_delete: [], workspaces_to_leave: [] }))
      .mockResolvedValueOnce(jsonResponse({ sent: true, expires_in: 600 }));
    const api = createApiClient({ baseUrl, fetch: fetchMock, getWorkspaceId: () => "workspace-1" });

    await expect(api.getAccountDeletionPreflight()).resolves.toMatchObject({ canDelete: true });
    await expect(api.sendAccountDeletionCode("ada@example.test")).resolves.toEqual({ devCode: null, expiresIn: 600 });
    const [previewUrl, previewInit] = fetchMock.mock.calls[0]!;
    const [codeUrl, codeInit] = fetchMock.mock.calls[1]!;
    expect(String(previewUrl)).toBe(`${baseUrl}/api/me/deletion/preflight`);
    expect(String(codeUrl)).toBe(`${baseUrl}/api/me/deletion/code`);
    expect(JSON.parse(String(codeInit?.body))).toEqual({ email: "ada@example.test" });
    for (const init of [previewInit, codeInit]) expect(new Headers(init?.headers).has("X-Workspace-ID")).toBe(false);
  });
});
