import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { refreshInbox } from "../workspace/invalidation";
import type { ArchiveAllInboxInput, IssueSnoozeResult, SnoozeInboxItemInput, SnoozeIssueInput } from "./schema";

export function markInboxRead(client: ApiClient, id: string, scope?: WriteScope) {
  return client.markInboxRead(id, scope);
}

export function markInboxUnread(client: ApiClient, id: string, scope?: WriteScope) {
  return client.markInboxUnread(id, scope);
}

export function markAllInboxRead(client: ApiClient, scope?: WriteScope) {
  return client.markAllInboxRead(scope);
}

export function archiveInboxItem(client: ApiClient, id: string, scope?: WriteScope) {
  return client.archiveInboxItem(id, scope);
}

export function archiveAllInbox(client: ApiClient, input: ArchiveAllInboxInput, scope?: WriteScope) {
  return client.archiveAllInbox(input, scope);
}

export function unarchiveInboxItem(client: ApiClient, id: string, scope?: WriteScope) {
  return client.unarchiveInboxItem(id, scope);
}

export function snoozeInboxItem(client: ApiClient, id: string, snoozedUntil: string, scope?: WriteScope) {
  return client.snoozeInboxItem(id, snoozedUntil, scope);
}

export function unsnoozeInboxItem(client: ApiClient, id: string, scope?: WriteScope) {
  return client.unsnoozeInboxItem(id, scope);
}

export function snoozeIssue(client: ApiClient, issueRef: string, snoozedUntil: string, scope?: WriteScope) {
  return client.snoozeIssue(issueRef, snoozedUntil, scope);
}

export function unsnoozeIssue(client: ApiClient, issueRef: string, scope?: WriteScope) {
  return client.unsnoozeIssue(issueRef, scope);
}

function useInboxMutation<TInput, TResult = void>(wsId: string, mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => refreshInbox(queryClient, wsId),
  });
}

export function useMarkInboxReadMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, (id: string) => markInboxRead(api, id, { workspaceId: wsId }));
}

export function useMarkInboxUnreadMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, (id: string) => markInboxUnread(api, id, { workspaceId: wsId }));
}

export function useMarkAllInboxReadMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, () => markAllInboxRead(api, { workspaceId: wsId }));
}

export function useArchiveInboxItemMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, (id: string) => archiveInboxItem(api, id, { workspaceId: wsId }));
}

/** Archives the listed items that are still in the given tab; the server ignores the rest. */
export function useArchiveAllInboxMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, (input: ArchiveAllInboxInput) => archiveAllInbox(api, input, { workspaceId: wsId }));
}

export function useUnarchiveInboxItemMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, (id: string) => unarchiveInboxItem(api, id, { workspaceId: wsId }));
}

export function useSnoozeInboxItemMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, ({ id, snoozedUntil }: SnoozeInboxItemInput) =>
    snoozeInboxItem(api, id, snoozedUntil, { workspaceId: wsId }));
}

export function useUnsnoozeInboxItemMutation(api: ApiClient, wsId: string) {
  return useInboxMutation(wsId, (id: string) => unsnoozeInboxItem(api, id, { workspaceId: wsId }));
}

export function useSnoozeIssueMutation(api: ApiClient, wsId: string) {
  return useInboxMutation<SnoozeIssueInput, IssueSnoozeResult>(wsId, ({ issueRef, snoozedUntil }) =>
    snoozeIssue(api, issueRef, snoozedUntil, { workspaceId: wsId }));
}

export function useUnsnoozeIssueMutation(api: ApiClient, wsId: string) {
  return useInboxMutation<string, IssueSnoozeResult>(wsId, (issueRef) =>
    unsnoozeIssue(api, issueRef, { workspaceId: wsId }));
}
