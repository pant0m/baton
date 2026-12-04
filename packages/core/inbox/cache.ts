import type { QueryClient } from "@tanstack/react-query";
import { workPrefixes } from "../workspace/work-keys";
import type { InboxList } from "./schema";

/** Rows show the issue's current title, which the issue's realtime update carries. */
export function patchInboxIssueTitle(client: QueryClient, wsId: string, issueId: string, title: string) {
  client.setQueriesData<InboxList>({ queryKey: workPrefixes.inbox(wsId) }, current => {
    if (!current?.items.some(item => item.issueId === issueId && item.issueTitle !== title)) return current;
    return { ...current, items: current.items.map(item => item.issueId === issueId ? { ...item, issueTitle: title } : item) };
  });
}
