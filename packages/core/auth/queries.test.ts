import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import { ApiError, createApiClient } from "../api/index";
import { meQueryOptions } from "./queries";

test.each([
  [new ApiError("Unauthorized", { status: 401, code: "unauthorized" }), 1],
  [new ApiError("Server error", { status: 500, code: "internal" }), 3],
  [new ApiError("Network error", { status: 0, code: "network" }), 3],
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
