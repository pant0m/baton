import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchPlugins(client: ApiClient, scope?: RequestScope) {
  return client.listPlugins(scope);
}

export function pluginsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.plugins(wsId),
    queryFn: ({ signal }) => fetchPlugins(api, { workspaceId: wsId, signal }),
  });
}

/** One plugin with its files, such as the baton-ui.json an administrator edits. */
export function pluginQueryOptions(api: ApiClient, wsId: string, pluginId: string) {
  return queryOptions({
    queryKey: [...workKeys.plugins(wsId), "detail", pluginId] as const,
    queryFn: ({ signal }) => api.getPlugin(pluginId, { workspaceId: wsId, signal }),
  });
}

export function fetchPluginCatalog(client: ApiClient, scope?: RequestScope) {
  return client.listPluginCatalog(scope);
}

export function pluginCatalogQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.pluginCatalog(wsId),
    queryFn: ({ signal }) => fetchPluginCatalog(api, { workspaceId: wsId, signal }),
  });
}

export function fetchAgentPlugins(client: ApiClient, agentId: string, scope?: RequestScope) {
  return client.listAgentPlugins(agentId, scope);
}

export function agentPluginsQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({
    queryKey: workKeys.agentPlugins(wsId, agentId),
    queryFn: ({ signal }) => fetchAgentPlugins(api, agentId, { workspaceId: wsId, signal }),
  });
}

export function publishedPluginPagesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.pluginPages(wsId),
    queryFn: ({ signal }) => api.listPluginPages({ workspaceId: wsId, signal }),
    refetchInterval: 30_000,
  });
}
