// @vitest-environment node
import { describe, expect, test, vi } from "vitest";
import { z } from "zod";
import { createApiClient } from "./client";
import { ApiError } from "./errors";
import { parseWithFallback, WorkspaceSchema } from "./schema";

const baseUrl = "http://baton.test";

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
  test("parseWithFallback returns parsed value when valid", () => {
    const schema = z.object({ name: z.string() });
    expect(parseWithFallback(schema, { name: "Baton" }, { name: "fallback" }, "test")).toEqual({
      name: "Baton",
    });
  });

  test("parseWithFallback returns fallback and warns once when invalid", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    const schema = z.object({ name: z.string() });

    expect(parseWithFallback(schema, { name: 42 }, { name: "fallback" }, "test context")).toEqual({
      name: "fallback",
    });
    expect(warn).toHaveBeenCalledTimes(1);
    expect(warn.mock.calls[0]?.[0]).toContain("test context");
    warn.mockRestore();
  });

  test("unknown workspace role falls back to member", () => {
    const workspace = WorkspaceSchema.parse({
      id: "workspace-1",
      name: "Acme",
      slug: "acme",
      issue_prefix: "ACM",
      role: "future-role",
    });
    expect(workspace.role).toBe("member");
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

    await expect(api.logout()).resolves.toBeUndefined();
    expect(json).not.toHaveBeenCalled();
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

  test.each([undefined, "later", "0", "-1", "1.5"])(
    "Retry-After %s leaves retryAfter undefined",
    async (retryAfter) => {
      const headers = retryAfter === undefined ? undefined : { "Retry-After": retryAfter };
      const { api } = clientWithResponse(jsonResponse({
        error: { code: "rate_limited", message: "Try later" },
      }, { status: 429, headers }));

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
