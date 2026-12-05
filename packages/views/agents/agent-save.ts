import { getCurrentWorkspaceId, refreshAgentSkills } from "@baton/core";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef } from "react";
import { useApi } from "../platform/api-context";
import { errorMessage } from "../shared/error-message";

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

export type SkillBindingFailure = { skillId: string; message: string };

/**
 * Binds skills to a newly created agent one at a time. The returned function resolves to the failed
 * bindings, or to undefined once the save scope has ended, in which case nothing more is bound.
 */
export function useBindAgentSkills(isCurrent: (scope: SaveScope | null) => scope is SaveScope) {
  const api = useApi();
  const client = useQueryClient();
  const bindSkill = useMutation({
    networkMode: "always",
    mutationFn: ({ scope, id, skillId }: { scope: SaveScope; id: string; skillId: string }) =>
      isCurrent(scope) ? api.bindAgentSkill(id, skillId, true) : Promise.resolve(undefined),
    onSuccess: async (saved, { scope, id }) => {
      if (!saved) return;
      await refreshAgentSkills(client, scope.workspaceId, id);
    },
  });

  return async (scope: SaveScope, id: string, skillIds: readonly string[]): Promise<SkillBindingFailure[] | undefined> => {
    const failures: SkillBindingFailure[] = [];
    for (const skillId of skillIds) {
      if (!isCurrent(scope)) return undefined;
      try {
        await bindSkill.mutateAsync({ scope, id, skillId });
      } catch (cause) {
        failures.push({ skillId, message: errorMessage(cause) });
      }
    }
    return isCurrent(scope) ? failures : undefined;
  };
}
