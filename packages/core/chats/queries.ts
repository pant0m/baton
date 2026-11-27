import { infiniteQueryOptions, queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import type { RunEvent, RunEventPage } from "../runs/schema";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { GetChatInput, ListChatsInput } from "./schema";

export const chatKeys = {
  all: (wsId: string) => workPrefixes.chats(wsId),
  list: (wsId: string, filters: ListChatsInput = {}) => workKeys.chats(wsId, filters),
  detailPrefix: (wsId: string) => workPrefixes.chat(wsId),
  detail: (wsId: string, id: string, options?: GetChatInput) => workKeys.chat(wsId, id, options),
  runEventsPrefix: (wsId: string, chatId?: string) => workPrefixes.chatRunEvents(wsId, chatId),
  runEvents: (wsId: string, chatId: string, runId: string) => workKeys.chatRunEvents(wsId, chatId, runId),
} as const;

export function chatsQueryOptions(api: ApiClient, wsId: string, options: ListChatsInput = {}) {
  return queryOptions({
    queryKey: chatKeys.list(wsId, options),
    queryFn: ({ signal }) => api.listChats(options, { workspaceId: wsId, signal }),
  });
}

export function chatsInfiniteQueryOptions(
  api: ApiClient,
  wsId: string,
  options: Omit<ListChatsInput, "cursor"> = {},
) {
  return infiniteQueryOptions({
    queryKey: [...chatKeys.list(wsId, options), "infinite"],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => api.listChats({ ...options, cursor: pageParam }, { workspaceId: wsId, signal }),
    getNextPageParam: last => last.nextCursor ?? undefined,
  });
}

export function chatQueryOptions(api: ApiClient, wsId: string, id: string, options?: GetChatInput) {
  return queryOptions({
    queryKey: chatKeys.detail(wsId, id, options),
    queryFn: ({ signal }) => api.getChat(id, options, { workspaceId: wsId, signal }),
  });
}

async function* readChatRunEventPages(
  api: Pick<ApiClient, "listChatRunEvents">,
  chatId: string,
  runId: string,
  afterSeq: number,
  signal: AbortSignal | undefined,
  workspaceId: string | null,
) {
  for (;;) {
    signal?.throwIfAborted();
    const page = await api.listChatRunEvents(chatId, runId, { afterSeq }, { signal, workspaceId });
    signal?.throwIfAborted();
    if (page.events.some((event, index) => event.seq !== afterSeq + index + 1) ||
        page.nextAfterSeq !== afterSeq + page.events.length ||
        (page.hasMore && page.events.length === 0)) {
      throw new ApiError("The server returned a noncontiguous run event page", {
        status: 200,
        code: "invalid_response",
      });
    }
    yield page;
    afterSeq = page.nextAfterSeq;
    if (!page.hasMore) return;
  }
}

export async function drainChatRunEvents(
  api: Pick<ApiClient, "listChatRunEvents"> & Partial<Pick<ApiClient, "getWorkspaceId">>,
  chatId: string,
  runId: string,
  afterSeq = 0,
  signal?: AbortSignal,
  workspaceId?: string | null,
): Promise<RunEventPage> {
  if (typeof api.getWorkspaceId !== "function") {
    if (typeof workspaceId !== "string" || !workspaceId) {
      throw new TypeError("workspaceId is required for a method-only chat run event reader");
    }
  } else if (workspaceId === undefined) {
    workspaceId = api.getWorkspaceId();
  }
  const events: RunEvent[] = [];
  for await (const page of readChatRunEventPages(api, chatId, runId, afterSeq, signal, workspaceId)) {
    signal?.throwIfAborted();
    events.push(...page.events);
    afterSeq = page.nextAfterSeq;
  }
  return { events, hasMore: false, nextAfterSeq: afterSeq };
}

export function chatRunEventsQueryOptions(api: ApiClient, wsId: string, chatId: string, runId: string) {
  const queryKey = chatKeys.runEvents(wsId, chatId, runId);
  return queryOptions({
    queryKey,
    async queryFn({ client, signal }) {
      let merged = client.getQueryData<RunEventPage>(queryKey) ?? { events: [], hasMore: false, nextAfterSeq: 0 };
      for await (const page of readChatRunEventPages(api, chatId, runId, merged.nextAfterSeq, signal, wsId)) {
        signal.throwIfAborted();
        merged = { ...page, events: page.events.length ? [...merged.events, ...page.events] : merged.events };
        if (page.hasMore) client.setQueryData(queryKey, merged);
      }
      return merged;
    },
  });
}

export function useChats(api: ApiClient, wsId: string, options: ListChatsInput & { enabled?: boolean } = {}) {
  const { enabled, ...input } = options;
  return useQuery({ ...chatsQueryOptions(api, wsId, input), enabled });
}

export function useInfiniteChats(
  api: ApiClient,
  wsId: string,
  options: Omit<ListChatsInput, "cursor"> & { enabled?: boolean } = {},
) {
  const { enabled, ...input } = options;
  return useInfiniteQuery({ ...chatsInfiniteQueryOptions(api, wsId, input), enabled });
}

export function useChat(api: ApiClient, wsId: string, id: string, options: GetChatInput & { enabled?: boolean } = {}) {
  const { enabled, ...input } = options;
  return useQuery({ ...chatQueryOptions(api, wsId, id, input), enabled });
}

export function useChatRunEvents(
  api: ApiClient,
  wsId: string,
  chatId: string,
  runId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({ ...chatRunEventsQueryOptions(api, wsId, chatId, runId), enabled: options?.enabled });
}
