"use client";

import {
  createApiClient, createLastWorkspaceStore, getCurrentWorkspaceId, shouldRetryRequest, workKeys,
} from "@baton/core";
import { ApiProvider, IssueViewProvider, LastWorkspaceProvider } from "@baton/views";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { getCsrfToken } from "../platform/cookies";
import { WebNavigation } from "../platform/navigation";
import { createBrowserStorage } from "../platform/storage";

export function Providers({ children }: { children: ReactNode }) {
  const [client] = useState(() => new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetryRequest },
      mutations: { retry: false },
    },
  }));
  const [api] = useState(() => {
    const http = createApiClient({ baseUrl: "", getCsrfToken, getWorkspaceId: getCurrentWorkspaceId });
    return {
      ...http,
      async deleteProject(id: string) {
        const workspaceId = getCurrentWorkspaceId();
        await http.deleteProject(id);
        // Refresh local pins even when the project deletion event cannot reach this client.
        if (workspaceId) void client.invalidateQueries({
          queryKey: workKeys.pins(workspaceId), exact: true,
          refetchType: getCurrentWorkspaceId() === workspaceId ? "active" : "none",
        });
      },
    };
  });
  const [storage] = useState(createBrowserStorage);
  const [workspaces] = useState(() => createLastWorkspaceStore(storage));

  return (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>
        <LastWorkspaceProvider store={workspaces}>
          <IssueViewProvider storage={storage}>
            <WebNavigation>{children}</WebNavigation>
          </IssueViewProvider>
        </LastWorkspaceProvider>
      </ApiProvider>
    </QueryClientProvider>
  );
}
