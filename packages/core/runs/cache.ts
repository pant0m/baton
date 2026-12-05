import type { QueryClient } from "@tanstack/react-query";
import { chatRunEventsKeyIds, workKeys, workPrefixes } from "../workspace/work-keys";

/**
 * Drops the cached events of a run whose log was purged. Event queries resume after their cached cursor, so a reader
 * would otherwise keep showing the deleted events.
 */
export async function resetRunEventCaches(client: QueryClient, wsId: string, runId: string) {
  await Promise.all([
    client.resetQueries({ queryKey: workKeys.runEvents(wsId, runId), exact: true }),
    client.resetQueries({
      queryKey: workPrefixes.chatRunEvents(wsId),
      predicate: ({ queryKey }) => chatRunEventsKeyIds(queryKey)?.runId === runId,
    }),
  ]);
}
