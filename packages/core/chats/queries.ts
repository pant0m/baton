import { infiniteQueryOptions, queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import type { RunEvent, RunEventPage } from "../runs/schema";
import { workKeys } from "../workspace/work-keys";
import type { GetChatInput, ListChatsInput } from "./schema";

export function chatsQueryOptions(api: ApiClient, wsId: string, options: ListChatsInput = {}) {
  return queryOptions({
    queryKey: workKeys.chats(wsId, options),
    queryFn: ({ signal }) => api.listChats(options, { workspaceId: wsId, signal }),
  });
}

export function chatSummaryQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.chatSummary(wsId),
    queryFn: ({ signal }) => api.getChatSummary({ workspaceId: wsId, signal }),
    enabled: typeof api.getChatSummary === "function",
  });
}

export function chatPinnedAgentsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.chatPinnedAgents(wsId),
    queryFn: ({ signal }) => api.listChatPinnedAgents({ workspaceId: wsId, signal }),
    enabled: typeof api.listChatPinnedAgents === "function",
  });
}

export function chatsInfiniteQueryOptions(
  api: ApiClient,
  wsId: string,
  options: Omit<ListChatsInput, "cursor"> = {},
) {
  return infiniteQueryOptions({
    queryKey: workKeys.chatsInfinite(wsId, options),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => api.listChats({ ...options, cursor: pageParam }, { workspaceId: wsId, signal }),
    getNextPageParam: last => last.nextCursor ?? undefined,
  });
}

export function chatQueryOptions(api: ApiClient, wsId: string, id: string, options?: GetChatInput) {
  return queryOptions({
    queryKey: workKeys.chat(wsId, id, options),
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
  const queryKey = workKeys.chatRunEvents(wsId, chatId, runId);
  return queryOptions<RunEventPage>({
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

export type ChatIssueReceiptInput = {
  userId: string;
  chatId: string;
  messageId: string;
  /** The issue the chat message last published, which the receipt is checked against. */
  issueId: string | null;
};

/**
 * Reads the publish receipt of a chat message whose issue could not be loaded. When the receipt names another
 * live issue (the message was republished), that issue is read too.
 */
export function chatIssueReceiptQueryOptions(api: ApiClient, wsId: string, { userId, chatId, messageId, issueId }: ChatIssueReceiptInput) {
  return queryOptions({
    queryKey: workKeys.chatIssueReceipt(wsId, userId, chatId, messageId, issueId),
    async queryFn({ signal }) {
      const scope = { workspaceId: wsId, signal };
      const status = await api.getChatIssueReceipt(chatId, messageId, scope);
      const liveIssue = status.issueId && status.issueId !== issueId ? await api.getIssue(status.issueId, scope) : null;
      return { ...status, liveIssue };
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

export function chatSuggestionsQueryOptions(api: ApiClient, wsId: string, chatId: string, messageId?: string) {
  return queryOptions({
    queryKey: workKeys.chatSuggestions(wsId, chatId, messageId),
    queryFn: ({ signal }) => api.listChatSuggestions(chatId, { workspaceId: wsId, signal }),
  });
}

export function useChatPinnedAgents(
  api: ApiClient,
  wsId: string,
  options?: { enabled?: boolean },
) {
  const query = chatPinnedAgentsQueryOptions(api, wsId);
  return useQuery({ ...query, enabled: (options?.enabled ?? true) && query.enabled });
}

export function useChatSuggestions(
  api: ApiClient,
  wsId: string,
  chatId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({ ...chatSuggestionsQueryOptions(api, wsId, chatId), enabled: options?.enabled });
}
