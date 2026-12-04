import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError, parseBusyRunConflict } from "../api/errors";
import { invalidateWithFreshRead, writeIssue } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type {
  Chat,
  ChatDetail,
  ChatQueuedAction,
  CreateChatInput,
  PublishChatIssueBundleInput,
  SendChatMessageInput,
  SynthesizeChatDraftInput,
  UpdateChatInput,
} from "./schema";

function applyUpdatedChatToDetail(client: QueryClient, wsId: string, updated: Chat) {
  client.setQueryData(workKeys.chat(wsId, updated.id), (prev: unknown) => {
    if (!prev || typeof prev !== "object" || !("chat" in prev)) return prev;
    return { ...(prev as ChatDetail), chat: updated };
  });
}

function refreshChat(client: QueryClient, wsId: string, chatId: string) {
  return Promise.all([
    invalidateWithFreshRead(client, { queryKey: workKeys.chat(wsId, chatId) }),
    invalidateWithFreshRead(client, { queryKey: workKeys.chatSummary(wsId) }),
    invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
  ]);
}

export function useRefreshChatSuggestions(api: ApiClient, wsId: string, chatId: string, messageId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => api.refreshChatSuggestions(chatId, messageId, { workspaceId: wsId }),
    onSuccess: batch => client.setQueryData(workKeys.chatSuggestions(wsId, chatId, messageId), batch),
  });
}

export function useMarkChatRead(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ chatId, messageId }: { chatId: string; messageId: string }) =>
      api.markChatRead(chatId, messageId, { workspaceId: wsId }),
    retry: (failures, error) => failures === 0 && error instanceof ApiError && (error.status === 0 || error.status >= 500),
    onSuccess: () => Promise.all([
      invalidateWithFreshRead(client, { queryKey: workKeys.chatSummary(wsId) }),
      invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
    ]),
  });
}

export function useSetChatPinned(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ chatId, pinned }: { chatId: string; pinned: boolean }) => api.setChatPinned(chatId, pinned, { workspaceId: wsId }),
    onSuccess: () => invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
  });
}

function useChatWrite<TInput>(wsId: string, mutationFn: (input: TInput) => Promise<Chat>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async (chat) => {
      applyUpdatedChatToDetail(client, wsId, chat);
      await refreshChat(client, wsId, chat.id);
    },
  });
}

export function useCreateChat(api: ApiClient, wsId: string) {
  return useChatWrite(wsId, (input: CreateChatInput) => api.createChat(input));
}

export function useUpdateChat(api: ApiClient, wsId: string) {
  return useChatWrite(wsId, ({ id, input }: { id: string; input: UpdateChatInput }) => api.updateChat(id, input));
}

function removeChatDraftAttachments(client: QueryClient, wsId: string, chatId: string, ids: readonly string[]) {
  if (!ids.length) return;
  client.setQueriesData<ChatDetail>({ queryKey: workKeys.chat(wsId, chatId) }, detail => detail && ({
    ...detail,
    draftAttachments: detail.draftAttachments.filter(file => !ids.includes(file.id)),
  }));
}

export function useDeleteChatDraftAttachment(api: ApiClient, wsId: string, chatId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteAttachment(id),
    onSuccess: (_, id) => {
      removeChatDraftAttachments(client, wsId, chatId, [id]);
      return invalidateWithFreshRead(client, { queryKey: workKeys.chat(wsId, chatId) });
    },
  });
}

export function useSendChatMessage(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: SendChatMessageInput }) => api.sendChatMessage(id, input),
    onSuccess: async ({ runInput }, { id, input }) => {
      removeChatDraftAttachments(client, wsId, id, input.attachment_ids ?? []);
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
    mutationFn: ({ chatId, runId, queuedAction }: { chatId: string; runId: string; queuedAction?: ChatQueuedAction }) =>
      api.stopChatRun(chatId, runId, queuedAction),
    onSuccess: async ({ restoredAttachments }, { chatId, runId }) => {
      if (restoredAttachments?.length) {
        client.setQueriesData<ChatDetail>({ queryKey: workKeys.chat(wsId, chatId) }, detail => detail && ({
          ...detail,
          draftAttachments: restoredAttachments,
        }));
      }
      await Promise.all([
        refreshChat(client, wsId, chatId),
        invalidateWithFreshRead(client, { queryKey: workKeys.runInputs(wsId, runId), exact: true }),
      ]);
    },
    onError: async (error, { chatId }) => {
      if (error instanceof ApiError && (error.code === "busy_run_state_changed" || error.code === "run_already_finished")) {
        await refreshChat(client, wsId, chatId);
      }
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
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.chatSummary(wsId) }),
      ]);
    },
  });
}

export function useSynthesizeChatDraft(api: ApiClient, wsId: string) {
  return useMutation({
    mutationFn: ({ chatId, input }: { chatId: string; input?: SynthesizeChatDraftInput }) =>
      api.synthesizeChatDraft(chatId, input, { workspaceId: wsId }),
  });
}

export function usePublishChatIssueBundle(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ chatId, input }: { chatId: string; input: PublishChatIssueBundleInput }) =>
      api.publishChatIssueBundle(chatId, input, { workspaceId: wsId }),
    onSuccess: async (bundle, { chatId }) => {
      writeIssue(client, wsId, bundle.parent);
      await Promise.all([
        refreshChat(client, wsId, chatId),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issues(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issue(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueChildren(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueSubtaskGraph(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.squadActiveGraph(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.chatIssueReceipts(wsId) }),
        bundle.parent.projectId
          ? invalidateWithFreshRead(client, { queryKey: workKeys.projects(wsId) })
          : undefined,
      ]);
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
export const useSynthesizeChatDraftMutation = useSynthesizeChatDraft;
export const usePublishChatIssueBundleMutation = usePublishChatIssueBundle;
