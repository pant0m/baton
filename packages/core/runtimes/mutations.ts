import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type {
  CreateRuntimeProfileInput, UpdateRuntimeProfileInput, UpdateRuntimeSharingInput, UpsertRuntimeRateLimitsInput,
} from "./schema";

// A forced refresh is a mutation rather than a refetch with different options: TanStack keeps the options of
// the last fetch, so a refresh queryFn could be replayed by later invalidations. Writing the result into the
// same key keeps runtime:changed invalidation working unchanged.
export function useRefreshRuntimeModelsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (runtimeId: string) => api.listRuntimeModels(runtimeId, { refresh: true }, { workspaceId: wsId }),
    onSuccess: async (data, runtimeId) => {
      const queryKey = workKeys.runtimeModels(wsId, runtimeId);
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, data);
    },
  });
}

// Same reasoning as the model refresh: a forced probe is written into the shared key instead of refetching.
export function useRefreshRuntimeProvidersMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (runtimeId: string) => api.listRuntimeProviders(runtimeId, { refresh: true }, { workspaceId: wsId }),
    onSuccess: async (data, runtimeId) => {
      const queryKey = workKeys.runtimeProviders(wsId, runtimeId);
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, data);
    },
  });
}

// Deleting a runtime unbinds its agents on the server, so both lists and any cached agent detail go stale.
export function useDeleteRuntimeMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runtimes(wsId), "delete"],
    mutationFn: (runtimeId: string) => api.deleteRuntime(runtimeId, { workspaceId: wsId }),
    onSuccess: async ({ deletedRuntimeId }) => {
      client.removeQueries({ queryKey: workKeys.runtimeModels(wsId, deletedRuntimeId), exact: true });
      client.removeQueries({ queryKey: workKeys.runtimeProviders(wsId, deletedRuntimeId), exact: true });
      client.removeQueries({ queryKey: workKeys.localSkills(wsId, deletedRuntimeId), exact: true });
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.agents(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.agent(wsId) }),
      ]);
    },
  });
}

// A rename or sharing change covers every runtime on the machine, and sharing decides who may list them.
export function useRenameRuntimeMachineMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runtimes(wsId), "rename"],
    mutationFn: ({ runtimeId, machineName }: { runtimeId: string; machineName: string }) =>
      api.renameRuntimeMachine(runtimeId, machineName, { workspaceId: wsId }),
    onSuccess: () => invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
  });
}

export function useUpdateRuntimeSharingMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runtimes(wsId), "sharing"],
    mutationFn: ({ runtimeId, input }: { runtimeId: string; input: UpdateRuntimeSharingInput }) =>
      api.updateRuntimeSharing(runtimeId, input, { workspaceId: wsId }),
    onSuccess: () => invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
  });
}

export function useCreateDaemonSetupTokenMutation(api: ApiClient, wsId: string) {
  return useMutation({
    mutationFn: () => api.createDaemonSetupToken({ workspaceId: wsId }),
  });
}

export function useCreateRuntimeProfile(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runtimeProfiles(wsId), "create"],
    mutationFn: (input: CreateRuntimeProfileInput) => api.createRuntimeProfile(input, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.runtimeProfiles(wsId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
      ]);
    },
  });
}

export function useUpdateRuntimeProfile(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runtimeProfiles(wsId), "update"],
    mutationFn: ({ id, input }: { id: string; input: UpdateRuntimeProfileInput }) =>
      api.updateRuntimeProfile(id, input, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.runtimeProfiles(wsId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
      ]);
    },
  });
}

export function useDeleteRuntimeProfile(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.runtimeProfiles(wsId), "delete"],
    mutationFn: (id: string) => api.deleteRuntimeProfile(id, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.runtimeProfiles(wsId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
      ]);
    },
  });
}

export function useUpsertRuntimeRateLimitsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.runtimeMetrics(wsId), "rate-limits"],
    mutationFn: ({ runtimeId, windows }: { runtimeId: string; windows: UpsertRuntimeRateLimitsInput["windows"] }) =>
      api.upsertRuntimeRateLimits(runtimeId, { windows }, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimeMetrics(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimes(wsId) }),
      ]);
    },
  });
}

export const useUpsertRuntimeRateLimits = useUpsertRuntimeRateLimitsMutation;
