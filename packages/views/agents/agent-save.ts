import { getCurrentWorkspaceId, workKeys, workPrefixes, type Agent } from "@baton/core";
import type { QueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef } from "react";

export type SaveScope = { workspaceId: string };

/**
 * A save scope is replaced whenever the workspace changes and cleared on unmount, so an async save that
 * resolves later can tell whether its dialog is still the one on screen, even after switching back.
 */
export function useSaveScope(workspaceId: string) {
  const active = useRef<SaveScope | null>(null);
  useLayoutEffect(() => {
    active.current = { workspaceId };
    return () => { active.current = null; };
  }, [workspaceId]);
  return {
    current: () => active.current,
    isCurrent: (scope: SaveScope | null): scope is SaveScope =>
      scope !== null && scope === active.current && scope.workspaceId === getCurrentWorkspaceId(),
  };
}

export async function cacheSavedAgent(client: QueryClient, workspaceId: string, saved: Agent, isCurrent: () => boolean) {
  const list = { queryKey: workPrefixes.agents(workspaceId) };
  const detail = { queryKey: workKeys.agent(workspaceId, saved.id), exact: true };
  await Promise.all([client.cancelQueries(list), client.cancelQueries(detail)]);
  client.setQueryData(detail.queryKey, saved);
  const refetchType = isCurrent() ? "active" : "none";
  void client.invalidateQueries({ ...list, refetchType });
  void client.invalidateQueries({ ...detail, refetchType });
}
