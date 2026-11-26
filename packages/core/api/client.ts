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
  type User,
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
  sendCode(email: string): Promise<{ devCode: string | null; expiresIn: number }>;
  verifyCode(email: string, code: string): Promise<{ user: User; isNew: boolean }>;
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
  const retryAfterNumber = retryAfterValue === null ? Number.NaN : Number(retryAfterValue);
  const retryAfter = Number.isInteger(retryAfterNumber) && retryAfterNumber > 0
    ? retryAfterNumber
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

export function createApiClient(options: ApiClientOptions): ApiClient {
  const fetchImpl = options.fetch ?? globalThis.fetch;
  const baseUrl = options.baseUrl.replace(/\/$/, "");

  async function request<T>(
    path: string,
    init: { method?: string; body?: unknown } = {},
    parse: (data: unknown) => T,
  ): Promise<T> {
    const method = init.method ?? "GET";
    const headers = new Headers();
    if (init.body !== undefined) {
      headers.set("Content-Type", "application/json");
    }
    const workspaceId = options.getWorkspaceId?.();
    if (workspaceId) {
      headers.set("X-Workspace-ID", workspaceId);
    }
    const csrfToken = options.getCsrfToken?.();
    if (method !== "GET" && csrfToken) {
      headers.set("X-CSRF-Token", csrfToken);
    }

    let response: Response;
    try {
      response = await fetchImpl(`${baseUrl}${path}`, {
        method,
        credentials: "include",
        headers,
        body: init.body === undefined ? undefined : JSON.stringify(init.body),
      });
    } catch {
      throw new ApiError("The API request could not reach the server", {
        status: 0,
        code: "network",
      });
    }
    if (!response.ok) {
      throw await errorFromResponse(response);
    }
    if (response.status === 204) {
      return undefined as T;
    }
    return parse(await response.json());
  }

  return {
    async sendCode(email) {
      const response = await request(
        "/api/auth/send-code",
        { method: "POST", body: { email } },
        (data) => SendCodeSchema.parse(data),
      );
      return { devCode: response.dev_code, expiresIn: response.expires_in };
    },
    async verifyCode(email, code) {
      const response = await request(
        "/api/auth/verify-code",
        { method: "POST", body: { email, code } },
        (data) => VerifyCodeSchema.parse(data),
      );
      return { user: response.user, isNew: response.is_new };
    },
    logout() {
      return request("/api/auth/logout", { method: "POST" }, () => undefined);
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
            issue_prefix: input.issuePrefix ?? "",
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
      return request(`/api/tokens/${encodeURIComponent(id)}`, { method: "DELETE" }, () => undefined);
    },
  };
}

const updateNameResponseSchema = MeSchema.pick({ user: true });
