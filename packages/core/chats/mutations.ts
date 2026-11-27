import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { parseBusyRunConflict } from "../api/errors";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { Chat, CreateChatInput, SendChatMessageInput, UpdateChatInput } from "./schema";

function refreshChat(client: QueryClient, wsId: string, chatId: string) {
  return Promise.all([
    invalidateWithFreshRead(client, { queryKey: workKeys.chat(wsId, chatId) }),
    invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
  ]);
}

function useChatWrite<TInput>(wsId: string, mutationFn: (input: TInput) => Promise<Chat>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async ({ id }) => {
      await refreshChat(client, wsId, id);
    },
  });
}

export function useCreateChat(api: ApiClient, wsId: string) {
  return useChatWrite(wsId, (input: CreateChatInput) => api.createChat(input));
}

export function useUpdateChat(api: ApiClient, wsId: string) {
  return useChatWrite(wsId, ({ id, input }: { id: string; input: UpdateChatInput }) => api.updateChat(id, input));
}

export function useSendChatMessage(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: SendChatMessageInput }) => api.sendChatMessage(id, input),
    onSuccess: async ({ runInput }, { id }) => {
      await Promise.all([
        refreshChat(client, wsId, id),
        runInput && invalidateWithFreshRead(client, { queryKey: workKeys.runInputs(wsId, runInput.runId), exact: true }),
      ]);
    },
    onError: async (error, { id }) => {
      if (parseBusyRunConflict(error)) {
        await refreshChat(client, wsId, id);
      }
    },
  });
}

export function useStopChatRun(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ chatId, runId }: { chatId: string; runId: string }) => api.stopChatRun(chatId, runId),
    onSuccess: async (_, { chatId, runId }) => {
      await Promise.all([
        refreshChat(client, wsId, chatId),
        invalidateWithFreshRead(client, { queryKey: workKeys.runInputs(wsId, runId), exact: true }),
      ]);
    },
  });
}

export function useAckChatDraftRecovery(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ chatId, runId }: { chatId: string; runId: string }) => api.ackChatDraftRecovery(chatId, runId),
    onSuccess: async (_, { chatId }) => {
      await refreshChat(client, wsId, chatId);
    },
  });
}

export function useArchiveChat(api: ApiClient, wsId: string) {
  return useChatWrite(wsId, (id: string) => api.archiveChat(id));
}

export function useRestoreChat(api: ApiClient, wsId: string) {
  return useChatWrite(wsId, (id: string) => api.restoreChat(id));
}

export function useDeleteChat(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteChat(id),
    onSuccess: async (_, id) => {
      client.removeQueries({ queryKey: workKeys.chat(wsId, id) });
      client.removeQueries({ queryKey: workPrefixes.chatRunEvents(wsId, id) });
      await invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) });
    },
  });
}

export const useCreateChatMutation = useCreateChat;
export const useUpdateChatMutation = useUpdateChat;
export const useSendChatMessageMutation = useSendChatMessage;
export const useStopChatRunMutation = useStopChatRun;
export const useAckChatDraftRecoveryMutation = useAckChatDraftRecovery;
export const useArchiveChatMutation = useArchiveChat;
export const useRestoreChatMutation = useRestoreChat;
export const useDeleteChatMutation = useDeleteChat;
