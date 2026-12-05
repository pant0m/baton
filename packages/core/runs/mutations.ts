import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeyEntityId, workKeys, workPrefixes } from "../workspace/work-keys";
import { resetRunEventCaches } from "./cache";
import type { FallbackRunInputResult } from "./schema";

export function fallbackRunInput(
  client: Pick<ApiClient, "fallbackRunInput">,
  runId: string,
  inputId: string,
  scope?: { workspaceId?: string | null },
): Promise<FallbackRunInputResult> {
  return client.fallbackRunInput(runId, inputId, scope);
}

export function useCancelRunMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runs(wsId), "cancel"],
    mutationFn: (id: string) => api.cancelRun(id, { workspaceId: wsId }),
    onSuccess: async ({ id, issueId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0 || (issueId !== null && workKeyEntityId(query.queryKey) === issueId),
        }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runs(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0,
        }),
      ]);
    },
  });
}

export function useRetryRunMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runs(wsId), "retry"],
    mutationFn: (id: string) => api.retryRun(id, { workspaceId: wsId }),
    onSuccess: async (retried, originalId) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, originalId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, retried.id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0 || (retried.issueId !== null && workKeyEntityId(query.queryKey) === retried.issueId),
        }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runs(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0,
        }),
      ]);
    },
  });
}

export interface PurgeRunTranscriptVariables {
  runId: string;
  /** The chat whose detail lists the run, for a chat run. */
  chatId?: string | null;
}

export function usePurgeRunTranscriptMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runs(wsId), "purge-transcript"],
    mutationFn: ({ runId }: PurgeRunTranscriptVariables) => api.purgeRunTranscript(runId, { workspaceId: wsId }),
    onSuccess: async (_purge, { runId, chatId }) => {
      const observed = { shouldRestart: (query: { getObserversCount(): number }) => query.getObserversCount() > 0 };
      await Promise.all([
        resetRunEventCaches(client, wsId, runId),
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, runId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }, observed),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runs(wsId) }, observed),
        ...(chatId ? [invalidateWithFreshRead(client, { queryKey: workKeys.chat(wsId, chatId) }, observed)] : []),
      ]);
    },
  });
}

export function useFallbackRunInput(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runs(wsId), "fallback-input"],
    mutationFn: ({ runId, inputId }: { runId: string; inputId: string }) =>
      api.fallbackRunInput(runId, inputId, { workspaceId: wsId }),
    onSuccess: async ({ input, run }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.runInputs(wsId, input.runId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, input.runId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, run.id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0 || (run.issueId !== null && workKeyEntityId(query.queryKey) === run.issueId),
        }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runs(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0,
        }),
      ]);
    },
  });
}

export const useFallbackRunInputMutation = useFallbackRunInput;
