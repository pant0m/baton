import { MutationObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { createApiClient, type Me } from "../api/index";
import { tokenKeys } from "../workspace/tokens";
import { useLogoutMutation, useVerifyCodeMutation } from "./mutations";
import { authKeys, meQueryOptions } from "./queries";

let queryClient: QueryClient;

// Use the real observer to execute mutation callbacks without a DOM renderer.
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => queryClient,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => {
    const observer = new MutationObserver(queryClient, options);
    return { mutateAsync: observer.mutate };
  },
}));

const previousMe: Me = {
  user: { id: "old", email: "old@example.test", name: "Old user" },
  workspaces: [],
};
const nextUser = { id: "new", email: "new@example.test", name: "New user" };
const verification = { email: nextUser.email, code: "123456" };

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  });
  queryClient.setQueryData(authKeys.me, previousMe);
  queryClient.setQueryData(tokenKeys.all, { tokens: [{ id: "old-token" }] });
});

test("logout clears the previous identity and tokens", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(new Response(null, { status: 204 }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });

  await useLogoutMutation(api).mutateAsync();

  expect(queryClient.getQueryData(authKeys.me)).toBeUndefined();
  expect(queryClient.getQueryData(tokenKeys.all)).toBeUndefined();
  expect(queryClient.getQueryCache().getAll()).toEqual([]);
});

test("verify clears the previous identity and invalidates me", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({
    user: nextUser, is_new: false,
  }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const invalidate = vi.spyOn(queryClient, "invalidateQueries");

  await expect(useVerifyCodeMutation(api).mutateAsync(verification)).resolves.toEqual({
    user: nextUser, isNew: false,
  });

  expect(queryClient.getQueryData(authKeys.me)).toBeUndefined();
  expect(queryClient.getQueryData(tokenKeys.all)).toBeUndefined();
  expect(invalidate).toHaveBeenCalledWith({ queryKey: authKeys.me });
});

test("verify clears the old cache before refetching an observed me query", async () => {
  const nextMe: Me = { user: nextUser, workspaces: [] };
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ user: nextUser, is_new: false }))
    .mockImplementationOnce(async () => {
      expect(queryClient.getQueryData(authKeys.me)).toBeUndefined();
      expect(queryClient.getQueryData(tokenKeys.all)).toBeUndefined();
      return Response.json(nextMe);
    });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const unsubscribe = new QueryObserver(queryClient, meQueryOptions(api)).subscribe(() => {});
  try {
    await useVerifyCodeMutation(api).mutateAsync(verification);
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(queryClient.getQueryData(authKeys.me)).toEqual(nextMe);
  } finally {
    unsubscribe();
  }
});
