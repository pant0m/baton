import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead, refreshProjectIssues, removeUnobservedQueries } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { AddProjectResourceInput, UpdateProjectResourceInput } from "./resource-schema";
import type {
  AddProjectMemberInput, CreateProjectFolderInput, CreateProjectInput, Project, ProjectList,
  UpdateProjectFolderInput, UpdateProjectInput, UpdateProjectWorkflowInput,
} from "./schema";

function useProjectWrite<TInput>(
  wsId: string, mutationFn: (input: TInput) => Promise<Project>,
  { changesWorkflow, pinFields }: {
    changesWorkflow?: boolean;
    pinFields?: (variables: TInput) => Pick<UpdateProjectInput, "name" | "icon">;
  } = {},
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async (project, variables) => {
      const key = workKeys.project(wsId, project.id);
      const fields = pinFields?.(variables);
      const before = fields && (client.getQueryData<Project>(key) ??
        client.getQueryData<ProjectList>(workKeys.projects(wsId))?.projects.find(item => item.id === project.id));
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, project);
      const invalidations = [client.invalidateQueries({ queryKey: workKeys.projects(wsId) })];
      if (changesWorkflow) invalidations.push(refreshProjectIssues(client, wsId, id => id === project.id));
      if ((fields?.name !== undefined && before?.name !== project.name) ||
          (fields?.icon !== undefined && before?.icon !== project.icon)) {
        invalidations.push(invalidateWithFreshRead(client, { queryKey: workKeys.pins(wsId), exact: true }));
      }
      await Promise.all(invalidations);
    },
  });
}

export function useCreateProjectMutation(api: ApiClient, wsId: string) {
  return useProjectWrite(wsId, (input: CreateProjectInput) => api.createProject(input));
}

export function useUpdateProjectMutation(api: ApiClient, wsId: string) {
  return useProjectWrite(wsId, ({ id, input }: { id: string; input: UpdateProjectInput }) => api.updateProject(id, input), { pinFields: ({ input }) => input });
}

export function useUpdateProjectWorkflowMutation(api: ApiClient, wsId: string) {
  return useProjectWrite(wsId, ({ id, input }: { id: string; input: UpdateProjectWorkflowInput }) => api.updateProjectWorkflow(id, input), { changesWorkflow: true });
}

export function useArchiveProjectMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: { id: string }) => api.archiveProject(id, { workspaceId: wsId }),
    onSuccess: async ({ project, pausedAutopilotIds }) => {
      const key = workKeys.project(wsId, project.id);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, project);
      const invalidations: Promise<unknown>[] = [
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
        client.invalidateQueries({ queryKey: workKeys.projectActivities(wsId, project.id) }),
      ];
      if (pausedAutopilotIds.length > 0) {
        invalidations.push(client.invalidateQueries({ queryKey: workKeys.autopilots(wsId) }));
      }
      await Promise.all(invalidations);
    },
  });
}

export function useRestoreProjectMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: { id: string }) => api.restoreProject(id, { workspaceId: wsId }),
    onSuccess: async (project) => {
      const key = workKeys.project(wsId, project.id);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, project);
      await Promise.all([
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
        client.invalidateQueries({ queryKey: workKeys.projectActivities(wsId, project.id) }),
      ]);
    },
  });
}

export function useSubscribeProjectMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ projectId }: { projectId: string }) => api.subscribeProject(projectId, { workspaceId: wsId }),
    onSuccess: async (subscription, { projectId }) => {
      const key = workKeys.projectSubscription(wsId, projectId);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, subscription);
      await client.invalidateQueries({ queryKey: key, exact: true });
    },
  });
}

export function useUnsubscribeProjectMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ projectId }: { projectId: string }) => api.unsubscribeProject(projectId, { workspaceId: wsId }),
    onSuccess: async (subscription, { projectId }) => {
      const key = workKeys.projectSubscription(wsId, projectId);
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, subscription);
      await client.invalidateQueries({ queryKey: key, exact: true });
    },
  });
}

export function useDeleteProjectMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, acknowledgement }: { id: string; acknowledgement?: import("../api/errors").ProjectContents }) => api.deleteProject(id, acknowledgement),
    onSuccess: async (_, { id }) => {
      const detail = { queryKey: workKeys.project(wsId, id), exact: true };
      removeUnobservedQueries(client, detail);
      await client.cancelQueries({ ...detail, type: "inactive" });
      client.removeQueries({ queryKey: workKeys.projectResources(wsId, id), exact: true });
      client.removeQueries({ queryKey: workKeys.projectMembers(wsId, id), exact: true });
      client.removeQueries({ queryKey: workKeys.projectSubscription(wsId, id), exact: true });
      client.removeQueries({ queryKey: workKeys.projectProgress(wsId, id), exact: true });
      await Promise.all([
        invalidateWithFreshRead(client, detail, { shouldRestart: query => query.isActive() }),
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.pins(wsId), exact: true }),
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

export type AddProjectMemberVariables =
  | { projectId: string; userId: string; role?: string }
  | { projectId: string; input: AddProjectMemberInput };

export function useAddProjectMemberMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (variables: AddProjectMemberVariables) => {
      const input: AddProjectMemberInput = "input" in variables
        ? variables.input
        : { userId: variables.userId, ...(variables.role !== undefined ? { role: variables.role } : {}) };
      return api.addProjectMember(variables.projectId, input, { workspaceId: wsId });
    },
    onSuccess: async (_, { projectId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.projectMembers(wsId, projectId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.project(wsId, projectId), exact: true }),
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
      ]);
    },
  });
}

export const useAddProjectMember = useAddProjectMemberMutation;

export function useRemoveProjectMemberMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ projectId, userId }: { projectId: string; userId: string }) =>
      api.removeProjectMember(projectId, userId, { workspaceId: wsId }),
    onSuccess: async (_, { projectId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.projectMembers(wsId, projectId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.project(wsId, projectId), exact: true }),
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
      ]);
    },
  });
}

export const useRemoveProjectMember = useRemoveProjectMemberMutation;

export function useCreateProjectFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateProjectFolderInput) => api.createProjectFolder(input, { workspaceId: wsId }),
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.projectFolders(wsId) }),
  });
}

export function useUpdateProjectFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateProjectFolderInput }) =>
      api.updateProjectFolder(id, input, { workspaceId: wsId }),
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.projectFolders(wsId) }),
  });
}

export function useReorderProjectFoldersMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (ids: readonly string[]) => api.reorderProjectFolders(ids, { workspaceId: wsId }),
    onSettled: () => client.invalidateQueries({ queryKey: workKeys.projectFolders(wsId) }),
  });
}

export function useDeleteProjectFolderMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteProjectFolder(id, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: workKeys.projectFolders(wsId) }),
        client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
        client.invalidateQueries({ queryKey: workPrefixes.project(wsId) }),
      ]);
    },
  });
}
