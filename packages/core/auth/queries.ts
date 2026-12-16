import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import type { AuthProviders } from "../api/schema";

export const authKeys = {
  me: ["me"] as const,
  providers: ["auth-providers"] as const,
  sessions: ["sessions"] as const,
  accountDeletion: ["account-deletion"] as const,
  cliRemote: (code: string) => ["cli-remote-login", code] as const,
};

export const defaultAuthProviders: AuthProviders = {
  emailCode: true,
  providers: [],
};

export function shouldRetryRequest(failureCount: number, error: unknown): boolean {
  return failureCount < 2
    && error instanceof ApiError
    && error.code !== "bad_gateway"
    && error.code !== "gateway_timeout"
    && (error.code === "network" || error.status >= 500);
}

export function meQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.me,
    queryFn: ({ signal }) => api.getMe({ signal }),
    retry: shouldRetryRequest,
  });
}

export function authProvidersQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.providers,
    queryFn: async ({ signal }) => {
      if (typeof api.getAuthProviders !== "function") return defaultAuthProviders;
      try {
        return await api.getAuthProviders({ signal });
      } catch {
        return defaultAuthProviders;
      }
    },
    retry: false,
  });
}

/** What deleting the account would do now; always refetched so the confirmation matches the server. */
export function accountDeletionPreflightQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.accountDeletion,
    queryFn: ({ signal }) => api.getAccountDeletionPreflight({ signal }),
    staleTime: 0,
    retry: shouldRetryRequest,
  });
}

export function sessionsQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.sessions,
    queryFn: ({ signal }) => api.listSessions({ signal }),
    retry: shouldRetryRequest,
  });
}

export function cliRemoteLoginQueryOptions(api: ApiClient, code: string) {
  return queryOptions({
    queryKey: authKeys.cliRemote(code),
    queryFn: ({ signal }) => api.getCliRemoteLogin(code, { signal }),
    staleTime: 0,
    retry: shouldRetryRequest,
  });
}
