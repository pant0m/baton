import type { QueryClient } from "@tanstack/react-query";
import { issueDetailFilter } from "../issues/cache";
import { workKeys } from "../workspace/work-keys";

export async function refreshIssueAttachments(client: QueryClient, wsId: string, issueId: string) {
  await Promise.all([
    client.invalidateQueries(issueDetailFilter(client, wsId, issueId)),
    client.invalidateQueries({ queryKey: workKeys.issueAttachments(wsId, issueId), exact: true }),
    client.invalidateQueries({ queryKey: workKeys.comments(wsId, issueId), exact: true }),
  ]);
}
