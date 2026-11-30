import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { refreshProjectIssues } from "../issues/cache";
import type { Project, ProjectList } from "../projects/schema";
import { workKeyEntityId, workKeys, workPrefixes } from "../workspace/work-keys";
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
      const invalidations = [client.invalidateQueries({ queryKey: workKeys.workflows(wsId) })];
      if (input.remap && Object.keys(input.remap).length) {
        const list = client.getQueryData<ProjectList>(workKeys.projects(wsId));
        const affectsProject = (id: string) => {
          const project = client.getQueryData<Project>(workKeys.project(wsId, id)) ?? list?.projects.find(entry => entry.id === id);
          return !project || project.workflowId === workflow.id;
        };
        invalidations.push(
          refreshProjectIssues(client, wsId, affectsProject),
          client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
          client.invalidateQueries({
            queryKey: workPrefixes.project(wsId),
            predicate: ({ queryKey }) => affectsProject(workKeyEntityId(queryKey) ?? ""),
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
      await client.invalidateQueries({ queryKey: workKeys.workflows(wsId) });
    },
  });
}

export function useSetDefaultWorkflowMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.setDefaultWorkflow(id, { workspaceId: wsId }),
    onSuccess: async (workflow) => {
      const key = workKeys.workflow(wsId, workflow.id);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, workflow);
      await Promise.all([
        client.invalidateQueries({ queryKey: workKeys.workflows(wsId) }),
        client.invalidateQueries({ queryKey: workPrefixes.workflow(wsId) }),
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
      ]);
    },
  });
}
