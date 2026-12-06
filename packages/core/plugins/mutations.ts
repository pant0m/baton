import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { refreshPlugins } from "../workspace/invalidation";
import { workKeys } from "../workspace/work-keys";
import type {
  CreatePluginInput,
  InstallGitPluginInput,
  InstallPluginTemplateInput,
  PreviewGitPluginInput,
  PreviewPluginUIInput,
  RemoveAgentPluginInput,
  ReplacePluginUIInput,
  SetAgentPluginInput,
  SyncGitPluginInput,
  SyncGitPluginOptions,
  UpdatePluginInput,
} from "./schema";

export function installPluginTemplate(client: ApiClient, input: InstallPluginTemplateInput, scope?: WriteScope) {
  return client.installPluginTemplate(input, scope);
}

export function previewGitPlugin(client: ApiClient, input: PreviewGitPluginInput, scope?: WriteScope) {
  return client.previewGitPlugin(input, scope);
}

export function installGitPlugin(client: ApiClient, input: InstallGitPluginInput, scope?: WriteScope) {
  return client.installGitPlugin(input, scope);
}

export function syncGitPlugin(client: ApiClient, id: string, options?: SyncGitPluginOptions, scope?: WriteScope) {
  return client.syncGitPlugin(id, options, scope);
}

export function createPlugin(client: ApiClient, input: CreatePluginInput, scope?: WriteScope) {
  return client.createPlugin(input, scope);
}

export function updatePlugin(client: ApiClient, id: string, input: UpdatePluginInput, scope?: WriteScope) {
  return client.updatePlugin(id, input, scope);
}

export function deletePlugin(client: ApiClient, id: string, scope?: WriteScope) {
  return client.deletePlugin(id, scope);
}

export function setAgentPlugin(
  client: ApiClient,
  agentId: string,
  pluginId: string,
  enabled: boolean,
  scope?: WriteScope,
) {
  return client.setAgentPlugin(agentId, pluginId, enabled, scope);
}

export function removeAgentPlugin(client: ApiClient, agentId: string, pluginId: string, scope?: WriteScope) {
  return client.removeAgentPlugin(agentId, pluginId, scope);
}

export function useInstallPluginTemplateMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: InstallPluginTemplateInput) => installPluginTemplate(api, input, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function usePreviewGitPluginMutation(api: ApiClient, wsId: string) {
  return useMutation({
    mutationFn: (input: PreviewGitPluginInput) => previewGitPlugin(api, input, { workspaceId: wsId }),
  });
}

export function useInstallGitPluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: InstallGitPluginInput) => installGitPlugin(api, input, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function useSyncGitPluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, ...confirmation }: SyncGitPluginInput) =>
      syncGitPlugin(api, id, confirmation, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function useCreatePluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CreatePluginInput) => createPlugin(api, input, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function useUpdatePluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdatePluginInput }) =>
      updatePlugin(api, id, input, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function usePreviewPluginUIMutation(api: ApiClient, wsId: string) {
  return useMutation({
    mutationFn: (input: PreviewPluginUIInput) => api.previewPluginUI(input, { workspaceId: wsId }),
  });
}

export function useReplacePluginUIMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, ...input }: ReplacePluginUIInput & { id: string }) => api.replacePluginUI(id, input, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function useDeletePluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => deletePlugin(api, id, { workspaceId: wsId }),
    onSuccess: () => refreshPlugins(queryClient, wsId),
  });
}

export function useSetAgentPluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ agentId, pluginId, enabled }: SetAgentPluginInput) =>
      setAgentPlugin(api, agentId, pluginId, enabled, { workspaceId: wsId }),
    onSuccess: (_, { agentId }) =>
      queryClient.invalidateQueries({ queryKey: workKeys.agentPlugins(wsId, agentId), exact: true }),
  });
}

export function useRemoveAgentPluginMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ agentId, pluginId }: RemoveAgentPluginInput) =>
      removeAgentPlugin(api, agentId, pluginId, { workspaceId: wsId }),
    onSuccess: (_, { agentId }) =>
      queryClient.invalidateQueries({ queryKey: workKeys.agentPlugins(wsId, agentId), exact: true }),
  });
}
