import { queryOptions, useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { invalidateWithFreshRead } from "./cache";
import type {
  CreateChatWakeupInput,
  CreateIssueWakeupInput,
  UpdateWakeupInput,
  Wakeup,
} from "./wakeups-schema";

export * from "./wakeups-schema";
export { describeWakeup, wakeupRemainingTime } from "./wakeup-description";

export function issueWakeupsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({
    queryKey: workKeys.issueWakeups(wsId, issueId),
    queryFn: ({ signal }) => api.listIssueWakeups(issueId, { workspaceId: wsId, signal }),
  });
}

export function useIssueWakeups(
  api: ApiClient,
  wsId: string,
  issueId: string,
  options?: { enabled?: boolean },
) {
  const supported = typeof (api as Partial<ApiClient>).listIssueWakeups === "function";
  return useQuery({
    ...issueWakeupsQueryOptions(api, wsId, issueId),
    enabled: Boolean(issueId) && supported && (options?.enabled ?? true),
  });
}

export function chatWakeupsQueryOptions(api: ApiClient, wsId: string, chatId: string) {
  return queryOptions({
    queryKey: workKeys.chatWakeups(wsId, chatId),
    queryFn: ({ signal }) => api.listChatWakeups(chatId, { workspaceId: wsId, signal }),
  });
}

export function useChatWakeups(
  api: ApiClient,
  wsId: string,
  chatId: string,
  options?: { enabled?: boolean },
) {
  const supported = typeof (api as Partial<ApiClient>).listChatWakeups === "function";
  return useQuery({
    ...chatWakeupsQueryOptions(api, wsId, chatId),
    enabled: Boolean(chatId) && supported && (options?.enabled ?? true),
  });
}

async function refreshWakeupScope(
  client: QueryClient,
  wsId: string,
  target: { issueId?: string | null; chatId?: string | null },
) {
  const jobs: Promise<unknown>[] = [];
  if (target.issueId) {
    jobs.push(
      invalidateWithFreshRead(client, { queryKey: workKeys.issueWakeups(wsId, target.issueId), exact: true }),
      invalidateWithFreshRead(client, { queryKey: workKeys.activities(wsId, target.issueId) }),
      invalidateWithFreshRead(client, { queryKey: workPrefixes.issues(wsId) }),
    );
  }
  if (target.chatId) {
    jobs.push(
      invalidateWithFreshRead(client, { queryKey: workKeys.chatWakeups(wsId, target.chatId), exact: true }),
      invalidateWithFreshRead(client, { queryKey: workKeys.chat(wsId, target.chatId) }),
      invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
    );
  }
  if (jobs.length === 0) {
    jobs.push(
      invalidateWithFreshRead(client, { queryKey: workPrefixes.issueWakeups(wsId) }),
      invalidateWithFreshRead(client, { queryKey: workPrefixes.chatWakeups(wsId) }),
    );
  }
  await Promise.all(jobs);
}

export function useCreateIssueWakeupMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueWakeups(wsId), "create"],
    mutationFn: ({ issueId, input }: { issueId: string; input: CreateIssueWakeupInput }) =>
      api.createIssueWakeup(issueId, input, { workspaceId: wsId }),
    onSuccess: async (wakeup, { issueId }) => {
      await refreshWakeupScope(client, wsId, { issueId: wakeup.issueId ?? issueId });
    },
  });
}

export function useCreateChatWakeupMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.chatWakeups(wsId), "create"],
    mutationFn: ({ chatId, input }: { chatId: string; input: CreateChatWakeupInput }) =>
      api.createChatWakeup(chatId, input, { workspaceId: wsId }),
    onSuccess: async (wakeup, { chatId }) => {
      await refreshWakeupScope(client, wsId, { chatId: wakeup.chatId ?? chatId });
    },
  });
}

export function useUpdateWakeupMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueWakeups(wsId), "update"],
    mutationFn: ({
      id,
      input,
    }: {
      id: string;
      input: UpdateWakeupInput;
      issueId?: string | null;
      chatId?: string | null;
    }) => api.updateWakeup(id, input, { workspaceId: wsId }),
    onSuccess: async (wakeup: Wakeup, variables) => {
      await refreshWakeupScope(client, wsId, {
        issueId: wakeup.issueId ?? variables.issueId,
        chatId: wakeup.chatId ?? variables.chatId,
      });
    },
  });
}

export function useDeleteWakeupMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueWakeups(wsId), "delete"],
    mutationFn: ({ id }: { id: string; issueId?: string | null; chatId?: string | null }) =>
      api.deleteWakeup(id, { workspaceId: wsId }),
    onSuccess: async (_, variables) => {
      await refreshWakeupScope(client, wsId, {
        issueId: variables.issueId,
        chatId: variables.chatId,
      });
    },
  });
}
