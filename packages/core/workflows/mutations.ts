import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { refreshProjectIssues } from "../issues/cache";
import type { Project } from "../projects/schema";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateWorkflowInput, UpdateWorkflowInput } from "./schema";

export function useCreateWorkflowMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateWorkflowInput) => api.createWorkflow(input),
    onSuccess: async workflow => {
      client.setQueryData(workKeys.workflow(wsId, workflow.id), workflow);
      await client.invalidateQueries({ queryKey: workKeys.workflows(wsId) });
    },
  });
}

export function useUpdateWorkflowMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateWorkflowInput }) => api.updateWorkflow(id, input),
    onSuccess: async (workflow, { input }) => {
      const key = workKeys.workflow(wsId, workflow.id);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, workflow);
      const invalidations = [
        client.invalidateQueries({ queryKey: workKeys.workflows(wsId) }),
        client.invalidateQueries({
          queryKey: workPrefixes.projectWorkflowPreviews(wsId),
          predicate: ({ queryKey }) => queryKey[4] === workflow.id,
        }),
      ];
      if (input.remap && Object.keys(input.remap).length) {
        const list = client.getQueryData<{ projects: Project[] }>(workKeys.projects(wsId));
        const affectsProject = (id: string) => {
          const project = client.getQueryData<Project>(workKeys.project(wsId, id)) ?? list?.projects.find(entry => entry.id === id);
          return !project || project.workflowId === workflow.id;
        };
        invalidations.push(
          refreshProjectIssues(client, wsId, affectsProject),
          client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
          client.invalidateQueries({
            queryKey: workPrefixes.projects(wsId),
            predicate: ({ queryKey }) => affectsProject(String(queryKey[3])),
          }),
          client.invalidateQueries({
            queryKey: workPrefixes.projectWorkflowPreviews(wsId),
            predicate: ({ queryKey }) => affectsProject(String(queryKey[3])),
          }),
        );
      }
      await Promise.all(invalidations);
    },
  });
}

export function useDeleteWorkflowMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteWorkflow(id),
    onSuccess: async (_, id) => {
      client.removeQueries({ queryKey: workKeys.workflow(wsId, id), exact: true });
      client.removeQueries({
        queryKey: workPrefixes.projectWorkflowPreviews(wsId),
        predicate: ({ queryKey }) => queryKey[4] === id,
      });
      await client.invalidateQueries({ queryKey: workKeys.workflows(wsId) });
    },
  });
}
