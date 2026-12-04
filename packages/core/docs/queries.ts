import { queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { ListDocsInput } from "./schema";

export function docsQueryOptions(api: ApiClient, wsId: string, filters: ListDocsInput = {}) {
  return queryOptions({
    queryKey: workKeys.docs(wsId, filters),
    queryFn: ({ signal }) => api.listDocs(filters, { workspaceId: wsId, signal }),
  });
}

export function useDocs(
  api: ApiClient,
  wsId: string,
  filters: ListDocsInput = {},
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...docsQueryOptions(api, wsId, filters),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function docFoldersQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.docFolders(wsId),
    queryFn: ({ signal }) => api.listDocFolders({ workspaceId: wsId, signal }),
  });
}

export function useDocFolders(
  api: ApiClient,
  wsId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...docFoldersQueryOptions(api, wsId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function docQueryOptions(api: ApiClient, wsId: string, docId: string) {
  return queryOptions({
    queryKey: workKeys.doc(wsId, docId),
    queryFn: ({ signal }) => api.getDoc(docId, { workspaceId: wsId, signal }),
  });
}

export function useDoc(
  api: ApiClient,
  wsId: string,
  docId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...docQueryOptions(api, wsId, docId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function docRevisionsQueryOptions(api: ApiClient, wsId: string, docId: string) {
  return queryOptions({
    queryKey: workKeys.docRevisions(wsId, docId),
    queryFn: ({ signal }) => api.listDocRevisions(docId, { workspaceId: wsId, signal }),
  });
}

export function useDocRevisions(
  api: ApiClient,
  wsId: string,
  docId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...docRevisionsQueryOptions(api, wsId, docId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function docCommentsQueryOptions(api: ApiClient, wsId: string, docId: string) {
  return queryOptions({
    queryKey: workKeys.docComments(wsId, docId),
    queryFn: ({ signal }) => api.listDocComments(docId, { workspaceId: wsId, signal }),
  });
}

export function useDocComments(
  api: ApiClient,
  wsId: string,
  docId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...docCommentsQueryOptions(api, wsId, docId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function useDocDiscussionRuns(api: ApiClient, wsId: string, docId: string) {
  return useQuery({
    queryKey: workKeys.docDiscussionRuns(wsId, docId),
    queryFn: ({ signal }) => api.listDocDiscussionRuns(docId, { workspaceId: wsId, signal }),
    refetchInterval: query => query.state.data?.runs.length ? 1_000 : false,
  });
}

export function useDocReference(api: ApiClient, wsId: string, id: string) {
  return useQuery({
    queryKey: [...workKeys.doc(wsId, id), "reference"],
    queryFn: ({ signal }) => api.getDocReference(id, { workspaceId: wsId, signal }),
  });
}

export function useDocRecoveredDrafts(
  api: ApiClient,
  wsId: string,
  docId: string,
  options?: { enabled?: boolean; seq?: number },
) {
  return useQuery({
    queryKey: [...workKeys.doc(wsId, docId), "recovered-drafts", options?.seq ?? 0],
    queryFn: ({ signal }) => api.listDocRecoveredDrafts(docId, { workspaceId: wsId, signal }),
    retry: false,
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function useDocRecoveredDraft(
  api: ApiClient,
  wsId: string,
  docId: string,
  draftId: string | null,
  options?: { enabled?: boolean },
) {
  return useQuery({
    queryKey: [...workKeys.doc(wsId, docId), "recovered-draft", draftId ?? ""],
    queryFn: ({ signal }) => api.getDocRecoveredDraft(docId, draftId!, { workspaceId: wsId, signal }),
    enabled: Boolean(draftId) && (options?.enabled ?? true),
    retry: false,
  });
}
