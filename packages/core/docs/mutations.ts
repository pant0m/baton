import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead, removeUnobservedQueries } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type {
  CreateDocCommentInput,
  CreateDocFolderInput,
  CreateDocInput,
  CreatePrivateDocInput,
  DocDetail,
  MoveDocFolderInput,
  MoveDocInput,
  RollbackDocInput,
  SetDocVisibilityInput,
  UpdateDocCommentInput,
  UpdateDocFolderInput,
  UpdateDocInput,
} from "./schema";

async function syncSavedDoc(client: ReturnType<typeof useQueryClient>, wsId: string, saved: DocDetail) {
  const detailKey = workKeys.doc(wsId, saved.id);
  await client.cancelQueries({ queryKey: detailKey, exact: true });
  client.setQueryData<DocDetail>(detailKey, saved);
  await Promise.all([
    invalidateWithFreshRead(client, { queryKey: workPrefixes.docs(wsId), exact: false }),
    invalidateWithFreshRead(client, { queryKey: workKeys.docRevisions(wsId, saved.id), exact: true }),
  ]);
}

export function useCreateDocMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "create"],
    mutationFn: (input: CreateDocInput) => api.createDoc(input, { workspaceId: wsId }),
    onSuccess: (created) => syncSavedDoc(client, wsId, created),
  });
}

export function useCreatePrivateDocMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "create-private"],
    mutationFn: (input: CreatePrivateDocInput) => api.createPrivateDoc(input, { workspaceId: wsId }),
    onSuccess: (created) => syncSavedDoc(client, wsId, created),
  });
}

export function useSetDocVisibilityMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "visibility"],
    mutationFn: ({ id, input }: { id: string; input: SetDocVisibilityInput }) =>
      api.setDocVisibility(id, input, { workspaceId: wsId }),
    onSuccess: async (saved) => {
      await syncSavedDoc(client, wsId, saved);
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.docComments(wsId, saved.id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.docDiscussionRuns(wsId, saved.id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.workspaceSearch(wsId), exact: false }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.inbox(wsId), exact: false }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId), exact: false }),
      ]);
    },
  });
}

export function useUpdateDocMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "update"],
    mutationFn: ({ id, input }: { id: string; input: UpdateDocInput }) =>
      api.updateDoc(id, input, { workspaceId: wsId }),
    onSuccess: (updated) => syncSavedDoc(client, wsId, updated),
  });
}

export function useMoveDocMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "move"],
    mutationFn: ({ id, input }: { id: string; input: MoveDocInput }) =>
      api.moveDoc(id, input, { workspaceId: wsId }),
    onSuccess: (moved) => syncSavedDoc(client, wsId, moved),
  });
}

export function useDeleteDocMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "delete"],
    mutationFn: (id: string) => api.deleteDoc(id, { workspaceId: wsId }),
    onSuccess: async (_, id) => {
      const detailKey = workKeys.doc(wsId, id);
      await client.cancelQueries({ queryKey: detailKey, exact: true });
      removeUnobservedQueries(client, { queryKey: detailKey, exact: true });
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.docs(wsId), exact: false }),
        invalidateWithFreshRead(client, { queryKey: workKeys.docRevisions(wsId, id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.docComments(wsId, id), exact: true }),
      ]);
    },
  });
}

export function useRollbackDocMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docs(wsId), "rollback"],
    mutationFn: ({ id, input }: { id: string; input: RollbackDocInput }) =>
      api.rollbackDoc(id, input, { workspaceId: wsId }),
    onSuccess: (rolledBack) => syncSavedDoc(client, wsId, rolledBack),
  });
}

export function useCreateDocCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docComments(wsId), "create"],
    mutationFn: ({ docId, input }: { docId: string; input: CreateDocCommentInput }) =>
      api.createDocComment(docId, input, { workspaceId: wsId }),
    onSuccess: async (comment, { docId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.docComments(wsId, docId) }),
        ...(comment.chatId
          ? [invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId), exact: false })]
          : []),
      ]);
    },
  });
}

export function useUpdateDocCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docComments(wsId), "update"],
    mutationFn: ({ docId, commentId, input }: { docId: string; commentId: string; input: UpdateDocCommentInput }) =>
      api.updateDocComment(docId, commentId, input, { workspaceId: wsId }),
    onSuccess: async (_, { docId }) => {
      await invalidateWithFreshRead(client, { queryKey: workKeys.docComments(wsId, docId), exact: true });
    },
  });
}

export function useDeleteDocCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docComments(wsId), "delete"],
    mutationFn: ({ docId, commentId }: { docId: string; commentId: string }) =>
      api.deleteDocComment(docId, commentId, { workspaceId: wsId }),
    onSuccess: async (_, { docId }) => {
      await invalidateWithFreshRead(client, { queryKey: workKeys.docComments(wsId, docId) });
    },
  });
}

export function useCreateDocFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docFolders(wsId), "create"],
    mutationFn: (input: CreateDocFolderInput) => api.createDocFolder(input, { workspaceId: wsId }),
    onSuccess: async () => {
      await invalidateWithFreshRead(client, { queryKey: workPrefixes.docFolders(wsId), exact: true });
    },
  });
}

export function useUpdateDocFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docFolders(wsId), "update"],
    mutationFn: ({ id, input }: { id: string; input: UpdateDocFolderInput }) =>
      api.updateDocFolder(id, input, { workspaceId: wsId }),
    onSuccess: async () => {
      await invalidateWithFreshRead(client, { queryKey: workPrefixes.docFolders(wsId), exact: true });
    },
  });
}

export function useMoveDocFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docFolders(wsId), "move"],
    mutationFn: ({ id, input }: { id: string; input: MoveDocFolderInput }) =>
      api.moveDocFolder(id, input, { workspaceId: wsId }),
    onSuccess: async () => {
      await invalidateWithFreshRead(client, { queryKey: workPrefixes.docFolders(wsId), exact: true });
    },
  });
}

export function useDeleteDocFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.docFolders(wsId), "delete"],
    mutationFn: (id: string) => api.deleteDocFolder(id, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.docFolders(wsId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.docs(wsId), exact: false }),
      ]);
    },
  });
}
