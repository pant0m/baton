// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { afterEach, expect, test } from "vitest";
import { applyRealtimeEvents, InboxListSchema, workKeys, type InboxList } from "../index";

const ws = "a0a3d76d-4d83-4dda-84b0-f1cf453f0890";
const time = "2026-12-04T01:00:00Z";
const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
afterEach(() => client.clear());

function inboxItem(id: string, issueId: string | null, issueTitle: string) {
  return {
    id, workspace_id: ws, user_id: "user", issue_id: issueId, issue_identifier: issueId ? "BAT-1" : "",
    issue_title: issueTitle, kind: "comment_mention", title: "BAT-1 Old title", body: "", created_at: time,
  };
}

test("issue:updated shows the issue's new title on inbox rows without refetching the inbox", () => {
  for (const tab of ["inbox", "archived"] as const) {
    client.setQueryData(workKeys.inbox(ws, tab), InboxListSchema.parse({
      items: [inboxItem(`${tab}-1`, "issue", "Old title"), inboxItem(`${tab}-2`, "other", "Other issue"), inboxItem(`${tab}-3`, null, "")],
      unread_count: 1,
    }));
  }
  applyRealtimeEvents(client, ws, [{
    type: "issue:updated", workspace_id: ws, actor: null,
    payload: { id: "issue", identifier: "BAT-1", title: "Renamed title" },
  }]);
  for (const tab of ["inbox", "archived"] as const) {
    const key = workKeys.inbox(ws, tab);
    expect(client.getQueryData<InboxList>(key)?.items.map(item => item.issueTitle)).toEqual(["Renamed title", "Other issue", ""]);
    expect(client.getQueryState(key)?.isInvalidated).toBe(false);
  }
});
