import type { InvalidateOptions, QueryClient } from "@tanstack/react-query";
import { issueDetailFilter } from "../issues/cache";
import { workKeys } from "../workspace/work-keys";

export async function refreshIssueAttachments(client: QueryClient, wsId: string, issueId: string, options?: InvalidateOptions) {
  await Promise.all([
    client.invalidateQueries(issueDetailFilter(client, wsId, issueId), options),
    client.invalidateQueries({ queryKey: workKeys.issueAttachments(wsId, issueId), exact: true }, options),
    client.invalidateQueries({ queryKey: workKeys.comments(wsId, issueId), exact: true }, options),
  ]);
}
