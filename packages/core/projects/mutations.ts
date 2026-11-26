import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead, refreshProjectIssues, removeUnobservedQueries } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { AddProjectResourceInput, UpdateProjectResourceInput } from "./resource-schema";
import type { CreateProjectInput, Project, UpdateProjectInput, UpdateProjectWorkflowInput } from "./schema";

function useProjectWrite<TInput>(
  wsId: string, mutationFn: (input: TInput) => Promise<Project>, changesWorkflow = false,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async project => {
      const key = workKeys.project(wsId, project.id);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, project);
      const invalidations = [client.invalidateQueries({ queryKey: workKeys.projects(wsId) })];
      if (changesWorkflow) {
        invalidations.push(
          client.invalidateQueries({ queryKey: [...workPrefixes.projectWorkflowPreviews(wsId), project.id] }),
          refreshProjectIssues(client, wsId, id => id === project.id),
        );
      }
      await Promise.all(invalidations);
    },
  });
}

export function useCreateProjectMutation(api: ApiClient, wsId: string) {
  return useProjectWrite(wsId, (input: CreateProjectInput) => api.createProject(input));
}

export function useUpdateProjectMutation(api: ApiClient, wsId: string) {
  return useProjectWrite(wsId, ({ id, input }: { id: string; input: UpdateProjectInput }) => api.updateProject(id, input));
}

export function useUpdateProjectWorkflowMutation(api: ApiClient, wsId: string) {
  return useProjectWrite(wsId, ({ id, input }: { id: string; input: UpdateProjectWorkflowInput }) => api.updateProjectWorkflow(id, input), true);
}

export function useDeleteProjectMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteProject(id),
    onSuccess: async (_, id) => {
      const detail = { queryKey: workKeys.project(wsId, id), exact: true };
      removeUnobservedQueries(client, detail);
      client.removeQueries({ queryKey: workKeys.projectResources(wsId, id), exact: true });
      client.removeQueries({ queryKey: [...workPrefixes.projectWorkflowPreviews(wsId), id] });
      await Promise.all([
        invalidateWithFreshRead(client, detail),
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
        client.invalidateQueries({ queryKey: workKeys.pins(wsId), exact: true }),
        refreshProjectIssues(client, wsId, projectId => projectId === id, true),
      ]);
    },
  });
}

function useResourceMutation<TInput extends { projectId: string }, TData>(
  wsId: string, mutationFn: (input: TInput) => Promise<TData>,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: (_, { projectId }) => client.invalidateQueries({ queryKey: workKeys.projectResources(wsId, projectId) }),
  });
}

export function useAddProjectResourceMutation(api: ApiClient, wsId: string) {
  return useResourceMutation(wsId, ({ projectId, input }: { projectId: string; input: AddProjectResourceInput }) =>
    api.addProjectResource(projectId, input));
}

export function useUpdateProjectResourceMutation(api: ApiClient, wsId: string) {
  return useResourceMutation(wsId, ({ projectId, resourceId, input }: {
    projectId: string; resourceId: string; input: UpdateProjectResourceInput;
  }) => api.updateProjectResource(projectId, resourceId, input));
}

export function useRemoveProjectResourceMutation(api: ApiClient, wsId: string) {
  return useResourceMutation(wsId, ({ projectId, resourceId }: { projectId: string; resourceId: string }) =>
    api.removeProjectResource(projectId, resourceId));
}
