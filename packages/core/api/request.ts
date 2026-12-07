import { z } from "zod";
import type { UploadRequest } from "../attachments/upload";
import { ApiError, parseErrorDetails } from "./errors";
import { ErrorResponseSchema } from "./schema";

export interface ApiClientOptions {
  baseUrl: string;
  fetch?: typeof fetch;
  XMLHttpRequestImpl?: new () => UploadRequest;
  getWorkspaceId?: () => string | null;
  getCsrfToken?: () => string | null;
}

/**
 * The explicit scope of one request. Query functions pass the workspace of their query key and TanStack Query's
 * abort signal, so a fetch started for one workspace never reads the mutable current workspace and is cancelled
 * when its query is. Without a `workspaceId`, the client falls back to `ApiClientOptions.getWorkspaceId`; `null`
 * sends no workspace header.
 */
export type RequestScope = { workspaceId?: string | null; signal?: AbortSignal };
/** The scope of a write: writes are not aborted by query cancellation, so only the workspace is explicit. */
export type WriteScope = Pick<RequestScope, "workspaceId">;

export type RequestPath = string | (() => string);
export type RequestInput = RequestScope & { method?: string } & (
  | { body?: unknown; multipart?: never }
  | { body?: never; multipart: () => FormData }
);

export interface RequestFn {
  (path: RequestPath, init: RequestInput): Promise<void>;
  <T>(path: RequestPath, init: RequestInput, parse: (data: unknown, headers: Headers) => T): Promise<T>;
}

/** What every endpoint module receives from `createApiClient`. */
export interface RequestContext {
  baseUrl: string;
  options: ApiClientOptions;
  getWorkspaceId(): string | null;
  requestHeaders(method: string, workspaceId?: string | null): Headers;
  request: RequestFn;
  requestText: (path: RequestPath, init: RequestScope) => Promise<string>;
}

const errorWithDetailsSchema = ErrorResponseSchema.extend({
  current_doc: z.unknown().optional(),
  error: ErrorResponseSchema.shape.error.extend({
    kind: z.unknown().optional(),
    current: z.unknown().optional(),
    current_doc: z.unknown().optional(),
    statuses: z.unknown().optional(),
    existing_id: z.unknown().optional(),
    details: z.unknown().optional(),
  }),
});

async function errorFromResponse(response: Response, signal?: AbortSignal): Promise<ApiError> {
  let body: unknown;
  try {
    body = await response.json();
  } catch (cause) {
    preserveAbort(signal, cause);
    body = undefined;
  }
  return responseError(response.status, body, response.headers.get("Retry-After"));
}

function preserveAbort(signal: AbortSignal | undefined, cause: unknown) {
  if (cause instanceof DOMException && cause.name === "AbortError") throw cause;
  signal?.throwIfAborted();
}

export function responseError(status: number, body: unknown, retryAfterValue: string | null): ApiError {
  const parsed = errorWithDetailsSchema.safeParse(body);
  const retryAfter = retryAfterValue !== null && /^[1-9][0-9]{0,8}$/.test(retryAfterValue)
    ? Number(retryAfterValue)
    : undefined;

  if (!parsed.success) {
    return new ApiError("The server returned an unexpected error response", {
      status,
      code: "unknown",
      retryAfter,
    });
  }
  return new ApiError(parsed.data.error.message, {
    status,
    code: parsed.data.error.code,
    field: parsed.data.error.field,
    details: parseErrorDetails(parsed.data.error.code, {
      ...parsed.data.error,
      ...(parsed.data.current_doc !== undefined && parsed.data.error.current_doc === undefined
        ? { current_doc: parsed.data.current_doc }
        : {}),
    }),
    retryAfter,
  });
}

export const truncated = (headers: Headers) => headers.get("X-Baton-Truncated") === "true";

export function withQuery(path: string, params: Record<string, string | number | boolean | undefined>) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined) query.set(key, String(value));
  }
  return query.size ? `${path}?${query}` : path;
}

export function parseCreateInput<T>(schema: z.ZodType<T>, input: unknown): T {
  const parsed = schema.safeParse(input);
  if (parsed.success) return parsed.data;
  const issue = parsed.error.issues[0];
  throw new ApiError("Invalid create input", {
    status: 400,
    code: "validation",
    field: issue?.path[0]?.toString(),
  });
}

export function createRequestContext(options: ApiClientOptions): RequestContext {
  const fetchImpl = options.fetch ?? globalThis.fetch;
  const baseUrl = options.baseUrl.replace(/\/+$/, "");

  const getWorkspaceId = () => options.getWorkspaceId?.() ?? null;

  function requestHeaders(method: string, workspaceId = getWorkspaceId()) {
    const headers = new Headers();
    if (workspaceId) headers.set("X-Workspace-ID", workspaceId);
    const csrfToken = method === "GET" ? null : options.getCsrfToken?.();
    if (csrfToken) headers.set("X-CSRF-Token", csrfToken);
    return headers;
  }

  function request(path: RequestPath, init: RequestInput): Promise<void>;
  function request<T>(path: RequestPath, init: RequestInput, parse: (data: unknown, headers: Headers) => T): Promise<T>;
  async function request<T>(
    path: RequestPath,
    init: RequestInput,
    parse?: (data: unknown, headers: Headers) => T,
  ): Promise<T | void> {
    let url: string;
    let fetchOptions: RequestInit;
    try {
      const method = init.method ?? "GET";
      const headers = requestHeaders(method, init.workspaceId);
      if (init.body !== undefined) headers.set("Content-Type", "application/json");
      url = `${baseUrl}${typeof path === "string" ? path : path()}`;
      fetchOptions = {
        method,
        credentials: "include",
        redirect: "error",
        headers,
        signal: init.signal,
        body: init.multipart?.() ?? JSON.stringify(init.body),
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
      init.signal?.throwIfAborted();
      throw new ApiError("The API request could not reach the server", {
        status: 0,
        code: "network",
        cause,
      });
    }
    if (!response.ok) {
      throw await errorFromResponse(response, init.signal);
    }
    if (parse) {
      try {
        return parse(response.status === 204 ? undefined : await response.json(), response.headers);
      } catch (cause) {
        preserveAbort(init.signal, cause);
        throw new ApiError("The server returned an invalid success response", {
          status: response.status,
          code: "invalid_response",
          cause,
        });
      }
    }
  }

  async function requestText(path: RequestPath, init: RequestScope): Promise<string> {
    let url: string;
    let fetchOptions: RequestInit;
    try {
      const headers = requestHeaders("GET", init.workspaceId);
      url = `${baseUrl}${typeof path === "string" ? path : path()}`;
      fetchOptions = {
        method: "GET",
        credentials: "include",
        redirect: "error",
        headers,
        signal: init.signal,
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
      init.signal?.throwIfAborted();
      throw new ApiError("The API request could not reach the server", {
        status: 0,
        code: "network",
        cause,
      });
    }
    if (!response.ok) {
      throw await errorFromResponse(response, init.signal);
    }
    try {
      return await response.text();
    } catch (cause) {
      preserveAbort(init.signal, cause);
      throw new ApiError("The server returned an invalid success response", {
        status: response.status,
        code: "invalid_response",
        cause,
      });
    }
  }

  return { baseUrl, options, getWorkspaceId, requestHeaders, request, requestText };
}
