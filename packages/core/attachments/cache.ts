import type { QueryClient } from "@tanstack/react-query";
import { invalidateWithFreshRead, issueDetailFilter } from "../issues/cache";
import { workKeys } from "../workspace/work-keys";

export async function refreshIssueAttachments(client: QueryClient, wsId: string, issueId: string) {
  await Promise.all([
    invalidateWithFreshRead(client, issueDetailFilter(client, wsId, issueId)),
    invalidateWithFreshRead(client, { queryKey: workKeys.issueAttachments(wsId, issueId), exact: true }),
    invalidateWithFreshRead(client, { queryKey: workKeys.comments(wsId, issueId), exact: true }),
  ]);
}
