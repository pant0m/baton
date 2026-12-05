import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead, removeUnobservedQueries } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type {
  CreateSkillInput, ImportSkillGitHubInput, SkillImportResult,
  ImportSkillRuntimeInput, ImportSkillUploadInput, UpsertSkillFileInput, UpdateSkillInput,
} from "./schema";

function useSkillWrite<TInput, TData>(
  wsId: string,
  mutationFn: (input: TInput) => Promise<TData>,
  changedId: (result: TData, input: TInput) => string | undefined,
  { affectsBindings = false, deletes = false } = {},
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async (result, input) => {
      const id = changedId(result, input);
      if (id === undefined) return;
      const detail = { queryKey: workKeys.skill(wsId, id), exact: true };
      const history = { queryKey: workKeys.skillRevisions(wsId, id) };
      if (deletes) {
        for (const filters of [detail, history]) {
          removeUnobservedQueries(client, { ...filters, predicate: query => query.state.fetchStatus === "idle" });
        }
      }
      const invalidations = [
        invalidateWithFreshRead(client, { queryKey: workKeys.skills(wsId), exact: true }),
        invalidateWithFreshRead(client, detail, { evictUnobservedOnNotFound: deletes ? () => true : undefined }),
        // Every content write may append a revision; the snapshots of existing revisions never change.
        invalidateWithFreshRead(client, { ...history, exact: true }),
      ];
      if (affectsBindings) {
        invalidations.push(invalidateWithFreshRead(
          client, { queryKey: workPrefixes.agentSkills(wsId) },
          { shouldRestart: query => query.getObserversCount() > 0 },
        ));
      }
      await Promise.all(invalidations);
    },
  });
}

export function useCreateSkillMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, (input: CreateSkillInput) => api.createSkill(input), skill => skill.id);
}

export function useUpdateSkillMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, ({ id, input }: { id: string; input: UpdateSkillInput }) => api.updateSkill(id, input),
    skill => skill.id, { affectsBindings: true });
}

export function useDeleteSkillMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, (id: string) => api.deleteSkill(id), (_, id) => id, { affectsBindings: true, deletes: true });
}

export function useUpsertSkillFileMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, ({ id, input }: { id: string; input: UpsertSkillFileInput }) => api.upsertSkillFile(id, input),
    (_, { id }) => id);
}

export function useDeleteSkillFileMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, ({ id, path }: { id: string; path: string }) => api.deleteSkillFile(id, path), (_, { id }) => id);
}

function importedSkillId({ skill }: SkillImportResult) {
  return skill?.id;
}

export function useImportSkillUploadMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, (input: ImportSkillUploadInput) => api.importSkillUpload(input), importedSkillId, { affectsBindings: true });
}

export function useImportSkillGitHubMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, (input: ImportSkillGitHubInput) => api.importSkillGitHub(input), importedSkillId, { affectsBindings: true });
}

export function useImportSkillRuntimeMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, (input: ImportSkillRuntimeInput) => api.importSkillRuntime(input), importedSkillId, { affectsBindings: true });
}

export function useRefreshSkillMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, (id: string) => api.refreshSkill(id), skill => skill.id, { affectsBindings: true });
}

export function useRollbackSkillMutation(api: ApiClient, wsId: string) {
  return useSkillWrite(wsId, ({ id, revision }: { id: string; revision: number }) =>
    api.rollbackSkill(id, revision, { workspaceId: wsId }), skill => skill.id, { affectsBindings: true });
}

function useAgentSkillWrite<TInput extends { agentId: string }, TData>(
  wsId: string, mutationFn: (input: TInput) => Promise<TData>,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: (_, { agentId }) => invalidateWithFreshRead(client, { queryKey: workKeys.agentSkills(wsId, agentId), exact: true }),
  });
}

export function useBindAgentSkillMutation(api: ApiClient, wsId: string) {
  return useAgentSkillWrite(wsId, ({ agentId, skillId, enabled }: { agentId: string; skillId: string; enabled: boolean }) =>
    api.bindAgentSkill(agentId, skillId, enabled));
}

export function useUnbindAgentSkillMutation(api: ApiClient, wsId: string) {
  return useAgentSkillWrite(wsId, ({ agentId, skillId }: { agentId: string; skillId: string }) =>
    api.unbindAgentSkill(agentId, skillId));
}
