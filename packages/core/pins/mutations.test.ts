// @vitest-environment node
import { MutationObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createApiClient, PinListSchema, pinsQueryOptions, useReorderPinsMutation } from "../index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

const ws = "workspace";
const pin = {
  id: "pin", item_type: "issue", item_id: "issue", title: "Before", identifier: "BAT-1",
  icon: null, position: 3, created_at: "2026-11-27T01:00:00Z",
};

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test.each(["success", "failure"])("reorder preserves a newer refetch and refreshes again at drain on %s", async outcome => {
  let respond!: (response: Response) => void;
  const old = new Promise<Response>(resolve => { respond = resolve; });
  const refetched = { pins: [{ ...pin, title: "Refetched", position: 0 }] };
  const latest = { pins: [{ ...pin, title: "Newest", position: 0 }] };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(old)
    .mockResolvedValueOnce(Response.json(refetched)).mockResolvedValueOnce(Response.json(latest));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new QueryObserver(client, {
    ...pinsQueryOptions(api, ws), initialData: PinListSchema.parse({ pins: [pin] }),
  });
  const titles: (string | undefined)[] = [];
  const stop = observer.subscribe(result => titles.push(result.data?.pins[0]?.title));
  try {
    const result = useReorderPinsMutation(api, ws).mutateAsync([pin.id]).catch((error: unknown) => error);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
    await observer.refetch();
    expect(observer.getCurrentResult().data).toEqual(PinListSchema.parse(refetched));
    titles.length = 0;
    respond(outcome === "success" ? Response.json({ pins: [{ ...pin, title: "Stale" }] })
      : Response.json({ error: { code: "internal", message: "Failed" } }, { status: 500 }));
    await result;
    expect(titles).not.toContain("Stale");
    expect(titles).not.toContain("Before");
    expect(observer.getCurrentResult().data).toEqual(PinListSchema.parse(latest));
    expect(fetch.mock.calls.map(([url]) => url)).toEqual(["/api/pins/order", "/api/pins", "/api/pins"]);
  } finally {
    stop();
  }
});

test("a structurally equal refetch still supersedes an older reorder response", async () => {
  let respond!: (response: Response) => void;
  const old = new Promise<Response>(resolve => { respond = resolve; });
  const unchanged = { pins: [{ ...pin, position: 0 }] };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(old)
    .mockResolvedValueOnce(Response.json(unchanged)).mockResolvedValueOnce(Response.json(unchanged));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new QueryObserver(client, {
    ...pinsQueryOptions(api, ws), initialData: PinListSchema.parse(unchanged),
  });
  const titles: (string | undefined)[] = [];
  const stop = observer.subscribe(result => titles.push(result.data?.pins[0]?.title));
  try {
    const pending = useReorderPinsMutation(api, ws).mutateAsync([pin.id]);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
    const before = observer.getCurrentResult().data;
    await observer.refetch();
    expect(observer.getCurrentResult().data).toBe(before);
    respond(Response.json({ pins: [{ ...pin, title: "Stale" }] }));
    await pending;
    expect(titles).not.toContain("Stale");
    expect(observer.getCurrentResult().data).toBe(before);
    expect(fetch).toHaveBeenCalledTimes(3);
  } finally {
    stop();
  }
});

test("draining a failed reorder supersedes a subscriber's initial pins fetch", async () => {
  let failReorder!: (response: Response) => void;
  const reorderResponse = new Promise<Response>(resolve => { failReorder = resolve; });
  let finishStaleRead!: (response: Response) => void;
  const staleRead = new Promise<Response>(resolve => { finishStaleRead = resolve; });
  const newest = { pins: [{ ...pin, title: "Newest" }] };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(reorderResponse)
    .mockReturnValueOnce(staleRead).mockResolvedValueOnce(Response.json(newest));
  const api = createApiClient({ baseUrl: "", fetch });
  const reorder = useReorderPinsMutation(api, ws).mutateAsync([pin.id]).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  const observer = new QueryObserver(client, pinsQueryOptions(api, ws));
  const stop = observer.subscribe(() => {});
  try {
    expect(fetch).toHaveBeenCalledTimes(2);
    failReorder(Response.json({ error: { code: "internal", message: "Failed" } }, { status: 500 }));
    // Let onSettled start its refetch before letting the earlier read complete.
    await vi.waitFor(() => expect(client.getQueryState(observer.options.queryKey)?.isInvalidated ||
      observer.getCurrentResult().data).toBeTruthy());
    finishStaleRead(Response.json({ pins: [pin] }));
    await expect(reorder).resolves.toMatchObject({ code: "internal" });
    expect(observer.getCurrentResult().data).toEqual(PinListSchema.parse(newest));
    expect(fetch).toHaveBeenCalledTimes(3);
  } finally {
    stop();
  }
});
