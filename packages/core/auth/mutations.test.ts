import { MutationObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { ApiError, createApiClient, type Me } from "../api/index";
import { tokenKeys } from "../workspace/tokens";
import { useCreateWorkspaceMutation } from "../workspace/mutations";
import { useDeleteAccountMutation, useLogoutMutation, useVerifyCodeMutation } from "./mutations";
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
  user: { id: "old", email: "old@example.test", name: "Old user", aboutMe: "", avatar: "", interfaceLanguage: null, timezone: null },
  workspaces: [],
};
const nextUser = { id: "new", email: "new@example.test", name: "New user", aboutMe: "", avatar: "", interfaceLanguage: null, timezone: null };
const nextMe: Me = { user: nextUser, workspaces: [] };
const verification = { email: nextUser.email, code: "123456" };

function unauthorizedResponse() {
  return Response.json({ error: { code: "unauthorized", message: "Unauthorized" } }, { status: 401 });
}

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  });
  queryClient.setQueryData(authKeys.me, previousMe);
  queryClient.setQueryData(tokenKeys.all, { tokens: [{ id: "old-token" }] });
});

test("logout clears the previous identity and tokens with no active observers", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(new Response(null, { status: 204 }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });

  await expect(useLogoutMutation(api).mutateAsync()).resolves.toEqual({ endSessionUrl: null });

  expect(queryClient.getQueryData(authKeys.me)).toBeUndefined();
  expect(queryClient.getQueryData(tokenKeys.all)).toBeUndefined();
  expect(queryClient.getQueryCache().getAll()).toEqual([]);
});

test("verify clears the previous identity and tokens with no active observers", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({
    user: nextUser, is_new: false,
  }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });

  await expect(useVerifyCodeMutation(api).mutateAsync(verification)).resolves.toEqual({
    user: nextUser, isNew: false,
  });

  expect(queryClient.getQueryData(authKeys.me)).toBeUndefined();
  expect(queryClient.getQueryData(tokenKeys.all)).toBeUndefined();
  expect(queryClient.getQueryCache().getAll()).toEqual([]);
});

test("logout notifies the mounted me observer and succeeds when its refetch returns 401", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(unauthorizedResponse());
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const observer = new QueryObserver(queryClient, meQueryOptions(api));
  const listener = vi.fn();
  const unsubscribe = observer.subscribe(listener);
  try {
    expect(observer.getCurrentResult().data).toEqual(previousMe);
    await expect(useLogoutMutation(api).mutateAsync()).resolves.toEqual({ endSessionUrl: null });

    const result = observer.getCurrentResult();
    expect(result.data).toBeUndefined();
    expect(result.isError).toBe(true);
    expect(result.error).toBeInstanceOf(ApiError);
    expect(result.error).toMatchObject({ status: 401, code: "unauthorized" });
    expect(listener).toHaveBeenCalled();
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(queryClient.getQueryCache().find({ queryKey: tokenKeys.all })).toBeUndefined();
  } finally {
    unsubscribe();
  }
});

test("verify gives the mounted me observer the new identity before resolving", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ user: nextUser, is_new: false }))
    .mockImplementationOnce(async () => {
      expect(queryClient.getQueryData(authKeys.me)).toBeUndefined();
      expect(queryClient.getQueryData(tokenKeys.all)).toBeUndefined();
      return Response.json(nextMe);
    });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const observer = new QueryObserver(queryClient, meQueryOptions(api));
  const unsubscribe = observer.subscribe(() => {});
  try {
    expect(observer.getCurrentResult().data).toEqual(previousMe);
    await useVerifyCodeMutation(api).mutateAsync(verification);

    expect(observer.getCurrentResult()).toMatchObject({ data: nextMe, isSuccess: true });
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    unsubscribe();
  }
});

test("verify moves a mounted me observer from 401 to signed in", async () => {
  queryClient.removeQueries({ queryKey: authKeys.me });
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(unauthorizedResponse())
    .mockResolvedValueOnce(Response.json({ user: nextUser, is_new: false }))
    .mockResolvedValueOnce(Response.json(nextMe));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const observer = new QueryObserver(queryClient, meQueryOptions(api));
  const unsubscribe = observer.subscribe(() => {});
  try {
    const initial = await observer.refetch();
    expect(initial.isError).toBe(true);
    expect(initial.error).toMatchObject({ status: 401 });

    await useVerifyCodeMutation(api).mutateAsync(verification);

    expect(observer.getCurrentResult()).toMatchObject({ data: nextMe, isSuccess: true });
    expect(fetch).toHaveBeenCalledTimes(3);
  } finally {
    unsubscribe();
  }
});

test.each(["logout", "verify"] as const)("%s clears stale data from a mounted disabled observer", async (operation) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(operation === "logout"
    ? new Response(null, { status: 204 })
    : Response.json({ user: nextUser, is_new: false }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const observer = new QueryObserver(queryClient, { ...meQueryOptions(api), enabled: false });
  const unsubscribe = observer.subscribe(() => {});
  try {
    expect(observer.getCurrentResult().data).toEqual(previousMe);
    if (operation === "logout") await useLogoutMutation(api).mutateAsync();
    else await useVerifyCodeMutation(api).mutateAsync(verification);
    expect(observer.getCurrentResult().data).toBeUndefined();
    expect(fetch).toHaveBeenCalledTimes(1);
  } finally {
    unsubscribe();
  }
});

test.each(["logout", "verify"] as const)("%s clears cached mutation results", async (operation) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(operation === "logout"
    ? new Response(null, { status: 204 })
    : Response.json({ user: nextUser, is_new: false }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const oldMutation = new MutationObserver(queryClient, {
    mutationFn: async () => ({ token: "old-plaintext-token" }),
  });
  await oldMutation.mutate();
  expect(queryClient.getMutationCache().getAll()).toHaveLength(1);

  if (operation === "logout") await useLogoutMutation(api).mutateAsync();
  else await useVerifyCodeMutation(api).mutateAsync(verification);

  expect(queryClient.getMutationCache().getAll()).toEqual([]);
});

test("create workspace updates the cached me before a failing refetch", async () => {
  const workspace = { id: "workspace", name: "Acme", slug: "acme", issuePrefix: "ACM", role: "owner", agentIssueCompletion: "allowed" };
  const cachedMe = { ...previousMe, workspaces: [{ ...workspace, id: "existing", slug: "existing" }] };
  const expectedMe = { ...cachedMe, workspaces: [...cachedMe.workspaces, workspace] };
  queryClient.setQueryData(authKeys.me, cachedMe);
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ ...workspace, issue_prefix: "ACM" }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const observer = new QueryObserver(queryClient, { ...meQueryOptions(api), retry: false });
  const unsubscribe = observer.subscribe(() => {});
  try {
    let meDuringRefetch: Me | undefined;
    fetch.mockImplementationOnce(async () => {
      meDuringRefetch = queryClient.getQueryData<Me>(authKeys.me);
      return Response.json({}, { status: 500 });
    });
    await expect(useCreateWorkspaceMutation(api).mutateAsync({
      name: workspace.name, slug: workspace.slug, issuePrefix: workspace.issuePrefix,
    })).resolves.toEqual(workspace);
    await expect.poll(() => observer.getCurrentResult().error).toMatchObject({ status: 500 });
    expect(meDuringRefetch).toEqual(expectedMe);
    expect(queryClient.getQueryData(authKeys.me)).toEqual(expectedMe);
  } finally {
    unsubscribe();
  }
});

test("deleting the account sends the confirmed workspaces and clears the previous identity", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ deleted: true }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "current-workspace" });

  await expect(useDeleteAccountMutation(api).mutateAsync({
    email: "old@example.test", code: "123456", workspaceIdsToDelete: ["solo"],
  })).resolves.toEqual({ deleted: true });

  const [url, init] = fetch.mock.calls[0]!;
  expect(String(url)).toBe("https://baton.test/api/me/deletion");
  expect(init?.method).toBe("POST");
  expect(new Headers(init?.headers).has("X-Workspace-ID")).toBe(false);
  expect(JSON.parse(String(init?.body))).toEqual({
    email: "old@example.test", code: "123456", workspace_ids_to_delete: ["solo"],
  });
  expect(queryClient.getQueryCache().getAll()).toEqual([]);
});

test("a refused account deletion keeps the cached identity", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(
    { error: { code: "account_deletion_changed", message: "changed" } }, { status: 409 },
  ));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });

  await expect(useDeleteAccountMutation(api).mutateAsync({
    email: "old@example.test", code: "123456", workspaceIdsToDelete: [],
  })).rejects.toMatchObject({ status: 409, code: "account_deletion_changed" });
  expect(queryClient.getQueryData(authKeys.me)).toEqual(previousMe);
});
