import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { InboxTab } from "./schema";

export function fetchInbox(client: ApiClient, tab?: InboxTab, scope?: RequestScope) {
  return client.listInbox(tab, scope);
}

export function inboxQueryOptions(api: ApiClient, workspaceId: string, tab: InboxTab = "inbox") {
  return queryOptions({
    queryKey: workKeys.inbox(workspaceId, tab),
    queryFn: ({ signal }) => fetchInbox(api, tab, { workspaceId, signal }),
  });
}
