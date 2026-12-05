import type { QueryClient } from "@tanstack/react-query";
import { workKeys } from "../workspace/work-keys";
import { InboxTabSchema, type InboxList } from "./schema";

/** Rows show the issue's current title, which the issue's realtime update carries. */
export function patchInboxIssueTitle(client: QueryClient, wsId: string, issueId: string, title: string) {
  for (const tab of InboxTabSchema.options) {
    client.setQueryData<InboxList>(workKeys.inbox(wsId, tab), current => {
      if (!current?.items.some(item => item.issueId === issueId && item.issueTitle !== title)) return current;
      return { ...current, items: current.items.map(item => item.issueId === issueId ? { ...item, issueTitle: title } : item) };
    });
  }
}
