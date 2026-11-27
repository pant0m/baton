import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import { workKeys } from "../workspace/work-keys";
import type { IssueRunListFilters, RunEvent, RunEventPage, RunListFilters } from "./schema";

export function runsQueryOptions(api: ApiClient, wsId: string, filters?: RunListFilters) {
  return queryOptions({ queryKey: workKeys.runs(wsId, filters), queryFn: () => api.listRuns(filters, { workspaceId: wsId }) });
}

export function issueRunsQueryOptions(api: ApiClient, wsId: string, issueRef: string, filters?: IssueRunListFilters) {
  return queryOptions({ queryKey: workKeys.issueRuns(wsId, issueRef, filters),
    queryFn: () => api.listIssueRuns(issueRef, filters, { workspaceId: wsId }) });
}

export function runQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.run(wsId, id), queryFn: () => api.getRun(id, { workspaceId: wsId }) });
}

export function runUsageQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.runUsage(wsId, id), queryFn: () => api.getRunUsage(id, { workspaceId: wsId }) });
}

export async function drainRunEvents(
  api: Pick<ApiClient, "listRunEvents">, runId: string, afterSeq = 0, signal?: AbortSignal, workspaceId?: string,
): Promise<RunEventPage> {
  const events: RunEvent[] = [];
  for (;;) {
    signal?.throwIfAborted();
    const page = await api.listRunEvents(runId, { afterSeq }, { signal, workspaceId });
    signal?.throwIfAborted();
    // Keep the cursor at the last contiguous event, even if a server page is malformed.
    if (page.events.some((event, index) => event.seq !== afterSeq + index + 1) ||
        page.nextAfterSeq !== afterSeq + page.events.length ||
        (page.hasMore && page.events.length === 0)) {
      throw new ApiError("The server returned a noncontiguous run event page", {
        status: 200, code: "invalid_response",
      });
    }
    events.push(...page.events);
    afterSeq = page.nextAfterSeq;
    if (!page.hasMore) return { events, hasMore: false, nextAfterSeq: afterSeq };
  }
}

export function runEventsQueryOptions(api: ApiClient, wsId: string, id: string) {
  const queryKey = workKeys.runEvents(wsId, id);
  return queryOptions({
    queryKey,
    async queryFn({ client, signal }) {
      const previous = client.getQueryData<RunEventPage>(queryKey);
      const page = await drainRunEvents(api, id, previous?.nextAfterSeq, signal, wsId);
      return previous && page.events.length === 0
        ? previous
        : { ...page, events: [...(previous?.events ?? []), ...page.events] };
    },
  });
}
