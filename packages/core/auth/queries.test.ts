import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import { ApiError, createApiClient } from "../api/index";
import { meQueryOptions } from "./queries";

test.each([
  [new ApiError("Unauthorized", { status: 401, code: "unauthorized" }), 1],
  [new ApiError("Server error", { status: 500, code: "internal" }), 3],
  [new ApiError("Other error", { status: 0, code: "unknown" }), 1],
  [new Error("Unexpected error"), 1],
])("me retry policy for %s", async (error, attempts) => {
  const api = createApiClient({ baseUrl: "https://baton.test" });
  const getMe = vi.spyOn(api, "getMe").mockRejectedValue(error);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: 4, retryDelay: 0 } },
  });

  await expect(queryClient.fetchQuery(meQueryOptions(api))).rejects.toBe(error);

  expect(getMe).toHaveBeenCalledTimes(attempts);
});

test.each([
  ["request_failed", 1, 0],
  ["network", 3, 3],
])("me handles %s from the API client", async (code, attempts, fetchCalls) => {
  const cause = new TypeError("Request unavailable");
  const fetch = vi.fn<typeof globalThis.fetch>().mockRejectedValue(cause);
  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => {
      if (code === "request_failed") throw cause;
      return null;
    },
  });
  const getMe = vi.spyOn(api, "getMe");
  const queryClient = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });

  const error = await queryClient.fetchQuery(meQueryOptions(api)).catch((reason: unknown) => reason);
  expect(getMe).toHaveBeenCalledTimes(attempts);
  expect(fetch).toHaveBeenCalledTimes(fetchCalls);
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 0, code, cause });
});
