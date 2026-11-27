"use client";

import {
  createApiClient, createLastWorkspaceStore, createSidebarStore, getCurrentWorkspaceId, shouldRetryRequest,
} from "@baton/core";
import { ApiProvider, ChatDraftProvider, IssueViewProvider, LastWorkspaceProvider, SidebarProvider } from "@baton/views";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { getCsrfToken } from "../platform/cookies";
import { WebNavigation } from "../platform/navigation";
import { createBrowserStorage, createDurableBrowserStorage } from "../platform/storage";

export function Providers({ children }: { children: ReactNode }) {
  const [client] = useState(() => new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetryRequest },
      mutations: { retry: false },
    },
  }));
  const [api] = useState(() => createApiClient({ baseUrl: "", getCsrfToken, getWorkspaceId: getCurrentWorkspaceId }));
  const [storage] = useState(createBrowserStorage);
  const [chatDraftStorage] = useState(createDurableBrowserStorage);
  const [workspaces] = useState(() => createLastWorkspaceStore(storage));
  const [sidebar] = useState(() => createSidebarStore(storage));

  return (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>
        <LastWorkspaceProvider store={workspaces}>
          <IssueViewProvider storage={storage}>
            <ChatDraftProvider storage={chatDraftStorage}>
              <SidebarProvider store={sidebar}>
                <WebNavigation>{children}</WebNavigation>
              </SidebarProvider>
            </ChatDraftProvider>
          </IssueViewProvider>
        </LastWorkspaceProvider>
      </ApiProvider>
    </QueryClientProvider>
  );
}
