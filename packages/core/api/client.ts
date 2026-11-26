import { ApiError } from "./errors";
import {
  AccessTokenListSchema,
  CreatedAccessTokenSchema,
  ErrorResponseSchema,
  MeSchema,
  SendCodeSchema,
  VerifyCodeSchema,
  WorkspaceSchema,
  type AccessToken,
  type CreatedAccessToken,
  type Me,
  type SendCodeResult,
  type User,
  type VerifyCodeResult,
  type Workspace,
} from "./schema";

export interface ApiClientOptions {
  baseUrl: string;
  fetch?: typeof fetch;
  getWorkspaceId?: () => string | null;
  getCsrfToken?: () => string | null;
}

export interface CreateWorkspaceInput {
  name: string;
  slug: string;
  issuePrefix?: string;
}

export interface CreateTokenInput {
  name: string;
  expiresInDays: 30 | 90 | 365 | null;
}

export interface ApiClient {
  sendCode(email: string): Promise<SendCodeResult>;
  verifyCode(email: string, code: string): Promise<VerifyCodeResult>;
  logout(): Promise<void>;
  getMe(): Promise<Me>;
  updateName(name: string): Promise<{ user: User }>;
  createWorkspace(input: CreateWorkspaceInput): Promise<Workspace>;
  listTokens(): Promise<{ tokens: AccessToken[] }>;
  createToken(input: CreateTokenInput): Promise<CreatedAccessToken>;
  revokeToken(id: string): Promise<void>;
}

async function errorFromResponse(response: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    body = undefined;
  }
  const parsed = ErrorResponseSchema.safeParse(body);
  const retryAfterValue = response.headers.get("Retry-After");
  const retryAfter = retryAfterValue !== null && /^[1-9][0-9]{0,8}$/.test(retryAfterValue)
    ? Number(retryAfterValue)
    : undefined;

  if (!parsed.success) {
    return new ApiError("The server returned an unexpected error response", {
      status: response.status,
      code: "unknown",
      retryAfter,
    });
  }
  return new ApiError(parsed.data.error.message, {
    status: response.status,
    code: parsed.data.error.code,
    field: parsed.data.error.field,
    retryAfter,
  });
}

type RequestPath = string | (() => string);
type RequestInput = { method?: string; body?: unknown };

export function createApiClient(options: ApiClientOptions): ApiClient {
  const fetchImpl = options.fetch ?? globalThis.fetch;
  const baseUrl = options.baseUrl.replace(/\/+$/, "");

  function request(path: RequestPath, init: RequestInput): Promise<void>;
  function request<T>(path: RequestPath, init: RequestInput, parse: (data: unknown) => T): Promise<T>;
  async function request<T>(
    path: RequestPath,
    init: RequestInput,
    parse?: (data: unknown) => T,
  ): Promise<T | void> {
    let url: string;
    let fetchOptions: RequestInit;
    try {
      const method = init.method ?? "GET";
      const headers = new Headers();
      if (init.body !== undefined) {
        headers.set("Content-Type", "application/json");
      }
      const workspaceId = options.getWorkspaceId?.();
      if (workspaceId) {
        headers.set("X-Workspace-ID", workspaceId);
      }
      const csrfToken = method === "GET" ? null : options.getCsrfToken?.();
      if (csrfToken) {
        headers.set("X-CSRF-Token", csrfToken);
      }
      url = `${baseUrl}${typeof path === "string" ? path : path()}`;
      fetchOptions = {
        method,
        credentials: "include",
        redirect: "error",
        headers,
        body: init.body === undefined ? undefined : JSON.stringify(init.body),
      };
    } catch (cause) {
      throw new ApiError("The API request could not be prepared", {
        status: 0,
        code: "request_failed",
        cause,
      });
    }
    let response: Response;
    try {
      response = await fetchImpl(url, fetchOptions);
    } catch (cause) {
      throw new ApiError("The API request could not reach the server", {
        status: 0,
        code: "network",
        cause,
      });
    }
    if (!response.ok) {
      throw await errorFromResponse(response);
    }
    if (parse) {
      try {
        return parse(await response.json());
      } catch (cause) {
        throw new ApiError("The server returned an invalid success response", {
          status: response.status,
          code: "invalid_response",
          cause,
        });
      }
    }
  }

  return {
    sendCode(email) {
      return request(
        "/api/auth/send-code",
        { method: "POST", body: { email } },
        (data) => SendCodeSchema.parse(data),
      );
    },
    verifyCode(email, code) {
      return request(
        "/api/auth/verify-code",
        { method: "POST", body: { email, code } },
        (data) => VerifyCodeSchema.parse(data),
      );
    },
    logout() {
      return request("/api/auth/logout", { method: "POST" });
    },
    getMe() {
      return request("/api/me", {}, (data) => MeSchema.parse(data));
    },
    updateName(name) {
      return request(
        "/api/me",
        { method: "PATCH", body: { name } },
        (data) => updateNameResponseSchema.parse(data),
      );
    },
    createWorkspace(input) {
      return request(
        "/api/workspaces",
        {
          method: "POST",
          body: {
            name: input.name,
            slug: input.slug,
            issue_prefix: input.issuePrefix || undefined,
          },
        },
        (data) => WorkspaceSchema.parse(data),
      );
    },
    listTokens() {
      return request(
        "/api/tokens",
        {},
        (data) => AccessTokenListSchema.parse(data),
      );
    },
    createToken(input) {
      return request(
        "/api/tokens",
        {
          method: "POST",
          body: { name: input.name, expires_in_days: input.expiresInDays },
        },
        (data) => CreatedAccessTokenSchema.parse(data),
      );
    },
    revokeToken(id) {
      return request(() => `/api/tokens/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
  };
}

const updateNameResponseSchema = MeSchema.pick({ user: true });
