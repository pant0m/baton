"use client";

import {
  createApiClient, createLastWorkspaceStore, createOnboardingGuideStore, createSidebarStore, createThemeStore,
  getCurrentWorkspaceId, shouldRetryRequest,
} from "@baton/core";
import { ApiProvider } from "@baton/views/platform/api-context";
import { ChatDraftProvider } from "@baton/views/chats/chat-draft-store";
import { IssueViewProvider } from "@baton/views/shared/issue-view-provider";
import { LanguageProvider } from "@baton/views/platform/language-provider";
import { LastWorkspaceProvider } from "@baton/views/platform/last-workspace";
import { OnboardingGuideProvider } from "@baton/views/platform/onboarding-guide";
import { SidebarProvider } from "@baton/views/layout/sidebar-provider";
import { ThemeProvider } from "@baton/views/platform/theme-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { usePathname } from "next/navigation";
import { lazy, useState, type ReactNode } from "react";
import { getCsrfToken } from "../platform/cookies";
import { WebNavigation } from "../platform/navigation";
import { createBrowserStorage, createDurableBrowserStorage } from "../platform/storage";

const WorkspaceSetupGuide = lazy(() =>
  import("@baton/views/onboarding/workspace-setup-guide").then(({ WorkspaceSetupGuide }) => ({ default: WorkspaceSetupGuide })),
);

export function Providers({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const publicPage = pathname === "/login" || pathname.startsWith("/invite/");
  const [client] = useState(() => new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetryRequest, staleTime: 30_000, refetchOnWindowFocus: false },
      mutations: { retry: false },
    },
  }));
  const [api] = useState(() => createApiClient({ baseUrl: "", getCsrfToken, getWorkspaceId: getCurrentWorkspaceId }));
  const [storage] = useState(createBrowserStorage);
  const [chatDraftStorage] = useState(createDurableBrowserStorage);
  const [workspaces] = useState(() => createLastWorkspaceStore(storage));
  const [onboardingGuide] = useState(() => createOnboardingGuideStore(storage));
  const [sidebar] = useState(() => createSidebarStore(storage));
  const [theme] = useState(() => createThemeStore(storage));

  return (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>
        <LastWorkspaceProvider store={workspaces}>
          <IssueViewProvider storage={storage}>
            <ChatDraftProvider storage={chatDraftStorage}>
              <ThemeProvider store={theme}>
                <OnboardingGuideProvider store={onboardingGuide} renderGuide={WorkspaceSetupGuide}>
                  <SidebarProvider store={sidebar}>
                    <WebNavigation><LanguageProvider publicPage={publicPage}>{children}</LanguageProvider></WebNavigation>
                  </SidebarProvider>
                </OnboardingGuideProvider>
              </ThemeProvider>
            </ChatDraftProvider>
          </IssueViewProvider>
        </LastWorkspaceProvider>
      </ApiProvider>
    </QueryClientProvider>
  );
}
