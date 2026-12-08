import { infiniteQueryOptions, queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { ApiError } from "../api/errors";
import { workKeys } from "../workspace/work-keys";
import type { IssueRunListFilters, RunEvent, RunEventPage, RunInputList, RunListFilters } from "./schema";

export function listRunInputs(
  client: Pick<ApiClient, "listRunInputs">,
  runId: string,
  scope?: RequestScope,
): Promise<RunInputList> {
  return client.listRunInputs(runId, scope);
}

export function runsQueryOptions(api: ApiClient, wsId: string, filters?: RunListFilters) {
  return queryOptions({ queryKey: workKeys.runs(wsId, filters), queryFn: ({ signal }) => api.listRuns(filters, { workspaceId: wsId, signal }) });
}

export function issueRunsQueryOptions(api: ApiClient, wsId: string, issueRef: string, filters?: IssueRunListFilters) {
  return queryOptions({ queryKey: workKeys.issueRuns(wsId, issueRef, filters),
    queryFn: ({ signal }) => api.listIssueRuns(issueRef, filters, { workspaceId: wsId, signal }) });
}

export function issueRunsInfiniteQueryOptions(
  api: ApiClient, wsId: string, issueRef: string, filters?: Omit<IssueRunListFilters, "cursor">,
) {
  return infiniteQueryOptions({
    queryKey: workKeys.issueRunsInfinite(wsId, issueRef, filters),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => api.listIssueRuns(issueRef, { ...filters, cursor: pageParam }, { workspaceId: wsId, signal }),
    getNextPageParam: last => last.nextCursor,
  });
}

export function activeIssueRunsQueryOptions(
  api: ApiClient, wsId: string, issueRef: string, status: "queued" | "claimed" | "running",
) {
  return queryOptions({
    queryKey: workKeys.issueRunsAll(wsId, issueRef, { status }),
    async queryFn({ signal }) {
      const runs = [];
      let cursor: string | undefined;
      do {
        const page = await api.listIssueRuns(issueRef, { status, cursor }, { workspaceId: wsId, signal });
        signal.throwIfAborted();
        runs.push(...page.runs);
        cursor = page.nextCursor;
      } while (cursor !== undefined);
      return runs;
    },
  });
}

export function runQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.run(wsId, id), queryFn: ({ signal }) => api.getRun(id, { workspaceId: wsId, signal }) });
}

export function runInputsQueryOptions(api: ApiClient, wsId: string, runId: string) {
  return queryOptions({
    queryKey: workKeys.runInputs(wsId, runId),
    queryFn: ({ signal }) => api.listRunInputs(runId, { workspaceId: wsId, signal }),
  });
}

export function useRunInputs(api: ApiClient, wsId: string, runId: string, options?: { enabled?: boolean }) {
  return useQuery({ ...runInputsQueryOptions(api, wsId, runId), enabled: options?.enabled });
}

export function runUsageQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.runUsage(wsId, id), queryFn: ({ signal }) => api.getRunUsage(id, { workspaceId: wsId, signal }) });
}

export function runCompareQueryOptions(api: ApiClient, wsId: string, leftRunId: string, rightRunId: string) {
  return queryOptions({
    queryKey: workKeys.runCompare(wsId, leftRunId, rightRunId),
    queryFn: ({ signal }) => api.compareRuns(leftRunId, rightRunId, { workspaceId: wsId, signal }),
  });
}

async function* readRunEventPages(
  api: Pick<ApiClient, "listRunEvents">, runId: string, afterSeq: number, signal: AbortSignal | undefined,
  workspaceId: string | null,
) {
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
    yield page;
    afterSeq = page.nextAfterSeq;
    if (!page.hasMore) return;
  }
}

export function drainRunEvents(
  api: Pick<ApiClient, "listRunEvents" | "getWorkspaceId">,
  runId: string, afterSeq?: number, signal?: AbortSignal, workspaceId?: string | null,
): Promise<RunEventPage>;
export function drainRunEvents(
  api: Pick<ApiClient, "listRunEvents">,
  runId: string, afterSeq: number | undefined, signal: AbortSignal | undefined, workspaceId: string,
): Promise<RunEventPage>;
export async function drainRunEvents(
  api: Pick<ApiClient, "listRunEvents"> & Partial<Pick<ApiClient, "getWorkspaceId">>,
  runId: string, afterSeq = 0, signal?: AbortSignal, workspaceId?: string | null,
): Promise<RunEventPage> {
  if (typeof api.getWorkspaceId !== "function") {
    if (typeof workspaceId !== "string" || !workspaceId) {
      throw new TypeError("workspaceId is required for a method-only run event reader");
    }
  } else if (workspaceId === undefined) {
    workspaceId = api.getWorkspaceId();
  }
  const events: RunEvent[] = [];
  for await (const page of readRunEventPages(api, runId, afterSeq, signal, workspaceId)) {
    signal?.throwIfAborted();
    events.push(...page.events);
    afterSeq = page.nextAfterSeq;
  }
  return { events, hasMore: false, nextAfterSeq: afterSeq };
}

export function runEventsQueryOptions(api: ApiClient, wsId: string, id: string) {
  const queryKey = workKeys.runEvents(wsId, id);
  return queryOptions<RunEventPage>({
    queryKey,
    async queryFn({ client, signal }) {
      const existing = client.getQueryData<RunEventPage>(queryKey) ?? { events: [], hasMore: false, nextAfterSeq: 0 };
      const accumulated = existing.events.slice();
      let lastPage: RunEventPage = existing;
      let appended = false;
      for await (const page of readRunEventPages(api, id, existing.nextAfterSeq, signal, wsId)) {
        signal.throwIfAborted();
        if (page.events.length > 0) {
          accumulated.push(...page.events);
          appended = true;
        }
        lastPage = page;
        if (page.hasMore) {
          client.setQueryData(queryKey, { ...page, events: accumulated.slice() });
        }
      }
      return appended ? { ...lastPage, events: accumulated } : { ...lastPage, events: existing.events };
    },
  });
}
