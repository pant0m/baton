"use client";

import {
  createApiClient, createLastWorkspaceStore, getCurrentWorkspaceId, shouldRetryRequest,
} from "@baton/core";
import { ApiProvider, LastWorkspaceProvider } from "@baton/views";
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
  const [api] = useState(() => createApiClient({ baseUrl: "", getCsrfToken, getWorkspaceId: getCurrentWorkspaceId }));
  const [workspaces] = useState(() => createLastWorkspaceStore(createBrowserStorage()));

  return (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>
        <LastWorkspaceProvider store={workspaces}>
          <WebNavigation>{children}</WebNavigation>
        </LastWorkspaceProvider>
      </ApiProvider>
    </QueryClientProvider>
  );
}
