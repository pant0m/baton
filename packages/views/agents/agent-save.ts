import { getCurrentWorkspaceId } from "@baton/core";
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
