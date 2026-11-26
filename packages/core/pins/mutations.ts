import { useMutation, useQueryClient } from "@tanstack/react-query";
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

export function useReorderPinsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  const queryKey = workKeys.pins(wsId);
  const filters = { queryKey, exact: true };
  const mutationKey = [...queryKey, "reorder"];
  const hasOverlap = () => client.isMutating({ mutationKey, exact: true }) > 1;

  return useMutation({
    mutationKey,
    scope: { id: JSON.stringify(mutationKey) },
    mutationFn: (ids: readonly string[]) => api.reorderPins(ids),
    onMutate: async ids => {
      await client.cancelQueries(filters);
      const before = client.getQueryData<PinList>(queryKey);
      const overlapping = hasOverlap();
      if (!before || before.pins.length !== ids.length || new Set(ids).size !== ids.length) return { overlapping };
      const byId = new Map(before.pins.map(pin => [pin.id, pin]));
      const pins = ids.flatMap((id, position) => {
        const pin = byId.get(id);
        return pin ? [{ ...pin, position }] : [];
      });
      if (pins.length !== ids.length) return { overlapping };
      const written = client.setQueryData<PinList>(queryKey, { pins });
      return { before, written, overlapping };
    },
    onSuccess: data => {
      if (!hasOverlap()) client.setQueryData(queryKey, data);
    },
    onError: async (error, _, context) => {
      const changedSet = error instanceof ApiError && error.status === 400 && error.code === "validation" && error.field === "ids";
      if (context?.written && client.getQueryData(queryKey) === context.written) client.setQueryData(queryKey, context.before);
      if (changedSet || context?.overlapping) await client.invalidateQueries(filters);
    },
  });
}
