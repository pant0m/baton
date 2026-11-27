import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateSquadInput, Squad, UpdateSquadInput } from "./schema";

function useSquadWrite<TInput>(wsId: string, mutationFn: (input: TInput) => Promise<Squad>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async ({ id }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.squad(wsId, id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.squads(wsId) }),
      ]);
    },
  });
}

export function useCreateSquad(api: ApiClient, wsId: string) {
  return useSquadWrite(wsId, (input: CreateSquadInput) => api.createSquad(input));
}

export function useUpdateSquad(api: ApiClient, wsId: string) {
  return useSquadWrite(wsId, ({ id, input }: { id: string; input: UpdateSquadInput }) => api.updateSquad(id, input));
}

export function useArchiveSquad(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.archiveSquad(id),
    onSuccess: async ({ squad, transferredIssues, transferredWorkflowSteps }) => {
      const invalidations: Promise<unknown>[] = [
        invalidateWithFreshRead(client, { queryKey: workKeys.squad(wsId, squad.id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.squads(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runs(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }),
      ];
      if (transferredIssues > 0) {
        invalidations.push(
          invalidateWithFreshRead(client, { queryKey: workPrefixes.issues(wsId) }),
          invalidateWithFreshRead(client, { queryKey: workPrefixes.issue(wsId) }),
        );
      }
      if (transferredWorkflowSteps > 0) {
        invalidations.push(
          invalidateWithFreshRead(client, { queryKey: workKeys.workflows(wsId), exact: true }),
          invalidateWithFreshRead(client, { queryKey: workPrefixes.workflows(wsId) }),
        );
      }
      await Promise.all(invalidations);
    },
  });
}

export const useCreateSquadMutation = useCreateSquad;
export const useUpdateSquadMutation = useUpdateSquad;
export const useArchiveSquadMutation = useArchiveSquad;
