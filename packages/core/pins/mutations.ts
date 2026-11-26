import { useMutation, useQueryClient, type Mutation, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import { workKeys } from "../workspace/work-keys";
import type { CreatePinInput, PinList } from "./schema";

export function useCreatePinMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: CreatePinInput) => api.createPin(input),
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.pins(wsId), exact: true }),
  });
}

export function useDeletePinMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ itemType, itemId }: CreatePinInput) => api.deletePin(itemType, itemId),
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.pins(wsId), exact: true }),
  });
}

type ReorderQueue = {
  pending: Set<Mutation>;
  confirmed: PinList | undefined;
  optimistic: PinList | undefined;
  refresh: boolean;
};

const trackedReorders = new WeakSet<Mutation>();
const reorders = new WeakMap<QueryClient, Map<string, ReorderQueue>>();

export function useReorderPinsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  const queryKey = workKeys.pins(wsId);
  const filters = { queryKey, exact: true };
  const mutationKey = [...queryKey, "reorder"];
  const pendingReorders = () => client.getMutationCache().findAll({ mutationKey, exact: true, status: "pending" });
  const queues = reorders.get(client) ?? new Map<string, ReorderQueue>();
  reorders.set(client, queues);

  return useMutation({
    mutationKey,
    scope: { id: JSON.stringify(mutationKey) },
    mutationFn: (ids: readonly string[]) => api.reorderPins(ids),
    onMutate: async ids => {
      const mutation = pendingReorders().find(entry => entry.state.variables === ids && !trackedReorders.has(entry));
      if (!mutation) return;
      trackedReorders.add(mutation);
      await client.cancelQueries(filters);
      const active = pendingReorders();
      if (!active.includes(mutation)) return;

      const before = client.getQueryData<PinList>(queryKey);
      // Only reuse the rollback state if an earlier reorder still belongs to this identity.
      const previous = queues.get(wsId);
      const queue = previous && active.some(entry => previous.pending.has(entry))
        ? previous : { pending: new Set<Mutation>(), confirmed: before, optimistic: undefined, refresh: false };
      queues.set(wsId, queue);
      queue.pending.add(mutation);
      const context = { queue, mutation };
      if (!before || before.pins.length !== ids.length || new Set(ids).size !== ids.length) return context;
      const byId = new Map(before.pins.map(pin => [pin.id, pin]));
      const pins = ids.flatMap((id, position) => {
        const pin = byId.get(id);
        return pin ? [{ ...pin, position }] : [];
      });
      if (pins.length === ids.length) queue.optimistic = client.setQueryData<PinList>(queryKey, { pins });
      return context;
    },
    onSuccess: (data, _, context) => {
      if (!context || !pendingReorders().includes(context.mutation)) return;
      const { queue } = context;
      queue.confirmed = data;
      if (queue.pending.size === 1) client.setQueryData(queryKey, data);
    },
    onError: (error, _, context) => {
      if (!context || !pendingReorders().includes(context.mutation)) return;
      const { queue } = context;
      if (error instanceof ApiError && error.status === 400 && error.code === "validation" && error.field === "ids") {
        queue.refresh = true;
        if (queue.pending.size > 1) void client.invalidateQueries({ ...filters, refetchType: "none" });
      }
      if (queue.pending.size === 1 && queue.optimistic && client.getQueryData(queryKey) === queue.optimistic) {
        client.setQueryData(queryKey, queue.confirmed);
      }
    },
    onSettled: async (_data, _error, _ids, context) => {
      if (!context) return;
      const { queue, mutation } = context;
      queue.pending.delete(mutation);
      if (queue.pending.size || queues.get(wsId) !== queue) return;
      queues.delete(wsId);
      if (queue.refresh && pendingReorders().includes(mutation)) await client.invalidateQueries(filters);
    },
  });
}
